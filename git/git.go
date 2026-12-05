// This package is responsible for committing and pushing the code to a git repo
// It is currently implemented by [gitcli.go]
package git

import "time"

type GitClient interface {
	// ReadFile reads a file from the cloned repo; path is relative to its root.
	ReadFile(path string) ([]byte, error)
	// Commit writes content to path (relative to the repo root, creating parent
	// folders) and commits it with the given message and timestamp.
	Commit(path, content, commitMessage string, timestamp time.Time) error
	Push() error
	// Cleanup removes the local clone. Call it once, after the last Push.
	Cleanup() error
}
