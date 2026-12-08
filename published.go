package main

// What the remote a push goes to has already, so the push check does not
// read it again: the commits its own remote-tracking refs reach, the
// commits the push's remote ids and the destination's advertised refs
// reach, and commits it holds under another id (the same patch, author and
// message: a rebase).

import (
	"os/exec"
	"strings"
	"time"
)

// publishedAskTimeout is how long the push check waits for the
// destination's refs; without them the check still runs, and reads more.
const publishedAskTimeout = 20 * time.Second

// publishedAdvertised is the ids the destination at url advertises (git
// ls-remote), nil when it does not answer in time. A url starting with
// "-" is not asked: it would be read as an option.
func publishedAdvertised(root, url string) []string {
	if url == "" || strings.HasPrefix(url, "-") {
		return nil
	}
	cmd := gitCommand(root, "ls-remote", "--", url)
	setEnv(cmd, "GIT_TERMINAL_PROMPT", "0")
	out, err := runBounded(cmd, 64<<20, publishedAskTimeout)
	if err != nil || !out.success() {
		return nil
	}
	var ids []string
	for _, line := range lines(lossy(out.Stdout)) {
		if id, _, ok := strings.Cut(trim(line), "\t"); ok && rulesIsSha(id) {
			ids = append(ids, id)
		}
	}
	return ids
}

// publishedHere is, of ids, the commits and tags this repository has, each
// once. An id that is not here excludes nothing git can read.
func publishedHere(root string, ids []string) []string {
	seen := map[string]bool{}
	var ask []string
	for _, id := range ids {
		if rulesIsSha(id) && !rulesIsZero(id) && !seen[id] {
			seen[id] = true
			ask = append(ask, id)
		}
	}
	if len(ask) == 0 {
		return nil
	}
	out, err := runGit(withStdin(gitCommand(root, "cat-file", "--batch-check=%(objectname) %(objecttype)"),
		strings.Join(ask, "\n")+"\n"))
	if err != nil {
		return nil
	}
	var here []string
	for _, line := range lines(lossy(out.Stdout)) {
		if id, kind, ok := strings.Cut(trim(line), " "); ok && (kind == "commit" || kind == "tag") {
			here = append(here, id)
		}
	}
	return here
}

// publishedRefs is the rev-list argument for the commits the destination
// already has: that remote's own remote-tracking refs (--remotes=NAME),
// never every remote's, since a private remote's commits are still read
// before they go public. It is nil when no remote here stands for the
// destination: a push to a URL no remote has, or a remote whose fetch and
// push URLs differ (its refs say what the fetch URL has, not where the
// push goes).
func publishedRefs(repo *rulesRepo, remote string, url *string) []string {
	if url == nil {
		return nil
	}
	want := normalizeURL(*url)
	for _, r := range repo.remotes {
		if r.name != remote && (r.pushURL == "" || normalizeURL(r.pushURL) != want || normalizeURL(remote) != want) {
			continue
		}
		if r.name == "" || strings.ContainsAny(r.name, "*?[\\") || len(r.urls) == 0 {
			return nil
		}
		for _, u := range r.urls {
			if normalizeURL(u) != want {
				return nil
			}
		}
		return []string{"--remotes=" + r.name}
	}
	return nil
}

// publishedPatches is, of the non-merge commits rng selects, those whose
// patch (git patch-id --stable), author and message the destination holds
// under another id: the same commit rebased. They are compared with the
// destination's commits that local does not reach, as git log
// --cherry-pick compares the two sides of a range.
func publishedPatches(root string, rng, refs []string, local string) (map[string]bool, error) {
	if len(refs) == 0 {
		return nil, nil
	}
	ours, err := gitOutput(root, append([]string{"rev-list", "--no-merges"}, rng...)...)
	if err != nil || trim(ours) == "" {
		return nil, err
	}
	theirs, err := gitOutput(root, append(append([]string{"rev-list", "--no-merges"}, refs...), "--not", local)...)
	if err != nil || trim(theirs) == "" {
		return nil, err
	}
	have := map[string]bool{}
	theirKeys, err := publishedKeys(root, theirs)
	if err != nil {
		return nil, err
	}
	for _, key := range theirKeys {
		have[key] = true
	}
	ourKeys, err := publishedKeys(root, ours)
	if err != nil {
		return nil, err
	}
	found := map[string]bool{}
	for id, key := range ourKeys {
		if have[key] {
			found[id] = true
		}
	}
	return found, nil
}

// publishedKeys is, for each of ids (one per line) that has a patch, its
// patch id, author and message in one string.
func publishedKeys(root, ids string) (map[string]string, error) {
	diffs, err := runGit(withStdin(gitCommand(root, "diff-tree", "--stdin", "-p", "--root", "--no-color",
		"--no-ext-diff", "--no-textconv", "--no-renames"), ids))
	if err != nil {
		return nil, err
	}
	out, err := runGit(withStdin(gitCommand(root, "patch-id", "--stable"), string(diffs.Stdout)))
	if err != nil {
		return nil, err
	}
	patches := map[string]string{}
	for _, line := range lines(lossy(out.Stdout)) {
		if patch, id, ok := strings.Cut(trim(line), " "); ok {
			patches[id] = patch
		}
	}
	// -z ends each field with a NUL: id, author, message.
	log, err := runGit(withStdin(gitCommand(root, "log", "-z", "--no-walk=unsorted", "--stdin",
		"--format=%H%x00%an <%ae>%x00%B"), ids))
	if err != nil {
		return nil, err
	}
	fields := strings.Split(lossy(log.Stdout), "\x00")
	keys := map[string]string{}
	for i := 0; i+2 < len(fields); i += 3 {
		id := trim(fields[i])
		if patch, ok := patches[id]; ok {
			keys[id] = patch + "\x00" + fields[i+1] + "\x00" + fields[i+2]
		}
	}
	return keys, nil
}

// withStdin is cmd reading input on its standard input.
func withStdin(cmd *exec.Cmd, input string) *exec.Cmd {
	cmd.Stdin = strings.NewReader(input)
	return cmd
}
