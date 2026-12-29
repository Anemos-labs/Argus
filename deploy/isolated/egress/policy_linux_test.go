package main

import (
	"bytes"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"testing"
)

func testPolicy(t *testing.T) policy {
	t.Helper()
	p, err := compilePolicy(destinations{
		"serviceA": {netip.MustParseAddr("8.8.8.8"), netip.MustParseAddr("1.1.1.1")},
		"serviceB": {netip.MustParseAddr("1.1.1.1")},
	})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPolicyClosedByDefault(t *testing.T) {
	p := testPolicy(t)
	const want = `create table inet argus_egress
add chain inet argus_egress input { type filter hook input priority 0; policy drop; }
add rule inet argus_egress input ip saddr 1.1.1.1 tcp sport 443 ct state established accept
add rule inet argus_egress input ip saddr 8.8.8.8 tcp sport 443 ct state established accept
add chain inet argus_egress forward { type filter hook forward priority 0; policy drop; }
add chain inet argus_egress output { type filter hook output priority 0; policy drop; }
add rule inet argus_egress output ip daddr 1.1.1.1 tcp dport 443 accept
add rule inet argus_egress output ip daddr 8.8.8.8 tcp dport 443 accept
`
	if p.batch != want {
		t.Fatalf("unexpected policy\n%s", p.batch)
	}
	for _, invalid := range []destinations{
		nil, {"empty": nil}, {"private": {netip.MustParseAddr("192.168.0.1")}},
		{"ipv6": {netip.MustParseAddr("::1")}}, {"mapped": {netip.MustParseAddr("::ffff:1.1.1.1")}},
		{"oversized": slices.Repeat([]netip.Addr{netip.MustParseAddr("1.1.1.1")}, 81)},
	} {
		if _, err := compilePolicy(invalid); err == nil {
			t.Fatal("invalid addresses compiled")
		}
	}
}

func TestPolicyAtomicInstallAndReadback(t *testing.T) {
	p := testPolicy(t)
	for name, tc := range map[string]struct {
		out    string
		failAt int
		valid  bool
	}{
		"installed":            {p.listed, 0, true},
		"numeric":              {strings.ReplaceAll(p.listed, "state established", "state 0x2"), 0, true},
		"already installed":    {p.listed, 1, false},
		"read error":           {p.listed, 2, false},
		"wrong table":          {strings.Replace(p.listed, "argus_egress", "other", 1), 0, false},
		"missing default drop": {strings.Replace(p.listed, "policy drop", "policy accept", 1), 0, false},
		"extra rule":           {strings.Replace(p.listed, "chain output {", "chain output { accept", 1), 0, false},
		"unexpected port":      {strings.Replace(p.listed, "443", "8443", 1), 0, false},
		"unexpected state":     {strings.Replace(p.listed, "state established", "state 0x3", 1), 0, false},
		"wrong destination":    {strings.Replace(p.listed, "1.1.1.1", "127.0.0.1", 1), 0, false},
		"truncated result":     {p.listed[:len(p.listed)/2], 0, false},
	} {
		t.Run(name, func(t *testing.T) {
			calls := 0
			err := p.install(func(input string, args ...string) ([]byte, error) {
				calls++
				switch calls {
				case 1:
					if input != p.batch || !slices.Equal(args, []string{"-f", "-"}) {
						t.Fatal("expected one atomic nftables transaction")
					}
				case 2:
					if input != "" || !slices.Equal(args, []string{"-n", "-y", "-s", "list", "table", "inet", table}) {
						t.Fatal("readback must address the dedicated table only")
					}
				default:
					t.Fatal("unexpected call")
				}
				if calls == tc.failAt {
					return nil, errors.New("synthetic failure")
				}
				return []byte(tc.out), nil
			})
			if (err == nil) != tc.valid || (tc.failAt == 1 && calls != 1) || (tc.failAt != 1 && calls != 2) {
				t.Fatalf("unexpected result after %d calls: %v", calls, err)
			}
		})
	}
}

func TestKernelGateRequiresDistinctNamespace(t *testing.T) {
	id := strings.Repeat("0b", 16)
	if addr, err := gateAddress("1:12", "1:13", id); err != nil || !strings.HasPrefix(addr, "@") {
		t.Fatal("missing namespace-scoped address")
	}
	for _, tc := range [][3]string{
		{"1:12", "1:12", id}, {"01:12", "1:12", id}, {"1:12", "", id}, {"", "1:13", id},
		{"invalid", "1:13", id}, {"1:0", "1:13", id}, {"1:12", "1:13", "short"},
		{"1:12", "1:13", strings.Repeat("X", 32)},
	} {
		if _, err := gateAddress(tc[0], tc[1], tc[2]); err == nil {
			t.Fatal("accepted invalid namespace identity")
		}
	}
}

func TestGuardCapabilities(t *testing.T) {
	status := func(cap int) string {
		return fmt.Sprintf("CapEff:\t%016x\nCapPrm:\t%016x\nCapBnd:\t%016x\nCapInh:\t0\nCapAmb:\t0\nNoNewPrivs:\t1\nSeccomp:\t2\n", cap, cap, cap)
	}
	for _, helper := range []bool{false, true} {
		uid, cap := 1000, 0
		if helper {
			uid, cap = 0, netAdmin
		}
		s := status(cap)
		if !guardIdentity(helper, uid, uid, s) {
			t.Fatal("valid identity rejected")
		}
		for _, bad := range []string{
			"", status(cap | 1), strings.Replace(s, "NoNewPrivs:\t1", "NoNewPrivs:\t0", 1),
			strings.Replace(s, "Seccomp:\t2", "Seccomp:\t0", 1),
			strings.Replace(s, "CapPrm:", "missing:", 1),
			strings.Replace(s, "CapInh:\t0", "CapInh:\t1", 1),
		} {
			if guardIdentity(helper, uid, uid, bad) {
				t.Fatal("invalid capability profile accepted")
			}
		}
		if guardIdentity(helper, 1000-uid, uid, s) || guardIdentity(helper, uid, 1000-uid, s) {
			t.Fatal("wrong user or group accepted")
		}
	}
}

func TestGuardProofBinding(t *testing.T) {
	p := testPolicy(t)
	want := proofFor(p, "installed")
	if err := receive(bytes.NewReader(want), want); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]byte{nil, want[:10], proofFor(p, "expected"), proofFor(policy{batch: p.batch + "extra"}, "installed")} {
		if err := receive(bytes.NewReader(bad), want); err == nil {
			t.Fatal("accepted missing or unrelated policy proof")
		}
	}
}

func TestPolicyModeCannotBeBypassedByOverlayOrder(t *testing.T) {
	t.Setenv("ARGUS_GUARD_ID", strings.Repeat("ab", 16))
	for _, mode := range []string{"broker", "broker-heimdallm"} {
		if err := run(mode); err == nil || !strings.Contains(err.Error(), "handshake") {
			t.Fatalf("accepted %s in guarded mode", mode)
		}
	}
	t.Setenv("ARGUS_GUARD_PROVIDER", "unknown")
	if err := run("guarded-broker"); err == nil || !strings.Contains(err.Error(), "policy mode") {
		t.Fatal("unknown provider mode accepted")
	}
}
