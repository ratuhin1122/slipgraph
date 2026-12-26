"""Prove that a backup can be restored. Run with: make restore-drill

Builds a small system with two workspaces, backs it up, restores the backup into a new
database server, and checks row counts, tenant isolation and the audit chain there.
Uses two Compose projects of its own and removes them afterwards, so it never touches
your data. Exits with an error if any check fails.
"""
import json
import os
import subprocess
import sys
import tempfile
import time
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
SOURCE, RESTORED, IMAGE = "slipgraph-drill", "slipgraph-restored", "slipgraph-drill"
PORTS = {SOURCE: ("18080", "15173"), RESTORED: ("18081", "15174")}
os.environ["PUBLIC_ORIGIN"] = "http://localhost:15173"
import smoke_client  # noqa: E402  (reads PUBLIC_ORIGIN when imported)

COUNTS = """SELECT format('SELECT %L, count(*) FROM %I.%I', table_schema||'.'||table_name, table_schema, table_name)
FROM information_schema.tables WHERE table_type='BASE TABLE' AND table_schema IN ('app','identity','migrations') ORDER BY 1 \\gexec"""
# Every tenant table must have row-level security enabled and forced.
UNPROTECTED = """SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
WHERE n.nspname='app' AND c.relkind='r' AND NOT (c.relrowsecurity AND c.relforcerowsecurity)"""


def compose(project, *arguments, **options):
    api, web = PORTS[project]
    environment = os.environ | {"COMPOSE_PROJECT_NAME": project, "API_PORT": api, "WEB_PORT": web, "SLIPGRAPH_IMAGE": IMAGE, "SLIPGRAPH_VERSION": "drill"}
    environment |= {name: "mock" for name in ["LLM_PROVIDER", "TRANSCRIPTION_PROVIDER", "EMBEDDING_PROVIDER"]}
    return subprocess.run(["docker", "compose", *arguments], cwd=ROOT, env=environment, check=True, **options)


def sql(project, query, role="postgres"):
    """Run psql as the superuser, or as the application's own role with its password."""
    command = ["psql", "-XAtq", "-v", "ON_ERROR_STOP=1", "-d", "slipgraph", "-U", role]
    if role != "postgres":
        command = ["sh", "-c", 'PGPASSWORD=$(cat /run/app/app_password) exec "$@"', "sh", *command, "-h", "127.0.0.1"]
    return compose(project, "exec", "-T", "postgres", *command, input=query.encode(), stdout=subprocess.PIPE).stdout.decode().replace("\r", "").strip()


def step(text):
    print(f"[{time.strftime('%H:%M:%S')}] {text}", flush=True)


def check(condition, text):
    if not condition:
        sys.exit(f"FAILED: {text}")
    step(f"ok: {text}")


def seed():
    """Two workspaces with a project, a task and a chat message each."""
    workspaces = []
    for index, name in enumerate(["Drill A", "Drill B"]):
        smoke_client.cookies.clear()
        session = smoke_client.fixture_identity(name, index)
        project = smoke_client.mutate("POST", "/projects", {"name": f"{name} project", "description": "", "start": "2030-01-01T00:00:00Z", "launch_due": None})
        smoke_client.mutate("POST", f"/projects/{project['id']}/tasks", {"title": f"{name} task", "description": "", "status": "todo", "owner_id": None, "start": "2030-01-01T00:00:00Z", "due": "2030-01-02T00:00:00Z", "estimate_minutes": 60, "milestone": False})
        workspaces.append(session["workspace_id"])
    return workspaces


def wait_until_quiet(project):
    for _ in range(60):
        if sql(project, "SELECT count(*) FROM app.events WHERE published_at IS NULL") == "0":
            return
        time.sleep(1)
    sys.exit("FAILED: the worker did not finish its queue")


def copy_volume(name):
    """Backups must include the authentication key and recordings, not only the database."""
    subprocess.run(["docker", "run", "--rm", "-v", f"{SOURCE}_{name}:/from:ro", "-v", f"{RESTORED}_{name}:/to", "alpine:3.23", "sh", "-c", "cp -a /from/. /to/"], check=True)


def verify_as_admin():
    """The real command, signed in to the restored system as workspace A's admin."""
    smoke_client.origin = "http://localhost:15174"
    smoke_client.cookies.clear()
    smoke_client.mutate("POST", "/auth/login", smoke_client.fixture_accounts[0])
    names = [project["name"] for project in smoke_client.request("GET", "/projects")]
    check(names == ["Drill A project"], "a user signs in and sees their own project only")
    result = compose(RESTORED, "exec", "-T", "api", "sh", "-c", "IFS= read -r SLIPGRAPH_SESSION; export SLIPGRAPH_SESSION; exec /app/slipgraph audit verify",
                     input=(smoke_client.cookies["__Host-slipgraph_access"] + "\n").encode(), stdout=subprocess.PIPE)
    return json.loads(result.stdout)


def drill(directory):
    started = time.monotonic()
    step("Starting the source system")
    compose(SOURCE, "up", "-d", "--build", "--wait", "--wait-timeout", "180")
    workspace_a, workspace_b = seed()
    wait_until_quiet(SOURCE)
    compose(SOURCE, "stop", "web", "api", "worker")

    step("Backing up")
    backup = Path(directory) / "slipgraph.dump"
    with backup.open("wb") as target:
        compose(SOURCE, "exec", "-T", "postgres", "pg_dump", "-U", "postgres", "-Fc", "slipgraph", stdout=target)
    before = sql(SOURCE, COUNTS)

    restoring = time.monotonic()
    step("Restoring into a new database server")
    compose(RESTORED, "create", "--no-build", stdout=subprocess.DEVNULL)
    for volume in ["app_credentials", "meeting_media"]:
        copy_volume(volume)
    compose(RESTORED, "up", "-d", "--no-build", "--wait", "--wait-timeout", "120", "postgres")
    with backup.open("rb") as source:
        compose(RESTORED, "exec", "-T", "postgres", "pg_restore", "-U", "postgres", "-d", "slipgraph", "--clean", "--if-exists", "--exit-on-error", "--single-transaction", stdin=source)
    after = sql(RESTORED, COUNTS)
    check(before == after and "app.audit_log|0" not in after, f"all {len(after.splitlines())} tables have the same number of rows")

    check(sql(RESTORED, UNPROTECTED) == "0", "row-level security is enabled and forced on every tenant table")
    read = "BEGIN; SELECT set_config('app.workspace_id','%s',true) \\g /dev/null\nSELECT count(*), count(*) FILTER (WHERE workspace_id<>'%s') FROM app.projects; COMMIT;"
    check(sql(RESTORED, read % (workspace_a, workspace_a), "slipgraph_app") == "1|0", "the application role reads workspace A only when working for A")
    check(sql(RESTORED, read % (workspace_b, workspace_b), "slipgraph_app") == "1|0", "the application role reads workspace B only when working for B")
    check(sql(RESTORED, "SELECT rolsuper OR rolbypassrls FROM pg_roles WHERE rolname='slipgraph_app'") == "f", "the application role cannot bypass row-level security")

    step("Starting the application on the restored database")
    os.environ["PUBLIC_ORIGIN"] = "http://localhost:15174"
    compose(RESTORED, "up", "-d", "--no-build", "--wait", "--wait-timeout", "180")
    audit = verify_as_admin()
    check(audit["valid"] and audit["entries"] >= 3, f"slipgraph audit verify passes with {audit['entries']} entries")
    step(f"PASSED. Restore took {time.monotonic() - restoring:.0f} s, the whole drill {time.monotonic() - started:.0f} s.")


def remove():
    for project in [SOURCE, RESTORED]:
        compose(project, "down", "--volumes", "--timeout", "5", stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    subprocess.run(["docker", "image", "rm", f"{IMAGE}:drill", f"{IMAGE}-web:drill"], check=False, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)


def main():
    remove()
    try:
        with tempfile.TemporaryDirectory() as directory:
            drill(directory)
    finally:
        remove()


if __name__ == "__main__":
    main()
