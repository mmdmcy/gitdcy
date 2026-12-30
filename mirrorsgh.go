package main

// What GitHub says of the repositories a folder of mirrors holds: which are
// forks and which are private, asked once per scan (`gh repo list`). A
// private repository is read as one on a self-hosted host is (no outside
// words, no shapes: nobody else sees it); in a fork only the owner's own
// commits are read, the upstream authors' are theirs.

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	mirrorsGHTimeout = 60 * time.Second
	mirrorsGHLimit   = 64 << 20
	// mirrorsFolderPrefix is the folder name a forge gives an owner's
	// mirrors (github-NAME): the owner, when --github-owner does not name
	// one.
	mirrorsFolderPrefix = "github-"
)

// mirrorsRepo is one of the owner's repositories on GitHub.
type mirrorsRepo struct {
	Name       string `json:"name"`
	IsFork     bool   `json:"isFork"`
	Visibility string `json:"visibility"`
}

// mirrorsGitHub is the owner's repositories by lower-case name; nil when
// GitHub could not be asked (detail says why).
type mirrorsGitHub struct {
	owner  string
	repos  map[string]mirrorsRepo
	detail string
}

// mirrorsOwner is the GitHub owner of the mirrors in dir: given, else the
// folder's name after github-; "" when neither names one.
func mirrorsOwner(given *string, dir string) string {
	if given != nil && trim(*given) != "" {
		return trim(*given)
	}
	base := filepath.Base(filepath.Clean(dir))
	if name, ok := strings.CutPrefix(strings.ToLower(base), mirrorsFolderPrefix); ok && name != "" {
		return base[len(mirrorsFolderPrefix):]
	}
	return ""
}

// mirrorsAsk asks program (gh) for owner's repositories, one call.
func mirrorsAsk(program, owner string) *mirrorsGitHub {
	found := &mirrorsGitHub{owner: owner}
	cmd := exec.Command(program, "repo", "list", owner, "--limit", "1000", "--json", "name,isFork,visibility")
	setEnv(cmd, "GH_PROMPT_DISABLED", "1")
	setEnv(cmd, "GH_NO_UPDATE_NOTIFIER", "1")
	fallback := ": forks are read whole and every mirror as published to a host that is not self-hosted"
	out, err := runBounded(cmd, mirrorsGHLimit, mirrorsGHTimeout)
	if err != nil {
		found.detail = program + " is not installed here" + fallback
		return found
	}
	if !out.success() {
		said := "no answer within " + mirrorsGHTimeout.String()
		for _, line := range lines(lossy(out.Stderr)) {
			if line = trim(line); line != "" {
				said = line
				break
			}
		}
		found.detail = program + " could not list " + owner + "'s repositories (" + said + ")" + fallback
		return found
	}
	var list []mirrorsRepo
	if json.Unmarshal(out.Stdout, &list) != nil {
		found.detail = program + " answered something unexpected" + fallback
		return found
	}
	found.repos = map[string]mirrorsRepo{}
	for _, r := range list {
		found.repos[strings.ToLower(r.Name)] = r
	}
	return found
}

// repo is what GitHub says of the mirror named name (any case); false when
// GitHub was not asked or does not list it.
func (g *mirrorsGitHub) repo(name string) (mirrorsRepo, bool) {
	if g == nil || g.repos == nil {
		return mirrorsRepo{}, false
	}
	r, ok := g.repos[strings.ToLower(name)]
	return r, ok
}

// mirrorsShared are addresses that commit for everyone: a rules file
// allows them (GitHub's web-flow commits a pull request merged on its site),
// but they are nobody's own, and in a fork they committed the upstream's
// history (thousands of commits in a fork of a large project).
var mirrorsShared = []string{"noreply@github.com"}

// mirrorsIdentities is the owner's own addresses: the global git
// identities, the rules file's identities (its own and its rules') and the
// identity profiles of GitDCY's local config, but mirrorsShared.
func mirrorsIdentities(file *RulesFile) []string {
	set := map[string]bool{}
	var list []string
	add := func(address string) {
		address = strings.ToLower(trim(address))
		if address != "" && !set[address] && !contains(mirrorsShared, address) {
			set[address] = true
			list = append(list, address)
		}
	}
	cmd := exec.Command("git", "config", "--global", "--includes", "--get-all", "user.email")
	// Resolve global config outside the caller's working directory so
	// conditional [includeIf "gitdir:..."] entries do not leak across scans.
	cmd.Dir = os.TempDir()
	if out, err := cmd.Output(); err == nil {
		for _, line := range lines(string(out)) {
			add(line)
		}
	}
	if file != nil {
		entries := append([]string{}, file.Identities...)
		for _, r := range file.Repos {
			entries = append(entries, r.Identities...)
		}
		for _, entry := range entries {
			_, address := identityParts(entry)
			add(address)
		}
	}
	if config := loadSavedLocalConfig(); config.IdentityProfiles != nil {
		for _, name := range sortedKeys(*config.IdentityProfiles) {
			add((*config.IdentityProfiles)[name].Email)
		}
	}
	return list
}

// mirrorsFilters is git log's words that select the commits one of
// addresses (or owner's GitHub no-reply address) authored. A commit the owner
// only committed (rebased or cherry-picked) is upstream's work: its content
// and author are not the owner's.
func mirrorsFilters(addresses []string, owner string) [][]string {
	var patterns []string
	for _, address := range addresses {
		patterns = append(patterns, "<"+regexp.QuoteMeta(address)+">")
	}
	if owner != "" {
		patterns = append(patterns, "<([0-9]+\\+)?"+regexp.QuoteMeta(strings.ToLower(owner))+"@users\\.noreply\\.github\\.com>")
	}
	if len(patterns) == 0 {
		return nil
	}
	words := []string{"--extended-regexp", "--regexp-ignore-case"}
	for _, p := range patterns {
		words = append(words, "--author="+p)
	}
	return [][]string{words}
}
