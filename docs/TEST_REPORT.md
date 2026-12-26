# Test report

Results are recorded only for checks that were run and whose output was read.
Host: Windows 11, 8 CPUs, 8 GB RAM, Go 1.27.0, Node 24.11.1, Docker 29.9.2.
`make` is not installed on this host, so Makefile commands were run directly.
The project rules followed are in `AGENTS.md`; there is no `CLAUDE.md`.

## Summary (2026-12-26, branch `test/full-verification`)

All phases, 0 to 12, were carried out, and the last full run passed on the development
computer. The first CI run on GitHub failed in two jobs, `compose` and `mutation`. "After
the first CI run", at the end, gives the causes and fixes.

| | Before | Now |
|---|---|---|
| Integration tests of the application, each also run with only row-level security in place | 15 | 54 |
| Browser flow steps | 0 | 9 |
| Property tests, alert rule tests, migration down/up test, deploy and restore drills | none | added |

One more integration test, the opt-in 100,000-item search benchmark, is always skipped.

| Phase | Tests and tools added | Bugs fixed |
|---|---|---|
| 0 Baseline | - | Vulnerable npm packages |
| 1 Sign-in and permissions | 68 operations x 5 callers, 7 HTTP test groups | 1 |
| 2 Tenant isolation | 4 tests, 1 extended | 0 |
| 3 Input validation | 5 tests, 2 fuzz targets | 4 |
| 4 Error handling | 8 tests | 4 |
| 5 Retries | 5 tests | 0 |
| 6 Agent safety | 2 tests | 0 |
| 7 Audit log | 3 tests | 1 |
| 8 Property and mutation | 7 property tests, boundary tests | 0 |
| 9 User flows | 9 browser steps | 0 |
| 10 Metrics and alerts | 4 tests, 12 tested alert rules | 1 |
| 11 Deployment | 3 tests, 2 drills | 0 |
| 12 CI | CI jobs; one hidden test added to Git | 1 |
| After the first CI run | 1 test | 1 |

Each phase below names its bugs and the test that reproduces each one. The most serious:
while Redis was down, one failed chat notification stopped approved changes from being
applied; and a brief database fault permanently failed an approved change.

**Mutation score:** policy 96% to 100%, risk about 67% to 93%, proposals 40% to 94%. The
proposals figure covers only the 15% of that package that fast tests reach.

### Decisions for you

1. **Default model budget.** 1 USD a day per workspace runs out after about one plan and
   one delay message, because worst-case prices are reserved and never given back.
2. **Go 1.27.0 on the development computer** has 19 known vulnerabilities. Update to
   1.27.5 or later. CI and the Docker image are not affected.
3. **The `low` risk level can never occur.**
4. **No audit-log page exists;** admins can only check that the record is intact.
5. **No alert reaches anyone** until an Alertmanager is configured.

### Flaky tests

- One sign-in in `TestEveryEndpointForEveryRole` failed once with a 500, with four heavy
  test programs running at once. It has not recurred in the eleven runs since, with at
  most two.
- Once, testcontainers could not find Docker when three programs started together.

### Gaps and risks

- Not run on the development computer: Playwright's own Chromium (installed Chrome was
  used). The CI browser job uses it, and passed.
- No real model, transcription or GitHub service was contacted, so real model quality and
  resistance to prompt injection are unproven. The tests prove that a hostile model can
  only suggest changes.
- No load test. The deploy drill had no user traffic, one server and an empty database.
- Password reset has no HTTP endpoint and comments do not exist, so neither has such tests.
- Long non-English text is refused early in chat, briefs and search (Phase 3).
- A retried event can arrive after newer ones (Phase 4). An over-budget workspace retries
  its indexing jobs every second (Phase 10).
- Deleting the newest audit rows together with the stored chain head cannot be detected
  unless heads are exported elsewhere (Phase 7).
- Backups are not scheduled or encrypted by these scripts.

## Phase 0: baseline (2026-12-25, commit 2fc2e86)

| Check | Result |
|---|---|
| `go build`, `go vet` | Pass |
| Unit tests with `-race`, and `go test ./...` | Pass |
| golangci-lint v2.15.0 | Pass, 0 issues |
| gosec v2.30.0 | Pass, 0 issues in 82 files, 0 suppressions |
| govulncheck v1.9.0 on Go 1.27.0 | **Fail**: 19 standard-library vulnerabilities |
| govulncheck v1.9.0 on Go 1.27.5 and 1.26.12 | Pass, 0 affecting vulnerabilities |
| Frontend typecheck, lint, build | Pass |
| Frontend tests | Pass, 20 tests in 8 files after the dependency update |
| `npm audit` | **Fail**: 14 vulnerable packages (2 critical, 4 high, 8 moderate); fixed below |
| Showcase script tests | Pass, 4 tests |
| Database integration tests (Docker) | Pass |
| Auth and tenant integration tests (Docker, `-race`) | Pass, 15 tests; 1 skipped |
| Same suite with application workspace filters removed (`rlstest`) | Pass, 15 tests; 1 skipped |
| `BenchmarkImpact10K` | 13.0 ms per operation, 3 iterations |

Skipped: `TestSearchBenchmark` is an opt-in 100,000-item performance benchmark.

### Fixed

- **Vulnerable npm packages.** `npm audit fix`, without `--force`, updated the
  lockfile; `npm audit` now reports 0. DOMPurify 3.5 declares that `sanitize` may
  return `null`, which failed the typecheck in four components. They now render
  empty text in that case. The failing typecheck and build reproduced the problem.

### Open

- Go 1.27.0 on the development host contains the 19 vulnerabilities above. Builds
  should use 1.27.5 or later, or 1.26.12 or later. CI and the Docker image already
  follow the latest 1.26 patch.

## Phase 1: authentication and permissions

### Added

- `api/endpoint-access.json` holds the literal expected status of all 68 OpenAPI
  operations for five callers: admin, member, viewer, anonymous and the admin of
  another workspace (340 combinations). `TestEveryEndpointForEveryRole` sends each
  request. `TestEveryOpenAPIOperationHasExpectedAccessForEveryRole` needs no Docker
  and fails CI when an operation has no expected access.
- Seven HTTP test groups: expired, revoked and tampered sessions; CSRF binding; login
  lockout; signup rate limit; invitations; role escalation; password reset tokens.

### Bugs found and fixed

| Bug | Reproducing test |
|---|---|
| Refreshing without a refresh cookie returned 403 instead of 401. Access was refused either way. | `TestEveryEndpointForEveryRole/refresh/anonymous` |

### Results

The first full run failed twice; neither failure was an application bug:

- `mapGitHubIssue/admin` returned 404 because the matrix had already disconnected
  GitHub. The matrix now restores connections before each request.
- golangci-lint reported an unused assignment in an existing integration test. The
  baseline and CI did not lint files with the `integration` tag; they now do.

After these test and lint changes, the affected tests and lint were rerun and passed.
The other tests were not repeated, because no application code changed after that run.

| Check | Result |
|---|---|
| `go vet`, unit tests with `-race`, database integration | Pass |
| Auth integration, 24 tests | 23 pass, 1 intentional skip |
| Same suite with application workspace filters removed | 23 pass, 1 intentional skip |
| golangci-lint, including integration tests | Pass, 0 issues |
| Frontend typecheck, lint, tests | Pass |

### Notes

- Password reset has no HTTP endpoint, so its tokens are tested at the service API.
- Once, when three test programs started together, testcontainers failed to find
  Docker ("rootless Docker is not supported on Windows"). It has not recurred with
  staggered starts. This is a local setup flake.
- The auth suite time limit in CI and the Makefile is now 20 minutes, up from 8.

## Phase 2: tenant isolation

Earlier tests already attacked every endpoint, job type, table read and search path
from another workspace. This phase added the cases they did not cover.

### Added

- `TestOtherWorkspaceCannotReachOrChangeAnything`: workspace B calls every operation
  on workspace A's objects, and names A's objects inside requests on its own. Every
  attempt returns 404, partial recording downloads included. A's view of its
  projects, chat, proposals, meetings and integrations is identical before and after.
- `TestMemberOfBothWorkspacesSeesOnlyTheCurrentOne`: belonging to two workspaces does
  not merge them, and switching ends the previous session.
- `TestLiveUpdatesStayInsideTheWorkspace`: B's open websocket receives nothing about
  A's messages or typing, and a frame that names a workspace is refused.
- `TestRuntimeDatabaseRoleHasNoPrivilegedAccess`: the application role is not a
  superuser, cannot bypass RLS, owns nothing and belongs to no other role. No tenant
  table lacks enabled and forced RLS.
- `TestEveryTenantTableRLSWithoutApplicationFilters` now also attempts a foreign
  INSERT, UPDATE and DELETE on every tenant table, and reads each table without a
  workspace set.

### Bugs found

None.

### Results

| Check | Result |
|---|---|
| `go vet`, unit tests with `-race`, golangci-lint, database integration | Pass |
| Auth integration, 28 tests | 27 pass, 1 intentional skip |
| Same suite with application workspace filters removed | 27 pass, 1 intentional skip |

Frontend checks were not repeated, because no frontend file changed.

## Phase 3: input validation

### Added

- `TestEveryJSONEndpointRejectsInvalidInput`: missing fields, wrong types, unknown
  fields, malformed and oversized JSON, boundary lengths, NUL and invalid UTF-8.
- `TestTextIsStoredExactly`: Unicode, SQL and HTML/script text is stored and returned
  unchanged.
- `TestInvalidPathsAndQueriesAreRejected`, `TestUploadsRejectInvalidFields` (type,
  magic bytes, size, path traversal names) and
  `TestSignedWebhooksWithInvalidContentAreRefused`.
- `FuzzDecodeAgentOutput` and `FuzzParseGitHubWebhook`, with seed tests.

### Bugs found and fixed

| Bug | Reproducing test |
|---|---|
| A NUL character caused a 500 in projects, tasks, search, transcript search and signed webhooks | `TestEveryJSONEndpointRejectsInvalidInput`, `TestInvalidPathsAndQueriesAreRejected`, `TestSignedWebhooksWithInvalidContentAreRefused` |
| Invalid UTF-8 caused a 500 in transcript search and recording titles | `TestInvalidPathsAndQueriesAreRejected`, `TestUploadsRejectInvalidFields` |
| Length limits counted bytes, so names in many non-Latin scripts were refused early (project, task, workspace, channel and recording names) | `TestTextIsStoredExactly`, `TestEveryJSONEndpointRejectsInvalidInput` |
| A version of 0 or less returned 409 instead of 400 when changing a role or deleting a project or task | `TestEveryJSONEndpointRejectsInvalidInput` |

### Results

| Check | Result |
|---|---|
| `go vet`, unit tests with `-race`, golangci-lint, database integration | Pass |
| Auth integration, 33 tests | 32 pass, 1 intentional skip |
| Same suite with application workspace filters removed | 32 pass, 1 intentional skip |
| Fuzzing, agent output (30 s) | About 209,000 inputs, no failures |
| Fuzzing, GitHub webhooks (20 s) | About 293,000 inputs, no failures |

Frontend checks were not repeated, because no frontend file changed.

### Known gaps

- Chat messages and briefs (8000) and search queries (500) are still limited in UTF-8
  bytes, partly by database checks, so long non-English text is refused early. For
  briefs and search the contract says characters. Fixing this needs a migration.
- The 64 KiB JSON body limit refuses some long non-ASCII task descriptions that the
  contract's 32000 characters allow.

## Phase 4: error handling

### Added

- `TestDatabaseOutageGivesSafeErrors`: with the database gone, every endpoint that
  needs it returns the same generic 500 and leaves cookies alone.
- `TestFailedLookupDoesNotSignAnyoneOut`: a lookup that fails partway through a request.
- `TestFailedWritesLeaveNothingBehind`: for every endpoint that changes data, the last
  write fails; no row, account or recording file may remain.
- `TestRedisOutageOnlyDelaysNotifications`, `TestDatabaseErrorDoesNotDiscardAnApproval`
  and `TestOneWorkspacesFaultDoesNotStopOthers`.
- `TestBadModelResponsesChangeNothing`: 13 kinds of timeout, failure and invalid output.
- `TestCrashedWorkerJobsFailCleanly`: agent run, transcription and question.

### Bugs found and fixed

Each test below failed on the Phase 3 code and passes now.

| Bug | Reproducing test |
|---|---|
| While Redis was down, a failed chat notification rolled back the whole event batch, so approved proposals were not applied and audit records were not written | `TestRedisOutageOnlyDelaysNotifications` |
| A temporary database error permanently failed an approved proposal | `TestDatabaseErrorDoesNotDiscardAnApproval` |
| A database error during login, refresh or any signed-in request returned 401, as if the user were signed out | `TestFailedLookupDoesNotSignAnyoneOut` |
| A fault in one workspace stopped agent and search jobs for every workspace after it | `TestOneWorkspacesFaultDoesNotStopOthers` |

### Known limits

- The retry of a failed event can reach a consumer after newer events.
- The API and worker refuse to start while the database or Redis is unreachable.

### Results

Phases 4 and 5 were checked together, on the exact files of both commits.

| Check | Result |
|---|---|
| `go vet`, unit tests with `-race`, golangci-lint, database integration | Pass |
| Auth integration, 46 tests | 45 pass, 1 intentional skip |
| Same suite with application workspace filters removed | 45 pass, 1 intentional skip |

An earlier run hit the 20-minute limit because other heavy tests ran beside it.
Frontend checks were not repeated, because no frontend file changed.

## Phase 5: safe retries and idempotency

### Added

- `TestDoubleSubmittedApprovalAppliesOnce`: simultaneous and repeated approvals, then
  two dispatchers at once. One approval, one task change, one audit row each.
- `TestRedeliveredEventsRepeatNothing`: every event is delivered again to every
  consumer; tasks, proposals, messages, mentions, assessments, events and audit rows
  stay the same and the audit chain stays valid.
- `TestRetriedAgentRunProposesOnce`, `TestTwoWorkersRunAJobOnce` and
  `TestResentMessageIsStoredOnce`.
- Webhook redelivery and repeated execution were already covered by
  `TestGitHubOAuthWebhookAndDelayIsolation` and the proposal integration test.

### Bugs found

None.

### Results

See Phase 4: both were checked in one run. Tests now share one Postgres server per
test program, each with its own copy of the migrated database, to shorten the suite.

## Phase 6: agent safety

### Added

- `TestTakenOverModelCanOnlySuggest`: planted text in a chat message and a task
  description controls the model completely. A well-formed change becomes a pending
  proposal; a self-approved change, a tool call and another workspace's task are
  refused. No task changes, and the planted text never leaves the data section.
- `TestInventedEvidenceIsRefused`: automatic delay detection refuses a quote that is
  not in the message.

Existing tests already covered the rest and still pass: unapproved, expired, tampered,
rejected and replayed proposals, a demoted approver, quota exhaustion and invalid
model output (`TestAgentSafetyFoundation`), transcripts (`TestMeetingsSecurityAndPipeline`),
GitHub text (`TestGitHubOAuthWebhookAndDelayIsolation`), and inert rendering
(`Chat.test.tsx`, `Proposals.test.tsx`, `AgentFeatures.test.tsx`, `Search.test.tsx`).

### Bugs found

None.

### Known gaps

- The offline demo model skips messages with some known attack phrases, so older tests
  that use it prove less than they seem to. The new tests use a hostile model instead.
- The product has no comments, so there is no comment fixture.

### Results

| Check | Result |
|---|---|
| `go vet`, unit tests with `-race`, golangci-lint, database integration | Pass |
| Auth integration, 48 tests | 47 pass, 1 intentional skip |
| Same suite with application workspace filters removed | 47 pass, 1 intentional skip |

In the first run, with four test programs at once, one sign-in in
`TestEveryEndpointForEveryRole` returned 500 after 13 seconds; it normally takes far less than one. The computer was
overloaded, and the likely cause is a password check outlasting the 10-second database
limit. The server log was not kept, so this is not confirmed.
All 24 tests of that half passed when run again without the overload.

## Phase 7: audit log

### Added

- `TestAuditRecordsWhoChangedWhat`: proposal created, rejected, expired, approved and
  executed; joining and role changes; sign-ins, wrong passwords and lockout. Each row
  is checked for actor and before/after.
- `TestAuditTamperingIsDetected`: the application role cannot change, delete, truncate
  or disable the log. With full database control, a changed event, actor, detail or time
  and a removed row are each reported by the real `slipgraph audit verify` command.
- `TestSecretsStayOutOfLogsAndAudit`: passwords, session and CSRF tokens, invitations,
  query strings and email addresses appear in neither the log nor the audit data.

### Bugs found and fixed

| Bug | Reproducing test |
|---|---|
| Failed sign-ins and account lockouts left no audit record | `TestAuditRecordsWhoChangedWhat` |

Attempts for unknown email addresses are not recorded, because they belong to no
workspace. Attempts on an account that is already locked add no rows, so an attacker
cannot flood the log.

### Known limits

- Deleting the newest rows together with the stored chain head cannot be detected from
  the database alone. The threat model asks operators to export heads elsewhere.

### Results

| Check | Result |
|---|---|
| `go vet`, unit tests with `-race`, golangci-lint, database integration | Pass |
| Auth integration, 51 tests | 50 pass, 1 intentional skip |
| Same suite with application workspace filters removed | 50 pass, 1 intentional skip |

## Phase 8: property-based and mutation testing

### Added

- `internal/risk/property_test.go` (10,000 generated plans): a longer delay never moves
  a date earlier or lowers the delayed task's risk, cycles are refused, and input order
  does not matter.
- `internal/policy/property_test.go` (2,000 cases): nobody can act in another
  workspace, unknown actions and roles are refused, and permissions only grow from
  viewer to member to admin.
- `internal/risk/levels_test.go` and `internal/proposals/limits_test.go`: exact
  boundaries that surviving mutants pointed at.

### Bugs found

None. The risk level `low` can never occur: 40,000 generated results never had it, and
the conditions for it are covered by `medium`. This is a product choice, so the code
is unchanged.

### Mutation score

Measured with gremlins v0.10.2, unit and property tests only. Efficacy is the share of
deliberate bugs that tests caught, among those in code the tests run.

| Package | Before | After | Mutants in code that these tests run |
|---|---|---|---|
| `internal/policy` | 96.08% (49/51) | **100%** (51/51) | 100% |
| `internal/risk` | about 67% (112/166; the run was cut one short) | **92.81%** (155/167) | 85% |
| `internal/proposals` | 40.00% (36/90) | **94.44%** (85/90) | **15%** (90 of 594) |

The 15% matters: most of `internal/proposals` works on the database, and its integration
tests are in another package and take minutes per run, so gremlins did not measure it.

The survivors looked at do not change a result: comparing two equal values, limits of
100,000 tasks and 1,000,000 dependencies that no test builds, checks that a JSON schema
already makes, and conditions behind the unreachable `low` level.

The test database no longer waits for the disk (`fsync=off`), which only a crash of the
whole computer could notice. It makes the suites somewhat faster.

### Results

| Check | Result |
|---|---|
| `go vet`, unit tests with `-race`, golangci-lint, database integration | Pass |
| Auth integration, 51 tests | 50 pass, 1 intentional skip |
| Same suite with application workspace filters removed | 50 pass, 1 intentional skip |

## Phase 9: user flows in a real browser

### Added

`web/e2e/journey.spec.ts` (Playwright, 9 steps, three people in separate browsers): sign
up, sign out, wrong password and sign in; create a workspace; invite and accept; turn a
brief into a plan and approve it; report a delay in chat and see it on the timeline;
approve one change and reject another; ask with a cited source; check the audit record;
and someone in another workspace finding none of it. `docs/TESTING.md` explains how to run it.

The Playwright MCP was not available. The app was explored with a built-in browser and
the page snapshots Playwright records.

### Found

- **The default model budget runs out during a short demo.** One plan, one delay message
  and a few index updates used the default 1 USD a day per workspace, so the first
  question failed with "Search could not finish". Each call reserves its worst-case
  price, about 0.06 USD to index one short text, and unused reservations are never
  returned. The limit works as designed and is a spending decision, so it was left
  alone; the flow tests set `LLM_DAILY_COST_MICROUSD=10000000`.
- There is no audit-log page. An admin can only open `/api/audit/verify`, which says
  whether the record is intact. The flow test checks that, and that a member is refused.

### Results

| Check | Result |
|---|---|
| Playwright, installed Chrome, real stack in mock mode | 9 of 9 pass, three runs in a row |
| Frontend typecheck, lint, 20 unit tests, build, `npm audit` | Pass, 0 vulnerabilities |
| Full Go suite in normal and RLS-only mode (no Go code changed) | Pass, 50 tests and 1 intentional skip in each |

## Phase 10: logs, metrics and alerts

### Added

- **Logs:** each request line has its route pattern, and each failure names a kind of
  error (such as `database_42501`, `timeout` or `limited`). Error text is still never
  logged, because it can quote content or secrets.
- **Metrics:** `METRICS_ADDR` serves Prometheus totals on a separate private listener:
  requests, latency, queue depth and age, jobs, model latency, tokens and cost, and open
  websockets. No workspace, user or content appears in them.
- **Alerts:** 12 rules in `deploy/monitoring/alerts.yml`, with tests in `alerts_test.yml`.
  `docker-compose.monitoring.yml` starts a Prometheus. No notification target is set up.
- **`docs/OPERATIONS.md`:** every log field, metric and alert, with first steps.
- **Tests:** `TestMetricsShowRequestsQueuesJobsAndModels`, `TestMetricsCountOpenWebsockets`,
  `TestRequestLogExplainsFailures`, `TestFailureNamesTheKindAndNothingElse`.

### Found and fixed

- A 500 response and a failed job were logged without any cause, so nobody could tell a
  database fault from a timeout. The logger removed the error text and put nothing in
  its place. `TestRequestLogExplainsFailures` and `TestFailureNamesTheKindAndNothingElse`.

### Found, not changed

- While a workspace is over its budget, its search-index jobs are tried again, and
  logged, about every second.

### Results

| Check | Result |
|---|---|
| `go vet`, unit tests with `-race`, golangci-lint, database integration | Pass |
| Auth integration, 54 tests, normal and RLS-only mode | 53 pass, 1 intentional skip, in each |
| `promtool` check and rule tests, Prometheus 3.7.3 | Pass, 12 rules |
| Real Prometheus with the running stack | Read the API and worker; all 12 rules healthy. `/metrics` on the web and API ports: 404 |
| Worker stopped on purpose | `ServiceDown` and `QueueMetricsStale` became pending within 45 seconds; not watched until they fired |

## Phase 11: deployment, rollback and backups

### Added

- `scripts/release.py`: `build` makes a versioned image that never changes; `deploy` backs
  up, migrates, then replaces the worker, API and web server one at a time, each only
  after the last is healthy; `rollback` returns to the previous version.
- `migrate down-to VERSION`, and `TestMigrationsGoDownAndUpAgain`: each of the ten
  migrations is undone and applied again, and the schema must be identical each time.
- `TestNewMigrationsOnlyAdd`: a new migration may not remove or rename anything unless
  its file is named `_contract_`.
- `docs/ROLLBACK.md`, `make restore-drill` and `scripts/release_drill.py`.

### Results (2026-12-26)

| Check | Result |
|---|---|
| `scripts/release_drill.py` | Pass, 228 s: deployed 1.0.0 and 1.1.0; 1.2.0 with a broken API was refused and 1.1.0 put back by itself; rolled back to 1.0.0 |
| `scripts/restore_drill.py` (what `make restore-drill` runs) | Pass, 122 s, of which 54 s to restore |
| - row counts | Same in all 33 tables |
| - row-level security | Enabled and forced on every tenant table; the application role read each workspace only when working for it |
| - sign-in and `slipgraph audit verify` on the restored system | Pass, 8 audit entries |

A database dump alone is not a usable backup. Without the `auth_key` file, everyone is
signed out and the worker silently skips every workspace. The runbook lists what to keep.

Not tested: a deploy under user traffic, more than one server, a large database, and
whether an old release can really run on a newer schema: there is only one schema so far.

| Check | Result |
|---|---|
| Migration cycle test; `go vet`, unit tests with `-race`, golangci-lint, database integration | Pass |
| Auth integration, 54 tests, normal and RLS-only mode | 53 pass, 1 intentional skip, in each |

## Phase 12: CI and final checks

### Added to CI

Longer property runs, 30 seconds of each fuzz target, mutation score floors (policy 95%,
risk 88%), alert rule tests, the browser flows, the deploy drill and the restore drill.
The migration cycle runs with the database integration tests.

### Found and fixed

- `TestRegisteredRoutesMatchOpenAPI` compares the real routes with the API contract, and
  the threat model relies on it, but it was never in Git: the ignore rule `coverage*`
  also matched `coverage_test.go`. CI had never run it. It passes and is now included.

### Results

| Check | Result |
|---|---|
| CI file checked with actionlint; both Compose overlays valid | Pass |
| Property tests with 2,000 cases each; mutation floor for policy | Pass |
| Fuzzing, 30 s each | Pass: about 232,000 agent outputs and 409,000 webhooks |
| Generated code matches the contract and schema | Pass, no changes |
| gosec v2.30.0; govulncheck v1.9.0 on Go 1.27.5 | Pass, 0 issues; 0 affecting vulnerabilities |
| CI's product, security, GitHub proxy and showcase smoke tests on a real stack | Pass |
| Restore drill, second run | Pass, 101 s, of which 43 s to restore |
| Final full run: vet, unit, lint, database integration, frontend checks | Pass |
| Final full run: auth integration, 54 tests, normal and RLS-only mode | 53 pass, 1 intentional skip, in each |

### After the first CI run

The first run on GitHub, for commit `fee88d7`, failed in two jobs.

| Failure | Cause | Fix |
|---|---|---|
| `compose`, search smoke test: "objects did not index" | A bug in the app, older than this branch. An item that changed while being indexed kept its lease, so search could not find it for up to a minute. | The lease is released and the next pass indexes the item. Reproducing test: `TestItemEditedDuringIndexingIsFoundAtOnce` |
| `mutation`, risk package: runner stopped the job | One deliberate bug makes the critical-path walk loop forever while using more and more memory | The job limits memory and gives each deliberate bug 20 seconds. In a Linux container the score is 92.81%, floor 88% |

`compose` had also failed in the last two runs on `main`, at a later step that this run did
not reach: Docker refuses a chosen container address on a network without a set subnet.
`deploy/ci-network.yml` now sets one, for CI only. With these fixes, all steps of the
`compose` job passed on a separate local stack.

The second run, for commit `a6bc3a2`, passed `mutation` and the search test, then failed in
`compose` at the final audit check. The check read the audit record before the worker,
which writes about once a second, had added the rows. With the worker paused, the old
script failed with the same error while the record was valid with 0 rows. The script now
waits up to 30 tries for the rows, and still fails at once if the record is ever invalid.
