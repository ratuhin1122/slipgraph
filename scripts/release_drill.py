"""Deploy two versions, refuse a broken third and roll back, on a throwaway stack.

Uses the same scripts/release.py that operators run, in a Compose project of its own
that is removed afterwards.
"""
import os
import shutil
import subprocess
import sys
import time
import urllib.request
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
PROJECT, IMAGE, WEB = "slipgraph-release-drill", "slipgraph-release-drill", "15175"
os.environ |= {"COMPOSE_PROJECT_NAME": PROJECT, "SLIPGRAPH_IMAGE": IMAGE, "API_PORT": "18082", "WEB_PORT": WEB}


def release(*arguments, succeeds=True):
    print("release.py", *arguments, flush=True)
    result = subprocess.run([sys.executable, str(ROOT / "scripts/release.py"), *arguments], cwd=ROOT, check=False)
    if (result.returncode == 0) != succeeds:
        sys.exit(f"FAILED: {arguments} returned {result.returncode}")


def docker(*arguments, **options):
    return subprocess.run(["docker", *arguments], cwd=ROOT, check=True, **options)


def expect(version):
    """The site answers and every service runs exactly this version."""
    with urllib.request.urlopen(f"http://127.0.0.1:{WEB}/api/healthz", timeout=10) as response:
        assert response.status == 200
    for service, image in {"api": IMAGE, "worker": IMAGE, "web": IMAGE + "-web"}.items():
        running = docker("inspect", "--format", "{{.Config.Image}} {{.State.Health.Status}}", f"{PROJECT}-{service}-1", stdout=subprocess.PIPE).stdout.decode().split()
        if running != [f"{image}:{version}", "healthy"]:
            sys.exit(f"FAILED: {service} is {running}, expected {version}")
    print(f"ok: every service runs {version} and is healthy", flush=True)


def remove():
    subprocess.run(["docker", "compose", "down", "--volumes", "--timeout", "5"], cwd=ROOT, check=False, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    images = [f"{name}:{version}" for name in [IMAGE, IMAGE + "-web"] for version in ["1.0.0", "1.1.0", "1.2.0-broken"]]
    subprocess.run(["docker", "image", "rm", *images], check=False, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    shutil.rmtree(ROOT / ".release" / PROJECT, ignore_errors=True)


def main():
    started = time.monotonic()
    remove()
    try:
        release("build", "1.0.0")
        release("deploy", "1.0.0")
        expect("1.0.0")
        release("build", "1.0.0", succeeds=False)
        release("build", "1.1.0")
        release("deploy", "1.1.0")
        expect("1.1.0")
        # A release whose API starts and exits at once.
        docker("build", "-q", "-t", f"{IMAGE}:1.2.0-broken", "-", input=f"FROM {IMAGE}:1.1.0\nRUN rm /app/api && ln -s /bin/false /app/api\n".replace("RUN", "USER 0\nRUN").encode() + b"USER 10001:10001\n")
        docker("tag", f"{IMAGE}-web:1.1.0", f"{IMAGE}-web:1.2.0-broken")
        release("deploy", "1.2.0-broken", succeeds=False)
        expect("1.1.0")
        release("rollback")
        expect("1.0.0")
        print(f"PASSED in {time.monotonic() - started:.0f} s", flush=True)
    finally:
        remove()


if __name__ == "__main__":
    main()
