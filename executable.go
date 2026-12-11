package main

// Programs and large files in a push. A compiled program (a Go or Rust
// build, a .exe) is build output, not source: it lands in a commit when a
// build writes next to the code and the file is staged with the rest, and
// git keeps it in the history for good. So the push check refuses a file a
// pushed commit adds or changes when it is an executable (ELF, PE/MZ or
// Mach-O, by its first bytes) or larger than executableLimit, unless the
// rules allow its path: a value on `allow` (the file's or the repository
// rule's) that is the path, or a folder of it ending in "/". Only a value
// that looks like a path (it has a "/" or a ".") counts here; a bare name
// such as "tv" is for the personal-data check alone.

import (
	"bytes"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// executableLimit is the size above which any file is refused.
const executableLimit = 10 << 20

const (
	findingExecutable FindingKind = "executable"
	findingLargeFile  FindingKind = "large-file"
)

// executableMagic is each executable format's first bytes.
var executableMagic = []struct {
	format string
	magic  []byte
}{
	{"ELF", []byte{0x7f, 'E', 'L', 'F'}},
	{"Mach-O", []byte{0xfe, 0xed, 0xfa, 0xce}},
	{"Mach-O", []byte{0xfe, 0xed, 0xfa, 0xcf}},
	{"Mach-O", []byte{0xce, 0xfa, 0xed, 0xfe}},
	{"Mach-O", []byte{0xcf, 0xfa, 0xed, 0xfe}},
	// A universal (fat) Mach-O; a Java class file starts the same, and is
	// build output too.
	{"Mach-O", []byte{0xca, 0xfe, 0xba, 0xbe}},
	{"PE", []byte{'M', 'Z'}},
}

// executableFormat is the format head starts with; "" for none.
func executableFormat(head []byte) string {
	for _, m := range executableMagic {
		if bytes.HasPrefix(head, m.magic) {
			return m.format
		}
	}
	return ""
}

// addedFile is a file a commit adds or changes: the commit's place in the
// list being read, its path, its new blob, and whether git shows it as
// binary.
type addedFile struct {
	commit int
	path   string
	id     string
	binary bool
}

// executableAllowed reports whether allow lets path in: the path itself, or
// a folder of it ending in "/". A value with neither a "/" nor a "." is a
// name, not a path, and lets no file in.
func executableAllowed(path string, allow []string) bool {
	for _, a := range allow {
		a = trim(a)
		if !strings.ContainsAny(a, "/.") {
			continue
		}
		if a == path || strings.HasSuffix(a, "/") && strings.HasPrefix(path, a) {
			return true
		}
	}
	return false
}

// executableSize is a size for people: "30.2 MiB".
func executableSize(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d bytes", n)
}

// executableFindings is, per file, its finding: an executable's format and
// size, or a large file's size; Kind "" for neither. Sizes come from `git
// cat-file --batch-check`; only binary files are read, for their first
// bytes.
func executableFindings(repo string, files []addedFile, allow []string) ([]Finding, error) {
	out := make([]Finding, len(files))
	var ids, binaries []string
	seen, seenBinary := map[string]bool{}, map[string]bool{}
	for _, f := range files {
		if executableAllowed(f.path, allow) {
			continue
		}
		if !seen[f.id] {
			seen[f.id] = true
			ids = append(ids, f.id)
		}
		if f.binary && !seenBinary[f.id] {
			seenBinary[f.id] = true
			binaries = append(binaries, f.id)
		}
	}
	if len(ids) == 0 {
		return out, nil
	}
	sizes, err := catFileSizes(repo, ids)
	if err != nil {
		return nil, err
	}
	formats := map[string]string{}
	err = catFileEach(repo, binaries, func(id string, _ int64, body io.Reader) error {
		head := make([]byte, 4)
		n, err := io.ReadFull(body, head)
		if err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
			return err
		}
		formats[id] = executableFormat(head[:n])
		return nil
	})
	if err != nil {
		return nil, err
	}
	for i, f := range files {
		if !seen[f.id] || executableAllowed(f.path, allow) {
			continue
		}
		size := sizes[f.id]
		if format := formats[f.id]; format != "" {
			out[i] = Finding{Place: f.path, Kind: findingExecutable, Shown: format + ", " + executableSize(size)}
		} else if size > executableLimit {
			out[i] = Finding{Place: f.path, Kind: findingLargeFile, Shown: executableSize(size)}
		}
	}
	return out, nil
}

// catFileSizes is each blob's size, from one `git cat-file --batch-check`.
func catFileSizes(repo string, ids []string) (map[string]int64, error) {
	cmd := gitCommand(repo, "cat-file", "--batch-check")
	cmd.Stdin = strings.NewReader(strings.Join(ids, "\n") + "\n")
	out, err := runGit(cmd)
	if err != nil {
		return nil, err
	}
	sizes := map[string]int64{}
	for i, line := range lines(lossy(out.Stdout)) {
		if i >= len(ids) {
			break
		}
		fields := strings.Fields(line)
		if len(fields) != 3 {
			return nil, errf("blob %s could not be read (git cat-file: %s), so its size was not checked", ids[i], trim(line))
		}
		size, err := strconv.ParseInt(fields[2], 10, 64)
		if err != nil {
			return nil, errf("git cat-file gave no size for blob %s: %s", ids[i], trim(line))
		}
		sizes[ids[i]] = size
	}
	if len(sizes) != len(ids) {
		return nil, errf("git cat-file gave the size of %d of %d blobs", len(sizes), len(ids))
	}
	return sizes, nil
}
