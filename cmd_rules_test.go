//go:build unix

package main

// `gitdcy rules` end to end: real repositories, real `git push` through the
// installed hook, in a sandbox with its own HOME and git config.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

const rulesZero = "0000000000000000000000000000000000000000"

type rulesSandbox struct {
	t    *testing.T
	root string
	path string
	bin  string
}

func newRulesSandbox(t *testing.T) *rulesSandbox {
	t.Helper()
	t.Parallel()
	bin := gitdcyBinary(t)
	s := &rulesSandbox{t: t, root: t.TempDir(), bin: bin}
	s.path = filepath.Dir(bin) + ":" + os.Getenv("PATH")
	rulesMkdir(t, filepath.Join(s.root, "home/.config/gitdcy"))
	rulesWrite(t, filepath.Join(s.root, "home/.gitconfig"), "[user]\n\tname = Test\n\temail = test@example.com\n[init]\n\tdefaultBranch = main\n")
	return s
}

func rulesMkdir(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
}

func rulesWrite(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func rulesRead(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func rulesExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// command is program run in dir with the sandbox's HOME, git config and
// PATH; env adds or replaces variables (pairs).
func (s *rulesSandbox) command(program, dir string, env []string, args ...string) *exec.Cmd {
	cmd := exec.Command(program, args...)
	cmd.Dir = dir
	home := filepath.Join(s.root, "home")
	set := map[string]string{
		"HOME":                home,
		"XDG_CONFIG_HOME":     filepath.Join(home, ".config"),
		"XDG_CACHE_HOME":      filepath.Join(home, ".cache"),
		"GIT_CONFIG_GLOBAL":   filepath.Join(home, ".gitconfig"),
		"GIT_CONFIG_NOSYSTEM": "1",
		"PATH":                s.path,
	}
	for i := 0; i+1 < len(env); i += 2 {
		set[env[i]] = env[i+1]
	}
	drop := map[string]bool{"GIT_DIR": true, "GIT_WORK_TREE": true, "GITDCY_READ_ONLY_STATUS": true}
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if _, ok := set[name]; !ok && !drop[name] {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	for name, value := range set {
		cmd.Env = append(cmd.Env, name+"="+value)
	}
	return cmd
}

type rulesOut struct {
	stdout, stderr string
	code           int
}

func (o rulesOut) text() string { return o.stdout + o.stderr }

func (s *rulesSandbox) run(cmd *exec.Cmd, input string) (rulesOut, error) {
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.Stdin = strings.NewReader(input)
	err := cmd.Run()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		return rulesOut{}, err
	}
	return rulesOut{stdout.String(), stderr.String(), cmd.ProcessState.ExitCode()}, nil
}

func (s *rulesSandbox) mustRun(cmd *exec.Cmd, input string) rulesOut {
	s.t.Helper()
	out, err := s.run(cmd, input)
	if err != nil {
		s.t.Fatal(err)
	}
	return out
}

func (s *rulesSandbox) git(dir string, args ...string) rulesOut {
	s.t.Helper()
	return s.mustRun(s.command("git", dir, nil, args...), "")
}

func (s *rulesSandbox) gitEnv(dir string, env []string, args ...string) rulesOut {
	s.t.Helper()
	return s.mustRun(s.command("git", dir, env, args...), "")
}

// ok is git's trimmed output; the test fails when git does.
func (s *rulesSandbox) ok(dir string, args ...string) string {
	s.t.Helper()
	out := s.git(dir, args...)
	if out.code != 0 {
		s.t.Fatalf("git %v: %s", args, out.text())
	}
	return trim(out.stdout)
}

func (s *rulesSandbox) gitdcy(dir string, args ...string) rulesOut {
	s.t.Helper()
	return s.mustRun(s.command(s.bin, dir, nil, args...), "")
}

func (s *rulesSandbox) gitdcyStdin(dir, input string, args ...string) rulesOut {
	s.t.Helper()
	return s.mustRun(s.command(s.bin, dir, nil, args...), input)
}

// rules writes the rules file where GitDCY's own config says it is.
func (s *rulesSandbox) rules(text string) string {
	s.t.Helper()
	rules := filepath.Join(s.root, "fleet/repos.toml")
	rulesMkdir(s.t, filepath.Dir(rules))
	rulesWrite(s.t, rules, text)
	rulesWrite(s.t, filepath.Join(s.root, "home/.config/gitdcy/local.toml"), fmt.Sprintf("rules_file = \"%s\"\n", rules))
	return rules
}

// configFiles is the names in GitDCY's config folder, sorted.
func (s *rulesSandbox) configFiles() []string {
	s.t.Helper()
	entries, err := os.ReadDir(filepath.Join(s.root, "home/.config/gitdcy"))
	if err != nil {
		s.t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// repo is a working repository with one commit and a bare origin next to
// it, and its first commit.
func (s *rulesSandbox) repo(name string) (string, string) {
	s.t.Helper()
	work := filepath.Join(s.root, name)
	forge := filepath.Join(s.root, name+"-forge.git")
	s.ok(s.root, "init", "-q", "--bare", forge)
	s.ok(s.root, "init", "-q", work)
	rulesWrite(s.t, filepath.Join(work, "README"), "hello\n")
	s.ok(work, "add", "README")
	s.ok(work, "commit", "-qm", "first")
	s.ok(work, "remote", "add", "origin", forge)
	return work, s.ok(work, "rev-parse", "HEAD")
}

func (s *rulesSandbox) commit(work, file, content string) string {
	s.t.Helper()
	rulesWrite(s.t, filepath.Join(work, file), content)
	s.ok(work, "add", file)
	s.ok(work, "commit", "-qm", "change "+file)
	return s.ok(work, "rev-parse", "HEAD")
}

func rulesJSON(t *testing.T, out rulesOut) any {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(out.stdout), &v); err != nil {
		t.Fatalf("%v: %s", err, out.text())
	}
	return v
}

// rulesAt is the value at path (object keys and list indexes) in v; nil
// when it is not there.
func rulesAt(v any, path ...any) any {
	for _, step := range path {
		switch key := step.(type) {
		case string:
			m, _ := v.(map[string]any)
			v = m[key]
		case int:
			list, _ := v.([]any)
			if key >= len(list) {
				return nil
			}
			v = list[key]
		}
	}
	return v
}

func rulesLen(v any) int {
	list, _ := v.([]any)
	return len(list)
}

// rulesPrivateAddress is built here so this file holds no address itself.
func rulesPrivateAddress() string { return "someone" + "@" + "gmail.com" }

func rulesRule(first, push, extra string) string {
	return fmt.Sprintf("selfhosted = [\"forge.example.com\"]\n\n[[repo]]\nname = \"example-app\"\nfirst_commit = \"%s\"\npush = %s\nnote = \"Customer data stays on our own forge\"\n%s", first, push, extra)
}

func TestRulesCmdASelfhostedRuleRefusesAPublicRemoteAndLetsItsOwnForgeThrough(t *testing.T) {
	s := newRulesSandbox(t)
	work, first := s.repo("app")
	s.rules(rulesRule(first, `"selfhosted"`, ""))
	if out := s.gitdcy(work, "rules", "install"); out.code != 0 {
		t.Fatal(out.text())
	}
	s.ok(work, "checkout", "-qb", "feature")
	if out := s.git(work, "push", "-q", "origin", "feature"); out.code != 0 {
		t.Fatalf("a path on this device is allowed: %s", out.text())
	}
	head := s.ok(work, "rev-parse", "HEAD")
	input := fmt.Sprintf("refs/heads/feature %s refs/heads/feature %s\n", head, rulesZero)
	out := s.gitdcyStdin(work, input, "rules", "check", "--stdin", "github", "https://user:t0ken@github.com/example-org/app.git")
	said := out.text()
	if out.code != 1 {
		t.Fatal(said)
	}
	for _, want := range []string{"REFUSED", "self-hosted hosts (forge.example.com)", "Customer data stays on our own forge", "question for the repository's owner"} {
		if !strings.Contains(said, want) {
			t.Errorf("no %q: %s", want, said)
		}
	}
	if strings.Contains(said, "t0ken") {
		t.Errorf("a token in a URL is never printed: %s", said)
	}
	if strings.Contains(said, "--no-verify") {
		t.Errorf("no way around it is offered: %s", said)
	}
	out = s.gitdcyStdin(work, input, "rules", "check", "--stdin", "forge", "ssh://git@forge.example.com:2222/team/app.git")
	if out.code != 0 {
		t.Errorf("a listed host is allowed: %s", out.text())
	}
}

func TestRulesCmdAProtectedBranchTakesOnlyAPullRequest(t *testing.T) {
	s := newRulesSandbox(t)
	work, first := s.repo("app")
	s.rules(rulesRule(first, `"anywhere"`, "protected = [\"main\"]\n"))
	s.gitdcy(work, "rules", "install")
	out := s.git(work, "push", "-q", "origin", "main")
	said := out.text()
	if out.code == 0 || !strings.Contains(said, `Branch main of "example-app" takes no direct push`) || !strings.Contains(said, "git push origin HEAD:refs/heads/NEW-BRANCH") {
		t.Fatal(said)
	}
	if out := s.git(work, "push", "-q", "origin", "HEAD:refs/heads/topic"); out.code != 0 {
		t.Fatal(out.text())
	}
	// Deleting the protected branch on the remote writes to it too.
	out = s.gitdcyStdin(work, fmt.Sprintf("(delete) %s refs/heads/main %s\n", rulesZero, first), "rules", "check", "--stdin", "origin", "/srv/git/app.git")
	if out.code != 1 {
		t.Fatal(out.text())
	}
}

func TestRulesCmdNowhereRefusesEvenAPathOnThisDevice(t *testing.T) {
	s := newRulesSandbox(t)
	work, first := s.repo("app")
	s.rules(rulesRule(first, `"nowhere"`, ""))
	s.gitdcy(work, "rules", "install")
	out := s.git(work, "push", "-q", "origin", "HEAD:refs/heads/topic")
	if out.code == 0 || !strings.Contains(out.text(), "is not pushed anywhere") {
		t.Fatal(out.text())
	}
}

func TestRulesCmdAListOfRemotesRefusesOneNotOnIt(t *testing.T) {
	s := newRulesSandbox(t)
	work, first := s.repo("app")
	s.rules(rulesRule(first, `["github.com/example-org/"]`, ""))
	s.gitdcy(work, "rules", "install")
	out := s.git(work, "push", "-q", "origin", "HEAD:refs/heads/topic")
	if out.code == 0 || !strings.Contains(out.text(), "may only be pushed to github.com/example-org/") {
		t.Fatal(out.text())
	}
	head := s.ok(work, "rev-parse", "HEAD")
	out = s.gitdcyStdin(work, fmt.Sprintf("refs/heads/topic %s refs/heads/topic %s\n", head, rulesZero), "rules", "check", "--stdin", "gh", "git@github.com:Example-Org/app.git")
	if out.code != 0 {
		t.Fatal(out.text())
	}
}

func TestRulesCmdWithoutARuleAPushGoesAnywhereAndIsStillReadForPersonalData(t *testing.T) {
	s := newRulesSandbox(t)
	work, _ := s.repo("app")
	s.rules("personal = [\"Jane Doe\"]\n")
	out := s.gitdcy(work, "rules", "check", "--format", "json")
	if out.code != 0 {
		t.Fatal(out.text())
	}
	v := rulesJSON(t, out)
	if rulesAt(v, "data", "rule") != nil || rulesAt(v, "data", "refused") != false {
		t.Fatal(out.text())
	}

	s.commit(work, "contact.txt", "mail "+rulesPrivateAddress()+"\n")
	out = s.gitdcy(work, "rules", "check")
	said := out.text()
	if out.code != 1 || !strings.Contains(said, "contact.txt:1: a private mail address (s…@gmail.com)") {
		t.Fatal(said)
	}
	if strings.Contains(said, rulesPrivateAddress()) {
		t.Errorf("the address is not printed whole: %s", said)
	}

	s.ok(work, "reset", "-q", "--hard", "HEAD~1")
	s.commit(work, "notes.txt", "met jane doe today\n")
	out = s.gitdcy(work, "rules", "check", "--format", "json")
	if out.code != 1 {
		t.Fatal(out.text())
	}
	v = rulesJSON(t, out)
	if rulesAt(v, "data", "findings", 0, "kind") != "personal-word" || rulesAt(v, "data", "findings", 0, "place") != "notes.txt:1" {
		t.Fatal(out.text())
	}
	if strings.Contains(strings.ToLower(out.text()), "jane doe") {
		t.Error(out.text())
	}

	s.ok(work, "reset", "-q", "--hard", "HEAD~1")
	s.rules(fmt.Sprintf("allow = [\"%s\"]\n", rulesPrivateAddress()))
	s.commit(work, "contact.txt", "mail "+rulesPrivateAddress()+"\n")
	if out := s.gitdcy(work, "rules", "check"); out.code != 0 {
		t.Errorf("an allowed address passes: %s", out.text())
	}
}

func TestRulesCmdTheCopyHoldsOnAMachineWithoutTheRulesFile(t *testing.T) {
	s := newRulesSandbox(t)
	work, first := s.repo("app")
	rules := s.rules(rulesRule(first, `"selfhosted"`, ""))
	out := s.gitdcy(work, "rules", "install", "--format", "json")
	if out.code != 0 || rulesAt(rulesJSON(t, out), "data", "copy_written") != true {
		t.Fatal(out.text())
	}
	if err := os.Rename(rules, withExtension(rules, "toml.elsewhere")); err != nil {
		t.Fatal(err)
	}
	out = s.gitdcy(work, "rules", "--format", "json")
	v := rulesJSON(t, out)
	if rulesAt(v, "data", "source") != "installed-copy" || rulesAt(v, "data", "rule", "push") != "selfhosted" {
		t.Fatal(out.text())
	}
	if rulesAt(v, "outcome") != "partial" {
		t.Errorf("it says the rules file is missing: %s", out.text())
	}
	head := s.ok(work, "rev-parse", "HEAD")
	out = s.gitdcyStdin(work, fmt.Sprintf("refs/heads/main %s refs/heads/main %s\n", head, rulesZero), "rules", "check", "--stdin", "github", "git@github.com:example-org/app.git")
	if out.code != 1 || !strings.Contains(out.text(), "gitdcy-rules.toml (a copy of the owner's rules file)") {
		t.Fatal(out.text())
	}
}

func TestRulesCmdAnExistingHookIsKeptAsideAndChained(t *testing.T) {
	s := newRulesSandbox(t)
	work, first := s.repo("app")
	s.rules(rulesRule(first, `"anywhere"`, ""))
	hooks := filepath.Join(work, ".git/hooks")
	marker := filepath.Join(s.root, "their-hook-ran")
	theirs := fmt.Sprintf("#!/bin/sh\ncat > %s\nexit \"${THEIR_EXIT:-0}\"\n", marker)
	rulesMkdir(t, hooks)
	rulesWrite(t, filepath.Join(hooks, "pre-push"), theirs)
	if err := os.Chmod(filepath.Join(hooks, "pre-push"), 0o755); err != nil {
		t.Fatal(err)
	}

	out := s.gitdcy(work, "rules", "install", "--format", "json")
	if out.code != 0 {
		t.Fatal(out.text())
	}
	chained, _ := rulesAt(rulesJSON(t, out), "data", "chained").(string)
	if !strings.HasPrefix(chained, "pre-push.bak-") {
		t.Fatal(out.text())
	}
	if got := rulesRead(t, filepath.Join(hooks, chained)); got != theirs {
		t.Errorf("kept aside as %q", got)
	}
	if out := s.git(work, "push", "-q", "origin", "HEAD:refs/heads/topic"); out.code != 0 {
		t.Fatal(out.text())
	}
	if !strings.Contains(rulesRead(t, marker), "refs/heads/topic") {
		t.Error("their hook got the same input")
	}

	out = s.gitdcy(work, "rules", "install", "--format", "json")
	v := rulesJSON(t, out)
	if rulesAt(v, "data", "hook_written") != false || rulesAt(v, "data", "copy_written") != false {
		t.Errorf("a second run changes nothing: %s", out.text())
	}
	if rulesAt(v, "data", "chained") != chained {
		t.Errorf("the chain is kept: %s", out.text())
	}
	entries, _ := os.ReadDir(hooks)
	backups := 0
	for _, e := range entries {
		if strings.Contains(e.Name(), ".bak-") {
			backups++
		}
	}
	if backups != 1 {
		t.Errorf("%d backups", backups)
	}

	s.commit(work, "b.txt", "more\n")
	if out := s.gitEnv(work, []string{"THEIR_EXIT", "1"}, "push", "-q", "origin", "HEAD:refs/heads/topic"); out.code == 0 {
		t.Error("a refusal by their hook stops the push")
	}
}

func TestRulesCmdInstallWritesNothingWhenCoreHooksPathWouldSkipTheHook(t *testing.T) {
	s := newRulesSandbox(t)
	work, first := s.repo("app")
	s.rules(rulesRule(first, `"selfhosted"`, ""))
	rulesMkdir(t, filepath.Join(work, ".husky"))
	rulesWrite(t, filepath.Join(work, ".husky/pre-push"), "#!/bin/sh\nnpm test\n")
	s.ok(work, "config", "core.hooksPath", ".husky")
	out := s.gitdcy(work, "rules", "install")
	if out.code != 1 || !strings.Contains(out.text(), "core.hooksPath") {
		t.Fatal(out.text())
	}
	if rulesExists(filepath.Join(work, ".git/hooks/pre-push")) || rulesExists(filepath.Join(work, ".git/gitdcy-rules.toml")) {
		t.Error("something was written")
	}
	// A hook there that calls the repository's own is enough.
	rulesWrite(t, filepath.Join(work, ".husky/pre-push"), "#!/bin/sh\n\"$(git rev-parse --git-dir)/hooks/pre-push\" \"$@\"\n")
	if out := s.gitdcy(work, "rules", "install"); out.code != 0 {
		t.Fatal(out.text())
	}
}

func TestRulesCmdInstallRefusesWithoutARuleAndTwoRulesRefuseEveryPush(t *testing.T) {
	s := newRulesSandbox(t)
	work, first := s.repo("app")
	s.rules("selfhosted = []\n")
	out := s.gitdcy(work, "rules", "install")
	if out.code != 1 || !strings.Contains(out.text(), fmt.Sprintf("first_commit = \"%s\"", first)) {
		t.Fatal(out.text())
	}
	if rulesExists(filepath.Join(work, ".git/hooks/pre-push")) {
		t.Error("a hook was written")
	}
	forge := s.ok(work, "remote", "get-url", "origin")
	s.rules(fmt.Sprintf("[[repo]]\nname = \"one\"\nfirst_commit = \"%s\"\n\n[[repo]]\nname = \"two\"\nremotes = [\"%s\"]\npush = \"nowhere\"\n", first, forge))
	if out := s.gitdcy(work, "rules", "install"); out.code != 1 {
		t.Fatal(out.text())
	}
	out = s.gitdcy(work, "rules", "check", "--format", "json")
	if out.code != 1 {
		t.Fatal(out.text())
	}
	v := rulesJSON(t, out)
	reason, _ := rulesAt(v, "data", "reasons", 0).(string)
	if rulesAt(v, "data", "refused") != true || !strings.Contains(reason, "Rules one, two") {
		t.Fatal(out.text())
	}
}

func TestRulesCmdARuleIsFoundByItsRemoteWhenTheFirstCommitIsNotKnown(t *testing.T) {
	s := newRulesSandbox(t)
	work, _ := s.repo("app")
	forge := s.ok(work, "remote", "get-url", "origin")
	s.rules(fmt.Sprintf("[[repo]]\nname = \"by-remote\"\nremotes = [\"%s/\"]\npush = \"nowhere\"\n", forge))
	out := s.gitdcy(work, "rules", "--format", "json")
	v := rulesJSON(t, out)
	matched, _ := rulesAt(v, "data", "matched_by", 0).(string)
	if rulesAt(v, "data", "rule", "name") != "by-remote" || !strings.HasPrefix(matched, "remote origin") || rulesAt(v, "data", "remotes", 0, "allowed") != false {
		t.Fatal(out.text())
	}
}

func TestRulesCmdALocalSettingsFileInTheRepositoryCannotMoveTheRulesFile(t *testing.T) {
	s := newRulesSandbox(t)
	work, first := s.repo("app")
	s.rules(rulesRule(first, `"nowhere"`, ""))
	empty := filepath.Join(s.root, "empty.toml")
	rulesWrite(t, empty, "")
	for _, setting := range [][2]string{
		{".gitdcy.local.toml", fmt.Sprintf("rules_file = \"%s\"\n", empty)},
		{".gitdcy.local.yaml", fmt.Sprintf("rules_file: %s\n", empty)},
	} {
		rulesWrite(t, filepath.Join(work, setting[0]), setting[1])
		out := s.gitdcy(work, "rules", "check", "--format", "json")
		v := rulesJSON(t, out)
		if rulesAt(v, "data", "rule") != "example-app" || rulesAt(v, "data", "refused") != true {
			t.Errorf("%s: %s", setting[0], out.text())
		}
		if err := os.Remove(filepath.Join(work, setting[0])); err != nil {
			t.Fatal(err)
		}
	}
}

// The YAML settings of a build before 2026-11-08, met by this one.
func TestRulesCmdAYAMLSettingsFileBecomesTOMLAndKeepsACopy(t *testing.T) {
	s := newRulesSandbox(t)
	work, first := s.repo("app")
	rules := s.rules(rulesRule(first, `"nowhere"`, ""))
	config := filepath.Join(s.root, "home/.config/gitdcy")
	if err := os.Remove(filepath.Join(config, "local.toml")); err != nil {
		t.Fatal(err)
	}
	yaml := fmt.Sprintf("# where the rules are\nrules_file: %s\n", rules)
	rulesWrite(t, filepath.Join(config, "local.yaml"), yaml)

	// Read only: read as YAML, nothing written.
	out := s.mustRun(s.command(s.bin, work, []string{"GITDCY_READ_ONLY_STATUS", "1"}, "rules", "--format", "json"), "")
	if rulesAt(rulesJSON(t, out), "data", "rule", "name") != "example-app" {
		t.Fatal(out.text())
	}
	if files := s.configFiles(); strings.Join(files, ",") != "local.yaml" {
		t.Fatalf("%v", files)
	}

	out = s.gitdcy(work, "rules", "--format", "json")
	if rulesAt(rulesJSON(t, out), "data", "rule", "name") != "example-app" {
		t.Fatal(out.text())
	}
	files := s.configFiles()
	if len(files) != 2 || files[0] != "local.toml" || !strings.HasPrefix(files[1], "local.yaml.bak-") {
		t.Fatalf("%v", files)
	}
	if got := rulesRead(t, filepath.Join(config, files[1])); got != yaml {
		t.Errorf("kept %q", got)
	}
	if got := rulesRead(t, filepath.Join(config, "local.toml")); got != fmt.Sprintf("rules_file = \"%s\"\n", rules) {
		t.Errorf("local.toml %q", got)
	}
	// And it keeps working from the TOML.
	out = s.gitdcy(work, "rules", "check", "--format", "json")
	if rulesAt(rulesJSON(t, out), "data", "refused") != true {
		t.Fatal(out.text())
	}
}

func TestRulesCmdYAMLThatWouldLoseSomethingOrCannotBeReadStaysAsItIs(t *testing.T) {
	s := newRulesSandbox(t)
	work, first := s.repo("app")
	rules := s.rules(rulesRule(first, `"nowhere"`, ""))
	config := filepath.Join(s.root, "home/.config/gitdcy")
	if err := os.Remove(filepath.Join(config, "local.toml")); err != nil {
		t.Fatal(err)
	}

	// A key that is no setting: still read, not converted, and doctor says
	// why.
	yaml := fmt.Sprintf("rules_file: %s\ncolour: blue\n", rules)
	rulesWrite(t, filepath.Join(config, "local.yaml"), yaml)
	out := s.gitdcy(work, "rules", "--format", "json")
	if rulesAt(rulesJSON(t, out), "data", "rule", "name") != "example-app" {
		t.Fatal(out.text())
	}
	if files := s.configFiles(); strings.Join(files, ",") != "local.yaml" {
		t.Fatalf("%v", files)
	}
	out = s.gitdcy(work, "doctor")
	if !strings.Contains(out.text(), "local.yaml is read as YAML, not converted to TOML: colour is not a GitDCY setting") {
		t.Error(out.text())
	}

	// YAML this build does not read: refused (the push check fails closed),
	// the file untouched.
	yaml = fmt.Sprintf("base: &r %s\nrules_file: *r\n", rules)
	rulesWrite(t, filepath.Join(config, "local.yaml"), yaml)
	out = s.gitdcy(work, "rules", "check", "--format", "json")
	if out.code != 1 || !strings.Contains(out.text(), "an anchor") {
		t.Fatal(out.text())
	}
	if files := s.configFiles(); strings.Join(files, ",") != "local.yaml" {
		t.Fatalf("%v", files)
	}
	if got := rulesRead(t, filepath.Join(config, "local.yaml")); got != yaml {
		t.Errorf("changed to %q", got)
	}
}

func TestRulesCmdACheckoutsYAMLIsConvertedOnlyWhereGitIgnoresTheResult(t *testing.T) {
	s := newRulesSandbox(t)
	work, first := s.repo("app")
	s.rules(rulesRule(first, `"nowhere"`, ""))
	rulesWrite(t, filepath.Join(work, ".gitdcy.local.yaml"), "workspace_root: ~/Code\n")
	s.ok(work, "add", ".gitdcy.local.yaml")
	s.ok(work, "commit", "-q", "-m", "local settings, tracked")
	// Its settings are read where GitDCY looks at repositories (status).
	s.gitdcy(work, "status", "--format", "json")
	// Tracked, and nothing ignores the new names: left as it is.
	if !rulesExists(filepath.Join(work, ".gitdcy.local.yaml")) || rulesExists(filepath.Join(work, ".gitdcy.local.toml")) {
		t.Fatal("converted a tracked file")
	}
	if got := s.ok(work, "status", "--porcelain"); got != "" {
		t.Fatal(got)
	}
	// Tracked, even with the new names ignored: still left.
	rulesWrite(t, filepath.Join(work, ".git/info/exclude"), ".gitdcy.local.toml\n.gitdcy.local.yaml.bak-*\n")
	s.gitdcy(work, "status", "--format", "json")
	if !rulesExists(filepath.Join(work, ".gitdcy.local.yaml")) {
		t.Fatal("converted a tracked file")
	}
	if got := s.ok(work, "status", "--porcelain"); got != "" {
		t.Fatal(got)
	}

	s.ok(work, "rm", "-q", "--cached", ".gitdcy.local.yaml")
	s.ok(work, "commit", "-q", "-m", "untracked again")
	rulesWrite(t, filepath.Join(work, ".git/info/exclude"), ".gitdcy.local.yaml\n.gitdcy.local.toml\n.gitdcy.local.yaml.bak-*\n")
	s.gitdcy(work, "status", "--format", "json")
	if rulesExists(filepath.Join(work, ".gitdcy.local.yaml")) {
		t.Fatal("not converted")
	}
	if got := rulesRead(t, filepath.Join(work, ".gitdcy.local.toml")); got != "workspace_root = \"~/Code\"\n" {
		t.Errorf("converted to %q", got)
	}
	if got := s.ok(work, "status", "--porcelain"); got != "" {
		t.Fatal(got)
	}
}

func TestRulesCmdErrorsComeAsTheJSONEnvelope(t *testing.T) {
	s := newRulesSandbox(t)
	notARepo := filepath.Join(s.root, "plain")
	rulesMkdir(t, notARepo)
	out := s.gitdcy(notARepo, "rules", "--format", "json")
	if out.code != 1 {
		t.Fatal(out.text())
	}
	v := rulesJSON(t, out)
	message, _ := rulesAt(v, "error", "message").(string)
	if rulesAt(v, "schema_version") != "gitdcy.response.v1" || rulesAt(v, "operation") != "rules" || rulesAt(v, "outcome") != "error" || !strings.Contains(message, "not inside a git repository") {
		t.Fatal(out.text())
	}

	work, _ := s.repo("app")
	s.rules("[[repo]]\nname = \"x\"\npush = \"github\"\nremotes = [\"x/y\"]\n")
	out = s.gitdcy(work, "rules", "check")
	if out.code != 1 {
		t.Fatalf("a broken rules file refuses the push: %s", out.text())
	}
	if !strings.Contains(out.text(), "is not valid") {
		t.Fatal(out.text())
	}
}

func TestRulesCmdTheHookRefusesWhenGitdcyIsGone(t *testing.T) {
	s := newRulesSandbox(t)
	work, first := s.repo("app")
	s.rules(rulesRule(first, `"anywhere"`, ""))
	bin := filepath.Join(s.root, "bin")
	rulesMkdir(t, bin)
	data, err := os.ReadFile(s.bin)
	if err != nil {
		t.Fatal(err)
	}
	copied := filepath.Join(bin, "gitdcy")
	if err := os.WriteFile(copied, data, 0o755); err != nil {
		t.Fatal(err)
	}
	// A test that forks while the copy is still open for writing keeps it
	// busy for a moment ("Text file busy"): start it again.
	var out rulesOut
	for try := 0; ; try++ {
		out, err = s.run(s.command(copied, work, nil, "rules", "install"), "")
		if err == nil {
			break
		}
		if !errors.Is(err, syscall.ETXTBSY) || try == 50 {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if out.code != 0 {
		t.Fatal(out.text())
	}
	if err := os.Rename(copied, copied+".moved"); err != nil {
		t.Fatal(err)
	}
	out = s.gitEnv(work, []string{"PATH", "/usr/bin:/bin"}, "push", "-q", "origin", "HEAD:refs/heads/topic")
	if out.code == 0 || !strings.Contains(out.text(), "gitdcy is not installed here") {
		t.Fatal(out.text())
	}
}

// rulesFakeGh puts a gh in front of the PATH that runs answer (a shell
// line).
func rulesFakeGh(s *rulesSandbox, answer string) {
	bin := filepath.Join(s.root, "fakebin")
	rulesMkdir(s.t, bin)
	rulesWrite(s.t, filepath.Join(bin, "gh"), "#!/bin/sh\n"+answer+"\n")
	if err := os.Chmod(filepath.Join(bin, "gh"), 0o755); err != nil {
		s.t.Fatal(err)
	}
	s.path = bin + ":" + s.path
}

// rulesPushedToGitHub adds the remote github (github.com/example-org/app)
// and pushes main to it; the push lands in the checkout's own forge
// (pushInsteadOf), so nothing leaves the sandbox, and git logs it as a push
// to github: the repository is the owner's own, its pull requests asked.
func rulesPushedToGitHub(s *rulesSandbox, work, name string) {
	s.t.Helper()
	url := "https://github.com/example-org/app.git"
	s.ok(work, "remote", "add", "github", url)
	s.ok(work, "config", "url."+filepath.Join(s.root, name+"-forge.git")+".pushInsteadOf", url)
	s.ok(work, "push", "-q", "github", "main")
}

// rulesOldCommit makes a commit dated days ago, on the branch checked out.
func rulesOldCommit(s *rulesSandbox, work, file string, days int64) {
	when := fmt.Sprintf("@%d +0000", time.Now().Unix()-days*86400)
	rulesWrite(s.t, filepath.Join(work, file), "old work\n")
	s.ok(work, "add", file)
	out := s.gitEnv(work, []string{"GIT_AUTHOR_DATE", when, "GIT_COMMITTER_DATE", when}, "commit", "-qm", "old work")
	if out.code != 0 {
		s.t.Fatal(out.text())
	}
}

const rulesOnePR = `echo '[{"number":7,"title":"Fix the thing","url":"https://github.com/example-org/app/pull/7","createdAt":"2026-01-01T00:00:00Z","author":{"login":"someone"},"repository":{"nameWithOwner":"example-org/app"},"isDraft":false}]'`

func TestRulesCmdAScanNamesEachRuleItsForbiddenRemotesAndPushedPersonalData(t *testing.T) {
	s := newRulesSandbox(t)
	work, first := s.repo("app")
	other, _ := s.repo("other")
	// Made in the same second, both first commits would be one and the same.
	s.ok(other, "commit", "-q", "--amend", "-m", "another first")
	s.rules(rulesRule(first, `"selfhosted"`, ""))
	s.ok(work, "remote", "add", "github", "https://github.com/example-org/app.git")
	// What already reached a remote: a commit with a private address.
	s.commit(other, "NOTES", "mail "+rulesPrivateAddress()+"\n")
	s.ok(other, "push", "-q", "origin", "main")

	out := s.gitdcy(s.root, "rules", "scan", "--format", "json", work, other, "/nonexistent/x")
	v := rulesJSON(t, out)
	if out.code != 0 || rulesAt(v, "operation") != "rules.scan" || rulesLen(rulesAt(v, "data", "checkouts")) != 3 {
		t.Fatal(out.text())
	}
	app := rulesAt(v, "data", "checkouts", 0)
	if rulesAt(app, "rule") != "example-app" || rulesLen(rulesAt(app, "forbidden")) != 1 ||
		rulesAt(app, "forbidden", 0, "name") != "github" || rulesAt(app, "forbidden", 0, "url") != "github.com/example-org/app" {
		t.Errorf("%v", app)
	}
	if rulesAt(app, "hygiene") != nil {
		t.Errorf("no [hygiene], no reminders: %v", app)
	}
	otherScan := rulesAt(v, "data", "checkouts", 1)
	if rulesAt(otherScan, "rule") != nil || rulesLen(rulesAt(otherScan, "forbidden")) != 0 || rulesLen(rulesAt(otherScan, "pushed_findings")) != 1 {
		t.Errorf("%v", otherScan)
	}
	if strings.Contains(out.stdout, rulesPrivateAddress()) {
		t.Error("not masked")
	}
	if rulesAt(v, "data", "checkouts", 2, "state") != "missing" || rulesAt(v, "outcome") != "partial" {
		t.Errorf("a missing checkout is a warning: %s", out.text())
	}

	// The same in words: the forbidden remote and the pushed finding.
	said := s.gitdcy(s.root, "rules", "scan", work, other).text()
	if !strings.Contains(said, "remote github -> github.com/example-org/app") || !strings.Contains(said, "pushed commit") {
		t.Error(said)
	}
}

func TestRulesCmdRemindersNameTheDirtyDishesAndNeverRefuseAPush(t *testing.T) {
	s := newRulesSandbox(t)
	work, first := s.repo("app")
	s.ok(work, "push", "-q", "origin", "main")
	s.ok(work, "branch", "-q", "--set-upstream-to=origin/main")
	rulesPushedToGitHub(s, work, "app")
	s.rules(rulesRule(first, `"anywhere"`, "") + "\n[hygiene]\nbranch_days = 3\n")
	rulesFakeGh(s, rulesOnePR)
	s.ok(work, "checkout", "-qb", "old-idea")
	rulesOldCommit(s, work, "IDEA", 10)
	s.ok(work, "checkout", "-q", "main")
	rulesWrite(t, filepath.Join(work, "README"), "changed\n")

	out := s.gitdcy(work, "rules", "scan", "--format", "json", ".")
	dishes := rulesAt(rulesJSON(t, out), "data", "checkouts", 0, "hygiene")
	var kinds []string
	for i := 0; i < rulesLen(rulesAt(dishes, "reminders")); i++ {
		kind, _ := rulesAt(dishes, "reminders", i, "kind").(string)
		kinds = append(kinds, kind)
	}
	if strings.Join(kinds, ",") != "dirty,unpushed,branch,pull-request" {
		t.Fatalf("%v: %s", kinds, out.text())
	}
	days, _ := rulesAt(dishes, "branches", 0, "days").(float64)
	if rulesAt(dishes, "branches", 0, "branch") != "old-idea" || days < 10 ||
		rulesAt(dishes, "unpushed_before_today") != float64(1) || rulesAt(dishes, "pull_requests", "open", 0, "number") != float64(7) {
		t.Errorf("%s", out.text())
	}

	// Before a push: the reminders, and the push goes.
	s.gitdcy(work, "rules", "install")
	s.ok(work, "checkout", "-q", "--", "README")
	s.commit(work, "NEW", "new\n")
	out = s.git(work, "push", "-q", "origin", "main")
	said := out.text()
	if out.code != 0 {
		t.Fatalf("a reminder never refuses: %s", said)
	}
	for _, want := range []string{"left lying around", "branch old-idea not merged into origin/main", "pull request #7 open", "1 commit(s) on other branches are on no remote"} {
		if !strings.Contains(said, want) {
			t.Errorf("no %q: %s", want, said)
		}
	}
}

func TestRulesCmdWithoutGhPullRequestsAreUnknownAndASkippedRepositoryGetsNoReminders(t *testing.T) {
	s := newRulesSandbox(t)
	work, first := s.repo("app")
	rulesPushedToGitHub(s, work, "app")
	rulesFakeGh(s, "echo 'To get started with GitHub CLI, please run:  gh auth login' >&2; exit 4")
	s.rules(rulesRule(first, `"anywhere"`, "") + "\n[hygiene]\n")
	out := s.gitdcy(work, "rules", "scan", "--format", "json", ".")
	v := rulesJSON(t, out)
	dishes := rulesAt(v, "data", "checkouts", 0, "hygiene")
	if rulesAt(v, "data", "pull_requests") != "unknown" || rulesAt(dishes, "pull_requests", "state") != "unknown" {
		t.Fatal(out.text())
	}
	found := false
	for i := 0; i < rulesLen(rulesAt(dishes, "reminders")); i++ {
		text, _ := rulesAt(dishes, "reminders", i, "text").(string)
		if rulesAt(dishes, "reminders", i, "kind") == "pull-requests-unknown" && strings.Contains(text, "gh auth login") {
			found = true
		}
	}
	if !found {
		t.Errorf("%s", out.text())
	}
	// In words it is said once for the scan, not per checkout.
	if said := s.gitdcy(work, "rules", "scan", ".").text(); strings.Count(said, "open pull requests") != 1 {
		t.Error(said)
	}

	s.rules(rulesRule(first, `"anywhere"`, "") + "\n[hygiene]\nskip = [\"github.com/Example-Org/\"]\n")
	out = s.gitdcy(work, "rules", "scan", "--format", "json", ".")
	checkout := rulesAt(rulesJSON(t, out), "data", "checkouts", 0)
	off, _ := rulesAt(checkout, "hygiene_off").(string)
	if rulesAt(checkout, "hygiene") != nil || !strings.Contains(off, "keeps its own rules") {
		t.Errorf("%v", checkout)
	}
	out = s.gitdcy(work, "rules", "check", "--format", "json")
	if reminders, ok := rulesAt(rulesJSON(t, out), "data", "reminders").([]any); !ok || len(reminders) != 0 {
		t.Error(out.text())
	}
}

// rulesPushedCache is the sandbox's cache of pushed commits already read,
// and a way to write it back.
func (s *rulesSandbox) pushedCache() (*pushedCache, func()) {
	s.t.Helper()
	path := filepath.Join(s.root, "home/.cache/gitdcy", pushedFile)
	var cache pushedCache
	if err := json.Unmarshal([]byte(rulesRead(s.t, path)), &cache); err != nil {
		s.t.Fatal(err)
	}
	return &cache, func() {
		data, err := json.Marshal(&cache)
		if err != nil {
			s.t.Fatal(err)
		}
		rulesWrite(s.t, path, string(data))
	}
}

// rulesPushedPlaces is the places of a scan's pushed findings, in order.
func rulesPushedPlaces(t *testing.T, out rulesOut) []string {
	t.Helper()
	checkout := rulesAt(rulesJSON(t, out), "data", "checkouts", 0)
	var places []string
	for i := 0; i < rulesLen(rulesAt(checkout, "pushed_findings")); i++ {
		place, _ := rulesAt(checkout, "pushed_findings", i, "place").(string)
		places = append(places, place)
	}
	return places
}

func TestRulesCmdAScanReadsAPushedCommitOnceUntilTheRulesOrTheHistoryChange(t *testing.T) {
	s := newRulesSandbox(t)
	work, first := s.repo("app")
	rules := rulesRule(first, `"anywhere"`, "")
	s.rules(rules)
	old := s.commit(work, "OLD", "mail "+rulesPrivateAddress()+"\n")
	s.ok(work, "push", "-q", "origin", "main")
	scan := func() rulesOut {
		out := s.gitdcy(work, "rules", "scan", "--format", "json", ".")
		if out.code != 0 {
			t.Fatal(out.text())
		}
		return out
	}
	if got := rulesPushedPlaces(t, scan()); strings.Join(got, ",") != "OLD:1" {
		t.Fatalf("the first scan reads every pushed commit: %v", got)
	}

	// What the cache says of the old commit is what a scan shows from now
	// on: a finding planted there shows it was not read again.
	cache, save := s.pushedCache()
	root := s.ok(work, "rev-parse", "--show-toplevel")
	kept := cache.Checkouts[root]
	if kept == nil || len(kept.Commits) != 2 {
		t.Fatalf("both pushed commits are kept: %+v", cache)
	}
	kept.Commits[old] = []Finding{{Place: "planted", Kind: findingPersonalWord, Shown: "p…"}}
	save()

	// A new pushed commit is read; the old one is not.
	s.commit(work, "NEW", "mail "+personalAt("other", "hotmail.com")+"\n")
	s.ok(work, "push", "-q", "origin", "main")
	out := scan()
	if got := rulesPushedPlaces(t, out); strings.Join(got, ",") != "NEW:1,planted" {
		t.Fatalf("only the new commit is read: %v", got)
	}
	if rulesAt(rulesJSON(t, out), "data", "checkouts", 0, "pushed_commits") != float64(3) {
		t.Errorf("%s", out.text())
	}

	// A change to the rules file reads every commit again.
	s.rules(rules + "# changed\n")
	if got := rulesPushedPlaces(t, scan()); strings.Join(got, ",") != "NEW:1,OLD:1" {
		t.Fatalf("a rules change reads everything again: %v", got)
	}

	// A rewritten history is read again: the new commit's replacement holds
	// another address, and the commit it replaced is no longer kept.
	replaced := s.ok(work, "rev-parse", "HEAD")
	rulesWrite(t, filepath.Join(work, "NEW"), "mail "+personalAt("third", "outlook.com")+"\n")
	s.ok(work, "commit", "-q", "-a", "--amend", "-m", "change NEW again")
	s.ok(work, "push", "-q", "-f", "origin", "main")
	out = scan()
	checkout := rulesAt(rulesJSON(t, out), "data", "checkouts", 0)
	if shown, _ := rulesAt(checkout, "pushed_findings", 0, "shown").(string); shown != "t…@outlook.com" ||
		strings.Join(rulesPushedPlaces(t, out), ",") != "NEW:1,OLD:1" {
		t.Fatalf("the rewritten commit is read: %s", out.text())
	}
	cache, _ = s.pushedCache()
	if _, ok := cache.Checkouts[root].Commits[replaced]; ok || len(cache.Checkouts[root].Commits) != 3 {
		t.Errorf("only the commits in the window are kept: %+v", cache.Checkouts[root])
	}
}

// A clone of another person's project: what its remote holds came by fetch,
// so its authors' addresses are not personal data that reached a remote from
// here; once this checkout pushes, its remote's commits are read again.
func TestRulesCmdAScanLeavesAProjectNobodyPushesFromHereAlone(t *testing.T) {
	s := newRulesSandbox(t)
	theirs, _ := s.repo("theirs")
	s.commit(theirs, "NOTES", "mail "+rulesPrivateAddress()+"\n")
	s.ok(theirs, "push", "-q", "origin", "main")
	mine := filepath.Join(s.root, "mine")
	s.ok(s.root, "clone", "-q", filepath.Join(s.root, "theirs-forge.git"), mine)
	s.commit(theirs, "MORE", "mail "+rulesPrivateAddress()+" again\n")
	s.ok(theirs, "push", "-q", "origin", "main")
	s.ok(mine, "fetch", "-q", "origin")

	v := rulesJSON(t, s.gitdcy(s.root, "rules", "scan", "--format", "json", mine))
	scan := rulesAt(v, "data", "checkouts", 0)
	if rulesLen(rulesAt(scan, "pushed_findings")) != 0 || rulesAt(scan, "pushed_off") == nil {
		t.Fatalf("someone else's fetched commits were read: %v", scan)
	}

	s.ok(mine, "pull", "-q", "--ff-only", "origin", "main")
	s.commit(mine, "MINE", "a change of mine\n")
	s.ok(mine, "push", "-q", "origin", "HEAD:main")
	v = rulesJSON(t, s.gitdcy(s.root, "rules", "scan", "--format", "json", mine))
	scan = rulesAt(v, "data", "checkouts", 0)
	if rulesAt(scan, "pushed_off") != nil || rulesLen(rulesAt(scan, "pushed_findings")) == 0 {
		t.Fatalf("a checkout that pushes has its remote read: %v", scan)
	}
}

func TestRulesCmdAnOutsideWordLeavesOnlyForASelfhostedHost(t *testing.T) {
	s := newRulesSandbox(t)
	work, _ := s.repo("app")
	s.rules("selfhosted = [\"forge.example.com\"]\noutside = [\"laptop-jane\"]\n")
	s.commit(work, "words.txt", "laptop-janet is another machine\n")
	if out := s.gitdcyStdin(work, fmt.Sprintf("refs/heads/main %s refs/heads/main %s\n", s.ok(work, "rev-parse", "HEAD"), rulesZero), "rules", "check", "--stdin", "github", "https://github.com/example-org/app.git"); out.code != 0 {
		t.Fatalf("an outside word is matched as a whole word only: %s", out.text())
	}
	s.commit(work, "notes.txt", "backed up from Laptop-Jane tonight\n")
	head := s.ok(work, "rev-parse", "HEAD")
	input := fmt.Sprintf("refs/heads/main %s refs/heads/main %s\n", head, rulesZero)

	out := s.gitdcyStdin(work, input, "rules", "check", "--stdin", "--format", "json", "github", "https://github.com/example-org/app.git")
	if out.code != 1 {
		t.Fatalf("an outside word does not leave for a public forge: %s", out.text())
	}
	v := rulesJSON(t, out)
	if rulesAt(v, "data", "findings", 0, "kind") != "personal-word" || rulesAt(v, "data", "findings", 0, "place") != "notes.txt:1" {
		t.Fatal(out.text())
	}
	if strings.Contains(strings.ToLower(out.text()), "laptop-jane") {
		t.Errorf("the word is not printed whole: %s", out.text())
	}

	out = s.gitdcyStdin(work, input, "rules", "check", "--stdin", "forge", "ssh://git@forge.example.com:2222/team/app.git")
	if out.code != 0 {
		t.Errorf("a self-hosted host may get it: %s", out.text())
	}

	s.rules("selfhosted = [\"forge.example.com\"]\noutside = [\" \"]\n")
	if out := s.gitdcyStdin(work, input, "rules", "check", "--stdin", "github", "https://github.com/example-org/app.git"); out.code == 0 || !strings.Contains(out.text(), "outside: an empty word") {
		t.Errorf("an empty outside word is refused: %s", out.text())
	}
}

func TestRulesCmdAScanFindsAnOutsideWordOnlyOnAPublicRemote(t *testing.T) {
	s := newRulesSandbox(t)
	work, _ := s.repo("app")
	s.rules("selfhosted = [\"forge.example.com\"]\noutside = [\"laptop-jane\"]\n")
	s.commit(work, "notes.txt", "backed up from laptop-jane tonight\n")
	// Pushed to the forge on this device: the word may be there.
	s.ok(work, "push", "-q", "origin", "main")
	out := s.gitdcy(s.root, "rules", "scan", "--format", "json", work)
	if out.code != 0 || rulesLen(rulesAt(rulesJSON(t, out), "data", "checkouts", 0, "pushed_findings")) != 0 {
		t.Fatalf("a self-hosted remote may hold an outside word: %s", out.text())
	}

	// The same commit on a public forge's remote (recorded as a push; the
	// forge itself is never contacted).
	s.ok(work, "remote", "add", "github", "https://github.com/example-org/app.git")
	s.ok(work, "update-ref", "-m", "update by push", "refs/remotes/github/main", "HEAD")
	out = s.gitdcy(s.root, "rules", "scan", "--format", "json", work)
	v := rulesJSON(t, out)
	findings := rulesAt(v, "data", "checkouts", 0, "pushed_findings")
	if rulesLen(findings) != 1 || rulesAt(findings, 0, "kind") != "personal-word" {
		t.Fatalf("%s", out.text())
	}
	if strings.Contains(strings.ToLower(out.stdout), "laptop-jane") {
		t.Error("not masked")
	}
}

func TestRulesCmdARepositoryThatServesAPublicSiteIsReadAsPublicEverywhere(t *testing.T) {
	s := newRulesSandbox(t)
	work, first := s.repo("example-site")
	rule := func(extra string) {
		s.rules(fmt.Sprintf("selfhosted = [\"forge.example.com\"]\noutside = [\"laptop-jane\"]\n\n[[repo]]\nname = \"example-site\"\nfirst_commit = %q\n%s", first, extra))
	}
	s.commit(work, "notes.txt", "backed up from laptop-jane tonight\n")
	head := s.ok(work, "rev-parse", "HEAD")
	input := fmt.Sprintf("refs/heads/main %s refs/heads/main %s\n", head, rulesZero)
	forge := "ssh://git@forge.example.com:2222/team/example-site.git"
	public := "https://github.com/example-org/example-site.git"

	// Without the setting, as before: the self-hosted forge may get the
	// word, a public forge may not.
	rule("")
	if out := s.gitdcyStdin(work, input, "rules", "check", "--stdin", "forge", forge); out.code != 0 {
		t.Fatalf("a private repository's push to its own forge carries an outside word: %s", out.text())
	}
	if out := s.gitdcyStdin(work, input, "rules", "check", "--stdin", "github", public); out.code != 1 {
		t.Fatalf("a public forge is refused the word: %s", out.text())
	}
	if out := s.gitdcy(work, "rules"); strings.Contains(out.stdout, "serves a public site") {
		t.Errorf("only a rule with the setting says so: %s", out.stdout)
	}
	s.ok(work, "push", "-q", "origin", "main")
	if v := rulesJSON(t, s.gitdcy(s.root, "rules", "scan", "--format", "json", work)); rulesLen(rulesAt(v, "data", "checkouts", 0, "pushed_findings")) != 0 {
		t.Fatalf("a self-hosted remote may hold an outside word: %v", v)
	}

	// With it, every push is read as a public one, the forge's too.
	rule("serves_public = true\n")
	out := s.gitdcyStdin(work, input, "rules", "check", "--stdin", "--format", "json", "forge", forge)
	if out.code != 1 {
		t.Fatalf("a repository that serves a public site sends no outside word anywhere: %s", out.text())
	}
	v := rulesJSON(t, out)
	if rulesAt(v, "data", "findings", 0, "kind") != "personal-word" || rulesAt(v, "data", "findings", 0, "place") != "notes.txt:1" {
		t.Fatal(out.text())
	}
	if strings.Contains(strings.ToLower(out.text()), "laptop-jane") {
		t.Errorf("the word is not printed whole: %s", out.text())
	}
	if out := s.gitdcyStdin(work, input, "rules", "check", "--stdin", "github", public); out.code != 1 {
		t.Errorf("a public forge is still refused the word: %s", out.text())
	}
	if out := s.gitdcy(work, "rules"); !strings.Contains(out.stdout, "serves a public site") {
		t.Errorf("the rule says it serves a public site: %s", out.stdout)
	}
	// And what already reached the self-hosted remote is read as public.
	v = rulesJSON(t, s.gitdcy(s.root, "rules", "scan", "--format", "json", work))
	findings := rulesAt(v, "data", "checkouts", 0, "pushed_findings")
	if rulesLen(findings) != 1 || rulesAt(findings, 0, "kind") != "personal-word" {
		t.Fatalf("the scan reads its self-hosted remote as public: %v", v)
	}

	// The setting is a boolean, and an unknown key is still refused.
	rule("serves_public = \"yes\"\n")
	if out := s.gitdcyStdin(work, input, "rules", "check", "--stdin", "forge", forge); out.code == 0 {
		t.Errorf("serves_public takes true or false: %s", out.text())
	}
}

func TestRulesCmdTheRepositorysOwnNameMayLeaveForItsOwnRemoteOnly(t *testing.T) {
	s := newRulesSandbox(t)
	work, _ := s.repo("widget")
	s.rules("selfhosted = [\"forge.example.com\"]\npersonal = [\"Jane Doe\"]\noutside = [\"Widget\", \"laptop-jane\"]\n")
	s.commit(work, "README.md", "# WIDGET\n\nwidget does one thing.\n")
	head := s.ok(work, "rev-parse", "HEAD")
	input := fmt.Sprintf("refs/heads/main %s refs/heads/main %s\n", head, rulesZero)
	for _, url := range []string{
		"https://github.com/example-org/widget.git",
		"https://github.com/example-org/Widget",
		"git@github.com:example-org/widget.git",
		"ssh://git@github.com/example-org/widget",
	} {
		if out := s.gitdcyStdin(work, input, "rules", "check", "--stdin", "github", url); out.code != 0 {
			t.Errorf("its own name may go to its own remote %s: %s", url, out.text())
		}
	}
	if out := s.gitdcyStdin(work, input, "rules", "check", "--stdin", "github", "https://github.com/example-org/other.git"); out.code != 1 {
		t.Errorf("the same word does not go to another repository: %s", out.text())
	}

	s.commit(work, "notes.txt", "widget, from laptop-jane, by Jane Doe\n")
	input = fmt.Sprintf("refs/heads/main %s refs/heads/main %s\n", s.ok(work, "rev-parse", "HEAD"), rulesZero)
	out := s.gitdcyStdin(work, input, "rules", "check", "--stdin", "--format", "json", "github", "https://github.com/example-org/widget.git")
	if out.code != 1 {
		t.Fatalf("the other words are still refused: %s", out.text())
	}
	findings := rulesAt(rulesJSON(t, out), "data", "findings")
	if rulesLen(findings) != 2 {
		t.Fatalf("one personal word and one other outside word: %s", out.text())
	}
	for i := 0; i < 2; i++ {
		if shown, _ := rulesAt(findings, i, "shown").(string); strings.HasPrefix(strings.ToLower(shown), "w") {
			t.Errorf("its own name is not reported: %s", out.text())
		}
	}
}

func TestRulesCmdAScanLeavesOutTheRepositorysOwnNameOnItsOwnRemoteOnly(t *testing.T) {
	s := newRulesSandbox(t)
	work, _ := s.repo("widget")
	s.rules("selfhosted = [\"forge.example.com\"]\noutside = [\"widget\"]\n")
	s.commit(work, "README.md", "# Widget\n")
	s.ok(work, "push", "-q", "origin", "main")
	s.ok(work, "remote", "add", "github", "git@github.com:example-org/Widget.git")
	s.ok(work, "update-ref", "-m", "update by push", "refs/remotes/github/main", "HEAD")
	out := s.gitdcy(s.root, "rules", "scan", "--format", "json", work)
	if out.code != 0 || rulesLen(rulesAt(rulesJSON(t, out), "data", "checkouts", 0, "pushed_findings")) != 0 {
		t.Fatalf("its own name on its own remote is no finding: %s", out.text())
	}

	s.ok(work, "remote", "add", "mirror", "https://github.com/example-org/other.git")
	s.ok(work, "update-ref", "-m", "update by push", "refs/remotes/mirror/main", "HEAD")
	out = s.gitdcy(s.root, "rules", "scan", "--format", "json", work)
	findings := rulesAt(rulesJSON(t, out), "data", "checkouts", 0, "pushed_findings")
	if rulesLen(findings) != 1 || rulesAt(findings, 0, "kind") != "personal-word" {
		t.Fatalf("the same word on another repository's remote is found once: %s", out.text())
	}
}

func TestRulesCmdARulesOwnAllowHoldsForItsRepositoryAlone(t *testing.T) {
	s := newRulesSandbox(t)
	work, first := s.repo("app")
	s.commit(work, "audit.txt", "account "+rulesPrivateAddress()+"\n")
	s.rules(rulesRule(first, `"anywhere"`, ""))
	if out := s.gitdcy(work, "rules", "check"); out.code != 1 {
		t.Fatalf("an address not allowed is refused: %s", out.text())
	}
	s.rules(rulesRule(first, `"anywhere"`, fmt.Sprintf("allow = [\"%s\"]\n", rulesPrivateAddress())))
	if out := s.gitdcy(work, "rules", "check"); out.code != 0 {
		t.Fatalf("the rule's own allow holds for its repository: %s", out.text())
	}
	// The scan of what was pushed reads the rule's allow as the check does.
	s.ok(work, "push", "-q", "origin", "main")
	if out := s.gitdcy(work, "rules", "scan", "--format", "json", "."); rulesLen(rulesAt(rulesJSON(t, out), "data", "checkouts", 0, "pushed_findings")) != 0 {
		t.Fatalf("the scan names an address the rule allows: %s", out.text())
	}
	// Another repository, with a root commit of its own.
	other := filepath.Join(s.root, "other")
	s.ok(s.root, "init", "-q", other)
	s.commit(other, "audit.txt", "account "+rulesPrivateAddress()+"\n")
	if out := s.gitdcy(other, "rules", "check"); out.code != 1 {
		t.Fatalf("another repository does not get the rule's allow: %s", out.text())
	}
	// A rule's allow takes what the file's allow takes, a home path too; an
	// empty value is refused.
	if file, err := rulesParse("[[repo]]\nname = \"a\"\nremotes = [\"x\"]\nallow = [\"/home/user\"]\n"); err != nil || file.validate() != nil {
		t.Errorf("a rule's allow refuses a home path: %v", err)
	}
	if file, err := rulesParse("[[repo]]\nname = \"a\"\nremotes = [\"x\"]\nallow = [\" \"]\n"); err == nil {
		if err := file.validate(); err == nil || !strings.Contains(err.Error(), "empty value in allow") {
			t.Errorf("an empty allow value is not refused: %v", err)
		}
	}
}

func TestRulesCmdTheRulesFileMayHoldTheAddressesItsRulesAllow(t *testing.T) {
	s := newRulesSandbox(t)
	fleet := filepath.Join(s.root, "fleet")
	rulesMkdir(t, fleet)
	s.ok(s.root, "init", "-q", fleet)
	s.rules("[[repo]]\nname = \"audits\"\nremotes = [\"forge.example.com/audits\"]\nallow = [\"" + rulesPrivateAddress() + "\"]\n")
	s.ok(fleet, "add", "repos.toml")
	s.ok(fleet, "commit", "-qm", "rules")
	if out := s.gitdcy(fleet, "rules", "check"); out.code != 0 {
		t.Fatalf("the rules file's own line with a rule's allowed address passes: %s", out.text())
	}
	s.commit(fleet, "notes.txt", "mail "+rulesPrivateAddress()+"\n")
	if out := s.gitdcy(fleet, "rules", "check"); out.code != 1 {
		t.Fatalf("elsewhere in the rules repository the address is still refused: %s", out.text())
	}
}

func TestRulesCmdAScanOnAForkCheckoutReadsOnlyTheOwnersCommits(t *testing.T) {
	s := newRulesSandbox(t)
	s.rules("selfhosted = [\"forge.example.com\"]\noutside = [\"laptop-jane\"]\nmessage_words = [\"co-authored-by: example bot\"]\n")

	// Set up an upstream bare repo with a third-party contributor's commits
	// holding a consumer address, a message word, an outside word and a home path.
	upstreamBare := filepath.Join(s.root, "upstream.git")
	forkBare := filepath.Join(s.root, "fork.git")
	s.ok(s.root, "init", "-q", "--bare", upstreamBare)
	s.ok(s.root, "init", "-q", "--bare", forkBare)

	upstreamWork := filepath.Join(s.root, "upstream-work")
	s.ok(s.root, "init", "-q", upstreamWork)
	bob := []string{
		"GIT_AUTHOR_NAME", "Bob Roe", "GIT_AUTHOR_EMAIL", personalAt("bob", "gmail.com"),
		"GIT_COMMITTER_NAME", "Bob Roe", "GIT_COMMITTER_EMAIL", personalAt("bob", "gmail.com"),
	}
	rulesWrite(t, filepath.Join(upstreamWork, "README"), "upstream project\n")
	s.ok(upstreamWork, "add", "README")
	if out := s.gitEnv(upstreamWork, bob, "commit", "-qm", "upstream init\n\n"+messageTrailer); out.code != 0 {
		t.Fatal(out.text())
	}
	rulesWrite(t, filepath.Join(upstreamWork, "UPSTREAM"), "from /home/bob/src on laptop-jane\n")
	s.ok(upstreamWork, "add", "UPSTREAM")
	if out := s.gitEnv(upstreamWork, bob, "commit", "-qm", "upstream change\n\n"+messageTrailer); out.code != 0 {
		t.Fatal(out.text())
	}
	s.ok(upstreamWork, "remote", "add", "origin", upstreamBare)
	s.ok(upstreamWork, "push", "-q", "origin", "main")

	// Clone as a fork checkout: origin is the owner's fork on GitHub,
	// upstream is the third-party repository (fetched, never pushed).
	work := filepath.Join(s.root, "fork-checkout")
	s.ok(s.root, "clone", "-q", upstreamBare, work)
	s.ok(work, "remote", "rename", "origin", "upstream")
	s.ok(work, "remote", "set-url", "upstream", "https://github.com/upstream-org/project.git")
	s.ok(work, "remote", "add", "origin", "https://github.com/alice/project.git")
	pushOrigin := func() {
		t.Helper()
		s.ok(work, "remote", "set-url", "origin", forkBare)
		s.ok(work, "push", "-q", "origin", "main")
		s.ok(work, "remote", "set-url", "origin", "https://github.com/alice/project.git")
	}

	// A commit authored by Bob and only committed (cherry-picked/rebased) by
	// the owner is still upstream's work.
	picked := []string{
		"GIT_AUTHOR_NAME", "Bob Roe", "GIT_AUTHOR_EMAIL", personalAt("bob", "gmail.com"),
		"GIT_COMMITTER_NAME", "Test", "GIT_COMMITTER_EMAIL", "test@example.com",
	}
	rulesWrite(t, filepath.Join(work, "PICKED"), "rebased /home/bob/picked\n")
	s.ok(work, "add", "PICKED")
	if out := s.gitEnv(work, picked, "commit", "-qm", "rebased upstream\n\n"+messageTrailer); out.code != 0 {
		t.Fatal(out.text())
	}

	// Push a clean commit authored by the owner to origin.
	s.commit(work, "FIX", "a clean pull request fix\n")
	pushOrigin()

	scan := func() any {
		t.Helper()
		out := s.gitdcy(s.root, "rules", "scan", "--format", "json", work)
		if out.code != 0 {
			t.Fatal(out.text())
		}
		return rulesAt(rulesJSON(t, out), "data", "checkouts", 0)
	}

	entry := scan()
	if rulesAt(entry, "fork") != true || rulesAt(entry, "pushed_off") != nil {
		t.Fatalf("fork checkout not detected as fork: %v", entry)
	}
	if rulesAt(entry, "pushed_commits") != float64(1) || rulesLen(rulesAt(entry, "pushed_findings")) != 0 {
		t.Fatalf("upstream commits triggered findings on fork checkout: %v", entry)
	}

	// Owner's own commit with personal data, a message word, an outside word
	// and a home path MUST still be caught on the fork (both via global
	// user.email and via the fork's GitHub owner no-reply address).
	rulesWrite(t, filepath.Join(work, "OWN"), "mail "+personalAt("leak", "gmail.com")+" from /home/alice/own on laptop-jane\n")
	s.ok(work, "add", "OWN")
	s.ok(work, "commit", "-qm", "owner change\n\n"+messageTrailer)
	aliceNoReply := []string{
		"GIT_AUTHOR_NAME", "Alice", "GIT_AUTHOR_EMAIL", "123456+Alice@users.noreply.github.com",
		"GIT_COMMITTER_NAME", "Alice", "GIT_COMMITTER_EMAIL", "123456+Alice@users.noreply.github.com",
	}
	rulesWrite(t, filepath.Join(work, "NOREPLY"), "clean file\n")
	s.ok(work, "add", "NOREPLY")
	if out := s.gitEnv(work, aliceNoReply, "commit", "-qm", "noreply commit\n\n"+messageTrailer); out.code != 0 {
		t.Fatal(out.text())
	}
	pushOrigin()

	entry = scan()
	if rulesAt(entry, "pushed_commits") != float64(3) {
		t.Fatalf("expected 3 owner commits on fork, got: %v", entry)
	}
	gotPlaces := map[string]bool{}
	for i := 0; i < rulesLen(rulesAt(entry, "pushed_findings")); i++ {
		f := rulesAt(entry, "pushed_findings", i)
		kind, _ := rulesAt(f, "kind").(string)
		place, _ := rulesAt(f, "place").(string)
		gotPlaces[kind+"@"+place] = true
		if strings.HasPrefix(place, "UPSTREAM") || strings.HasPrefix(place, "PICKED") || place == "author" {
			t.Errorf("upstream finding leaked into fork scan: %v", f)
		}
	}
	for _, want := range []string{
		"consumer-address@OWN:1",
		"message-word@message",
		"personal-word@OWN:1",
		"home-path@OWN:1",
	} {
		if !gotPlaces[want] {
			t.Errorf("missing owner finding %s; got %v", want, gotPlaces)
		}
	}
	// Both owner commits' message-word findings must be reported.
	msgWords := 0
	for i := 0; i < rulesLen(rulesAt(entry, "pushed_findings")); i++ {
		if rulesAt(entry, "pushed_findings", i, "kind") == "message-word" {
			msgWords++
		}
	}
	if msgWords != 2 {
		t.Errorf("expected 2 owner message-word findings (global + github noreply), got %d: %v", msgWords, rulesAt(entry, "pushed_findings"))
	}

	// Adding a [[repo]] rule for the checkout disables fork filtering and
	// invalidates the cache so every commit (including Bob's) is read again.
	first := s.ok(work, "rev-list", "--max-parents=0", "HEAD")
	s.rules(fmt.Sprintf("selfhosted = [\"forge.example.com\"]\noutside = [\"laptop-jane\"]\nmessage_words = [\"co-authored-by: example bot\"]\n\n[[repo]]\nname = \"ruled-fork\"\nfirst_commit = %q\n", first))
	entry = scan()
	if rulesAt(entry, "fork") != nil || rulesAt(entry, "pushed_commits") != float64(6) {
		t.Fatalf("ruled repo must scan every commit without fork filtering: %v", entry)
	}
	foundBob := false
	for i := 0; i < rulesLen(rulesAt(entry, "pushed_findings")); i++ {
		if place, _ := rulesAt(entry, "pushed_findings", i, "place").(string); place == "UPSTREAM:1" {
			foundBob = true
		}
	}
	if !foundBob {
		t.Errorf("ruled repo did not scan upstream commits: %v", rulesAt(entry, "pushed_findings"))
	}
}

func TestRulesCmdAScanDoesNotTreatOwnReposAsForks(t *testing.T) {
	s := newRulesSandbox(t)
	s.rules("selfhosted = [\"forge.example.com\"]\nidentities = [\"Alice <alice@users.noreply.github.com>\"]\nmessage_words = [\"co-authored-by: example bot\"]\n")

	bob := []string{
		"GIT_AUTHOR_NAME", "Bob Roe", "GIT_AUTHOR_EMAIL", personalAt("bob", "gmail.com"),
		"GIT_COMMITTER_NAME", "Bob Roe", "GIT_COMMITTER_EMAIL", personalAt("bob", "gmail.com"),
	}
	makeRepo := func(name string) string {
		work, _ := s.repo(name)
		rulesWrite(t, filepath.Join(work, "CONTRIB"), "mail "+personalAt("bob", "gmail.com")+"\n")
		s.ok(work, "add", "CONTRIB")
		if out := s.gitEnv(work, bob, "commit", "-qm", "contrib\n\n"+messageTrailer); out.code != 0 {
			t.Fatal(out.text())
		}
		s.ok(work, "push", "-q", "origin", "main")
		return work
	}

	// 1. Single-remote repo with no rule: all commits scanned.
	single := makeRepo("single")
	// 2. Repo pushed to GitHub with an unpushed self-hosted sync remote: NOT a fork.
	withSelfhosted := makeRepo("with-selfhosted")
	s.ok(withSelfhosted, "remote", "add", "sync", "ssh://git@forge.example.com:2222/team/app.git")
	// 3. Repo pushed to self-hosted forge with an unpushed remote under the
	// owner's own GitHub account: NOT a fork.
	withOwnMirror := makeRepo("with-own-mirror")
	s.ok(withOwnMirror, "remote", "add", "github", "https://github.com/alice/app.git")

	for _, work := range []string{single, withSelfhosted, withOwnMirror} {
		out := s.gitdcy(s.root, "rules", "scan", "--format", "json", work)
		if out.code != 0 {
			t.Fatal(out.text())
		}
		entry := rulesAt(rulesJSON(t, out), "data", "checkouts", 0)
		if rulesAt(entry, "fork") != nil {
			t.Errorf("%s wrongly treated as fork: %v", work, entry)
		}
		if rulesLen(rulesAt(entry, "pushed_findings")) == 0 {
			t.Errorf("%s failed to flag third-party commit: %v", work, entry)
		}
	}
}

func TestRulesCmdScanMultiPushURLRemoteScansPublicDestination(t *testing.T) {
	s := newRulesSandbox(t)
	s.rules("selfhosted = [\"forge.example.com\"]\noutside = [\"laptop-jane\"]\n")
	work, _ := s.repo("app")
	s.commit(work, "notes.txt", "from /home/alice/app on laptop-jane\n")
	s.ok(work, "push", "-q", "origin", "main")
	// Add a self-hosted push URL first and a public push URL second.
	s.ok(work, "remote", "set-url", "--push", "--add", "origin", "ssh://git@forge.example.com:2222/team/app.git")
	s.ok(work, "remote", "set-url", "--push", "--add", "origin", "https://github.com/example-org/app.git")

	out := s.gitdcy(s.root, "rules", "scan", "--format", "json", work)
	if out.code != 0 {
		t.Fatal(out.text())
	}
	entry := rulesAt(rulesJSON(t, out), "data", "checkouts", 0)
	kinds := map[string]bool{}
	for i := 0; i < rulesLen(rulesAt(entry, "pushed_findings")); i++ {
		if k, ok := rulesAt(entry, "pushed_findings", i, "kind").(string); ok {
			kinds[k] = true
		}
	}
	if !kinds["home-path"] || !kinds["personal-word"] {
		t.Fatalf("expected public push URL findings when local push URL is first, got: %v", entry)
	}
}

func TestRulesCmdScanRequiresPositiveForkEvidence(t *testing.T) {
	s := newRulesSandbox(t)
	s.rules("selfhosted = [\"forge.example.com\"]\n")
	bob := []string{
		"GIT_AUTHOR_NAME", "Bob Roe", "GIT_AUTHOR_EMAIL", personalAt("bob", "gmail.com"),
		"GIT_COMMITTER_NAME", "Bob Roe", "GIT_COMMITTER_EMAIL", personalAt("bob", "gmail.com"),
	}
	work, _ := s.repo("app")
	rulesWrite(t, filepath.Join(work, "CONTRIB"), "mail "+personalAt("bob", "gmail.com")+"\n")
	s.ok(work, "add", "CONTRIB")
	if out := s.gitEnv(work, bob, "commit", "-qm", "contrib"); out.code != 0 {
		t.Fatal(out.text())
	}
	s.ok(work, "push", "-q", "origin", "main")

	// 1. Unpushed public remote under another owner with NO fetched refs.
	s.ok(work, "remote", "add", "other", "https://github.com/other-org/unrelated.git")
	out := s.gitdcy(s.root, "rules", "scan", "--format", "json", work)
	if out.code != 0 {
		t.Fatal(out.text())
	}
	entry := rulesAt(rulesJSON(t, out), "data", "checkouts", 0)
	if rulesAt(entry, "fork") != nil {
		t.Fatalf("unfetched remote wrongly marked checkout as fork: %v", entry)
	}
	if rulesLen(rulesAt(entry, "pushed_findings")) == 0 {
		t.Fatalf("unfetched remote suppressed third-party commit finding: %v", entry)
	}

	// 2. Fetched remote with unrelated history (no shared root commit).
	unrelatedBare := filepath.Join(s.root, "unrelated.git")
	s.ok(s.root, "init", "-q", "--bare", unrelatedBare)
	unrelatedWork := filepath.Join(s.root, "unrelated-work")
	s.ok(s.root, "init", "-q", unrelatedWork)
	s.commit(unrelatedWork, "README", "unrelated root\n")
	s.ok(unrelatedWork, "remote", "add", "origin", unrelatedBare)
	s.ok(unrelatedWork, "push", "-q", "origin", "main")

	s.ok(work, "remote", "set-url", "other", unrelatedBare)
	s.ok(work, "fetch", "-q", "other")
	s.ok(work, "remote", "set-url", "other", "https://github.com/other-org/unrelated.git")

	out = s.gitdcy(s.root, "rules", "scan", "--format", "json", work)
	if out.code != 0 {
		t.Fatal(out.text())
	}
	entry = rulesAt(rulesJSON(t, out), "data", "checkouts", 0)
	if rulesAt(entry, "fork") != nil {
		t.Fatalf("unrelated fetched remote wrongly marked checkout as fork: %v", entry)
	}
	if rulesLen(rulesAt(entry, "pushed_findings")) == 0 {
		t.Fatalf("unrelated fetched remote suppressed third-party commit finding: %v", entry)
	}
}

func TestRulesCmdScanIncludesConditionalGitIdentities(t *testing.T) {
	s := newRulesSandbox(t)
	workDir := filepath.Join(s.root, "work-repos")
	rulesMkdir(t, workDir)
	globalInc := filepath.Join(s.root, "global-inc.gitconfig")
	condInc := filepath.Join(s.root, "cond-inc.gitconfig")
	rulesWrite(t, globalInc, "[user]\n\temail = included@example.com\n")
	rulesWrite(t, condInc, "[user]\n\temail = cond-owner@example.com\n")
	globalCfg := filepath.Join(s.root, "home", ".gitconfig")
	prevCfg, _ := os.ReadFile(globalCfg)
	rulesWrite(t, globalCfg, string(prevCfg)+"\n[include]\n\tpath = "+globalInc+"\n[includeIf \"gitdir:"+filepath.ToSlash(workDir)+"/\"]\n\tpath = "+condInc+"\n")

	// Set up an upstream repo and fork checkout inside workDir.
	upstreamBare := filepath.Join(s.root, "upstream.git")
	forkBare := filepath.Join(s.root, "fork.git")
	s.ok(s.root, "init", "-q", "--bare", upstreamBare)
	s.ok(s.root, "init", "-q", "--bare", forkBare)
	upWork := filepath.Join(s.root, "upstream-work")
	s.ok(s.root, "init", "-q", upWork)
	bob := []string{
		"GIT_AUTHOR_NAME", "Bob Roe", "GIT_AUTHOR_EMAIL", personalAt("bob", "gmail.com"),
		"GIT_COMMITTER_NAME", "Bob Roe", "GIT_COMMITTER_EMAIL", personalAt("bob", "gmail.com"),
	}
	rulesWrite(t, filepath.Join(upWork, "UPSTREAM"), "mail "+personalAt("bob", "gmail.com")+"\n")
	s.ok(upWork, "add", "UPSTREAM")
	if out := s.gitEnv(upWork, bob, "commit", "-qm", "upstream"); out.code != 0 {
		t.Fatal(out.text())
	}
	s.ok(upWork, "remote", "add", "origin", upstreamBare)
	s.ok(upWork, "push", "-q", "origin", "main")

	work := filepath.Join(workDir, "fork")
	s.ok(s.root, "clone", "-q", upstreamBare, work)
	s.ok(work, "remote", "rename", "origin", "upstream")
	s.ok(work, "remote", "set-url", "upstream", "https://github.com/upstream-org/project.git")
	s.ok(work, "remote", "add", "origin", forkBare)

	// Commit using the conditionally included identity (not in --local or --global without --includes).
	cond := []string{
		"GIT_AUTHOR_NAME", "Cond Owner", "GIT_AUTHOR_EMAIL", "cond-owner@example.com",
		"GIT_COMMITTER_NAME", "Cond Owner", "GIT_COMMITTER_EMAIL", "cond-owner@example.com",
	}
	rulesWrite(t, filepath.Join(work, "COND"), "from /home/alice/cond\n")
	s.ok(work, "add", "COND")
	if out := s.gitEnv(work, cond, "commit", "-qm", "conditional owner commit"); out.code != 0 {
		t.Fatal(out.text())
	}
	// Also commit using the globally included identity.
	glob := []string{
		"GIT_AUTHOR_NAME", "Global Owner", "GIT_AUTHOR_EMAIL", "included@example.com",
		"GIT_COMMITTER_NAME", "Global Owner", "GIT_COMMITTER_EMAIL", "included@example.com",
	}
	rulesWrite(t, filepath.Join(work, "GLOB"), "from /home/alice/glob\n")
	s.ok(work, "add", "GLOB")
	if out := s.gitEnv(work, glob, "commit", "-qm", "global included owner commit"); out.code != 0 {
		t.Fatal(out.text())
	}
	s.ok(work, "push", "-q", "origin", "main")
	s.ok(work, "remote", "set-url", "origin", "https://github.com/alice/project.git")

	s.rules("selfhosted = [\"forge.example.com\"]\n")
	out := s.gitdcy(s.root, "rules", "scan", "--format", "json", work)
	if out.code != 0 {
		t.Fatal(out.text())
	}
	entry := rulesAt(rulesJSON(t, out), "data", "checkouts", 0)
	if rulesAt(entry, "fork") != true {
		t.Fatalf("expected fork checkout: %v", entry)
	}
	places := map[string]bool{}
	for i := 0; i < rulesLen(rulesAt(entry, "pushed_findings")); i++ {
		if p, ok := rulesAt(entry, "pushed_findings", i, "place").(string); ok {
			places[p] = true
		}
	}
	if !places["COND:1"] || !places["GLOB:1"] {
		t.Fatalf("expected both conditional and global included identities to be scanned, got: %v", entry)
	}
	if places["UPSTREAM:1"] {
		t.Fatalf("upstream commit leaked into fork scan: %v", entry)
	}
}

func TestMirrorsIdentitiesIncludesGlobalInclude(t *testing.T) {
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	rulesMkdir(t, filepath.Join(home, ".config", "gitdcy"))
	inc := filepath.Join(dir, "included.gitconfig")
	cond := filepath.Join(dir, "conditional.gitconfig")
	workDir := filepath.Join(dir, "work-repos")
	repo := filepath.Join(workDir, "repo")
	rulesMkdir(t, repo)
	rulesWrite(t, inc, "[user]\n\temail = included@example.com\n")
	rulesWrite(t, cond, "[user]\n\temail = cond-only@example.com\n")
	rulesWrite(t, filepath.Join(home, ".gitconfig"),
		"[include]\n\tpath = "+inc+"\n[includeIf \"gitdir:"+filepath.ToSlash(workDir)+"/\"]\n\tpath = "+cond+"\n")
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, ".gitconfig"))

	// Initialise a repo inside workDir and chdir into it to ensure conditional
	// includeIf rules do not leak into global mirrorsIdentities lookups.
	if err := exec.Command("git", "-C", repo, "init", "-q").Run(); err != nil {
		t.Fatal(err)
	}
	t.Chdir(repo)

	ids := mirrorsIdentities(nil)
	if !contains(ids, "included@example.com") {
		t.Errorf("mirrorsIdentities missed global [include] email: %v", ids)
	}
	if contains(ids, "cond-only@example.com") {
		t.Errorf("mirrorsIdentities leaked conditional [includeIf] email from cwd: %v", ids)
	}
}

func TestRulesCmdScanMarksFailedHistoryReadAsError(t *testing.T) {
	s := newRulesSandbox(t)
	s.rules("selfhosted = [\"forge.example.com\"]\n")
	work, _ := s.repo("app")
	s.commit(work, "a.txt", "hello\n")
	s.ok(work, "push", "-q", "origin", "main")
	// Trigger a real git log -p failure without breaking rulesOpen.
	s.ok(work, "config", "diff.algorithm", "no-such-algorithm")

	jsonOut := s.gitdcy(s.root, "rules", "scan", "--format", "json", work)
	if jsonOut.code != 0 {
		t.Fatal(jsonOut.text())
	}
	entry := rulesAt(rulesJSON(t, jsonOut), "data", "checkouts", 0)
	if rulesAt(entry, "state") != "error" {
		t.Fatalf("expected state=error for failed history read, got: %v", entry)
	}
	detail, _ := rulesAt(entry, "detail").(string)
	if !strings.Contains(detail, "could not be read") {
		t.Fatalf("expected error detail, got: %q", detail)
	}

	humanOut := s.gitdcy(s.root, "rules", "scan", work)
	if humanOut.code != 0 {
		t.Fatal(humanOut.text())
	}
	if strings.Contains(humanOut.stdout, "nothing left lying around") {
		t.Fatalf("human output misreported failed scan as clean:\n%s", humanOut.stdout)
	}
	if !strings.Contains(humanOut.stdout, "error:") || !strings.Contains(humanOut.stdout, "could not be read") {
		t.Fatalf("human output missing error detail:\n%s", humanOut.stdout)
	}
}

func TestRulesCmdMirrorsFailedHistoryReadPrintsErrorOnce(t *testing.T) {
	s := newRulesSandbox(t)
	s.rules("selfhosted = [\"forge.example.com\"]\n")
	work, _ := s.repo("app")
	s.commit(work, "a.txt", "hello\n")
	mirrors := filepath.Join(s.root, "mirrors")
	rulesMkdir(t, mirrors)
	bare := filepath.Join(mirrors, "app.git")
	s.ok(s.root, "init", "-q", "--bare", bare)
	s.ok(work, "push", "-q", bare, "main")
	s.ok(bare, "config", "remote.origin.url", "ssh://git@forge.example.com:2222/team/app.git")
	s.ok(bare, "config", "diff.algorithm", "no-such-algorithm")

	out := s.gitdcy(s.root, "rules", "scan", "--mirrors", mirrors)
	if out.code != 0 {
		t.Fatal(out.text())
	}
	if got := strings.Count(out.stdout, "could not be read:"); got != 1 {
		t.Fatalf("expected mirror error to be printed once, got %d:\n%s", got, out.stdout)
	}
}
