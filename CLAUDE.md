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
- Mocks are generated with mockgen (`go.uber.org/mock`): `mockgen -source=code/code.go` → `mocks/mock_code/`, `mockgen -source=git/git.go` → `mocks/mock_git/`. Regenerate if those interfaces change.

## Architecture

Flow: `main.go` → `cmd.Execute(urlOverride)` → parses flags into `config.Config` → builds `code.NewLeetCode` + `git.NewGitCli` → `handler.Handler.Execute()`.

- **`handler/`** orchestrates against two interfaces: `code.CodeClient` (`FetchSubmissions`) and `git.GitClient` (`Commit`, `Push`). It maps each submission to folder `"<id> <Title>"`, file `<id><titleSlug>.<ext>` (extension from a LeetCode-lang → extension map in `buildFileName`; add new languages there), and commits. Commit errors are logged and skipped; fetch/push errors panic.
- **`code/leetcode.go`** is the only `CodeClient`. It POSTs GraphQL queries embedded via `//go:embed` from `code/leetcode-graphql/*.json` (separate `*-cn-*` query files for leetcode.cn). Sequence: user progress question list → per question, submission list (latest accepted) → submission detail (code). Per-question failures are skipped with a warning; it only errors if zero submissions succeed.
  - Site is detected from the GraphQL URL (`leetcode.cn` substring), which sets cookie domain and Origin/Referer. CN additionally sends `csrftoken` + `cf_clearance` cookies and `x-csrftoken` header. The session cookie is also sent as `Authorization: Bearer`.
  - Retries: up to `maxRetry=25` with 1s backoff (the API is flaky). CN is throttled with a 9s sleep per detail request (~60 req / 10 min sliding window) and waits `rateLimitBackoff=520s` when it detects the rate-limit message.
- **`git/gitcli.go`** is the only `GitClient` and wraps the `git` binary via `os/exec`. It is stateful on the process CWD: `NewGitCli` deletes any existing folder with the repo's name, clones, and `os.Chdir`s into it; `Push` pushes, `chdir ..`, and deletes the clone. Commit timestamps are set via both `--date` and `GIT_COMMITTER_DATE`.
- **`cmd/ratelimit-probe/`** is a standalone tool for measuring leetcode.cn's rate limit; not part of the main binary.
- `config.BearerToken` and the `bearerTokenArg` constant exist but no flag is registered for them.

## Tests

- `code/leetcode_test.go` uses an `httptest` server with a swappable `currentHandler`; fixture responses live in `code/leetcode-testdata/`.
- `handler/handler_test.go` uses the gomock mocks.
- `git/gitcli_test.go` creates and `chdir`s into `~/test-gitcli-folder` (in the user's home dir) and runs real git commands there.
- `integration/integration_test.go` runs `cmd.Execute` end to end against a mock LeetCode server and a local bare repo, passing flags by appending to `os.Args`.
- Because `gitcli` and its tests change the process CWD, be careful with anything that assumes a stable working directory.

## Release

`.github/workflows/build-and-release.yml` runs on every push/PR to `main`: build, test, then creates a GitHub release named after the `VERSION` env var (if the tag doesn't exist) and uploads cross-compiled binaries. Bump `VERSION` there to cut a new release.
