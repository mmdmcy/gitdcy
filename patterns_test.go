package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

// The published example IBANs (made-up accounts that pass the check).
const (
	patternIBANNL = "NL91ABNA0417164300"
	patternIBANGB = "GB82WEST12345698765432"
)

func patternKinds(found []personalFound) []string {
	var kinds []string
	for _, f := range found {
		kinds = append(kinds, string(f.kind)+" "+f.shown)
	}
	return kinds
}

func TestPatternsFindHomePathsTailnetAddressesAndIBANs(t *testing.T) {
	for _, c := range []struct {
		line, kind, shown string
	}{
		{"cd /home/alice/projects", "home-path", "/home/a…"},
		{"HOME=/home/alice", "home-path", "/home/a…"},
		{`"path": "/Users/alice/Library/x"`, "home-path", "/Users/a…"},
		{`C:\Users\alice\AppData`, "home-path", `C:\Users\a…`},
		{`{"dir": "C:\\Users\\alice\\AppData"}`, "home-path", `C:\Users\a…`},
		{`C:\Users\Alex Smith\Documents`, "home-path", `C:\Users\A…`},
		{`{"dir": "C:\\Users\\Alex Smith\\Documents"}`, "home-path", `C:\Users\A…`},
		{`C:\Users\Alex Smith/notes`, "home-path", `C:\Users\A…`},
		{"C:/Users/alice/AppData", "home-path", "/Users/a…"},
		{"file:///home/alice/notes.txt", "home-path", "/home/a…"},
		{"ssh 100.101.102.103", "tailnet-address", "100.…"},
		{"server = 100.127.255.1:8080", "tailnet-address", "100.…"},
		{"http://100.101.102.103/api/v1", "tailnet-address", "100.…"},
		{"https://100.101.102.103/", "tailnet-address", "100.…"},
		{"http://100.101.102.103/24", "tailnet-address", "100.…"},
		{"http://100.101.102.103/24/users", "tailnet-address", "100.…"},
		{"http://user@100.101.102.103/32", "tailnet-address", "100.…"},
		{"://100.101.102.103/24", "tailnet-address", "100.…"},
		{"100.101.102.103/123", "tailnet-address", "100.…"},
		{"addr fd7a:115c:a1e0::1234 up", "tailnet-address", "fd7a:115c:a1e0:…"},
		{"[FD7A:115C:A1E0:AB12:4843:CD96:6262:1A2B]:22", "tailnet-address", "fd7a:115c:a1e0:…"},
		{"open https://host.tail1a2b.ts.net/ now", "tailnet-address", "h….ts.net"},
		{"pay to " + patternIBANNL + ".", "iban", "NL…"},
		{"IBAN: GB82 WEST 1234 5698 7654 32", "iban", "GB…"},
	} {
		found := patternsIn(c.line, map[string]bool{})
		if len(found) != 1 || string(found[0].kind) != c.kind || found[0].shown != c.shown {
			t.Errorf("%q: %v", c.line, patternKinds(found))
		}
	}
}

func TestPatternsLeavePlaceholdersAndRangesAlone(t *testing.T) {
	for _, line := range []string{
		"/home/user/.config", "/home/USERNAME/x", "/home/$USER/x", "/home/${USER}/x", "/home/<name>/x",
		"/home/%USERNAME%/x", "/home/…/x", "/home/runner/work", "/home/linuxbrew/.linuxbrew",
		"/Users/Shared/x", `C:\Users\Public\x`, `C:\Users\Default\x`, `C:\Users\All Users\x`, `C:\Users\alice is here`,
		"/home/your-name/x", "/home/*/x", "/home/u/x", "/home/.config/x", `C:\Users\Administrator\x`, "/Users/.../x", "~/x and $HOME/x",
		"https://example.com/home/news/", "https://example.com/Users/123/profile", "api/home/x",
		"/var/home", "/home", "/home/",
		"resolver 100.100.100.100", "100.64.0.0 to 100.127.255.255", "here.tail.ts.net", "range 100.64.0.0/10", "100.101.102.103/32", "allow 100.101.102.103/24, next", "100.101.102.103/24.", "http://example.com/100.101.102.103/24", "/100.101.102.103/24", "8.8.8.8 and 192.168.1.10 and 100.63.255.255 and 100.128.0.1",
		"version 1.100.101.102.103", "fd7a:115c:a1e0::/48", "*.ts.net", "your-tailnet.ts.net", "machine.tailnet-name.ts.net",
		"example.ts.net.au", "NL91ABNA0417164301", "NL91ABNA041716430", "XX91ABNA0417164300", "sha NL91ABNA0417164300X",
	} {
		if found := patternsIn(line, map[string]bool{}); len(found) != 0 {
			t.Errorf("%q: %v", line, patternKinds(found))
		}
	}
	if !ibanValid(patternIBANGB) || !ibanValid(patternIBANNL) {
		t.Error("the examples pass the check")
	}
}

func TestPatternsIPv4CIDRLongLine(t *testing.T) {
	line := strings.Repeat("100.64.0.1/24 ", 10000)
	if found := patternsIn(line, map[string]bool{}); len(found) != 0 {
		t.Fatalf("unexpected findings: %v", patternKinds(found))
	}
	if !isIPv4CIDR("http://example.com/100.101.102.103/24", 19, 34) {
		t.Error("path after host should still be treated as CIDR")
	}
	if isIPv4CIDR("http://100.101.102.103/24", 7, 22) {
		t.Error("URL host should not be treated as CIDR")
	}
	if isIPv4CIDR("http://user@100.101.102.103/32", 12, 27) {
		t.Error("URL host with userinfo should not be treated as CIDR")
	}
}

func TestPatternsTheAllowListExemptsAnExactValue(t *testing.T) {
	line := "/home/alice/x /home/bob/y 100.101.102.103 100.101.102.104 " + patternIBANNL + " GB82 WEST 1234 5698 7654 32 h.tail1a2b.ts.net"
	if got := patternsIn(line, map[string]bool{}); len(got) != 7 {
		t.Fatalf("%v", patternKinds(got))
	}
	allowed := map[string]bool{
		"/home/alice": true, "bob": true, "100.101.102.103": true,
		strings.ToLower(patternIBANNL): true, strings.ToLower(patternIBANGB): true, "h.tail1a2b.ts.net": true,
	}
	got := patternKinds(patternsIn(line, allowed))
	if len(got) != 1 || got[0] != "tailnet-address 100.…" {
		t.Errorf("only the address not allowed is left: %v", got)
	}
	// Spaced Windows names require matching the full name, not just its first token.
	spaced := `C:\Users\Alex Smith\Documents`
	if got := patternsIn(spaced, map[string]bool{"alex": true}); len(got) != 1 {
		t.Errorf("first token alone exempted spaced name: %v", patternKinds(got))
	}
	if got := patternsIn(spaced, map[string]bool{"alex smith": true}); len(got) != 0 {
		t.Errorf("full spaced name should be exempted: %v", patternKinds(got))
	}
	if got := patternsIn(spaced, map[string]bool{`c:\users\alex smith`: true}); len(got) != 0 {
		t.Errorf("full spaced folder should be exempted: %v", patternKinds(got))
	}
}

func TestRulesCmdAPushToAPublicForgeIsReadForTheShapes(t *testing.T) {
	s := newRulesSandbox(t)
	work, _ := s.repo("app")
	s.rules("selfhosted = [\"forge.example.com\"]\n")
	s.commit(work, "notes.txt", "copied from /home/alice/app to 100.101.102.103\n")
	input := fmt.Sprintf("refs/heads/main %s refs/heads/main %s\n", s.ok(work, "rev-parse", "HEAD"), rulesZero)
	out := s.gitdcyStdin(work, input, "rules", "check", "--stdin", "--format", "json", "github", "https://github.com/example-org/app.git")
	findings := rulesAt(rulesJSON(t, out), "data", "findings")
	if out.code != 1 || rulesLen(findings) != 2 || rulesAt(findings, 0, "kind") != "home-path" || rulesAt(findings, 1, "kind") != "tailnet-address" {
		t.Fatalf("%s", out.text())
	}
	if strings.Contains(out.stdout, "alice") || strings.Contains(out.stdout, "102.103") {
		t.Errorf("masked: %s", out.stdout)
	}
	if out := s.gitdcyStdin(work, input, "rules", "check", "--stdin", "forge", "ssh://git@forge.example.com:2222/team/app.git"); out.code != 0 {
		t.Errorf("a self-hosted host may get them: %s", out.text())
	}
	s.rules("selfhosted = [\"forge.example.com\"]\nallow = [\"/home/alice\", \"100.101.102.103\"]\n")
	if out := s.gitdcyStdin(work, input, "rules", "check", "--stdin", "github", "https://github.com/example-org/app.git"); out.code != 0 {
		t.Errorf("allowed values pass: %s", out.text())
	}
}

// A scan of all history finds what an old commit on a public remote holds;
// the second one reads nothing again (a finding planted in the cache shows
// it), and a change to the rules reads everything again.
func TestRulesCmdAScanOfAllHistoryIsReadOnceUntilTheRulesChange(t *testing.T) {
	s := newRulesSandbox(t)
	work, _ := s.repo("app")
	rules := "selfhosted = [\"forge.example.com\"]\n"
	s.rules(rules)
	rulesOldCommit(s, work, "OLD", 400)
	rulesWrite(t, filepath.Join(work, "OLD"), "kept in /home/alice/old\n")
	when := fmt.Sprintf("@%d +0000", time.Now().Unix()-400*86400)
	if out := s.gitEnv(work, []string{"GIT_AUTHOR_DATE", when, "GIT_COMMITTER_DATE", when}, "commit", "-qam", "old path"); out.code != 0 {
		t.Fatal(out.text())
	}
	old := s.ok(work, "rev-parse", "HEAD")
	s.ok(work, "remote", "add", "github", "https://github.com/example-org/app.git")
	s.ok(work, "update-ref", "-m", "update by push", "refs/remotes/github/main", "HEAD")
	scan := func(args ...string) rulesOut {
		t.Helper()
		out := s.gitdcy(s.root, append([]string{"rules", "scan", "--format", "json", work}, args...)...)
		if out.code != 0 {
			t.Fatal(out.text())
		}
		return out
	}
	if got := rulesPushedPlaces(t, scan()); len(got) != 0 {
		t.Fatalf("seven days do not reach the old commit: %v", got)
	}
	out := scan("--since", "all")
	if got := rulesPushedPlaces(t, out); strings.Join(got, ",") != "OLD:1" || rulesAt(rulesJSON(t, out), "data", "since") != "all" {
		t.Fatalf("all history: %s", out.text())
	}

	// The outside pass is kept too: plant a finding there.
	cache, save := s.pushedCache()
	var keys []string
	for key := range cache.Checkouts {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	if len(keys) != 2 || !strings.Contains(keys[1], "\x00outside\x00") {
		t.Fatalf("the checkout and its outside pass are kept: %q", keys)
	}
	outside := cache.Checkouts[keys[1]]
	if _, ok := outside.Commits[old]; !ok || len(outside.Commits) != 3 {
		t.Fatalf("%+v", outside)
	}
	outside.Commits[old] = []Finding{{Place: "planted", Kind: findingHomePath, Shown: "p…"}}
	save()
	if got := rulesPushedPlaces(t, scan("--since", "all")); strings.Join(got, ",") != "planted" {
		t.Fatalf("nothing is read again: %v", got)
	}
	// A narrower scan keeps what the wider one read.
	scan()
	if got := rulesPushedPlaces(t, scan("--since", "all")); strings.Join(got, ",") != "planted" {
		t.Fatalf("a scan of seven days forgets nothing: %v", got)
	}
	s.rules(rules + "# changed\n")
	if got := rulesPushedPlaces(t, scan("--since", "all")); strings.Join(got, ",") != "OLD:1" {
		t.Fatalf("a rules change reads everything again: %v", got)
	}
}

// rulesTree is every path under dir with its mode, size and time.
func rulesTree(t *testing.T, dir string) string {
	t.Helper()
	var b strings.Builder
	err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		fmt.Fprintf(&b, "%s %v %d %d\n", path, info.Mode(), info.Size(), info.ModTime().UnixNano())
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestRulesCmdMirrorsAreReadWholeAndLeftAsTheyWere(t *testing.T) {
	s := newRulesSandbox(t)
	s.rules("selfhosted = [\"forge.example.com\"]\noutside = [\"laptop-jane\"]\n")
	work, _ := s.repo("app")
	s.commit(work, "notes.txt", "from laptop-jane: /home/alice/app\n")
	s.ok(work, "tag", "v1")
	s.ok(work, "checkout", "-qb", "side")
	s.commit(work, "side.txt", "pay "+patternIBANNL+"\n")
	mirrors := filepath.Join(s.root, "mirrors")
	rulesMkdir(t, mirrors)
	for _, name := range []string{"public", "own", "unknown"} {
		bare := filepath.Join(mirrors, name+".git")
		s.ok(s.root, "init", "-q", "--bare", bare)
		s.ok(work, "push", "-q", bare, "main", "side", "v1")
	}
	s.ok(filepath.Join(mirrors, "public.git"), "config", "remote.origin.url", "https://github.com/example-org/public.git")
	s.ok(filepath.Join(mirrors, "own.git"), "config", "remote.origin.url", "ssh://git@forge.example.com:2222/team/own.git")
	if err := os.WriteFile(filepath.Join(mirrors, "not-a-mirror.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Read only: a write in the folder would fail.
	factsSh(t, s.root, "chmod -R a-w mirrors")
	t.Cleanup(func() { factsSh(t, s.root, "chmod -R u+w mirrors") })
	before := rulesTree(t, mirrors)

	scan := func() any {
		t.Helper()
		out := s.gitdcy(s.root, "rules", "scan", "--mirrors", mirrors, "--format", "json")
		if out.code != 0 {
			t.Fatal(out.text())
		}
		if strings.Contains(out.stdout, "alice") || strings.Contains(out.stdout, patternIBANNL) || strings.Contains(out.stdout, "laptop-jane") {
			t.Errorf("masked: %s", out.stdout)
		}
		return rulesJSON(t, out)
	}
	kinds := func(v any, i int) string {
		var list []string
		found := rulesAt(v, "data", "checkouts", i, "pushed_findings")
		for j := 0; j < rulesLen(found); j++ {
			list = append(list, rulesAt(found, j, "kind").(string))
		}
		sort.Strings(list)
		return strings.Join(list, ",")
	}
	v := scan()
	if rulesAt(v, "data", "since") != "all" || rulesLen(rulesAt(v, "data", "checkouts")) != 3 {
		t.Fatalf("%v", v)
	}
	// own, public, unknown: in the folder's order.
	if got := kinds(v, 0); got != "" {
		t.Errorf("a self-hosted mirror may hold them: %s", got)
	}
	if got := kinds(v, 1); got != "home-path,iban,personal-word" || rulesAt(v, "data", "checkouts", 1, "pushed_commits") != float64(3) {
		t.Errorf("a public mirror's branches and tags are read: %s %v", got, rulesAt(v, "data", "checkouts", 1))
	}
	if got := kinds(v, 2); got != "home-path,iban,personal-word" || rulesAt(v, "data", "checkouts", 2, "detail") == "" {
		t.Errorf("a mirror with no URL is read as public: %s", got)
	}
	if rulesAt(v, "data", "checkouts", 1, "hygiene") != nil || rulesAt(v, "data", "checkouts", 1, "hygiene_off") == nil {
		t.Error("no reminders for a mirror")
	}
	cache, _ := s.pushedCache()
	if len(cache.Checkouts) != 3 {
		t.Errorf("each mirror is kept: %d", len(cache.Checkouts))
	}
	scan()
	if after := rulesTree(t, mirrors); after != before {
		t.Errorf("nothing in the folder changed:\n%s\n%s", before, after)
	}

	out := s.gitdcy(s.root, "rules", "scan", "--mirrors", mirrors, "--published-at", "ssh://git@forge.example.com/team/")
	if out.code != 0 || !strings.Contains(out.stdout, "3 mirror(s)") || !strings.Contains(out.stdout, "2 more mirror(s): nothing found") {
		t.Errorf("--published-at names where a mirror with no URL is: %s", out.text())
	}
}

func TestRulesCmdMirrorsTakeTheirOwnRulesAllow(t *testing.T) {
	s := newRulesSandbox(t)
	work, _ := s.repo("app")
	s.commit(work, "notes.txt", "cd /home/alice/app\n")
	other, _ := s.repo("other")
	s.commit(other, "notes.txt", "cd /home/alice/other\n")
	// The sandbox's repositories share their first commit: the rule is
	// found by its mirror's remote.
	s.rules("[[repo]]\nname = \"app\"\nremotes = [\"https://github.com/example-org/app.git\"]\npush = \"anywhere\"\nallow = [\"alice\"]\n")
	mirrors := filepath.Join(s.root, "mirrors")
	rulesMkdir(t, mirrors)
	for name, from := range map[string]string{"app": work, "other": other} {
		bare := filepath.Join(mirrors, name+".git")
		s.ok(s.root, "init", "-q", "--bare", bare)
		s.ok(from, "push", "-q", bare, "main")
		s.ok(bare, "config", "remote.origin.url", "https://github.com/example-org/"+name+".git")
	}
	out := s.gitdcy(s.root, "rules", "scan", "--mirrors", mirrors, "--format", "json")
	if out.code != 0 {
		t.Fatal(out.text())
	}
	v := rulesJSON(t, out)
	found := map[string]int{}
	for i := 0; i < rulesLen(rulesAt(v, "data", "checkouts")); i++ {
		path := rulesAt(v, "data", "checkouts", i, "path").(string)
		found[strings.TrimSuffix(filepath.Base(path), ".git")] = rulesLen(rulesAt(v, "data", "checkouts", i, "pushed_findings"))
	}
	if found["app"] != 0 {
		t.Errorf("the rule's allow was not applied to its mirror: %v", found)
	}
	if found["other"] == 0 {
		t.Errorf("a mirror without that rule lost its finding: %v", found)
	}
}

func TestReviewOnlyTheHistoricalHomePath(t *testing.T) {
	s := newRulesSandbox(t)
	work, _ := s.repo("app")
	s.rules("selfhosted = [\"forge.example.com\"]\n")
	s.ok(work, "remote", "add", "github", "https://github.com/example-org/app.git")
	sample := "/home/" + "jdoe" + "/test\n"
	s.commit(work, "fixture", sample)
	publish := func() { s.ok(work, "update-ref", "-m", "update by push", "refs/remotes/github/main", "HEAD") }
	publish()
	scan := func() any {
		out := s.gitdcy(s.root, "rules", "scan", "--format", "json", work)
		if out.code != 0 {
			t.Fatal(out.text())
		}
		return rulesAt(rulesJSON(t, out), "data", "checkouts", 0)
	}
	first := scan()
	id, ok := rulesAt(first, "pushed_findings", 0, "review_id").(string)
	if !ok || len(id) != 64 {
		t.Fatal(first)
	}
	file := filepath.Join(s.root, "home/.config/gitdcy/history-reviews.json")
	rulesWrite(t, file, fmt.Sprintf(`{"%s":"synthetic fixture"}`, id))
	got := scan()
	if rulesLen(rulesAt(got, "pushed_findings")) != 0 || rulesLen(rulesAt(got, "reviewed_findings")) != 1 {
		t.Fatal(got)
	}
	// A review cannot authorize a push to a new destination.
	input := fmt.Sprintf("refs/heads/main %s refs/heads/main %s\n", s.ok(work, "rev-parse", "HEAD"), rulesZero)
	out := s.gitdcyStdin(work, input, "rules", "check", "--stdin", "--format", "json", "another", "https://github.com/example-org/another.git")
	if out.code != 1 || rulesLen(rulesAt(rulesJSON(t, out), "data", "findings")) != 1 {
		t.Fatal(out.text())
	}
	s.commit(work, "fixture", sample+"next\n"+sample)
	publish()
	if got := scan(); rulesLen(rulesAt(got, "pushed_findings")) != 1 {
		t.Fatal(got)
	}
	s.ok(work, "remote", "set-url", "github", "https://github.com/example-org/another.git")
	if got := scan(); rulesLen(rulesAt(got, "pushed_findings")) != 2 {
		t.Fatal(got)
	}
	s.ok(work, "remote", "set-url", "github", "https://github.com/example-org/app.git")
	rulesWrite(t, file, "invalid")
	if got := scan(); rulesLen(rulesAt(got, "pushed_findings")) != 2 {
		t.Fatal(got)
	}
}
