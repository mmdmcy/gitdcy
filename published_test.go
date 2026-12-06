//go:build unix

package main

// The push check leaves out what the remote pushed to has already: the
// commits its own remote-tracking refs reach, and a commit it holds under
// another id (a rebase). Real repositories in a sandbox; nothing is pushed
// anywhere but the sandbox's own bare repositories.

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// publishedStranger authors upstream's commits, with a private address.
func publishedStranger() []string {
	return []string{"GIT_AUTHOR_NAME", "Up Stream", "GIT_AUTHOR_EMAIL", "upstream" + "@" + "gmail.com",
		"GIT_COMMITTER_NAME", "Up Stream", "GIT_COMMITTER_EMAIL", "upstream" + "@" + "gmail.com"}
}

// commitAs commits file with content in work under env's identity.
func (s *rulesSandbox) commitAs(work string, env []string, file, content string) string {
	s.t.Helper()
	rulesWrite(s.t, filepath.Join(work, file), content)
	s.ok(work, "add", file)
	if out := s.gitEnv(work, env, "commit", "-qm", "change "+file); out.code != 0 {
		s.t.Fatal(out.text())
	}
	return s.ok(work, "rev-parse", "HEAD")
}

// checkPush is the hook's check of pushing local over the remote's branch
// at remoteSha, to remote at its own URL.
func (s *rulesSandbox) checkPush(work, remote, local, remoteSha string) rulesOut {
	s.t.Helper()
	line := fmt.Sprintf("refs/heads/pr %s refs/heads/pr %s\n", s.ok(work, "rev-parse", local), remoteSha)
	return s.gitdcyStdin(work, line, "rules", "check", "--stdin", "--format", "json", remote, s.ok(work, "remote", "get-url", "--push", remote))
}

// publishedFork is a fork: work, whose origin has upstream's commits on
// main and a pull request branch pr, fetched; and pr's remote commit.
func publishedFork(s *rulesSandbox) (string, string) {
	work, _ := s.repo("fork")
	s.rules("identities = [\"Test <test@example.com>\"]\n")
	s.commitAs(work, publishedStranger(), "upstream.txt", "one\n")
	s.ok(work, "push", "-q", "origin", "main")
	s.ok(work, "switch", "-q", "-c", "pr")
	s.commit(work, "feature.txt", "feature\n")
	s.ok(work, "push", "-q", "origin", "pr")
	s.ok(work, "switch", "-q", "main")
	s.commitAs(work, publishedStranger(), "upstream2.txt", "two\n")
	s.ok(work, "push", "-q", "origin", "main")
	s.ok(work, "fetch", "-q", "origin")
	return work, s.ok(work, "rev-parse", "origin/pr")
}

func TestPublishedUpstreamCommitsOnTheDestinationAreNotReadAgain(t *testing.T) {
	s := newRulesSandbox(t)
	work, remotePr := publishedFork(s)
	s.ok(work, "switch", "-q", "pr")
	s.ok(work, "rebase", "-q", "main")
	out := s.checkPush(work, "origin", "pr", remotePr)
	if out.code != 0 {
		t.Fatalf("upstream's commits on origin/main are on the destination already: %s", out.text())
	}
	if n := rulesAt(rulesJSON(t, out), "data", "commits"); n != float64(1) {
		t.Errorf("only the rebased commit is read: %s", out.text())
	}
	// Without the remote-tracking refs the destination's commits are not
	// known, and are read.
	s.ok(work, "update-ref", "-d", "refs/remotes/origin/main")
	if out := s.checkPush(work, "origin", "pr", remotePr); out.code != 1 {
		t.Fatalf("a commit the destination is not known to have is read: %s", out.text())
	}
}

func TestPublishedAPrivateRemotesCommitsAreStillReadForAPublicOne(t *testing.T) {
	s := newRulesSandbox(t)
	work, _ := s.repo("app")
	s.rules("identities = [\"Test <test@example.com>\"]\n")
	private := filepath.Join(s.root, "private.git")
	s.ok(s.root, "init", "-q", "--bare", private)
	s.ok(work, "remote", "add", "private", private)
	s.commitAs(work, publishedStranger(), "internal.txt", "internal\n")
	s.ok(work, "push", "-q", "private", "main")
	s.ok(work, "fetch", "-q", "private")
	out := s.checkPush(work, "origin", "main", rulesZero)
	if out.code != 1 || !strings.Contains(out.stdout, "Up Stream") {
		t.Fatalf("a commit on the private remote alone is read before it goes to origin: %s", out.text())
	}
	if out := s.checkPush(work, "private", "main", rulesZero); out.code != 0 {
		t.Fatalf("to the private remote itself the commit is there already: %s", out.text())
	}
	// A remote whose push URL is not where it fetches from: its refs say
	// nothing of the push's destination.
	s.ok(work, "remote", "set-url", "--push", "private", filepath.Join(s.root, "app-forge.git"))
	if out := s.checkPush(work, "private", "main", rulesZero); out.code != 1 {
		t.Fatalf("refs fetched from elsewhere are not the destination's: %s", out.text())
	}
}

func TestPublishedARebasedForeignCommitPassesOnlyWithTheSamePatch(t *testing.T) {
	s := newRulesSandbox(t)
	work, _ := s.repo("fork")
	s.rules("identities = [\"Test <test@example.com>\"]\n")
	s.ok(work, "push", "-q", "origin", "main")
	s.ok(work, "switch", "-q", "-c", "pr")
	s.commit(work, "feature.txt", "feature\n")
	// The maintainer's commit on the pull request, already on origin.
	s.commitAs(work, publishedStranger(), "feature.txt", "feature\nby the maintainer\n")
	s.ok(work, "push", "-q", "origin", "pr")
	s.ok(work, "switch", "-q", "main")
	s.commit(work, "other.txt", "other\n")
	s.ok(work, "push", "-q", "origin", "main")
	s.ok(work, "fetch", "-q", "origin")
	remotePr := s.ok(work, "rev-parse", "origin/pr")
	s.ok(work, "switch", "-q", "pr")
	s.ok(work, "rebase", "-q", "main")

	out := s.checkPush(work, "origin", "pr", remotePr)
	if out.code != 0 {
		t.Fatalf("the maintainer's commit, rebased with the same patch, is on origin already: %s", out.text())
	}

	// Rebased by someone else: the committer is new, and read.
	s.ok(work, "branch", "-q", "rebased", "HEAD")
	s.gitEnv(work, publishedStranger()[4:], "commit", "-q", "--amend", "--no-edit")
	out = s.checkPush(work, "origin", "pr", remotePr)
	found, _ := rulesAt(rulesJSON(t, out), "data", "findings").([]any)
	if out.code != 1 || len(found) == 0 {
		t.Fatalf("a new committer is read: %s", out.text())
	}
	for _, f := range found {
		if rulesAt(f, "place") != "committer" {
			t.Errorf("only the committer is new: %s", out.text())
		}
	}

	// A changed patch is new, and its author is read.
	s.ok(work, "reset", "-q", "--hard", "rebased")
	rulesWrite(t, filepath.Join(work, "feature.txt"), "feature\nby the maintainer, changed\n")
	s.ok(work, "add", "feature.txt")
	s.ok(work, "commit", "-q", "--amend", "--no-edit")
	out = s.checkPush(work, "origin", "pr", remotePr)
	if out.code != 1 || rulesAt(rulesJSON(t, out), "data", "findings", 0, "place") != "author" {
		t.Fatalf("a foreign commit with a changed patch is refused: %s", out.text())
	}

	// A changed message is new too.
	s.ok(work, "reset", "-q", "--hard", "rebased")
	s.ok(work, "commit", "-q", "--amend", "-m", "reworded")
	if out := s.checkPush(work, "origin", "pr", remotePr); out.code != 1 {
		t.Fatalf("a foreign commit with a changed message is refused: %s", out.text())
	}

	// A new foreign commit is refused.
	s.ok(work, "reset", "-q", "--hard", "rebased")
	s.commitAs(work, publishedStranger(), "new.txt", "new\n")
	out = s.checkPush(work, "origin", "pr", remotePr)
	if out.code != 1 || !strings.Contains(out.stdout, "Up Stream") {
		t.Fatalf("a new foreign commit is refused: %s", out.text())
	}
}
