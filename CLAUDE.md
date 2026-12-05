# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## What this is

`glsync` is a Go CLI (module `github.com/ahmed-e-abdulaziz/glsync`, Go 1.23.3) that fetches the latest accepted submission for every solved LeetCode question and commits each one into a git repo using the original submission timestamp, then pushes. It supports leetcode.com (default) and leetcode.cn (`-site=cn`).

## Commands

```sh
make build            # go build .
make install          # go install .
make test             # go test -v ./...
go test ./code -run TestFetchSubmissions -v   # single test
make run ARGS="-lc-cookie=<LEETCODE_SESSION> -repo-url=<url>"   # run locally (go run . $(ARGS))
```

- Cross-compile targets: `make build-{linux,darwin}-{amd64,arm64}`, `make build-windows-amd64`.
- Tests shell out to real `git` and need `user.name`/`user.email` configured (CI sets them before `make test`).
- Mocks are generated with mockgen; regenerate them when `code/code.go` or `git/git.go` interfaces change:
  `go run go.uber.org/mock/mockgen@latest -source=code/code.go -destination=mocks/mock_code/code_mock.go` (same for `git/git.go` → `mocks/mock_git/git_mock.go`). mockgen v0.5.0 doesn't build on current Go; v0.6.0 output works with the v0.5.0 library in `go.mod`.

## Architecture

Flow: `main.go` → `cmd.Execute(urlOverride)` → parses flags into `config.Config` → builds `code.NewLeetCode` + `git.NewGitCli` (which clones the target repo) → `handler.Handler.Execute()`.

- **`handler/`** drives the sync against two interfaces, `code.CodeClient` and `git.GitClient`:
  1. Reads `.glsync.json` (sync state, `handler/state.go`) from the repo. Questions whose `lastSubmittedAt` isn't newer than the recorded one are skipped with no requests.
  2. `FetchLatestAcceptedSubmission` for the rest; if the submission ID matches the recorded one, the code fetch is skipped.
  3. Sorts oldest first, then `FetchSubmissionCode` + `Commit` each, into folder `"<id> <Title>"`, file `<id><titleSlug>.<ext>` (extension map in `buildFileName`, `.txt` fallback).
  4. Every `pushEvery` (50) commits and at the end: commits the state file (dated at the newest synced submission, not now), then pushes. Finally `Cleanup` deletes the clone.
  - Per-question failures are logged and skipped (and not recorded, so they retry next run). `code.IsAccessDenied` errors stop the run, after pushing what was committed. Fetch-questions and push failures panic.
- **`code/leetcode.go`** is the only `CodeClient`. It POSTs GraphQL queries embedded via `//go:embed` from `code/leetcode-graphql/*.json` (separate `*-cn-*` query files for leetcode.cn).
  - Site is detected from the GraphQL URL (`leetcode.cn` substring), which sets cookie domain and Origin/Referer. CN additionally sends `csrftoken` + `cf_clearance` cookies and `x-csrftoken` header, and sleeps 9s before each code fetch. The session cookie is also sent as `Authorization: Bearer`.
  - Commit dates come from the submission list's `timestamp`. The CN query doesn't request it (schema unverified), so CN falls back to the question's `lastSubmittedAt`.
- **`code/retry.go`**: every query goes through `withRetry`. `queryLeetcode` classifies each failure as transient (network, 5xx, null/empty data: 2s doubling to 30s), timeout (30s client timeout; waits 30s), rate-limited (429 or the CN message: `Retry-After`, else 30s doubling to 5m, 520s on CN), fatal, or auth (401/403: no retry). 8 attempts total. `leetcode.sleep` is injectable so tests don't wait.
- **`git/gitcli.go`** is the only `GitClient` and wraps the `git` binary via `os/exec`. It is stateful on the process CWD: `NewGitCli` deletes any existing folder with the repo's name, clones, and `os.Chdir`s into it; `Cleanup` does `chdir ..` and deletes the clone. Commit timestamps are set via both `--date` and `GIT_COMMITTER_DATE`.
- **`cmd/ratelimit-probe/`** is a standalone tool for measuring leetcode.cn's rate limit; not part of the main binary.
- `config.BearerToken` and the `bearerTokenArg` constant exist but no flag is registered for them.

## Tests

- `code/leetcode_test.go` uses an `httptest` server with a swappable `currentHandler` and records retry waits in `sleeps`; fixture responses live in `code/leetcode-testdata/`.
- `handler/handler_test.go` uses the gomock mocks.
- `git/gitcli_test.go` creates and `chdir`s into `~/test-gitcli-folder` (in the user's home dir) and runs real git commands there.
- `integration/integration_test.go` runs `cmd.Execute` end to end against a mock LeetCode server and a local bare repo, passing flags by appending to `os.Args` (so `cmd.Execute` can only run once per process; the second, cached run builds the handler directly).
- Because `gitcli` and its tests change the process CWD, be careful with anything that assumes a stable working directory.

## Release

`.github/workflows/build-and-release.yml` runs on every push/PR to `main`: build, test, then creates a GitHub release named after the `VERSION` env var (if the tag doesn't exist) and uploads cross-compiled binaries. Bump `VERSION` there to cut a new release.
