//go:build unix

package main

// Programs and large files in a push: real repositories in a sandbox with
// its own HOME, and fake programs that are only their first bytes.

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestRulesCmdAnExecutableIsRefusedUnlessItsPathIsAllowed(t *testing.T) {
	for name, head := range map[string]string{
		"ELF":    "\x7fELF\x02\x01\x01\x00",
		"PE":     "MZ\x90\x00\x03\x00",
		"Mach-O": "\xcf\xfa\xed\xfe\x07\x00\x00\x01",
	} {
		t.Run(name, func(t *testing.T) {
			s := newRulesSandbox(t)
			work, first := s.repo("app")
			s.rules(rulesRule(first, "\"anywhere\"", ""))
			s.commit(work, "tool", head+"\x00\x00rest of the program")
			short := s.ok(work, "rev-parse", "--short", "HEAD")
			out := s.gitdcy(work, "rules", "check")
			said := out.text()
			if out.code != 1 || !strings.Contains(said, "commit "+short+" tool: an executable program ("+name+", ") ||
				!strings.Contains(said, "git rm --cached") || !strings.Contains(said, "allow") || strings.Contains(said, "personal data") {
				t.Fatal(said)
			}
			v := rulesJSON(t, s.gitdcy(work, "rules", "check", "--format", "json"))
			if rulesLen(rulesAt(v, "data", "findings")) != 1 || rulesAt(v, "data", "findings", 0, "kind") != "executable" {
				t.Fatalf("one finding, of its own kind: %v", v)
			}

			// A bare name is no path: allow = ["tool"] lets the file in no more
			// than a name on the personal-data list does.
			s.rules(rulesRule(first, "\"anywhere\"", "allow = [\"tool\"]\n"))
			if out := s.gitdcy(work, "rules", "check"); out.code != 1 {
				t.Fatalf("a bare name is no allow for a file: %s", out.text())
			}
			// The rule's allow takes the path, or a folder of it.
			s.ok(work, "reset", "-q", "--hard", "HEAD~1")
			rulesMkdir(t, work+"/bin")
			s.commit(work, "bin/tool", head)
			s.rules(rulesRule(first, "\"anywhere\"", "allow = [\"bin/tool\"]\n"))
			if out := s.gitdcy(work, "rules", "check"); out.code != 0 {
				t.Fatalf("allow the path: %s", out.text())
			}
			s.rules(rulesRule(first, "\"anywhere\"", "allow = [\"bin/\"]\n"))
			if out := s.gitdcy(work, "rules", "check"); out.code != 0 {
				t.Fatalf("allow the folder: %s", out.text())
			}
			s.rules(rulesRule(first, "\"anywhere\"", "allow = [\"bin\", \"bin/too\"]\n"))
			if out := s.gitdcy(work, "rules", "check"); out.code != 1 {
				t.Fatalf("a folder without its slash, or a prefix of the name, is no allow: %s", out.text())
			}
		})
	}
}

// A bare allow name is for the personal-data check only: a program or large
// file named like one passes nothing, while the same name still lets a home
// folder through that check.
func TestRulesCmdABareAllowNameDoesNotLetAFileInButStillLetsAHomeFolderThrough(t *testing.T) {
	for _, file := range []string{"tv", "mac", "it", "alice", "jdoe"} {
		t.Run(file, func(t *testing.T) {
			s := newRulesSandbox(t)
			work, first := s.repo("app")
			s.rules(rulesRule(first, "\"anywhere\"", ""))
			s.commit(work, file, "\x7fELF\x02\x01\x01\x00\x00rest of the program")
			s.rules(rulesRule(first, "\"anywhere\"", "allow = [\""+file+"\"]\n"))
			if out := s.gitdcy(work, "rules", "check"); out.code != 1 || !strings.Contains(out.text(), " "+file+": an executable program (ELF, ") {
				t.Fatalf("a bare name %q lets the program at the top in: %s", file, out.text())
			}
			s.rules(rulesRule(first, "\"anywhere\"", "allow = [\"bin/"+file+"\"]\n"))
			rulesMkdir(t, work+"/bin")
			s.ok(work, "reset", "-q", "--hard", "HEAD~1")
			s.commit(work, "bin/"+file, "\x7fELF\x02\x01\x01\x00\x00rest of the program")
			if out := s.gitdcy(work, "rules", "check"); out.code != 0 {
				t.Fatalf("the path bin/%s is allowed: %s", file, out.text())
			}
			// The same name still lets a home folder of that name through the
			// personal-data check, and only there.
			s.commit(work, "notes.txt", "cd /home/"+file+"/app\n")
			input := fmt.Sprintf("refs/heads/main %s refs/heads/main %s\n", s.ok(work, "rev-parse", "HEAD"), rulesZero)
			github := []string{"--stdin", "github", "https://github.com/example-org/app.git"}
			if out := s.gitdcyStdin(work, input, append([]string{"rules", "check"}, github...)...); out.code != 1 {
				t.Fatalf("a home folder is refused without its allow: %s", out.text())
			}
			s.rules(rulesRule(first, "\"anywhere\"", "allow = [\"bin/"+file+"\", \""+file+"\"]\n"))
			if out := s.gitdcyStdin(work, input, append([]string{"rules", "check"}, github...)...); out.code != 0 {
				t.Fatalf("a bare name allows its home folder: %s", out.text())
			}
		})
	}
}

func TestRulesCmdAnExecutableAMergeAddsIsRefused(t *testing.T) {
	program, err := os.ReadFile("/usr/bin/true")
	if err != nil {
		t.Skip(err)
	}
	s := newRulesSandbox(t)
	work, first := s.repo("app")
	s.rules(rulesRule(first, "\"anywhere\"", ""))
	s.ok(work, "checkout", "-qb", "side")
	side := s.commit(work, "side-tool", "\x7fELF\x02\x01\x01\x00")
	s.ok(work, "checkout", "-q", "main")
	s.commit(work, "notes.txt", "main's own change\n")
	// The file is in neither parent: only the merge commit adds it.
	s.ok(work, "merge", "-q", "--no-ff", "--no-commit", "side")
	rulesWrite(t, work+"/tool", string(program))
	s.ok(work, "add", "tool")
	s.ok(work, "commit", "-qm", "merge side")
	merge := s.ok(work, "rev-parse", "--short", "HEAD")
	out := s.gitdcy(work, "rules", "check")
	said := out.text()
	if out.code != 1 || !strings.Contains(said, "commit "+merge+" tool: an executable program (ELF, ") {
		t.Fatal(said)
	}
	if !strings.Contains(said, "commit "+side[:len(merge)]+" side-tool: ") {
		t.Fatalf("the side commit's own program: %s", said)
	}
}

func TestRulesCmdALargeFileIsRefusedAndASmallBinaryOrADeletionPasses(t *testing.T) {
	s := newRulesSandbox(t)
	work, first := s.repo("app")
	s.rules(rulesRule(first, "\"anywhere\"", ""))

	// A small binary file that is no program passes.
	s.commit(work, "logo.png", "\x89PNG\r\n\x1a\n\x00\x00")
	if out := s.gitdcy(work, "rules", "check"); out.code != 0 {
		t.Fatalf("a small image passes: %s", out.text())
	}
	s.ok(work, "push", "-q", "origin", "main")
	s.ok(work, "branch", "-q", "--set-upstream-to=origin/main")

	// A text file over the limit is refused.
	s.commit(work, "data.csv", strings.Repeat("a,b\n", executableLimit/4+1))
	short := s.ok(work, "rev-parse", "--short", "HEAD")
	out := s.gitdcy(work, "rules", "check")
	if out.code != 1 || !strings.Contains(out.text(), "commit "+short+" data.csv: a file over 10 MiB (10.0 MiB)") {
		t.Fatal(out.text())
	}
	s.ok(work, "reset", "-q", "--hard", "HEAD~1")

	// Deleting a program adds nothing.
	s.commit(work, "tool.exe", "\x7fELF\x02")
	s.rules(rulesRule(first, "\"anywhere\"", "allow = [\"tool.exe\"]\n"))
	s.ok(work, "push", "-q", "origin", "main")
	s.rules(rulesRule(first, "\"anywhere\"", ""))
	s.ok(work, "rm", "-q", "tool.exe")
	s.ok(work, "commit", "-qm", "gone")
	if out := s.gitdcy(work, "rules", "check"); out.code != 0 {
		t.Fatalf("a deletion passes: %s", out.text())
	}
}

func TestExecutableFormatAndSize(t *testing.T) {
	for head, want := range map[string]string{
		"\x7fELF": "ELF", "MZ": "PE", "\xfe\xed\xfa\xce": "Mach-O", "\xca\xfe\xba\xbe": "Mach-O",
		"\x7fEL": "", "M": "", "%PDF": "", "": "",
	} {
		if got := executableFormat([]byte(head)); got != want {
			t.Errorf("%q: %q, want %q", head, got, want)
		}
	}
	if got := executableSize(31_600_000); got != "30.1 MiB" {
		t.Errorf("size %q", got)
	}
}
