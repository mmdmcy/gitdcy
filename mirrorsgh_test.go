package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
)

// testTailnetJSON is a made-up tailnet as `tailscale status --json` gives
// it: this device and two peers.
const testTailnetJSON = `{
  "BackendState": "Running",
  "MagicDNSSuffix": "tail1a2b.ts.net",
  "Self": {"DNSName": "laptop.tail1a2b.ts.net.", "TailscaleIPs": ["100.101.102.103", "fd7a:115c:a1e0::1234"]},
  "Peer": {
    "nodekey:1": {"DNSName": "host.tail1a2b.ts.net.", "TailscaleIPs": ["100.101.102.104", "fd7a:115c:a1e0:ab12:4843:cd96:6262:1a2b"]},
    "nodekey:2": {"DNSName": "shared.tail5c6d.ts.net.", "TailscaleIPs": ["100.127.255.1"]}
  }
}`

func testTailnetStatus() tailnetStatus {
	var status tailnetStatus
	if err := json.Unmarshal([]byte(testTailnetJSON), &status); err != nil {
		panic(err)
	}
	return status
}

// testStandIn is a shell script that prints out and exits with code: a
// stand-in for tailscale or gh.
func testStandIn(out string, code int) string {
	return fmt.Sprintf("#!/bin/sh\ncat <<'GITDCY_TEST_EOF'\n%s\nGITDCY_TEST_EOF\nexit %d\n", out, code)
}

// testStandInDir is a new folder holding program as a stand-in script.
func testStandInDir(t *testing.T, program, script string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, program), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestTailnetOnlyItsOwnAddressesAndNamesAreFound(t *testing.T) {
	for _, line := range []string{
		"ssh 100.101.102.103", "peer 100.127.255.1:22", "[fd7a:115c:a1e0:ab12:4843:cd96:6262:1a2b]:22",
		"https://tail1a2b.ts.net/", "open other.tail1a2b.ts.net now", "shared.tail5c6d.ts.net",
	} {
		if found := patternsIn(line, map[string]bool{}); len(found) != 1 || found[0].kind != findingTailnet {
			t.Errorf("%q: %v", line, patternKinds(found))
		}
	}
	// Test values in the range, another tailnet's names: nobody's device.
	for _, line := range []string{
		"ssh 100.64.0.1", "listen 100.64.1.10:80", "dns 100.100.0.7", "addr fd7a:115c:a1e0::99 up",
		"machine.tail9999.ts.net", "other.tail5c6d.ts.net",
	} {
		if found := patternsIn(line, map[string]bool{}); len(found) != 0 {
			t.Errorf("%q: %v", line, patternKinds(found))
		}
	}
	var none tailnetSet
	if current := tailnetCurrent(); none.hasName("tail1a2b.ts.net") || !current.hasName("tail1a2b.ts.net") {
		t.Error("an unknown tailnet holds nothing")
	}
}

func TestTailnetIsAskedOfTailscaleAndSaysWhyNot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("stand-ins are shell scripts")
	}
	t.Parallel()
	good := testStandInDir(t, "tailscale", testStandIn(testTailnetJSON, 0))
	set := tailnetAsk(filepath.Join(good, "tailscale"))
	if !set.known || len(set.addrs) != 5 || set.suffix != "tail1a2b.ts.net" || !set.names["host.tail1a2b.ts.net"] {
		t.Fatalf("%+v", set)
	}
	if set.fingerprint() != tailnetParse(testTailnetStatus()).fingerprint() || set.fingerprint() == (&tailnetSet{}).fingerprint() {
		t.Error("the fingerprint names the set")
	}
	down := testStandInDir(t, "tailscale", "#!/bin/sh\necho 'failed to connect to local tailscaled' >&2\nexit 1\n")
	if set := tailnetAsk(filepath.Join(down, "tailscale")); set.known || !strings.Contains(set.detail, "not running (failed to connect") {
		t.Errorf("%+v", set)
	}
	if set := tailnetAsk(filepath.Join(t.TempDir(), "tailscale")); set.known || !strings.Contains(set.detail, "not installed") {
		t.Errorf("%+v", set)
	}
	out := testStandInDir(t, "tailscale", testStandIn(`{"BackendState": "NeedsLogin"}`, 0))
	if set := tailnetAsk(filepath.Join(out, "tailscale")); set.known || !strings.Contains(set.detail, "NeedsLogin") {
		t.Errorf("%+v", set)
	}
}

func TestMirrorsTheOwnerIsGivenOrTheFolders(t *testing.T) {
	given := "Alice"
	for _, c := range []struct {
		given *string
		dir   string
		want  string
	}{
		{nil, "/srv/repositories/github-alice", "alice"},
		{nil, "/srv/repositories/github-alice/", "alice"},
		{&given, "/srv/repositories/github-bob", "Alice"},
		{nil, "/srv/repositories/mirrors", ""},
		{nil, "/srv/repositories/github-", ""},
	} {
		if got := mirrorsOwner(c.given, c.dir); got != c.want {
			t.Errorf("%s: %q", c.dir, got)
		}
	}
}

// The mirrors of a made-up owner, alice: a public repository, a private
// one and a fork, all holding a home path and a tailnet address.
type mirrorsFixture struct {
	s       *rulesSandbox
	work    string
	mirrors string
}

var mirrorsUpstream = []string{"GIT_AUTHOR_NAME", "Bob Roe", "GIT_AUTHOR_EMAIL", "bob@example.org",
	"GIT_COMMITTER_NAME", "Bob Roe", "GIT_COMMITTER_EMAIL", "bob@example.org"}

func newMirrorsFixture(t *testing.T) *mirrorsFixture {
	if runtime.GOOS == "windows" {
		t.Skip("stand-ins are shell scripts")
	}
	s := newRulesSandbox(t)
	s.rules("selfhosted = [\"forge.example.com\"]\n")
	work, _ := s.repo("app")
	s.commitAs(work, mirrorsUpstream, "upstream.txt", "from /home/bob/src to 100.101.102.104\n")
	// The owner's own commits: by the GitHub no-reply address, and one
	// only committed by the git identity (test@example.com).
	s.commitAs(work, []string{"GIT_AUTHOR_NAME", "Alice", "GIT_AUTHOR_EMAIL", "123456+Alice@users.noreply.github.com",
		"GIT_COMMITTER_NAME", "Alice", "GIT_COMMITTER_EMAIL", "123456+Alice@users.noreply.github.com"}, "own.txt", "kept in /home/alice/own\n")
	s.commitAs(work, []string{"GIT_AUTHOR_NAME", "Carol", "GIT_AUTHOR_EMAIL", "carol@example.net",
		"GIT_COMMITTER_NAME", "Test", "GIT_COMMITTER_EMAIL", "test@example.com"}, "picked.txt", "see /home/carol/x\n")
	mirrors := filepath.Join(s.root, "repositories", "github-alice")
	rulesMkdir(t, mirrors)
	for _, name := range []string{"public", "private", "fork", "gone"} {
		bare := filepath.Join(mirrors, name+".git")
		s.ok(s.root, "init", "-q", "--bare", bare)
		s.ok(work, "push", "-q", bare, "main")
	}
	return &mirrorsFixture{s, work, mirrors}
}

// gh puts a stand-in gh first on the sandbox's PATH.
func (f *mirrorsFixture) gh(script string) {
	f.s.path = testStandInDir(f.s.t, "gh", script) + ":" + f.s.path
}

const mirrorsGHList = `[{"name":"Public","isFork":false,"visibility":"PUBLIC"},{"name":"Private","isFork":false,"visibility":"PRIVATE"},{"name":"Fork","isFork":true,"visibility":"PUBLIC"}]`

func (f *mirrorsFixture) scan(args ...string) any {
	f.s.t.Helper()
	out := f.s.gitdcy(f.s.root, append([]string{"rules", "scan", "--mirrors", f.mirrors, "--format", "json"}, args...)...)
	if out.code != 0 {
		f.s.t.Fatal(out.text())
	}
	for _, value := range []string{"home/alice", "home/bob", "home/carol", "102.104"} {
		if strings.Contains(out.stdout, value) {
			f.s.t.Errorf("masked (%s): %s", value, out.stdout)
		}
	}
	return rulesJSON(f.s.t, out)
}

// mirrorsByName is each mirror's entry by its folder name.
func mirrorsByName(v any) map[string]any {
	out := map[string]any{}
	list := rulesAt(v, "data", "checkouts")
	for i := 0; i < rulesLen(list); i++ {
		entry := rulesAt(list, i)
		out[strings.TrimSuffix(filepath.Base(rulesAt(entry, "path").(string)), ".git")] = entry
	}
	return out
}

func mirrorsKinds(entry any) string {
	var list []string
	found := rulesAt(entry, "pushed_findings")
	for j := 0; j < rulesLen(found); j++ {
		list = append(list, rulesAt(found, j, "kind").(string)+"@"+rulesAt(found, j, "place").(string))
	}
	sort.Strings(list)
	return strings.Join(list, ",")
}

func TestRulesCmdMirrorsOfAForkReadTheOwnersCommitsAndAPrivateOneAsSelfHosted(t *testing.T) {
	f := newMirrorsFixture(t)
	f.gh("#!/bin/sh\n[ \"$*\" = 'repo list alice --limit 1000 --json name,isFork,visibility' ] || { echo \"unexpected: $*\" >&2; exit 2; }\n" +
		"cat <<'EOF'\n" + mirrorsGHList + "\nEOF\n")
	v := f.scan()
	if detail := rulesAt(v, "data", "detail"); detail != nil {
		t.Errorf("gh and tailscale answered: %v", detail)
	}
	got := mirrorsByName(v)
	public, private, fork, gone := got["public"], got["private"], got["fork"], got["gone"]
	all := "home-path@own.txt:1,home-path@picked.txt:1,home-path@upstream.txt:1,tailnet-address@upstream.txt:1"
	if mirrorsKinds(public) != all || rulesAt(public, "visibility") != "public" || rulesAt(public, "fork") != false {
		t.Errorf("public: %s %v", mirrorsKinds(public), public)
	}
	if mirrorsKinds(private) != "" || rulesAt(private, "visibility") != "private" || rulesAt(private, "pushed_commits") != float64(4) {
		t.Errorf("a private one is read as on a self-hosted host: %s %v", mirrorsKinds(private), private)
	}
	// Two: the first commit is the git identity's too; the one the owner only
	// cherry-picked (picked.txt) is upstream's work.
	if mirrorsKinds(fork) != "home-path@own.txt:1" || rulesAt(fork, "fork") != true || rulesAt(fork, "pushed_commits") != float64(2) {
		t.Errorf("a fork: the owner's authored commits alone: %s %v", mirrorsKinds(fork), fork)
	}
	if mirrorsKinds(gone) != all || rulesAt(gone, "visibility") != nil || rulesAt(gone, "fork") != nil {
		t.Errorf("one GitHub does not list is read as before: %v", gone)
	}

	// A rerun reads only new commits: a finding planted in the fork's cache
	// stays, and a new commit of the owner's is read.
	cache, save := f.s.pushedCache()
	var forkKey string
	for key, read := range cache.Checkouts {
		if strings.HasSuffix(key, "\x00mirror\x00fork") {
			forkKey = key
			if len(read.Commits) != 2 {
				t.Fatalf("the fork's own commits are kept: %v", read.Commits)
			}
			for id := range read.Commits {
				read.Commits[id] = []Finding{{Place: "planted", Kind: findingHomePath, Shown: "p…"}}
			}
		}
	}
	if forkKey == "" || len(cache.Checkouts) != 4 {
		t.Fatalf("%d kept", len(cache.Checkouts))
	}
	save()
	f.s.commitAs(f.work, mirrorsUpstream, "later.txt", "/home/bob/later\n")
	f.s.commitAs(f.work, nil, "mine.txt", "/home/alice/mine\n")
	f.s.ok(f.work, "push", "-q", filepath.Join(f.mirrors, "fork.git"), "main")
	fork = mirrorsByName(f.scan())["fork"]
	if mirrorsKinds(fork) != "home-path@mine.txt:1,home-path@planted,home-path@planted" || rulesAt(fork, "pushed_commits") != float64(3) {
		t.Errorf("only the new commit is read: %s", mirrorsKinds(fork))
	}
	// --github-owner names the owner whatever the folder is called.
	f.gh("#!/bin/sh\n[ \"$3\" = 'alice' ] && exit 0\ncat <<'EOF'\n" + mirrorsGHList + "\nEOF\n")
	if v := f.scan("--github-owner", "ALICE"); rulesAt(mirrorsByName(v)["private"], "visibility") != "private" {
		t.Errorf("--github-owner: %v", v)
	}
}

func TestRulesCmdMirrorsAPrivateOneThatServesAPublicSiteIsReadAsPublic(t *testing.T) {
	f := newMirrorsFixture(t)
	f.gh("#!/bin/sh\ncat <<'EOF'\n" + mirrorsGHList + "\nEOF\n")
	first := f.s.ok(f.work, "rev-list", "--max-parents=0", "HEAD")
	f.s.rules(fmt.Sprintf("selfhosted = [\"forge.example.com\"]\n\n[[repo]]\nname = \"example-site\"\nfirst_commit = %q\nserves_public = true\n", first))
	got := mirrorsByName(f.scan())
	all := "home-path@own.txt:1,home-path@picked.txt:1,home-path@upstream.txt:1,tailnet-address@upstream.txt:1"
	private := got["private"]
	if mirrorsKinds(private) != all || rulesAt(private, "visibility") != "private" {
		t.Errorf("private on GitHub, but it serves a public site: %s %v", mirrorsKinds(private), private)
	}
	if detail, _ := rulesAt(private, "detail").(string); !strings.Contains(detail, "serves a public site") || strings.Contains(detail, "self-hosted") {
		t.Errorf("its detail says why: %q", detail)
	}
	if mirrorsKinds(got["public"]) != all {
		t.Errorf("a public one is read as before: %s", mirrorsKinds(got["public"]))
	}
}

func TestRulesCmdMirrorsWithoutGhOrTailscaleAreReadAsBefore(t *testing.T) {
	f := newMirrorsFixture(t)
	f.gh("#!/bin/sh\necho 'You are not logged into any GitHub hosts. To log in, run: gh auth login' >&2\nexit 4\n")
	v := f.scan()
	detail, _ := rulesAt(v, "data", "detail").(string)
	if !strings.Contains(detail, "could not list alice's repositories (You are not logged into") || !strings.Contains(detail, "forks are read whole") {
		t.Errorf("says why: %q", detail)
	}
	all := "home-path@own.txt:1,home-path@picked.txt:1,home-path@upstream.txt:1,tailnet-address@upstream.txt:1"
	for name, entry := range mirrorsByName(v) {
		if mirrorsKinds(entry) != all || rulesAt(entry, "visibility") != nil {
			t.Errorf("%s: %s", name, mirrorsKinds(entry))
		}
	}
	// Without tailscale: no tailnet addresses, and one line says so.
	f.s.path = testStandInDir(t, "tailscale", "#!/bin/sh\necho 'failed to connect to local tailscaled' >&2\nexit 1\n") + ":" + f.s.path
	out := f.s.gitdcy(f.s.root, "rules", "scan", "--mirrors", f.mirrors)
	if out.code != 0 || !strings.Contains(out.stdout, "tailscale is not running (failed to connect to local tailscaled): tailnet addresses were not read") ||
		strings.Contains(out.stdout, "a tailnet address") {
		t.Errorf("%s", out.text())
	}
	v = f.scan()
	if detail, _ := rulesAt(v, "data", "detail").(string); len(lines(detail)) != 2 || !strings.HasPrefix(detail, "tailscale is not running") {
		t.Errorf("one line each: %q", detail)
	}
	if got := mirrorsKinds(mirrorsByName(v)["public"]); got != "home-path@own.txt:1,home-path@picked.txt:1,home-path@upstream.txt:1" {
		t.Errorf("the tailnet kind is skipped: %s", got)
	}
}

// GitHub's web-flow address commits for everyone: allowed in the rules
// file, it still names none of the owner's commits in a fork.
func TestRulesCmdMirrorsAForkIsNotReadForWhatGitHubCommittedForOthers(t *testing.T) {
	f := newMirrorsFixture(t)
	f.s.rules("selfhosted = [\"forge.example.com\"]\nidentities = [\"Test <test@example.com>\", \"GitHub <noreply@github.com>\"]\n")
	f.s.commitAs(f.work, []string{"GIT_AUTHOR_NAME", "Bob Roe", "GIT_AUTHOR_EMAIL", "bob@example.org",
		"GIT_COMMITTER_NAME", "GitHub", "GIT_COMMITTER_EMAIL", "noreply@github.com"}, "merged.txt", "/home/bob/merged\n")
	f.s.ok(f.work, "push", "-q", filepath.Join(f.mirrors, "fork.git"), "main")
	f.gh("#!/bin/sh\ncat <<'EOF'\n" + mirrorsGHList + "\nEOF\n")
	fork := mirrorsByName(f.scan())["fork"]
	if got := mirrorsKinds(fork); got != "home-path@own.txt:1" || rulesAt(fork, "pushed_commits") != float64(2) {
		t.Errorf("%s %v", got, rulesAt(fork, "pushed_commits"))
	}
}
