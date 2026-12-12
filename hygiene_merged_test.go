package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// mergedRepo is a repository in a temporary folder (under the tests' own
// home) with main holding a file of ten lines and a branch off it.
func mergedRepo(t *testing.T) (string, func(args ...string) string, func(name, text, msg string)) {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com", "GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	write := func(name, text, msg string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		run("add", name)
		run("commit", "-q", "-m", msg)
	}
	run("init", "-q", "-b", "main")
	write("a.txt", "1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n", "start")
	write("b.txt", "b\n", "b")
	run("switch", "-q", "-c", "topic")
	write("a.txt", "1\nTWO\n3\n4\n5\n6\n7\n8\n9\n10\n", "two")
	write("c.txt", "c\n", "c")
	run("switch", "-q", "main")
	write("b.txt", "b on main\n", "main moves on")
	return dir, run, write
}

func TestHygieneSquashMergedBranchIsMerged(t *testing.T) {
	dir, run, _ := mergedRepo(t)
	run("merge", "-q", "--squash", "topic")
	run("commit", "-q", "-m", "topic squashed")
	if !hygInBase(dir, "refs/heads/topic", "main") {
		t.Fatal("a squash-merged branch counted as not merged")
	}
	if got := hygUnmerged(dir, "main", 0, time.Now().Unix()); len(got) != 0 {
		t.Fatalf("hygiene reminds of a squash-merged branch: %+v", got)
	}
}

func TestHygieneBranchMergedOneCommitAtATimeIsMerged(t *testing.T) {
	dir, run, _ := mergedRepo(t)
	run("cherry-pick", "topic~1")
	run("cherry-pick", "topic")
	if !hygInBase(dir, "refs/heads/topic", "main") {
		t.Fatal("a branch picked one commit at a time counted as not merged")
	}
}

func TestHygieneLaterEditsOnMainAfterSquashLeaveItMerged(t *testing.T) {
	dir, run, write := mergedRepo(t)
	run("merge", "-q", "--squash", "topic")
	run("commit", "-q", "-m", "topic squashed")
	write("a.txt", "ONE\nTWO\nTHREE\n4\n5\n6\n7\n8\n9\n10\n", "around it")
	write("c.txt", "c changed later\n", "c later")
	if !hygInBase(dir, "refs/heads/topic", "main") {
		t.Fatal("later edits on main made a squash-merged branch not merged")
	}
}

func TestHygieneBranchWithOneChangeMainLacksIsNotMerged(t *testing.T) {
	dir, run, write := mergedRepo(t)
	run("merge", "-q", "--squash", "topic")
	run("commit", "-q", "-m", "topic squashed")
	run("switch", "-q", "topic")
	write("d.txt", "only here\n", "one more")
	run("switch", "-q", "main")
	if hygInBase(dir, "refs/heads/topic", "main") {
		t.Fatal("a branch with a change main lacks counted as merged")
	}
	got := hygUnmerged(dir, "main", 0, time.Now().Unix())
	if len(got) != 1 || got[0].Branch != "topic" {
		t.Fatalf("hygiene should remind of topic: %+v", got)
	}
}

func TestHygienePlainUnmergedBranchIsNotMerged(t *testing.T) {
	dir, _, _ := mergedRepo(t)
	if hygInBase(dir, "refs/heads/topic", "main") {
		t.Fatal("an unmerged branch counted as merged")
	}
	got := hygUnmerged(dir, "main", 0, time.Now().Unix())
	if len(got) != 1 || got[0].Branch != "topic" || got[0].Commits != 2 {
		t.Fatalf("hygiene should remind of topic with 2 commits: %+v", got)
	}
}
