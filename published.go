package main

// What the remote a push goes to has already, so the push check does not
// read it again: the commits its own remote-tracking refs reach.

import (
	"strings"
)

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
