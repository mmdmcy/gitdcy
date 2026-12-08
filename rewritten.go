package main

// A checkout whose upstream was rewritten (a force push, as after removing
// data from the history with git-filter-repo): its branches still hold the
// old commits, and the next pull and push would bring them back. When that
// is provably safe, `checkouts update` follows the rewrite: it writes the
// old history to a bundle beside the checkout, moves each branch that
// followed a rewritten remote branch to its new tip, and deletes a branch
// that is all old history when its remote branch is gone. Old objects stay
// in the repository, reachable from no ref, so no push sends them; nothing
// runs gc or expires a reflog.
//
// The old tips are the values a fetch replaced with "forced-update" in the
// remote-tracking refs' reflogs (the files backend's logs/refs/remotes; a
// repository without them is read as before). A branch is on the old
// history when some of its commits are on no remote-tracking ref but in an
// old tip; a commit in neither is the checkout's own.

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const checkoutsTempRefs = "refs/gitdcy-pre-rewrite/"

// checkoutsRewrite is what a rewritten upstream means for one checkout.
type checkoutsRewrite struct {
	// Branches are the local branches on the old history.
	Branches []checkoutsRewrittenBranch `json:"branches"`
	// Left says why update leaves it as it is; empty when update follows it.
	Left []string `json:"left"`
	// Command is what a person runs to follow it by hand, when left.
	Command string `json:"command"`
	// Bundle is where the old history is kept (planned, or written).
	Bundle string `json:"bundle"`
	// Removed are files the rewritten history no longer has and that
	// following took out of the folder (their content is in the bundle);
	// those the rewritten history ignores stay in the folder.
	Removed []string `json:"removed"`
	// OldRefs are the refs following leaves on an old tip: a remote-tracking
	// ref whose remote branch may be gone (git fetch --prune clears it), a
	// branch it keeps, a tag. They still hold the old history.
	OldRefs []string `json:"old_refs"`

	oldTips []string
}

// checkoutsRewrittenBranch is one local branch on the old history.
type checkoutsRewrittenBranch struct {
	Branch string `json:"branch"`
	// Upstream is the remote branch it follows (origin/main); empty when none.
	Upstream string `json:"upstream"`
	// Own counts its commits that never reached the remote.
	Own uint32 `json:"own"`
	// Action is follow (to the upstream's new tip), delete (all old history,
	// its remote branch gone) or keep.
	Action string `json:"action"`

	tip, target string
	// against excludes what the branch is measured against.
	against []string
}

// checkoutsForcedTips are the old values of the remote-tracking refs that a
// fetch force-updated, as their reflogs hold them.
func checkoutsForcedTips(dir string) []string {
	common, err := checkoutsReadText(dir, "rev-parse", "--git-common-dir")
	if err != nil {
		return nil
	}
	common = trim(common)
	if !filepath.IsAbs(common) {
		common = filepath.Join(dir, common)
	}
	root := filepath.Join(common, "logs", "refs", "remotes")
	seen := map[string]bool{}
	var tips []string
	_ = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		for _, line := range lines(lossy(data)) {
			ids, message, _ := strings.Cut(line, "\t")
			fields := strings.Fields(ids)
			if len(fields) < 2 || !strings.HasSuffix(trim(message), "forced-update") {
				continue
			}
			old := fields[0]
			if strings.Trim(old, "0") == "" || seen[old] {
				continue
			}
			seen[old] = true
			tips = append(tips, old)
		}
		return nil
	})
	return tips
}

// checkoutsCount is how many commits `rev-list` gives for these revisions
// (`^ID` excludes), missing objects ignored.
func checkoutsCount(dir string, revs []string) (uint32, error) {
	out, err := checkoutsRevList(dir, revs, "--count")
	if err != nil {
		return 0, err
	}
	n, _ := checkoutsParseUint(trim(out), 32)
	return uint32(n), nil
}

func checkoutsRevList(dir string, revs []string, args ...string) (string, error) {
	all := append([]string{"rev-list", "--ignore-missing", "--stdin"}, args...)
	out, err := runGit(withStdin(readingGitCommand(dir, all...), strings.Join(revs, "\n")+"\n"))
	if err != nil {
		return "", err
	}
	return lossy(out.Stdout), nil
}

// checkoutsNot is each id as an exclusion.
func checkoutsNot(ids []string) []string {
	not := make([]string, len(ids))
	for i, id := range ids {
		not[i] = "^" + id
	}
	return not
}

// checkoutsRewriteOf reads whether the checkout's upstream was rewritten
// and what following it means; nil when no branch is on an old history.
func checkoutsRewriteOf(dir, given string, found *checkoutsCheckout) (*checkoutsRewrite, error) {
	tips := checkoutsForcedTips(dir)
	if len(tips) == 0 {
		return nil, nil
	}
	// Only the tips still in the repository (gc may have pruned old ones).
	existing, err := checkoutsRevList(dir, tips, "--no-walk")
	if err != nil {
		return nil, err
	}
	if tips = strings.Fields(existing); len(tips) == 0 {
		return nil, nil
	}
	remoteRefs, err := checkoutsReadText(dir, "for-each-ref", "--format=%(refname) %(objectname)", "refs/remotes")
	if err != nil {
		return nil, err
	}
	remotes := map[string]string{}
	var remoteIDs []string
	for _, line := range lines(remoteRefs) {
		if name, id, ok := strings.Cut(trim(line), " "); ok {
			remotes[name] = id
			remoteIDs = append(remoteIDs, id)
		}
	}
	heads, err := checkoutsReadText(dir, "for-each-ref", "--format=%(refname:short)%00%(objectname)%00%(upstream)", "refs/heads")
	if err != nil {
		return nil, err
	}
	notRemote := checkoutsNot(remoteIDs)
	notOld := append(append([]string{}, notRemote...), checkoutsNot(tips)...)
	rw := &checkoutsRewrite{Left: []string{}, Removed: []string{}, OldRefs: []string{}, oldTips: tips}
	var ownElsewhere []string
	for _, line := range lines(heads) {
		parts := strings.Split(strings.TrimRight(line, "\r"), "\x00")
		if len(parts) != 3 {
			continue
		}
		name, tip, upstream := parts[0], parts[1], parts[2]
		// What the branch has beyond its upstream, or beyond every
		// remote-tracking ref when it follows none that exists; some of it
		// in an old tip puts it on the old history.
		target, exists := remotes[upstream]
		against := notRemote
		if exists {
			against = []string{"^" + target}
		}
		beyond, err := checkoutsCount(dir, append([]string{tip}, against...))
		if err != nil || beyond == 0 {
			if err != nil {
				return nil, err
			}
			continue
		}
		beyondNew, err := checkoutsCount(dir, append(append([]string{tip}, against...), checkoutsNot(tips)...))
		if err != nil {
			return nil, err
		}
		own, err := checkoutsCount(dir, append([]string{tip}, notOld...))
		if err != nil {
			return nil, err
		}
		if beyondNew == beyond {
			if own > 0 {
				ownElsewhere = append(ownElsewhere, fmt.Sprintf("%s has %d commit(s) of its own that never reached the remote", name, own))
			}
			continue
		}
		b := checkoutsRewrittenBranch{Branch: name, Own: own, Action: "keep", tip: tip, against: against}
		if strings.HasPrefix(upstream, "refs/remotes/") {
			b.Upstream = strings.TrimPrefix(upstream, "refs/remotes/")
		}
		switch {
		case own > 0:
		case exists && b.Upstream != "":
			b.Action, b.target = "follow", target
		case b.Upstream != "" && name != found.Branch:
			b.Action = "delete"
		}
		rw.Branches = append(rw.Branches, b)
	}
	if len(rw.Branches) == 0 {
		return nil, nil
	}
	rw.Bundle = checkoutsBundleName(given, dir, time.Now(), false)
	rw.Left, rw.Command = checkoutsRewriteLeft(dir, found, rw, ownElsewhere, notOld)
	rw.OldRefs = checkoutsOldRefs(dir, rw)
	return rw, nil
}

// checkoutsRewriteLeft is why following is not safe, and what a person
// runs instead; nothing when it is safe.
func checkoutsRewriteLeft(dir string, found *checkoutsCheckout, rw *checkoutsRewrite,
	ownElsewhere, notOld []string) ([]string, string) {
	left := []string{}
	tracked := 0
	for _, f := range found.Files {
		if f.Status != "??" {
			tracked++
		}
	}
	if tracked > 0 {
		left = append(left, fmt.Sprintf("%d local change(s) to tracked files", tracked))
	}
	if _, err := checkoutsReadText(dir, "rev-parse", "-q", "--verify", "refs/stash"); err == nil {
		left = append(left, "a stash (git stash list)")
	}
	if list, err := checkoutsReadText(dir, "worktree", "list", "--porcelain"); err == nil &&
		strings.Count("\n"+list, "\nworktree ") > 1 {
		left = append(left, "other worktrees of this repository")
	}
	command := ""
	var current *checkoutsRewrittenBranch
	for i := range rw.Branches {
		b := &rw.Branches[i]
		if b.Branch == found.Branch {
			current = b
		}
		if b.Own == 0 {
			continue
		}
		left = append(left, fmt.Sprintf("%s has %d commit(s) of its own that never reached the remote", b.Branch, b.Own))
		if command == "" && b.Upstream != "" {
			if base := checkoutsRewriteBase(dir, b.tip, b.against, notOld); base != "" {
				command = fmt.Sprintf("git -C %s rebase --onto %s %s %s",
					checkoutsShellWord(found.Path), b.Upstream, base, b.Branch)
			}
		}
	}
	left = append(left, ownElsewhere...)
	if current != nil && current.Own == 0 && current.Action != "follow" {
		left = append(left, fmt.Sprintf("the checked-out branch %s is old history and follows no remote branch that still exists", current.Branch))
	}
	if current != nil && current.Action == "follow" {
		if here := checkoutsWouldOverwrite(dir, current.target); len(here) > 0 {
			left = append(left, fmt.Sprintf("the rewritten history has %d file(s) that are here untracked or ignored and would be overwritten (%s): move them aside first",
				len(here), checkoutsSome(here)))
			return left, command
		}
		if command == "" && len(left) > 0 {
			command = fmt.Sprintf("git -C %s reset --keep %s", checkoutsShellWord(found.Path), current.Upstream)
		}
	}
	return left, command
}

// checkoutsRewriteBase is the newest commit of tip that only the old
// history has: a rebase onto the new history from there moves only the
// branch's own commits.
func checkoutsRewriteBase(dir, tip string, against, notOld []string) string {
	offRemote, err := checkoutsRevList(dir, append([]string{tip}, against...))
	if err != nil {
		return ""
	}
	own, err := checkoutsRevList(dir, append([]string{tip}, notOld...))
	if err != nil {
		return ""
	}
	mine := map[string]bool{}
	for _, id := range lines(own) {
		mine[trim(id)] = true
	}
	for _, id := range lines(offRemote) {
		if id = trim(id); id != "" && !mine[id] {
			return id[:min(len(id), 12)]
		}
	}
	return ""
}

// checkoutsWouldOverwrite are the files target tracks and HEAD does not
// that are in the folder (untracked or ignored): `reset --keep` would
// overwrite an ignored one without a word.
func checkoutsWouldOverwrite(dir, target string) []string {
	out, err := checkoutsReadGit(dir, "diff", "--name-only", "-z", "--no-renames", "--diff-filter=A", "HEAD", target)
	if err != nil {
		return nil
	}
	var here []string
	for _, name := range strings.Split(lossy(out), "\x00") {
		if name == "" {
			continue
		}
		if _, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(name))); err == nil {
			here = append(here, name)
		}
	}
	return here
}

// checkoutsSome is up to three names, and how many more.
func checkoutsSome(names []string) string {
	if len(names) <= 3 {
		return strings.Join(names, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(names[:3], ", "), len(names)-3)
}

// checkoutsBundleName is NAME.pre-rewrite-YYYY-MM-DD.bundle beside the
// checkout, as given (~/code/app.pre-rewrite-...); with free, the first
// such name not taken (-2, -3, ...), and the path to write it to.
func checkoutsBundleName(given, dir string, now time.Time, free bool) string {
	shown := strings.TrimRight(given, `/\`)
	if !strings.HasPrefix(shown, "~/") && !filepath.IsAbs(shown) {
		if abs, err := filepath.Abs(dir); err == nil {
			shown = abs
		}
	}
	base := shown + ".pre-rewrite-" + now.Format("2006-01-02")
	if !free {
		return base + ".bundle"
	}
	for n := 1; ; n++ {
		name := base + ".bundle"
		if n > 1 {
			name = fmt.Sprintf("%s-%d.bundle", base, n)
		}
		if _, err := os.Lstat(expandHome(name)); err != nil {
			return name
		}
	}
}

// checkoutsShellWord is s as one word for a POSIX shell, a leading ~/
// left to the shell.
func checkoutsShellWord(s string) string {
	prefix := ""
	if rest, ok := strings.CutPrefix(s, "~/"); ok {
		prefix, s = "~/", rest
	}
	plain := s != ""
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("_./:@%+=,-", c)) {
			plain = false
			break
		}
	}
	if plain {
		return prefix + s
	}
	return prefix + "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// checkoutsFollow follows the rewrite: the bundle first, then the
// checked-out branch with `reset --keep` (it refuses to touch local
// changes), then the other branches. A file the rewritten history no longer
// has stays in the folder when that history ignores it (an .env taken out
// of the history); otherwise it goes, its content in the bundle.
func checkoutsFollow(dir, given, branch string, rw *checkoutsRewrite) error {
	bundle := checkoutsBundleName(given, dir, time.Now(), true)
	if err := checkoutsWriteBundle(dir, expandHome(bundle), rw.oldTips); err != nil {
		rw.Bundle = ""
		return wrap(err, "write the bundle of the old history (nothing was moved)")
	}
	rw.Bundle = bundle
	for _, b := range rw.Branches {
		if b.Branch != branch || b.Action != "follow" {
			continue
		}
		removed, err := checkoutsReadGit(dir, "diff", "--name-only", "-z", "--no-renames", "--diff-filter=D", "HEAD", b.target)
		if err != nil {
			return err
		}
		// The index's file times first, as git status does: a checkout
		// copied or restored from a backup has every file "not uptodate"
		// to reset --keep, though none changed (a copied clone refused).
		// Exit 1 only names files that do differ, which reset --keep then
		// refuses itself.
		_, _ = gitOutput(dir, "update-index", "-q", "--refresh")
		if _, err := gitOutput(dir, "reset", "--quiet", "--keep", b.target); err != nil {
			return wrapf(err, "move %s to %s", b.Branch, b.Upstream)
		}
		kept, err := checkoutsKeepIgnored(dir, b.tip, removed)
		if err != nil {
			return wrap(err, "keep the files the rewritten history ignores")
		}
		for _, name := range strings.Split(lossy(removed), "\x00") {
			if name != "" && !kept[name] {
				rw.Removed = append(rw.Removed, name)
			}
		}
	}
	for _, b := range rw.Branches {
		ref := "refs/heads/" + b.Branch
		switch {
		case b.Branch == branch:
		case b.Action == "follow":
			if _, err := gitOutput(dir, "update-ref", "-m", "gitdcy: follow the rewritten "+b.Upstream, ref, b.target, b.tip); err != nil {
				return wrapf(err, "move %s to %s", b.Branch, b.Upstream)
			}
		case b.Action == "delete":
			if _, err := gitOutput(dir, "update-ref", "-d", ref, b.tip); err != nil {
				return wrapf(err, "delete %s", b.Branch)
			}
		}
	}
	return nil
}

// checkoutsWriteBundle writes every branch and tag and the old tips (under
// refs that exist only while the bundle is written) to path.
func checkoutsWriteBundle(dir, path string, tips []string) error {
	var made []string
	defer func() {
		for _, ref := range made {
			_, _ = gitOutput(dir, "update-ref", "-d", ref)
		}
	}()
	for i, tip := range tips {
		ref := fmt.Sprintf("%s%d", checkoutsTempRefs, i+1)
		if _, err := gitOutput(dir, "update-ref", ref, tip, ""); err == nil {
			made = append(made, ref)
		}
	}
	_, err := gitOutput(dir, "bundle", "create", path, "--branches", "--tags", "--glob="+checkoutsTempRefs+"*")
	return err
}

// checkoutsKeepIgnored puts back, untracked, the removed files (NUL
// separated) that the checkout now ignores, from the old commit.
func checkoutsKeepIgnored(dir, old string, removed []byte) (map[string]bool, error) {
	kept := map[string]bool{}
	if len(removed) == 0 {
		return kept, nil
	}
	cmd := withStdin(readingGitCommand(dir, "check-ignore", "--stdin", "-z"), string(removed))
	out, err := gitCommandOutput(cmd)
	if err != nil {
		return nil, err
	}
	if code, ok := out.code(); !ok || code > 1 {
		return nil, errf("%s", commandError("git check-ignore", out))
	}
	var names []string
	for _, name := range strings.Split(lossy(out.Stdout), "\x00") {
		if name != "" {
			kept[name] = true
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return kept, nil
	}
	list := strings.Join(names, "\x00") + "\x00"
	for _, args := range [][]string{
		{"checkout", "--quiet", old, "--pathspec-from-file=-", "--pathspec-file-nul"},
		{"rm", "--quiet", "--cached", "--pathspec-from-file=-", "--pathspec-file-nul"},
	} {
		cmd := withStdin(gitCommand(dir, args...), list)
		setEnv(cmd, "GIT_LITERAL_PATHSPECS", "1")
		if _, err := runGit(cmd); err != nil {
			return nil, err
		}
	}
	return kept, nil
}

// checkoutsOldRefs are the refs that hold an old tip and that following
// does not move or delete.
func checkoutsOldRefs(dir string, rw *checkoutsRewrite) []string {
	acted := map[string]bool{}
	for _, b := range rw.Branches {
		if b.Action != "keep" {
			acted["refs/heads/"+b.Branch] = true
		}
	}
	args := []string{"for-each-ref", "--format=%(refname)"}
	for _, tip := range rw.oldTips {
		args = append(args, "--contains", tip)
	}
	refs := []string{}
	out, err := checkoutsReadText(dir, args...)
	if err != nil {
		return refs
	}
	for _, ref := range lines(out) {
		if ref = trim(ref); ref != "" && !acted[ref] && !strings.HasPrefix(ref, checkoutsTempRefs) {
			refs = append(refs, ref)
		}
	}
	return refs
}
