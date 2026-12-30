package main

// `gitdcy rules scan`: every checkout on the device against the rules, read
// only. Per checkout: which rule applies and where it lets the repository
// go, the remotes that rule forbids (a self-hosted-only repository with a
// public remote), whether git runs the push check there, personal data in
// what already reached a remote (only the commits not read before:
// pushed.go), and the reminders about work left lying around (hygiene.go).

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	// scanSince is how far back pushed commits are read for personal data
	// without --since.
	scanSince = "7 days ago"
	// scanAll is --since for everything that reached a remote.
	scanAll = "all"
	// scanWorkers is how many checkouts are read at the same time.
	scanWorkers   = 8
	scanGHTimeout = 20 * time.Second
)

// CheckoutScan is one checkout against the rules.
type CheckoutScan struct {
	// As given (~/code/app stays ~/code/app).
	Path string `json:"path"`
	// ok, missing or error.
	State  string `json:"state"`
	Detail string `json:"detail"`
	// Its top folder.
	Repository string      `json:"repository"`
	Rule       *string     `json:"rule"`
	Source     *RuleSource `json:"source"`
	// Where the rule lets it go, in words.
	Push *string `json:"push"`
	// Rules that all match it: its pushes are refused until one is left.
	Conflicts []string      `json:"conflicts"`
	Remotes   []RemoteState `json:"remotes"`
	// The remotes its rule does not allow: a push there is refused.
	Forbidden []RemoteState `json:"forbidden"`
	// The pre-push hook, for a checkout with a rule.
	Hook *HookState `json:"hook"`
	// Commits that reached a remote since `since`, read for personal data.
	PushedCommits  int       `json:"pushed_commits"`
	PushedFindings []Finding `json:"pushed_findings"`
	Reviewed       []Finding `json:"reviewed_findings,omitempty"`
	// Why its commits on a remote were not read: nothing was ever pushed
	// from this checkout, so they are someone else's, fetched (a clone of
	// another person's project); null when they were read.
	PushedOff *string `json:"pushed_off"`
	// The reminders; null when they are off for it (hygiene_off says why).
	Hygiene    *Hygiene `json:"hygiene"`
	HygieneOff *string  `json:"hygiene_off"`
	// With --mirrors and GitHub asked: public, private or internal (as GitHub
	// says, lower case), and whether it is a fork (only the owner's own
	// commits read). Fork is also true for a checkout detected as a fork of
	// someone else's repository. Absent otherwise.
	Visibility string `json:"visibility,omitempty"`
	Fork       *bool  `json:"fork,omitempty"`
}

// ScanReport is every checkout against the rules file.
type ScanReport struct {
	RulesFile      string `json:"rules_file"`
	RulesFileFound bool   `json:"rules_file_found"`
	// What already reached a remote is read from this on (git's --since;
	// "all": all of it).
	Since string `json:"since"`
	// With --mirrors, the folder whose bare repositories were read: each
	// is an entry of checkouts, with no rule and no reminders.
	Mirrors *string `json:"mirrors,omitempty"`
	// What the scan could not read as it would have, one line each (no
	// tailscale here, so no tailnet addresses; gh not asked); absent when
	// nothing.
	Detail string `json:"detail,omitempty"`
	// The [hygiene] settings; null when the rules file has none (no
	// reminders).
	Hygiene *HygieneRules `json:"hygiene"`
	// GitHub's open pull requests for the scan as a whole: known, unknown
	// (gh could not be asked, pull_requests_detail says why, and each
	// checkout on GitHub has a pull-requests-unknown reminder) or not-asked
	// (no reminders, or no checkout on GitHub).
	PullRequests       string `json:"pull_requests"`
	PullRequestsDetail string `json:"pull_requests_detail,omitempty"`
	// Hosts whose fetches were refused for want of credentials (by
	// `gitdcy checkouts`), each said once; empty when none.
	FetchRefused []FetchRefused `json:"fetch_refused"`
	// How many personal words and allowed addresses are read for (the
	// words are not shown).
	PersonalWords    int `json:"personal_words"`
	AllowedAddresses int `json:"allowed_addresses"`
	// How many words commit messages are read for.
	MessageWords int `json:"message_words"`
	// Who may author and commit a push (the rules file's identities; a
	// [[repo]] may hold its own); empty: no identity check. Read on a
	// push only, never on what already reached a remote.
	AllowedIdentities []string       `json:"allowed_identities"`
	Checkouts         []CheckoutScan `json:"checkouts"`
}

// scanSinceText is the --since git reads: git reads a bare date as that day
// at the current time; a day means from its start.
func scanSinceText(since *string) string {
	if since == nil || trim(*since) == "" {
		return scanSince
	}
	day := trim(*since)
	if strings.EqualFold(day, scanAll) {
		return scanAll
	}
	if len(day) == 10 && strings.Trim(day, "0123456789-") == "" {
		return day + " 00:00"
	}
	return day
}

// scanParallel is items through f, with up to eight at a time, in order.
func scanParallel[T, U any](items []T, f func(T) U) []U {
	out := make([]U, len(items))
	if len(items) == 0 {
		return out
	}
	size := (len(items) + scanWorkers - 1) / scanWorkers
	var wg sync.WaitGroup
	for start := 0; start < len(items); start += size {
		end := min(start+size, len(items))
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := start; i < end; i++ {
				out[i] = f(items[i])
			}
		}()
	}
	wg.Wait()
	return out
}

func scanFirstLine(text string) string {
	if first := lines(text); len(first) > 0 {
		return trim(first[0])
	}
	return trim(text)
}

// scanRead is one checkout's rules report, or why it could not be read;
// nil when it is no checkout.
type scanRead struct {
	report *RulesReport
	err    string
}

// scanURLs is the checkout's remote URLs, push and fetch, as configured
// (as the push check reads them).
func scanURLs(report *RulesReport) []string {
	var urls []string
	if report.repo != nil {
		for _, remote := range report.repo.remotes {
			urls = append(urls, remote.urls...)
		}
		return urls
	}
	for _, remote := range report.Remotes {
		if remote.URL != nil {
			urls = append(urls, *remote.URL)
		}
	}
	return urls
}

// scanOwnURLs is the URLs of the remotes something was pushed to from this
// checkout: its own repositories, the ones whose open pull requests are
// asked for (a fork's upstream, or a clone of another person's project,
// is not).
func scanOwnURLs(report *RulesReport) []string {
	if report.repo == nil || report.repo.gitDir == "" {
		return scanURLs(report)
	}
	pushed := pushedRemotes(report.repo.gitDir)
	var urls []string
	for _, remote := range report.repo.remotes {
		if pushed[remote.name] {
			urls = append(urls, remote.urls...)
		}
	}
	return urls
}

// FetchRefused is a host this device's fetches are refused by for want of
// credentials: its checkouts' remote-tracking refs are as old as their last
// good fetch.
type FetchRefused struct {
	Host string `json:"host"`
	// When the last fetch was refused (Unix seconds), and what git said.
	At    int64  `json:"at"`
	Error string `json:"error"`
	// The oldest last good fetch among its checkouts (Unix seconds); null
	// when one never fetched.
	Since *int64 `json:"since"`
	// How many checkouts' remote state was not judged for it.
	Checkouts int `json:"checkouts"`
}

// rulesScan reads every checkout in paths against the rules file at
// rulesPath. gh is the program asked for open pull requests (gh on the
// PATH).
func rulesScan(rulesPath string, paths []string, since *string, gitdcy, gh string) (*ScanReport, error) {
	file, err := readRules(rulesPath)
	if err != nil {
		return nil, err
	}
	sinceText := scanSinceText(since)
	var rules *HygieneRules
	config := personalConfig{}
	identities := []string{}
	if file != nil {
		rules = file.Hygiene
		config = personalConfig{words: file.Personal, allow: file.Allow, messageWords: file.MessageWords, rulesFileAllow: file.ruleAllows()}
		identities = append(identities, file.Identities...)
	}
	reads := scanParallel(paths, func(given string) *scanRead {
		dir := expandHome(given)
		if _, err := os.Stat(joinPath(dir, ".git")); err != nil {
			return nil
		}
		report, err := rulesReport(rulesPath, dir, gitdcy)
		if err != nil {
			return &scanRead{err: scanFirstLine(chainText(err))}
		}
		return &scanRead{report: report}
	})
	// One question to GitHub per owner, for every checkout the reminders
	// are for.
	var owners []string
	if rules != nil {
		set := map[string]bool{}
		for _, read := range reads {
			if read == nil || read.report == nil {
				continue
			}
			if _, skipped := rules.skippedBy(scanURLs(read.report)); skipped {
				continue
			}
			if _, skipped := rules.skippedFolder(read.report.Repository); skipped {
				continue
			}
			if repo, ok := githubRepository(scanOwnURLs(read.report)); ok {
				if owner, _, ok := splitOnce(repo, "/"); ok {
					set[owner] = true
				}
			}
		}
		owners = sortedKeys(set)
	}
	github := hygUnknown("not asked")
	if len(owners) > 0 {
		github = hygAsk(gh, owners, nil, scanGHTimeout)
	}
	pullRequests, detail := "not-asked", ""
	if len(owners) > 0 {
		pullRequests = "known"
		if why, failed := github.failure(); failed {
			pullRequests, detail = "unknown", why
		}
	}
	type job struct {
		given string
		read  *scanRead
	}
	jobs := make([]job, len(paths))
	for i := range paths {
		jobs[i] = job{paths[i], reads[i]}
	}
	refusals := fetchFailLoad(fetchFailPath())
	cachePath := pushedPath()
	cache := pushedLoad(cachePath)
	base := pushedBase(rulesPath)
	reviews := historyReviews()
	ownerIdentities := mirrorsIdentities(file)
	ownerGitHub := scanGitHubLogins(ownerIdentities)
	type done struct {
		found CheckoutScan
		// What to keep of its pushed commits, by cache key; nil when they
		// were not read.
		kept map[string]*pushedRead
	}
	results := scanParallel(jobs, func(j job) done {
		found := CheckoutScan{Path: j.given}
		switch {
		case j.read == nil:
			found.State = "missing"
			found.Detail = "no folder at that path"
			if rulesIsDir(expandHome(j.given)) {
				found.Detail = "not a git checkout at that path"
			}
			return done{found, nil}
		case j.read.report == nil:
			found.State, found.Detail = "error", j.read.err
			return done{found, nil}
		}
		report := j.read.report
		found.State = "ok"
		found.Repository = report.Repository
		if report.Rule != nil {
			name := report.Rule.Name
			found.Rule = &name
			hook := report.Hook
			found.Hook = &hook
		}
		found.Source, found.Push, found.Conflicts = report.Source, report.Push, report.Conflicts
		for _, remote := range report.Remotes {
			if !remote.Allowed && remote.URL != nil {
				found.Forbidden = append(found.Forbidden, remote)
			}
		}
		found.Remotes = report.Remotes
		root := report.Repository
		config := config
		config.rulesFile = personalRulesFile(rulesPath, root)
		// A rule's own allow adds to the file's, for its repository alone,
		// as the push check reads it (a fork's upstream author, allowed for
		// that fork, was still named in every scan).
		if report.Rule != nil && len(report.Rule.Allow) > 0 {
			config.allow = append(append([]string{}, config.allow...), report.Rule.Allow...)
		}
		allowed := personalOwnIdentities(root, config.allow)
		kept := map[string]*pushedRead{}
		var pushed map[string]bool
		if report.repo.gitDir != "" {
			pushed = pushedRemotes(report.repo.gitDir)
		}
		if report.repo.gitDir != "" && len(pushed) == 0 {
			off := "nothing was pushed from this checkout, so what is on its remotes came by fetch, someone else's"
			found.PushedOff = &off
		} else {
			var selfhosted []string
			if file != nil {
				selfhosted = file.Selfhosted
			}
			filters := scanForkFilters(report, pushed, selfhosted, ownerIdentities, ownerGitHub)
			scanBase := base
			if len(filters) > 0 {
				fork := true
				found.Fork = &fork
				scanBase += "\x00fork\x00" + strings.Join(filters[0], "\x00")
			}
			against := pushedAgainst(scanBase, allowed)
			commits, findings, read, err := pushedScan(root, []string{"--remotes"}, filters, sinceText, config, allowed, against, cache.Checkouts[root])
			if err != nil {
				found.State = "error"
				found.Detail = "what reached a remote could not be read: " + scanFirstLine(chainText(err))
			} else {
				found.PushedCommits, found.PushedFindings = commits, findings
				kept[root] = read
			}
			if file != nil {
				outside, err := scanOutside(root, report.repo.remotes, file.Selfhosted, file.Outside, report.Rule.servesPublic(), filters, sinceText, config.rulesFile, allowed, against, cache.Checkouts, kept)
				if err != nil {
					found.State = "error"
					msg := "what reached a public remote could not be read: " + scanFirstLine(chainText(err))
					if found.Detail != "" {
						found.Detail += "; " + msg
					} else {
						found.Detail = msg
					}
				} else {
					for _, f := range outside {
						if f.Kind == findingHomePath && f.ReviewID != "" && strings.TrimSpace(reviews[f.ReviewID]) != "" {
							found.Reviewed = append(found.Reviewed, f)
						} else {
							found.PushedFindings = append(found.PushedFindings, f)
						}
					}
				}
			}
		}
		urls := scanURLs(report)
		if rules == nil {
			off := "the rules file has no [hygiene] table"
			found.HygieneOff = &off
		} else if prefix, skipped := rules.skippedBy(urls); skipped {
			off := "keeps its own rules: its remote starts with " + prefix + " ([hygiene] skip)"
			found.HygieneOff = &off
		} else if name, skipped := rules.skippedFolder(root); skipped {
			off := "a copy kept as it was: it lies under a folder named " + name + " ([hygiene] skip_folders)"
			found.HygieneOff = &off
		} else if hygEmpty(root) {
			off := "an empty checkout: no commit and no file"
			found.HygieneOff = &off
		} else {
			own := scanOwnURLs(report)
			h := hygRead(report.repo, *rules, own, github, nil, false)
			if _, onGitHub := githubRepository(urls); onGitHub && h.PullRequests.State == "not-asked" {
				h.PullRequests.Detail = "nothing was pushed to its GitHub remote from here: someone else's repository, not asked"
			}
			if host, _, refused := refusals.refusing(urls); refused {
				hygStale(&h, host)
			}
			found.Hygiene = &h
		}
		return done{found, kept}
	})
	checkouts := make([]CheckoutScan, len(results))
	for i, r := range results {
		checkouts[i] = r.found
		for key, read := range r.kept {
			cache.Checkouts[key] = read
		}
	}
	scanForget(cache)
	pushedSave(cachePath, cache)
	return &ScanReport{
		Detail:             scanDetail(file != nil),
		FetchRefused:       scanFetchRefused(refusals, checkouts),
		RulesFile:          rulesPath,
		RulesFileFound:     file != nil,
		Since:              sinceText,
		Hygiene:            rules,
		PullRequests:       pullRequests,
		PullRequestsDetail: detail,
		PersonalWords:      len(config.words),
		AllowedAddresses:   len(config.allow),
		MessageWords:       len(config.messageWords),
		AllowedIdentities:  identities,
		Checkouts:          checkouts,
	}, nil
}

// scanForget drops what the cache keeps for checkouts (and mirrors) that
// are gone.
func scanForget(cache *pushedCache) {
	for key := range cache.Checkouts {
		root, _, _ := strings.Cut(key, "\x00")
		if _, err := os.Stat(root); errors.Is(err, fs.ErrNotExist) {
			delete(cache.Checkouts, key)
		}
	}
}

// scanFetchRefused is each refusing host with the checkouts it left stale,
// by host.
func scanFetchRefused(refusals *fetchFailures, checkouts []CheckoutScan) []FetchRefused {
	byHost := map[string]*FetchRefused{}
	for _, c := range checkouts {
		if c.Hygiene == nil || c.Hygiene.StaleRemote == nil {
			continue
		}
		host := *c.Hygiene.StaleRemote
		r, ok := byHost[host]
		if !ok {
			failure := refusals.Hosts[host]
			r = &FetchRefused{Host: host, At: failure.At, Error: failure.Error}
			byHost[host] = r
		}
		r.Checkouts++
		if at := c.Hygiene.FetchedAt; at != nil && (r.Since == nil || *at < *r.Since) {
			since := *at
			r.Since = &since
		}
	}
	list := []FetchRefused{}
	for _, host := range sortedKeys(byHost) {
		list = append(list, *byHost[host])
	}
	return list
}

// scanStaleText is what a refusing host leaves stale, in words.
func scanStaleText(f FetchRefused) string {
	since := "never fetched"
	if f.Since != nil {
		since = "as of " + time.Unix(*f.Since, 0).UTC().Format("2006-01-02")
	}
	return fmt.Sprintf("the remote refs of %d checkout(s) are %s, so pulls, pushes and merges against them are not judged (give this device a login for it, then gitdcy checkouts)", f.Checkouts, since)
}

// scanRemoteTarget is a remote URL's canonical host and owner (first path
// segment), resolving SSH aliases as remoteAllowed does; false for a local
// path or a URL without a host and path.
func scanRemoteTarget(url string) (host, owner string, ok bool) {
	if isLocal(url) {
		return "", "", false
	}
	norm := normalizeURL(url)
	h, rest, found := strings.Cut(norm, "/")
	if !found || h == "" || rest == "" {
		return "", "", false
	}
	if rulesSSH(url) {
		if real, resolved := sshHostname(h); resolved && real != "" {
			h = real
		}
	}
	if o, _, hasRepo := strings.Cut(rest, "/"); hasRepo {
		return h, o, true
	}
	return h, "", true
}

// scanGitHubLogins is the GitHub account names named by GitHub no-reply
// addresses in addresses.
func scanGitHubLogins(addresses []string) map[string]bool {
	logins := map[string]bool{}
	for _, address := range addresses {
		local, ok := strings.CutSuffix(strings.ToLower(trim(address)), "@users.noreply.github.com")
		if !ok {
			continue
		}
		if _, login, hasID := strings.Cut(local, "+"); hasID {
			local = login
		}
		if local != "" {
			logins[local] = true
		}
	}
	return logins
}

// scanCheckoutIdentities is base plus every effective user.email configured
// for the checkout at root (including conditional includes), without
// mirrorsShared.
func scanCheckoutIdentities(root string, base []string) []string {
	out, err := gitOutput(root, "config", "--includes", "--get-all", "user.email")
	if err != nil {
		return base
	}
	list := append([]string{}, base...)
	for _, line := range lines(out) {
		address := strings.ToLower(trim(line))
		if address != "" && !contains(mirrorsShared, address) && !contains(list, address) {
			list = append(list, address)
		}
	}
	return list
}

// scanRemoteRoots returns the root commit IDs reachable from remote's fetched
// remote-tracking refs. Returns nil when the remote has no fetched refs or git
// fails.
func scanRemoteRoots(root, remote string) map[string]bool {
	out, err := gitOutput(root, "for-each-ref", "--format=%(objectname)", "refs/remotes/"+remote+"/")
	if err != nil {
		return nil
	}
	var refs []string
	for _, line := range lines(out) {
		if id := trim(line); id != "" {
			refs = append(refs, id)
		}
	}
	if len(refs) == 0 {
		return nil
	}
	cmd := gitCommand(root, "rev-list", "--max-parents=0", "--stdin")
	cmd.Stdin = strings.NewReader(strings.Join(refs, "\n") + "\n")
	res, err := runGit(cmd)
	if err != nil {
		return nil
	}
	roots := map[string]bool{}
	for _, line := range lines(lossy(res.Stdout)) {
		if id := trim(line); id != "" {
			roots[id] = true
		}
	}
	return roots
}

// scanForkFilters returns author filters for a checkout that is a fork of
// someone else's repository: no rule matches it (nor conflicts on it),
// something was pushed to at least one remote from here, and another remote
// not pushed from here points to a non-self-hosted repository under a
// different host or owner with fetched refs that share history with a pushed
// remote. In that checkout only commits authored by the owner's own identities
// are read, as rulesScanMirrors does for GitHub forks; nil otherwise (every
// commit is read as before).
func scanForkFilters(report *RulesReport, pushed map[string]bool, selfhosted, baseIdentities []string, ownerGitHub map[string]bool) [][]string {
	if report.Rule != nil || len(report.Conflicts) > 0 || report.repo == nil || report.repo.gitDir == "" || len(pushed) == 0 {
		return nil
	}
	type target struct{ host, owner string }
	pushedTargets := map[target]bool{}
	pushedOwners := map[string]bool{}
	var pushedNames []string
	githubOwner := ""
	hasPushed, hasOther := false, false
	for _, r := range report.repo.remotes {
		if pushed[r.name] {
			hasPushed = true
			pushedNames = append(pushedNames, r.name)
			for _, u := range r.urls {
				if h, o, ok := scanRemoteTarget(u); ok {
					pushedTargets[target{h, o}] = true
					if o != "" {
						pushedOwners[o] = true
					}
					if h == "github.com" && o != "" && (githubOwner == "" || r.name == "origin") {
						githubOwner = o
					}
				}
			}
		} else {
			hasOther = true
		}
	}
	if !hasPushed || !hasOther {
		return nil
	}
	var pushedRoots map[string]bool
	rootsLoaded := false
	isFork := false
	for _, r := range report.repo.remotes {
		if pushed[r.name] {
			continue
		}
		candidate := false
		for _, u := range r.urls {
			if remoteSelfhosted(u, selfhosted) {
				continue
			}
			h, o, ok := scanRemoteTarget(u)
			if !ok {
				continue
			}
			if pushedTargets[target{h, o}] {
				continue
			}
			if o != "" && pushedOwners[o] {
				continue
			}
			if h == "github.com" && o != "" && ownerGitHub[o] {
				continue
			}
			candidate = true
			break
		}
		if !candidate {
			continue
		}
		if !rootsLoaded {
			rootsLoaded = true
			pushedRoots = map[string]bool{}
			for _, name := range pushedNames {
				for id := range scanRemoteRoots(report.repo.root, name) {
					pushedRoots[id] = true
				}
			}
		}
		if len(pushedRoots) == 0 {
			break
		}
		for id := range scanRemoteRoots(report.repo.root, r.name) {
			if pushedRoots[id] {
				isFork = true
				break
			}
		}
		if isFork {
			break
		}
	}
	if !isFork {
		return nil
	}
	return mirrorsFilters(scanCheckoutIdentities(report.repo.root, baseIdentities), githubOwner)
}

// scanOutside reads the commits on the checkout's remotes that are not on
// a self-hosted host (every remote, when its rule serves a public site) for
// the outside words and for the shapes in patterns.go, from since on, each remote for the words outsideWordsFor
// gives it (remotes given the same words are read together). Only those
// findings are reported here: the pass over every remote finds the rest.
// Each group's commits go through the cache as the pass over every remote
// does (cache, under the checkout's top folder and the group's words); what
// to keep is added to kept.
func scanOutside(root string, remotes []rulesRemote, selfhosted, outside []string, public bool, filters [][]string, since, rulesFile string, allowed map[string]bool, against string, cache, kept map[string]*pushedRead) ([]Finding, error) {
	var keys []string
	groups := map[string][]string{}
	words := map[string][]string{}
	for _, remote := range remotes {
		for _, url := range remote.pushTargets() {
			if url == "" || !public && remoteSelfhosted(url, selfhosted) {
				continue
			}
			w := outsideWordsFor(outside, url)
			key := strings.Join(w, "\x00")
			if _, ok := groups[key]; !ok {
				keys = append(keys, key)
				words[key] = w
			}
			ref := "--remotes=" + remote.name
			if !contains(groups[key], ref) {
				groups[key] = append(groups[key], ref)
			}
		}
	}
	var findings []Finding
	seen := map[Finding]bool{}
	for _, key := range keys {
		sum := sha256.Sum256([]byte(key))
		at := root + "\x00outside\x00" + hex.EncodeToString(sum[:8])
		var scope []string
		for _, r := range remotes {
			scope = append(scope, r.name)
			scope = append(scope, r.pushTargets()...)
		}
		config := personalConfig{wholeWords: words[key], patterns: true, rulesFile: rulesFile, reviewScope: strings.Join(scope, "\x00")}
		_, found, read, err := pushedScan(root, groups[key], filters, since, config, allowed, against, cache[at])
		if err != nil {
			return nil, err
		}
		kept[at] = read
		for _, f := range scanOutsideKinds(found) {
			if !seen[f] {
				seen[f] = true
				findings = append(findings, f)
			}
		}
	}
	return findings, nil
}

// scanOutsideKinds is the findings only a read for what leaves the
// self-hosted hosts makes: the outside words and the shapes.
func scanOutsideKinds(found []Finding) []Finding {
	var out []Finding
	for _, f := range found {
		switch f.Kind {
		case findingPersonalWord, findingHomePath, findingTailnet, findingIBAN:
			out = append(out, f)
		}
	}
	return out
}

// scanMirrorOff is why a mirror has no reminders.
const scanMirrorOff = "a bare mirror: no work tree, so no reminders"

// scanDetail is what a scan says of itself: tailnet addresses not read for
// want of tailscale (only when there is a rules file: without one nothing
// is read for them anyway).
func scanDetail(rules bool, more ...string) string {
	var out []string
	if t := tailnetCurrent(); rules && !t.known {
		out = append(out, t.detail)
	}
	for _, line := range more {
		if line != "" {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}

// rulesScanMirrors reads every bare repository directly in dir (NAME.git)
// against the rules file at rulesPath, read only: all its branches and tags,
// as published to the URL its config names for a remote (origin first), else
// publishedAt followed by its name (without .git), else to a host that is
// not self-hosted (read for everything; its name still counts as its own).
// The whole history by default; since narrows it. Nothing is written in
// dir: what was read is kept in the user's cache folder.
//
// With a GitHub owner (githubOwner, else dir's name after github-), gh is
// asked once for the owner's repositories: a private one is read as one on a
// self-hosted host, and of a fork only the commits one of the owner's own
// identities authored or committed are read.
func rulesScanMirrors(rulesPath, dir string, since, publishedAt, githubOwner *string, gh string) (*ScanReport, error) {
	file, err := readRules(rulesPath)
	if err != nil {
		return nil, err
	}
	sinceText := scanAll
	if since != nil {
		sinceText = scanSinceText(since)
	}
	dir = expandHome(dir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, wrap(err, "reading the mirrors in "+dir)
	}
	var paths []string
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".git") && rulesIsDir(joinPath(dir, entry.Name())) {
			paths = append(paths, joinPath(dir, entry.Name()))
		}
	}
	config := personalConfig{}
	var selfhosted, outside []string
	if file != nil {
		config = personalConfig{words: file.Personal, allow: file.Allow, messageWords: file.MessageWords, rulesFileAllow: file.ruleAllows()}
		selfhosted, outside = file.Selfhosted, file.Outside
	}
	var github *mirrorsGitHub
	var forkFilters [][]string
	forkKey := ""
	if owner := mirrorsOwner(githubOwner, dir); owner != "" && len(paths) > 0 {
		github = mirrorsAsk(gh, owner)
		filters := mirrorsFilters(mirrorsIdentities(file), owner)
		if len(filters) > 0 {
			forkFilters = filters
			forkKey = strings.Join(filters[0], "\x00")
		}
	}
	cachePath := pushedPath()
	cache := pushedLoad(cachePath)
	base := pushedBase(rulesPath)
	type done struct {
		found CheckoutScan
		key   string
		kept  *pushedRead
	}
	results := scanParallel(paths, func(path string) done {
		found := CheckoutScan{Path: path, Repository: path, State: "ok"}
		off := scanMirrorOff
		found.HygieneOff = &off
		name := strings.TrimSuffix(filepath.Base(path), ".git")
		url, known := scanMirrorURL(path)
		if !known && publishedAt != nil && trim(*publishedAt) != "" {
			url, known = trim(*publishedAt)+name, true
		}
		repo, listed := github.repo(name)
		if !known && listed {
			url, known = "https://github.com/"+github.owner+"/"+repo.Name, true
		}
		private := false
		var filters [][]string
		if listed {
			found.Visibility = strings.ToLower(repo.Visibility)
			fork := repo.IsFork
			found.Fork = &fork
			// Internal is seen by the organization's members alone: not
			// published either.
			private = found.Visibility == "private" || found.Visibility == "internal"
			if fork {
				filters = forkFilters
			}
		}
		config := config
		config.rulesFile = personalRulesFile(rulesPath, path)
		// A mirror's own rule (by its first commit or remotes, as a
		// checkout's) adds its allow to the file's, for that mirror alone;
		// one that serves a public site is read as public, private or not.
		public := false
		if file != nil {
			if local, err := rulesOpen(path); err == nil {
				for _, rule := range file.Repos {
					if len(rulesMatches(rule, local)) > 0 {
						if len(rule.Allow) > 0 {
							config.allow = append(append([]string{}, config.allow...), rule.Allow...)
						}
						public = rule.ServesPublic
						break
					}
				}
			}
		}
		if public {
			private = false
		}
		outsideURL := name
		if known {
			shown := normalizeURL(url)
			found.Remotes = []RemoteState{{Name: "origin", URL: &shown, Allowed: true}}
			outsideURL = url
		} else {
			found.Detail = "its config names no remote URL: read as published to a host that is not self-hosted (--published-at names where)"
		}
		if file != nil && (public || !private && (!known || !remoteSelfhosted(url, selfhosted))) {
			config.wholeWords = outsideWordsFor(outside, outsideURL)
			config.patterns = true
		}
		var notes []string
		if private {
			notes = append(notes, "private on GitHub: read as on a self-hosted host")
		}
		if public {
			notes = append(notes, "serves a public site: read as public")
		}
		if filters != nil {
			notes = append(notes, "a fork on GitHub: only the owner's own commits are read")
		}
		if len(notes) > 0 && found.Detail == "" {
			found.Detail = strings.Join(notes, "; ")
		}
		allowed := personalOwnIdentities(path, config.allow)
		key := personalResolve(path) + "\x00mirror"
		against := base + "\x00mirror\x00" + outsideURL
		if private {
			against += "\x00private"
		}
		if filters != nil {
			key += "\x00fork"
			against += "\x00fork\x00" + forkKey
		}
		commits, findings, read, err := pushedScan(path, []string{"--branches", "--tags"}, filters, sinceText, config, allowed, pushedAgainst(against, allowed), cache.Checkouts[key])
		if err != nil {
			found.State, found.Detail = "error", "could not be read: "+scanFirstLine(chainText(err))
			return done{found, key, nil}
		}
		found.PushedCommits, found.PushedFindings = commits, findings
		return done{found, key, read}
	})
	checkouts := make([]CheckoutScan, len(results))
	for i, r := range results {
		checkouts[i] = r.found
		if r.kept != nil {
			cache.Checkouts[r.key] = r.kept
		}
	}
	scanForget(cache)
	pushedSave(cachePath, cache)
	identities := []string{}
	if file != nil {
		identities = append(identities, file.Identities...)
	}
	ghDetail := ""
	if github != nil {
		ghDetail = github.detail
	}
	return &ScanReport{
		Detail:            scanDetail(file != nil, ghDetail),
		FetchRefused:      []FetchRefused{},
		RulesFile:         rulesPath,
		RulesFileFound:    file != nil,
		Since:             sinceText,
		Mirrors:           &dir,
		PullRequests:      "not-asked",
		PersonalWords:     len(config.words),
		AllowedAddresses:  len(config.allow),
		MessageWords:      len(config.messageWords),
		AllowedIdentities: identities,
		Checkouts:         checkouts,
	}, nil
}

// scanMirrorURL is the URL the bare repository at path names for a remote
// in its own config file (origin first, else the first one), and whether it
// names one.
func scanMirrorURL(path string) (string, bool) {
	out, err := gitOutput(path, "config", "--file", joinPath(path, "config"), "--get-regexp", `^remote\..*\.url$`)
	if err != nil {
		return "", false
	}
	first := ""
	for _, line := range lines(out) {
		key, value, ok := strings.Cut(trim(line), " ")
		if !ok || trim(value) == "" {
			continue
		}
		if key == "remote.origin.url" {
			return trim(value), true
		}
		if first == "" {
			first = trim(value)
		}
	}
	return first, first != ""
}

// Only the user's config folder can supply reviews. Unreadable or invalid
// records leave every finding active. Neither push checks nor mirrors use them.
func historyReviews() map[string]string {
	dir, err := configDir()
	if err != nil {
		return nil
	}
	raw, err := os.ReadFile(filepath.Join(dir, "history-reviews.json"))
	var reviews map[string]string
	if err != nil || json.Unmarshal(raw, &reviews) != nil {
		return nil
	}
	return reviews
}
