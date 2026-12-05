package git

import (
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/ahmed-e-abdulaziz/glsync/config"
)

const commitDateEnvVar = "GIT_COMMITTER_DATE"

type gitcli struct {
	cfg            config.Config
	repoFolderName string
}

func NewGitCli(cfg config.Config) gitcli {
	gh := gitcli{cfg: cfg}
	url := strings.Split(gh.cfg.RepoUrl, "/")
	gh.repoFolderName = strings.Split(url[len(url)-1], ".")[0]
	if _, err := os.Stat(gh.repoFolderName); err == nil {
		log.Printf(`Removing folder: [%v] as it is the same as the repo folder's name to be able to clone the repo`,
			gh.repoFolderName)
		os.RemoveAll(gh.repoFolderName)
	}
	log.Printf("Cloning %s next\n", gh.repoFolderName)
	out, err := exec.Command("git", "clone", cfg.RepoUrl).CombinedOutput()
	if err != nil {
		log.Println("Output ", string(out))
		log.Println("Error", err.Error())
		log.Panicf(
			`Encountered an error while cloning the repo.
			Please create your repo on Git before using glsync, the repo: "%s" doesn't exist`,
			cfg.RepoUrl)
	}
	err = os.Chdir(gh.repoFolderName)
	if err != nil {
		log.Panicf("Couldn't chdir into repo folder %s. Please check permissions and try again", gh.repoFolderName)
	}
	log.Printf("Cloned %s successfully\n", gh.repoFolderName)
	return gh
}

func (g gitcli) ReadFile(path string) ([]byte, error) {
	return os.ReadFile(path)
}

func (g gitcli) Commit(path, content, commitMessage string, timestamp time.Time) error {
	err := g.writeFile(path, content)
	if err != nil {
		return fmt.Errorf("encountered the following error while creating the file %s:\n%v", path, err)
	}
	out, err := exec.Command("git", "add", "--", path).CombinedOutput()
	if err != nil {
		return fmt.Errorf(`encountered an error while executing the command 'git add -- %s' in folder %s.
			The error: %s with command output: %s`, path, g.repoFolderName, err, string(out))
	}
	gitDate := g.toGitDate(timestamp)
	cmd := exec.Command("git", "commit", "--date", gitDate, "-m", commitMessage)
	cmd.Env = append(os.Environ(), commitDateEnvVar+"="+gitDate)
	out, err = cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf(`encountered an error while executing the command 'git commit --date %s -m %q' in folder %s.
			The error: %s
			with command output: %s`,
			gitDate, commitMessage, g.repoFolderName, err, string(out))
	}
	return nil
}

func (g gitcli) Push() error {
	out, err := exec.Command("git", "push").CombinedOutput()
	if err != nil {
		return fmt.Errorf("encountered an error while doing the command 'git push' in the repo folder %s: %w\n%s",
			g.repoFolderName, err, out)
	}
	return nil
}

// Cleanup leaves the cloned repo folder and deletes it.
func (g gitcli) Cleanup() error {
	err := os.Chdir("..")
	if err != nil {
		return errors.New("couldn't go back to the enclosing folder 'cd ..', could be a permissions issue")
	}
	err = os.RemoveAll(g.repoFolderName)
	if err != nil {
		return fmt.Errorf("couldn't delete the repo folder after pushing 'rm -rf %s', could be a permissions issue",
			g.repoFolderName)
	}
	return nil
}

func (g gitcli) writeFile(path, content string) error {
	// Ignore existing folders and files, to update the file content
	if err := os.MkdirAll(filepath.Dir(path), os.ModePerm); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(content), 0o644)
}

func (g gitcli) toGitDate(timestamp time.Time) string {
	_, offset := timestamp.Zone()
	return fmt.Sprintf("%v %+05d", timestamp.Unix(), offset)
}
