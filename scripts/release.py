"""Build, deploy and roll back versioned releases of the Compose stack.

    python scripts/release.py build 1.4.0
    python scripts/release.py deploy 1.4.0
    python scripts/release.py rollback

deploy backs up the database, applies the new migrations while the old version keeps
running, then replaces one service at a time. Each must become healthy before the next
starts. If one does not, the previous version is put back and the command fails.
Migrations are never undone here: they only add, so the previous version still works.
"""
import argparse
import json
import os
import re
import subprocess
import sys
import time
import urllib.error
import urllib.request
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
PROJECT = os.environ.get("COMPOSE_PROJECT_NAME", "slipgraph")
STATE = ROOT / ".release" / PROJECT
IMAGE = os.environ.get("SLIPGRAPH_IMAGE", "slipgraph")
WEB = "http://127.0.0.1:" + os.environ.get("WEB_PORT", "5173")
# The worker understands events of both versions, so it goes first.
SERVICES = ["worker", "api", "web"]
WAIT_SECONDS = "120"


def compose(version, *arguments, check=True, **options):
    environment = os.environ | {"SLIPGRAPH_VERSION": version, "COMPOSE_PROJECT_NAME": PROJECT}
    return subprocess.run(["docker", "compose", *arguments], cwd=ROOT, env=environment, check=check, **options)


def valid(version):
    if not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9._-]{0,127}", version) or version in ("latest", "dev"):
        raise argparse.ArgumentTypeError("use a fixed version such as 1.4.0 or a commit ID")
    return version


def exists(image):
    return subprocess.run(["docker", "image", "inspect", image], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, check=False).returncode == 0


def load():
    path = STATE / "state.json"
    return json.loads(path.read_text()) if path.exists() else {"current": None, "previous": None}


def save(current, previous):
    STATE.mkdir(parents=True, exist_ok=True)
    (STATE / "state.json").write_text(json.dumps({"current": current, "previous": previous}) + "\n")


def build(version):
    if exists(f"{IMAGE}:{version}"):
        sys.exit(f"{version} is already built. Versions never change; choose a new one.")
    # migrate, api and worker share one image.
    compose(version, "build", "api", "web")


def backup(version):
    """Write a complete database dump. It holds private data: keep it access-controlled."""
    STATE.mkdir(parents=True, exist_ok=True)
    path = STATE / f"before-{version}-{time.strftime('%Y%m%dT%H%M%S')}.dump"
    descriptor = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL | getattr(os, "O_BINARY", 0), 0o600)
    with os.fdopen(descriptor, "wb") as target:
        compose(version, "exec", "-T", "postgres", "pg_dump", "-U", "postgres", "-Fc", "slipgraph", stdout=target)
    if path.stat().st_size == 0:
        raise RuntimeError("backup is empty")
    return path


def start(version, service):
    compose(version, "up", "-d", "--no-build", "--no-deps", "--wait", "--wait-timeout", WAIT_SECONDS, service)


def check_site():
    """Ask through the web server, the way a user's browser does."""
    for path in ["/", "/api/healthz"]:
        for attempt in range(10):
            try:
                with urllib.request.urlopen(WEB + path, timeout=10) as response:
                    if response.status == 200:
                        break
            except (urllib.error.URLError, OSError):
                pass
            time.sleep(2)
        else:
            raise RuntimeError(f"{path} does not answer")


def replace(version):
    for service in SERVICES:
        print(f"Starting {service} {version}", flush=True)
        start(version, service)
    check_site()


def deploy(version):
    for image in [f"{IMAGE}:{version}", f"{IMAGE}-web:{version}"]:
        if not exists(image):
            sys.exit(f"{image} not found. Build or pull it first.")
    current = load()["current"]
    compose(version, "up", "-d", "--no-build", "--wait", "--wait-timeout", WAIT_SECONDS, "postgres", "redis")
    # Always: a stack that was not started by this script may already hold data.
    print(f"Backup: {backup(version)}", flush=True)
    compose(version, "run", "--rm", "migrate")
    try:
        replace(version)
    except (subprocess.CalledProcessError, RuntimeError) as error:
        if current is None:
            sys.exit(f"{version} is not healthy: {error}. There is no earlier version to return to.")
        print(f"{version} is not healthy: {error}. Returning to {current}.", flush=True)
        replace(current)
        sys.exit(f"Deploy of {version} failed; {current} is running again.")
    save(version, current if current != version else load()["previous"])
    print(f"{version} is running", flush=True)


def rollback():
    state = load()
    if not state["previous"]:
        sys.exit("There is no previous version to return to.")
    replace(state["previous"])
    save(state["previous"], None)
    print(f"{state['previous']} is running again", flush=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    commands = parser.add_subparsers(dest="command", required=True)
    for name in ["build", "deploy"]:
        commands.add_parser(name).add_argument("version", type=valid)
    commands.add_parser("rollback")
    arguments = parser.parse_args()
    if arguments.command == "rollback":
        rollback()
    else:
        {"build": build, "deploy": deploy}[arguments.command](arguments.version)


if __name__ == "__main__":
    main()
