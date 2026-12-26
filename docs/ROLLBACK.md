# Deploy, roll back and restore

These steps are for the Compose stack on one server. All commands run from the
repository root. Set `COMPOSE_PROJECT_NAME` if the stack is not called `slipgraph`.

## Deploy

```sh
python scripts/release.py build 1.4.0
python scripts/release.py deploy 1.4.0
```

A version is built once and never changes. `deploy` then:

1. starts Postgres and Redis if needed and backs up the database to `.release/<project>/`;
2. applies new migrations while the old version keeps running;
3. replaces the worker, the API and the web server, one at a time. Each must pass its
   health check before the next starts;
4. loads the site through the web server.

If a step after the migrations fails, the previous version is started again and the
command exits with an error. Expect a few seconds of refused requests while the API
container is replaced: there is one instance of each service.

Database dumps hold private data. Move them to encrypted storage and delete old ones.

## Roll back a bad release

Roll back when `HighErrorRate`, `ServiceDown` or `JobsFailing` starts after a deploy.

```sh
python scripts/release.py rollback
```

This starts the previous version and leaves the database as it is. Then check that
<http://localhost:5173> opens, the alert clears and the log shows no new errors.

It works because migrations only add things (see below). It goes back one version; to
go further, `deploy` the older version by name.

## Migrations: expand, then contract

The old version runs during every deploy and after every rollback, so a release may
only add tables, columns and indexes. `TestNewMigrationsOnlyAdd` enforces this. To
rename or remove something, use two releases:

1. **Expand:** add the new column and write to both. Release and let it settle.
2. **Contract:** in a later release, remove the old column in a file named
   `NNNNN_contract_*.sql`. After that release, do not roll back past step 1.

Every migration has a tested way down, but undoing one deletes the data it holds. Use
it only if a migration itself is broken, and back up first:

```sh
docker compose run --rm migrate /app/migrate down-to 10
```

Going below version 6 is refused once agent history exists, rather than losing it.

## Restore a backup

A database dump alone is not enough. Back up these together:

- the database dump;
- the `app_credentials` volume. Without its `auth_key`, everyone is signed out, the
  worker silently skips every workspace, and GitHub tokens cannot be read;
- the `meeting_media` volume, which holds the recordings.

To restore, follow the steps that `scripts/restore_drill.py` runs: create the new
stack, copy the two volumes, start only Postgres, run `pg_restore`, compare row counts,
then start everything and run `slipgraph audit verify` as an admin.

Changes made after the backup are lost, and the audit chain ends where the backup
does. Compare it with your exported chain heads.

## Restore drill

```sh
make restore-drill
```

This builds a small system, backs it up, restores it into a new database server and
checks row counts, tenant isolation, sign-in and the audit chain. It uses projects of
its own and does not touch your data. Run it monthly and after every change to
backups. The last recorded result is in [TEST_REPORT.md](TEST_REPORT.md).
