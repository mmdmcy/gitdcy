package main

// Personal data found by its shape rather than by a word on a list, read
// wherever the outside words are (a push to, or what reached, a host that is
// not self-hosted):
//
//   - home-path: a home folder's name in a path (/home/NAME/, /Users/NAME/,
//     C:\Users\NAME\, also with doubled backslashes as JSON writes them);
//     placeholder names (user, runner, $USER, <name>, ...) are not;
//   - tailnet-address: an address of a device on this device's tailnet, or
//     its MagicDNS name (tailnet.go: asked of tailscale once per run); any
//     other address in Tailscale's ranges (100.64.0.0/10,
//     fd7a:115c:a1e0::/48) is a documentation or test value, and without
//     tailscale the kind is not read;
//   - iban: a bank account number that passes the IBAN check.
//
// A value on the rules file's allow list, exactly (in any case), is no
// finding: a home path as /home/NAME (or the NAME alone), an address or
// name as written, an IBAN without spaces.

import (
	"net/netip"
	"regexp"
	"strings"
)

const (
	findingHomePath FindingKind = "home-path"
	findingTailnet  FindingKind = "tailnet-address"
	findingIBAN     FindingKind = "iban"
)

// patternPlaceholders are home folder names that name nobody: the
// documentation's stand-ins and the accounts of CI runners, containers and
// images.
var patternPlaceholders = []string{
	"user", "username", "you", "me", "name", "example", "runner", "runneradmin",
	"ubuntu", "root", "vagrant", "codespace", "node", "app", "builder", "shared",
	"public", "default", "linuxbrew", "vscode", "gitpod", "test", "tester",
	"admin", "administrator", "guest", "someone", "owner", "janedoe", "johndoe",
	"jane", "john", "all users",
}

var (
	// A home folder: the separator before it must start a path (not the
	// middle of a URL's path), and the name ends at the next separator.
	patternHome      = regexp.MustCompile(`(?:^|[^A-Za-z0-9._~/\\-]|file://)(/home/|/Users/|[A-Za-z]:\\{1,2}[Uu][Ss][Ee][Rr][Ss]\\{1,2})([^/\\\s"'` + "`" + `()\[\],;:|=]+)`)
	patternName      = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	patternNameSpace = regexp.MustCompile(`^[A-Za-z0-9._ -]+$`)
	patternIPv4 = regexp.MustCompile(`[0-9]{1,3}(?:\.[0-9]{1,3}){3}`)
	patternTS   = regexp.MustCompile(`(?i)[a-z0-9-]+(?:\.[a-z0-9-]+)*\.ts\.net`)
)

// patternsIn is every home path, tailnet address and IBAN in line whose
// value is not in allowed, each once, masked.
func patternsIn(line string, allowed map[string]bool) []personalFound {
	var out []personalFound
	seen := map[string]bool{}
	add := func(kind FindingKind, value, shown string, allowedAs ...string) {
		key := string(kind) + "\x00" + value
		if seen[key] {
			return
		}
		for _, a := range allowedAs {
			if allowed[rustLower(a)] {
				return
			}
		}
		seen[key] = true
		out = append(out, personalFound{kind, shown})
	}
	// Each shape's regular expression runs only on a line that holds its
	// fixed part: most lines hold none.
	lower := strings.ToLower(line)
	var homes, ipv4s, names [][]int
	if strings.Contains(line, "/home/") || strings.Contains(line, "/Users/") || strings.Contains(lower, "users\\") {
		homes = patternHome.FindAllStringSubmatchIndex(line, -1)
	}
	if strings.Contains(line, "100.") {
		ipv4s = patternIPv4.FindAllStringIndex(line, -1)
	}
	if strings.Contains(lower, ".ts.net") {
		names = patternTS.FindAllStringIndex(line, -1)
	}
	for _, m := range homes {
		prefix, name := line[m[2]:m[3]], strings.TrimRight(line[m[4]:m[5]], ".")
		windows := !strings.HasPrefix(prefix, "/")
		// Windows usernames can contain spaces: capture up to the next path
		// separator before checking placeholders.
		if windows && m[5] < len(line) && line[m[5]] == ' ' {
			full, ok := patternWindowsSpacedName(line, m[4])
			if !ok {
				continue
			}
			name = full
		}
		if !patternHomeName(name, windows) {
			continue
		}
		folder := prefix + name
		if windows {
			folder = strings.ReplaceAll(folder, `\\`, `\`)
			prefix = strings.ReplaceAll(prefix, `\\`, `\`)
		}
		add(findingHomePath, rustLower(folder), prefix+personalFirst(name)+"…", folder, name)
	}
	for _, m := range ipv4s {
		start, end := m[0], m[1]
		if start > 0 && (isASCIIDigit(line[start-1]) || line[start-1] == '.') {
			continue
		}
		if end < len(line) && (isASCIIDigit(line[end]) || isIPv4CIDR(line, start, end) ||
			line[end] == '.' && end+1 < len(line) && isASCIIDigit(line[end+1])) {
			continue
		}
		addr, err := netip.ParseAddr(line[start:end])
		// The range's first and last address name the range, not a device.
		if err != nil || !patternTailnet4.Contains(addr) || addr == patternResolver ||
			addr == patternTailnet4.Addr() || addr == patternTailnetLast || !tailnetCurrent().hasAddr(addr) {
			continue
		}
		add(findingTailnet, addr.String(), "100.…", addr.String())
	}
	for from := 0; ; {
		at := strings.Index(lower[from:], "fd7a:115c:a1e0:")
		if at < 0 {
			break
		}
		start := from + at
		end := start
		for end < len(lower) && (isHexByte(lower[end]) || lower[end] == ':') {
			end++
		}
		from = end
		if start > 0 && (isHexByte(lower[start-1]) || lower[start-1] == ':') {
			continue
		}
		if end < len(lower) && (lower[end] == '/' || isASCIIAlnum(rune(lower[end]))) {
			continue
		}
		addr, err := netip.ParseAddr(strings.TrimRight(lower[start:end], ":"))
		if err != nil {
			addr, err = netip.ParseAddr(lower[start:end])
		}
		if err != nil || !patternTailnet6.Contains(addr) || !tailnetCurrent().hasAddr(addr) {
			continue
		}
		add(findingTailnet, addr.String(), "fd7a:115c:a1e0:…", addr.String())
	}
	for _, m := range names {
		start, end := m[0], m[1]
		if start > 0 && (isASCIIAlnum(rune(line[start-1])) || strings.IndexByte("-.@_", line[start-1]) >= 0) {
			continue
		}
		if end < len(line) && (isASCIIAlnum(rune(line[end])) || line[end] == '-' || line[end] == '_' ||
			line[end] == '.' && end+1 < len(line) && isASCIIAlnum(rune(line[end+1]))) {
			continue
		}
		name := strings.ToLower(line[start:end])
		labels := strings.Split(strings.TrimSuffix(name, ".ts.net"), ".")
		if patternTailnetPlaceholder(labels[len(labels)-1]) || !tailnetCurrent().hasName(name) {
			continue
		}
		add(findingTailnet, name, personalFirst(name)+"….ts.net", name)
	}
	for _, iban := range ibansIn(line) {
		add(findingIBAN, iban, iban[:2]+"…", iban)
	}
	return out
}

var (
	patternTailnet4 = netip.MustParsePrefix("100.64.0.0/10")
	patternTailnet6 = netip.MustParsePrefix("fd7a:115c:a1e0::/48")
	// Tailscale's DNS resolver, the same address on every tailnet.
	patternResolver    = netip.MustParseAddr("100.100.100.100")
	patternTailnetLast = netip.MustParseAddr("100.127.255.255")
)

// patternWindowsSpacedName reads a Windows folder name containing spaces from
// start up to the next path separator.
func patternWindowsSpacedName(line string, start int) (string, bool) {
	end := start
	for end < len(line) {
		c := line[end]
		if c == '\\' || c == '/' {
			raw := strings.TrimRight(line[start:end], ".")
			if raw == "" || strings.HasPrefix(raw, " ") || strings.HasSuffix(raw, " ") {
				return "", false
			}
			return raw, true
		}
		if strings.IndexByte("\"'`()[]{},;:|=	\r\n", c) >= 0 {
			return "", false
		}
		end++
	}
	return "", false
}

// isIPv4CIDR reports whether line[start:end] is followed by CIDR network-prefix
// notation (/0 through /32) rather than a URL path.
func isIPv4CIDR(line string, start, end int) bool {
	if end >= len(line) || line[end] != '/' {
		return false
	}
	if at := strings.LastIndex(line[:start], "://"); at >= 0 {
		between := line[at+3 : start]
		if !strings.ContainsAny(between, "/ \t") {
			return false
		}
	}
	i := end + 1
	digits := 0
	val := 0
	for i < len(line) && isASCIIDigit(line[i]) {
		val = val*10 + int(line[i]-'0')
		digits++
		i++
		if digits > 2 {
			return false
		}
	}
	if digits == 0 || val > 32 {
		return false
	}
	if i < len(line) {
		c := line[i]
		if isASCIIAlnum(rune(c)) || c == '/' || c == '-' || c == '_' || c == '?' || c == '#' || c == '%' ||
			(c == '.' && i+1 < len(line) && isASCIIAlnum(rune(line[i+1]))) {
			return false
		}
	}
	return true
}

// patternHomeName reports whether name could be a person's home folder:
// not a placeholder, not a variable or template, only the characters user
// names take.
func patternHomeName(name string, allowSpace bool) bool {
	re := patternName
	if allowSpace {
		re = patternNameSpace
	}
	if name == "" || strings.ContainsAny(name, "$%<>{}*…") || strings.Contains(name, "..") || !re.MatchString(name) {
		return false
	}
	// One letter (/home/u/) is a stand-in; a dot first (/home/.config/)
	// is a folder written without its home.
	if len(name) == 1 || name[0] == '.' {
		return false
	}
	lower := strings.ToLower(name)
	return !contains(patternPlaceholders, lower) && !strings.HasPrefix(lower, "your")
}

// patternTailnetPlaceholder reports whether the tailnet's label in a
// MagicDNS name is a documentation stand-in (your-tailnet, tailxxxx).
func patternTailnetPlaceholder(label string) bool {
	switch label {
	case "tail", "tailnet", "tailnet-name", "my-tailnet", "mytailnet", "example", "tail-scale":
		return true
	}
	return strings.HasPrefix(label, "your") || strings.Contains(label, "example") || strings.Contains(label, "xxxx")
}

// personalFirst is value's first character.
func personalFirst(value string) string {
	for _, r := range value {
		return string(r)
	}
	return ""
}

func isASCIIDigit(c byte) bool { return c >= '0' && c <= '9' }

func isHexByte(c byte) bool {
	return isASCIIDigit(c) || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

// ibanLength is each country's IBAN length (ISO 13616's registry).
var ibanLength = map[string]int{
	"AD": 24, "AE": 23, "AL": 28, "AT": 20, "AZ": 28, "BA": 20, "BE": 16, "BG": 22, "BH": 22, "BR": 29,
	"BY": 28, "CH": 21, "CR": 22, "CY": 28, "CZ": 24, "DE": 22, "DK": 18, "DO": 28, "EE": 20, "EG": 29,
	"ES": 24, "FI": 18, "FO": 18, "FR": 27, "GB": 22, "GE": 22, "GI": 23, "GL": 18, "GR": 27, "GT": 28,
	"HR": 21, "HU": 28, "IE": 22, "IL": 23, "IQ": 23, "IS": 26, "IT": 27, "JO": 30, "KW": 30, "KZ": 20,
	"LB": 28, "LC": 32, "LI": 21, "LT": 20, "LU": 20, "LV": 21, "LY": 25, "MC": 27, "MD": 24, "ME": 22,
	"MK": 19, "MR": 27, "MT": 31, "MU": 30, "NL": 18, "NO": 15, "PK": 24, "PL": 28, "PS": 29, "PT": 25,
	"QA": 29, "RO": 24, "RS": 22, "SA": 24, "SC": 31, "SE": 24, "SI": 19, "SK": 24, "SM": 27, "ST": 25,
	"SV": 28, "TL": 23, "TN": 24, "TR": 26, "UA": 29, "VA": 22, "VG": 24, "XK": 20,
}

func ibanUpper(c byte) bool { return c >= 'A' && c <= 'Z' }

// ibansIn is every IBAN in line (upper case, a space allowed after each
// group of four), compact, that has its country's length and passes the
// mod-97 check.
func ibansIn(line string) []string {
	var out []string
	for start := 0; start+4 <= len(line); start++ {
		if !ibanUpper(line[start]) || !ibanUpper(line[start+1]) || !isASCIIDigit(line[start+2]) || !isASCIIDigit(line[start+3]) {
			continue
		}
		if start > 0 && isASCIIAlnum(rune(line[start-1])) {
			continue
		}
		length, ok := ibanLength[line[start:start+2]]
		if !ok {
			continue
		}
		var b strings.Builder
		at := start
		for at < len(line) && b.Len() < length {
			c := line[at]
			switch {
			case isASCIIDigit(c) || ibanUpper(c):
				b.WriteByte(c)
				at++
			case c == ' ' && b.Len()%4 == 0 && at+1 < len(line) && line[at+1] != ' ':
				at++
			default:
				at = len(line) + 1
			}
		}
		if b.Len() != length || at > len(line) || (at < len(line) && isASCIIAlnum(rune(line[at]))) {
			continue
		}
		if iban := b.String(); ibanValid(iban) {
			out = append(out, iban)
			start = at - 1
		}
	}
	return out
}

// ibanValid is the IBAN check: the first four characters moved to the end,
// letters as 10 to 35, the number mod 97 is 1.
func ibanValid(iban string) bool {
	rest := iban[4:] + iban[:4]
	n := 0
	for i := 0; i < len(rest); i++ {
		c := rest[i]
		if isASCIIDigit(c) {
			n = (n*10 + int(c-'0')) % 97
		} else {
			n = (n*100 + int(c-'A') + 10) % 97
		}
	}
	return n == 1
}
