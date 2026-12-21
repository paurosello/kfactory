package definition

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Exercise the literal setup sent to the sandbox, with a temporary data root.
func TestAcceptanceTesterScratchCheckout(t *testing.T) {
	for _, tool := range []string{"sh", "git", "mktemp"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(err)
		}
	}
	root := t.TempDir()
	repo := filepath.Join(root, "workspace")
	if err := os.Mkdir(repo, 0700); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	git("init", "-q")
	commit := func(value string) string {
		if err := os.WriteFile(filepath.Join(repo, "answer"), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
		git("add", "answer")
		git("-c", "user.name=Tester", "-c", "user.email=test@example.invalid", "commit", "--no-gpg-sign", "-qm", "test: "+value)
		return git("rev-parse", "HEAD")
	}
	base, head := commit("wrong"), commit("correct")
	prompt := mustStarter(t).Roles["acceptance-tester"].Prompt
	start := strings.Index(prompt, "set -eu")
	end := strings.Index(prompt, `cd "$scratch/head"`)
	if start < 0 || end < start {
		t.Fatal("missing acceptance tester setup")
	}
	setup := strings.ReplaceAll(prompt[start:end+len(`cd "$scratch/head"`)], "/data/", `"$root"/`)
	run := func(sha, probe string) ([]byte, error) {
		cmd := exec.Command("sh", "-c", setup+probe)
		cmd.Env = append(os.Environ(), "root="+root, "head="+sha, "merge_base="+base)
		return cmd.CombinedOutput()
	}
	const probe = `
  echo 'test "$(cat answer)" = correct' > probe.sh
  sh probe.sh
  git worktree add --detach "$scratch/base" "$merge_base"
  cd "$scratch/base"
  if sh "$scratch/head/probe.sh"; then exit 1; fi
  `
	if out, err := run(head, probe); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if _, err := run(base, ""); err == nil {
		t.Fatal("accepted stale checkout")
	}
	if git("status", "--porcelain") != "" || git("rev-parse", "HEAD") != head {
		t.Fatal("original workspace changed")
	}
}
