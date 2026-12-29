package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// The default egress mode never calls these functions. Guarded deployments use
// a new network namespace, one non-root broker and one one-shot NET_ADMIN helper.
// Before opening the proxy, the broker requires fresh proof from a root peer on
// a Linux abstract Unix socket scoped to that namespace. No proof lives on disk.
const (
	table    = "argus_egress"
	netAdmin = 1 << 12
)

var (
	errNamespace = errors.New("expected a fresh Argus network namespace distinct from the launcher")
	errPrivilege = errors.New("unexpected egress process identity or capabilities")
	errProof     = errors.New("no verified namespace firewall for this broker")
)

// No command-line fragments or policy text come from the caller. Only canonical
// IPv4 literals that have passed the public-address checks reach nftables.
type policy struct {
	batch  string
	listed string
}

func compilePolicy(pins destinations) (policy, error) {
	var addrs []netip.Addr
	for _, ips := range pins {
		for _, ip := range ips {
			if !public(ip) {
				return policy{}, errors.New("invalid egress address")
			}
			addrs = append(addrs, ip)
		}
	}
	if len(addrs) == 0 || len(addrs) > 80 {
		return policy{}, errors.New("invalid number of egress destinations")
	}
	slices.SortFunc(addrs, netip.Addr.Compare)
	addrs = slices.Compact(addrs)
	var src, listed strings.Builder
	fmt.Fprintf(&src, "create table inet %s\n", table)
	fmt.Fprintf(&listed, "table inet %s {\n", table)
	for _, hook := range []string{"input", "forward", "output"} {
		head := fmt.Sprintf("type filter hook %s priority 0; policy drop;", hook)
		fmt.Fprintf(&src, "add chain inet %s %s { %s }\n", table, hook, head)
		fmt.Fprintf(&listed, "chain %s {\n%s\n", hook, head)
		for _, ip := range addrs {
			var rule string
			switch hook {
			case "input":
				rule = "ip saddr " + ip.String() + " tcp sport 443 ct state established accept"
			case "output":
				rule = "ip daddr " + ip.String() + " tcp dport 443 accept"
			default:
				continue
			}
			fmt.Fprintf(&src, "add rule inet %s %s %s\n", table, hook, rule)
			fmt.Fprintln(&listed, rule)
		}
		fmt.Fprintln(&listed, "}")
	}
	fmt.Fprintln(&listed, "}")
	return policy{src.String(), listed.String()}, nil
}

type nftCall func(string, ...string) ([]byte, error)

func (p policy) install(call nftCall) error {
	// One atomic transaction. 'create' fails on a pre-existing table, and
	// this helper never flushes, deletes or modifies an existing policy.
	if _, err := call(p.batch, "-f", "-"); err != nil {
		return errors.New("could not create the namespace firewall")
	}
	out, err := call("", "-n", "-y", "-s", "list", "table", "inet", table)
	// nft -n spells the single established state as 0x2 on some releases.
	// All other tokens, including the number, order and hooks of the rules,
	// must match exactly. Unknown output fails closed before the proxy opens.
	active := strings.ReplaceAll(string(out), "ct state 0x2 accept", "ct state established accept")
	if err != nil || !slices.Equal(strings.Fields(active), strings.Fields(p.listed)) {
		return errors.New("active namespace firewall differs from the approved rules")
	}
	return nil
}

func nft(input string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/local/bin/argus-nft", args...)
	cmd.Env = []string{"LC_ALL=C"}
	cmd.Stdin = strings.NewReader(input)
	return cmd.Output()
}

func netNamespace() (string, error) {
	var st syscall.Stat_t
	if err := syscall.Stat("/proc/self/ns/net", &st); err != nil {
		return "", errNamespace
	}
	return fmt.Sprintf("%d:%d", st.Dev, st.Ino), nil
}

func gateAddress(parent, current, generation string) (string, error) {
	id, err := hex.DecodeString(generation)
	device, inode, ok := strings.Cut(parent, ":")
	d, dErr := strconv.ParseUint(device, 10, 64)
	i, iErr := strconv.ParseUint(inode, 10, 64)
	if err != nil || len(id) != 16 || !ok || dErr != nil || iErr != nil || i == 0 ||
		parent != fmt.Sprintf("%d:%d", d, i) || current == "" || parent == current {
		return "", errNamespace
	}
	return "@argus-guard-" + generation, nil
}

func ownGuard(helper bool) (string, error) {
	current, err := netNamespace()
	if err != nil {
		return "", err
	}
	if helper && (os.Getpid() != 1 || current != os.Getenv("ARGUS_GUARD_TARGET")) {
		return "", errNamespace
	}
	status, err := os.ReadFile("/proc/self/status")
	if err != nil || !guardIdentity(helper, os.Geteuid(), os.Getegid(), string(status)) {
		return "", errPrivilege
	}
	return gateAddress(os.Getenv("ARGUS_GUARD_PARENT"), current, os.Getenv("ARGUS_GUARD_ID"))
}

func guardIdentity(helper bool, uid, gid int, status string) bool {
	expectedCaps := uint64(0)
	if helper {
		if uid != 0 || gid != 0 {
			return false
		}
		expectedCaps = netAdmin
	} else if uid <= 0 || gid <= 0 {
		return false
	}
	values := map[string]string{}
	for line := range strings.Lines(status) {
		key, value, _ := strings.Cut(line, ":")
		values[key] = strings.TrimSpace(value)
	}
	for _, name := range []string{"CapInh", "CapAmb"} {
		n, err := strconv.ParseUint(values[name], 16, 64)
		if err != nil || n != 0 {
			return false
		}
	}
	for _, name := range []string{"CapEff", "CapPrm", "CapBnd"} {
		n, err := strconv.ParseUint(values[name], 16, 64)
		if err != nil || n != expectedCaps {
			return false
		}
	}
	return values["NoNewPrivs"] == "1" && values["Seccomp"] == "2"
}

func peerIs(c *net.UnixConn, uid, gid uint32) bool {
	raw, err := c.SyscallConn()
	if err != nil {
		return false
	}
	var peer *syscall.Ucred
	err = raw.Control(func(fd uintptr) {
		peer, _ = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	})
	return err == nil && peer != nil && peer.Uid == uid && peer.Gid == gid
}

func proofFor(p policy, stage string) []byte {
	sum := sha256.Sum256([]byte(stage + "\n" + p.batch))
	return sum[:]
}

func receive(r io.Reader, expected []byte) error {
	buf := make([]byte, len(expected))
	if _, err := io.ReadFull(r, buf); err != nil || !bytes.Equal(buf, expected) {
		return errProof
	}
	return nil
}

func waitForPolicy(pins destinations) error {
	address, err := ownGuard(false)
	if err != nil {
		return err
	}
	p, err := compilePolicy(pins)
	if err != nil {
		return err
	}
	l, err := net.ListenUnix("unix", &net.UnixAddr{Net: "unix", Name: address})
	if err != nil {
		return err
	}
	defer l.Close()
	_ = l.SetDeadline(time.Now().Add(60 * time.Second))
	c, err := l.AcceptUnix()
	if err != nil {
		return errProof
	}
	defer c.Close()
	if !peerIs(c, 0, 0) {
		return errPrivilege
	}
	_ = c.SetDeadline(time.Now().Add(20 * time.Second))
	if _, err := c.Write(proofFor(p, "expected")); err != nil {
		return errProof
	}
	return receive(c, proofFor(p, "installed"))
}

func policyCommand(mode string) error {
	if mode == "netns" {
		id, err := netNamespace()
		if err == nil {
			fmt.Println(id)
		}
		return err
	}
	if mode != "install-policy" {
		return errProof
	}
	address, err := ownGuard(true)
	if err != nil {
		return err
	}
	uid, uidErr := strconv.ParseUint(os.Getenv("ARGUS_UID"), 10, 32)
	gid, gidErr := strconv.ParseUint(os.Getenv("ARGUS_GID"), 10, 32)
	if uidErr != nil || gidErr != nil || uid == 0 || gid == 0 {
		return errPrivilege
	}
	provider := os.Getenv("ARGUS_GUARD_PROVIDER")
	if provider != "default" && provider != "heimdallm" {
		return errProof
	}
	pins, err := loadPins(os.Getenv, provider == "heimdallm")
	if err != nil {
		return err
	}
	p, err := compilePolicy(pins)
	if err != nil {
		return err
	}
	peer, err := net.DialTimeout("unix", address, 3*time.Second)
	if err != nil {
		return errProof
	}
	defer peer.Close()
	c, ok := peer.(*net.UnixConn)
	if !ok {
		return errProof
	}
	if !peerIs(c, uint32(uid), uint32(gid)) {
		return errPrivilege
	}
	_ = c.SetDeadline(time.Now().Add(20 * time.Second))
	if err := receive(c, proofFor(p, "expected")); err != nil {
		return err
	}
	if err := p.install(nft); err != nil {
		return err
	}
	if _, err := c.Write(proofFor(p, "installed")); err != nil {
		return errProof
	}
	return nil
}
