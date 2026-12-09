package main

// The tailnet this device is on, as `tailscale status --json` gives it: its
// devices' addresses (this one's and every peer's), its MagicDNS suffix and
// each device's MagicDNS name. Only these are personal data of the
// tailnet-address kind (patterns.go): an address in Tailscale's range that
// no device here has is a documentation or test value (100.64.0.1), not a
// device. Read once per run, when a line first needs it, so a push check
// that meets no candidate never asks.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/netip"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	tailnetTimeout = 10 * time.Second
	tailnetLimit   = 64 << 20
)

// tailnetProgram is the program asked (tailscale on the PATH).
var tailnetProgram = "tailscale"

// tailnetSet is the tailnet's real addresses and names.
type tailnetSet struct {
	// Whether tailscale answered; without it the kind is not read at all.
	known bool
	// Why it is not known, in one line.
	detail string
	addrs  map[netip.Addr]bool
	// The MagicDNS suffix (tail1234.ts.net), lower case, without the final
	// dot; "" when it has none.
	suffix string
	// Every device's MagicDNS name, lower case, without the final dot.
	names map[string]bool
}

var (
	tailnetOnce sync.Once
	tailnetNow  *tailnetSet
)

// tailnetCurrent is this device's tailnet, asked once per run.
func tailnetCurrent() *tailnetSet {
	tailnetOnce.Do(func() { tailnetNow = tailnetAsk(tailnetProgram) })
	return tailnetNow
}

// tailnetStatus is the part of `tailscale status --json` read here.
type tailnetStatus struct {
	BackendState   string
	MagicDNSSuffix string
	Self           *tailnetPeer
	Peer           map[string]*tailnetPeer
}

type tailnetPeer struct {
	DNSName      string
	TailscaleIPs []string
}

// tailnetAsk asks program for the tailnet's status.
func tailnetAsk(program string) *tailnetSet {
	cmd := exec.Command(program, "status", "--json")
	out, err := runBounded(cmd, tailnetLimit, tailnetTimeout)
	if err != nil {
		return &tailnetSet{detail: "tailscale is not installed here: tailnet addresses were not read"}
	}
	var status tailnetStatus
	if json.Unmarshal(out.Stdout, &status) != nil {
		said := "it answered something unexpected"
		for _, line := range lines(lossy(out.Stderr)) {
			if line = trim(line); line != "" {
				said = line
				break
			}
		}
		return &tailnetSet{detail: "tailscale is not running (" + said + "): tailnet addresses were not read"}
	}
	set := tailnetParse(status)
	if len(set.addrs) == 0 {
		state := status.BackendState
		if state == "" {
			state = "no address"
		}
		return &tailnetSet{detail: "tailscale has no tailnet here (" + state + "): tailnet addresses were not read"}
	}
	return set
}

// tailnetParse is the set a status names.
func tailnetParse(status tailnetStatus) *tailnetSet {
	set := &tailnetSet{known: true, addrs: map[netip.Addr]bool{}, names: map[string]bool{}}
	set.suffix = strings.TrimSuffix(strings.ToLower(trim(status.MagicDNSSuffix)), ".")
	peers := []*tailnetPeer{status.Self}
	for _, p := range status.Peer {
		peers = append(peers, p)
	}
	for _, p := range peers {
		if p == nil {
			continue
		}
		for _, ip := range p.TailscaleIPs {
			if addr, err := netip.ParseAddr(trim(ip)); err == nil {
				set.addrs[addr.Unmap()] = true
			}
		}
		if name := strings.TrimSuffix(strings.ToLower(trim(p.DNSName)), "."); strings.Contains(name, ".") {
			set.names[name] = true
		}
	}
	return set
}

// hasAddr reports whether addr is one of the tailnet's devices.
func (s *tailnetSet) hasAddr(addr netip.Addr) bool {
	return s.known && s.addrs[addr.Unmap()]
}

// hasName reports whether name (lower case) names the tailnet: its suffix,
// a name under it, or a device's MagicDNS name.
func (s *tailnetSet) hasName(name string) bool {
	if !s.known {
		return false
	}
	if s.names[name] {
		return true
	}
	return s.suffix != "" && (name == s.suffix || strings.HasSuffix(name, "."+s.suffix))
}

// fingerprint names the set, so a scan's cache is read again when the
// tailnet changes (a device joins) or tailscale could not be asked.
func (s *tailnetSet) fingerprint() string {
	if !s.known {
		return "no tailnet"
	}
	var all []string
	for addr := range s.addrs {
		all = append(all, addr.String())
	}
	for name := range s.names {
		all = append(all, name)
	}
	sort.Strings(all)
	sum := sha256.Sum256([]byte(s.suffix + "\n" + strings.Join(all, "\n")))
	return hex.EncodeToString(sum[:])
}
