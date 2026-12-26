# Running the tests

| What | Command | Needs |
|---|---|---|
| Unit and frontend tests | `make test-unit` | Go, Node |
| Everything, with real Postgres and Redis | `make test` | Docker |
| Linters and vulnerability checks | `make lint` | |
| User flows in a browser | see below | Docker |
| Property tests, further than usual | `go test ./internal/risk ./internal/policy -rapid.checks=2000 -rapid.nofailfile` | |
| Mutation tests | `gremlins unleash --schemata --workers 2 ./internal/risk` | [gremlins](https://github.com/go-gremlins/gremlins) v0.10.2 |
| Fuzz tests | `go test ./internal/proposals -run=^$ -fuzz=FuzzDecodeAgentOutput -fuzztime=30s` | |
| Alert rules | the `alerts` job in `.github/workflows/ci.yml` | Docker |
| Deploy and rollback | `python scripts/release_drill.py` | Docker |
| Backup and restore | `make restore-drill` | Docker |

The integration tests hash real passwords. Do not run more than two of them at once on
a small computer: password checks then exceed the database's 10-second limits.

## User flows

The tests sign up three people, so use a stack you can throw away. Sign-ups are limited
to five an hour per address; a second run within the hour needs a new stack.

```sh
export COMPOSE_PROJECT_NAME=slipgraph-e2e
export LLM_PROVIDER=mock TRANSCRIPTION_PROVIDER=mock EMBEDDING_PROVIDER=mock
export LLM_DAILY_COST_MICROUSD=10000000   # the default budget ends partway through
docker compose up --build -d --wait
npx --prefix web playwright install chromium   # or set E2E_CHANNEL=chrome
npm --prefix web run test:e2e
docker compose down --volumes
```
