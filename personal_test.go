package main

import (
	"reflect"
	"testing"
)

// personalAt puts an address together, so this file holds none itself (the
// check reads it too when it is pushed).
func personalAt(local, domain string) string { return local + "@" + domain }

func TestPersonalConsumerAddressesAndWordsAreFoundMasked(t *testing.T) {
	me, someone, proton := personalAt("me", "gmail.com"), personalAt("Someone", "Gmail.com"), personalAt("x", "proton.me")
	allowed := map[string]bool{me: true}
	words := []string{"Jane Doe"}
	got := personalIn("signed in as "+someone+", plan on "+proton+".", words, allowed)
	want := []personalFound{{findingConsumerAddress, "s…@gmail.com"}, {findingConsumerAddress, "x…@proton.me"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	got = personalIn("met jane doe gisteren", words, allowed)
	want = []personalFound{{findingPersonalWord, "j… (word 1 of the personal list)"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestPersonalOwnIdentityCompanyAddressesAndHandlesAreNotFound(t *testing.T) {
	me := personalAt("me", "gmail.com")
	allowed := map[string]bool{me: true}
	words := []string{"Jane Doe"}
	for _, line := range []string{
		"author " + me,
		personalAt("info", "example.com") + " and " + personalAt("noreply", "github.com"),
		"a lone @ sign and @handle",
	} {
		if got := personalIn(line, words, allowed); len(got) != 0 {
			t.Errorf("%q: %v", line, got)
		}
	}
	if got := personalIn("nothing here", []string{" "}, allowed); len(got) != 0 {
		t.Errorf("an empty word found: %v", got)
	}
}

func TestPersonalTheSameAddressTwiceOnALineIsOneFinding(t *testing.T) {
	someone := personalAt("someone", "hotmail.com")
	if got := personalIn(someone+" "+someone, nil, map[string]bool{}); len(got) != 1 {
		t.Errorf("got %v", got)
	}
}

func TestPersonalLowercaseIsRusts(t *testing.T) {
	for in, want := range map[string]string{"ΟΔΥΣΣΕΥΣ": "οδυσσευς", "Σ": "σ", "İx": "i̇x", "ABC": "abc"} {
		if got := rustLower(in); got != want {
			t.Errorf("rustLower(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPersonalWholeWordIsNotFoundInsideAnother(t *testing.T) {
	for text, want := range map[string]bool{
		"asked by jo, 2026-11-25": true,
		"(jo)":                    true,
		"jo":                      true,
		"reinstall for joe":       false,
		"major work":              false,
		"jo2 and xjo":             false,
	} {
		if got := wholeWordIn(text, "jo"); got != want {
			t.Errorf("%q: %v, want %v", text, got, want)
		}
	}
}

func TestPersonalLogScansAddedLinesStartingWithDoublePlus(t *testing.T) {
	s := newRulesSandbox(t)
	work, _ := s.repo("app")
	s.commit(work, "notes.txt", "before\n")
	addr1 := personalAt("first", "gmail.com")
	addr2 := personalAt("second", "gmail.com")
	addr3 := personalAt("third", "gmail.com")
	content := "++ b/fake.txt " + addr1 + "\n++" + addr2 + "\nplain " + addr3 + "\n"
	s.commit(work, "notes.txt", content)
	commits, err := personalLog(work, []string{"-n", "1"}, "", personalConfig{}, map[string]bool{})
	if err != nil {
		t.Fatal(err)
	}
	if len(commits) != 1 {
		t.Fatalf("got %d commits", len(commits))
	}
	got := map[string]string{}
	for _, f := range commits[0].findings {
		got[f.Place] = f.Shown
	}
	for place, want := range map[string]string{
		"notes.txt:1": "f…@gmail.com",
		"notes.txt:2": "+…@gmail.com", // "++" is preserved and matched as part of the local part
		"notes.txt:3": "t…@gmail.com",
	} {
		if got[place] != want {
			t.Errorf("place %s: got %q, want %q (all findings: %+v)", place, got[place], want, commits[0].findings)
		}
	}
}

func TestPersonalLogHandlesSuppressedBlankContextLines(t *testing.T) {
	s := newRulesSandbox(t)
	work, _ := s.repo("app")
	s.ok(work, "config", "diff.suppressBlankEmpty", "true")
	s.ok(work, "config", "diff.interHunkContext", "10")
	s.commit(work, "a.txt", "line1\n\nline3\nline4\nline5\n")
	s.commit(work, "b.txt", "clean\n")
	addrA := personalAt("first", "gmail.com")
	addrB := personalAt("second", "gmail.com")
	rulesWrite(t, work+"/a.txt", "LINE1\n\nline3\nline4\n"+addrA+"\n")
	rulesWrite(t, work+"/b.txt", addrB+"\n")
	s.ok(work, "commit", "-qam", "edit across blank context")
	commits, err := personalLog(work, []string{"-n", "1"}, "", personalConfig{}, map[string]bool{})
	if err != nil {
		t.Fatal(err)
	}
	if len(commits) != 1 {
		t.Fatalf("got %d commits", len(commits))
	}
	got := map[string]string{}
	for _, f := range commits[0].findings {
		got[f.Place] = f.Shown
	}
	for place, want := range map[string]string{
		"a.txt:5": "f…@gmail.com",
		"b.txt:1": "s…@gmail.com",
	} {
		if got[place] != want {
			t.Errorf("place %s: got %q, want %q (all findings: %+v)", place, got[place], want, commits[0].findings)
		}
	}
}
