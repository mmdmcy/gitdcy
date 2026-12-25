package main

import (
	"reflect"
	"testing"
)

func TestScanABareDayIsReadFromItsStart(t *testing.T) {
	day, ago := "2026-10-24", "3 days ago"
	if got := scanSinceText(&day); got != "2026-10-24 00:00" {
		t.Errorf("got %q", got)
	}
	if got := scanSinceText(&ago); got != ago {
		t.Errorf("got %q", got)
	}
	if got := scanSinceText(nil); got != scanSince {
		t.Errorf("got %q", got)
	}
}

func TestScanWorkIsSpreadAndKeptInOrder(t *testing.T) {
	items := make([]int, 20)
	want := make([]int, 20)
	for i := range items {
		items[i], want[i] = i, i*2
	}
	if got := scanParallel(items, func(n int) int { return n * 2 }); !reflect.DeepEqual(got, want) {
		t.Errorf("got %v", got)
	}
	if got := scanParallel([]int{}, func(n int) int { return n }); len(got) != 0 {
		t.Errorf("got %v", got)
	}
}

func TestScanRemoteTargetAndGitHubLogins(t *testing.T) {
	for _, c := range []struct {
		url         string
		host, owner string
		ok          bool
	}{
		{"https://github.com/Alice/Project.git", "github.com", "alice", true},
		{"https://gitlab.com/Group/Sub/Repo.git", "gitlab.com", "group", true},
		{"https://git.example.org/project.git", "git.example.org", "", true},
		{"../local-forge.git", "", "", false},
		{"/srv/repos/app.git", "", "", false},
	} {
		h, o, ok := scanRemoteTarget(c.url)
		if h != c.host || o != c.owner || ok != c.ok {
			t.Errorf("%q: got (%q, %q, %v), want (%q, %q, %v)", c.url, h, o, ok, c.host, c.owner, c.ok)
		}
	}
	logins := scanGitHubLogins([]string{
		"Alice@users.noreply.github.com",
		"123456+Bob@users.noreply.github.com",
		"carol@example.com",
	})
	want := map[string]bool{"alice": true, "bob": true}
	if !reflect.DeepEqual(logins, want) {
		t.Errorf("logins: got %v, want %v", logins, want)
	}
	if got := mirrorsFilters(nil, ""); got != nil {
		t.Errorf("empty mirrorsFilters: got %v, want nil", got)
	}
}
