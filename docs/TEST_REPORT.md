# Test report

Results are recorded only for checks that were run and whose output was read.
Host: Windows 11, 8 CPUs, 8 GB RAM, Go 1.27.0, Node 24.11.1, Docker 29.9.2.
`make` is not installed on this host, so Makefile commands were run directly.
The project rules followed are in `AGENTS.md`; there is no `CLAUDE.md`.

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
