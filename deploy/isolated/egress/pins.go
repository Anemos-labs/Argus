package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"slices"
	"strings"
	"time"
)

// Only the operator-side resolve command uses DNS. The broker dials IP literals
// approved before it starts. Its configuration cannot add another destination.
type destination struct{ host, key string }

var allowed = []destination{
	{"github.com", "ARGUS_GITHUB_IPV4"},
	{"api.github.com", "ARGUS_API_IPV4"},
	{"api.openai.com", "ARGUS_OPENAI_IPV4"},
	{"auth.openai.com", "ARGUS_AUTH_IPV4"},
}

func targets(heimdallm bool) []destination {
	if heimdallm {
		return append(slices.Clone(allowed), destination{"api-staging.heimdallm.com", "ARGUS_HEIMDALLM_IPV4"})
	}
	return allowed
}

type destinations map[string][]netip.Addr

// Exclude every IANA special-use IPv4 block, including carrier NAT, link-local,
// benchmarking, protocol assignment, 6to4 and documentation ranges. An external
// firewall also excludes the deployment's own public IPs, internal routes and LAN.
var reserved = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("127.0.0.0/8"),
	netip.MustParsePrefix("169.254.0.0/16"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.31.196.0/24"),
	netip.MustParsePrefix("192.52.193.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"),
	netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("192.175.48.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("224.0.0.0/3"),
}

func public(a netip.Addr) bool {
	return a.Is4() && a.IsGlobalUnicast() && !slices.ContainsFunc(reserved, func(p netip.Prefix) bool {
		return p.Contains(a)
	})
}

func loadPins(get func(string) string, heimdallm bool) (destinations, error) {
	pins := make(destinations)
	for _, target := range targets(heimdallm) {
		raw := strings.Split(get(target.key), ",")
		if len(raw) > 16 {
			return nil, fmt.Errorf("too many IPs in %s", target.key)
		}
		for _, item := range raw {
			addr, err := netip.ParseAddr(item)
			if err != nil || !public(addr) {
				return nil, fmt.Errorf("expected public IPv4 addresses in %s", target.key)
			}
			if !slices.Contains(pins[target.host], addr) {
				pins[target.host] = append(pins[target.host], addr)
			}
		}
	}
	return pins, nil
}

type lookupFunc func(context.Context, string, string) ([]netip.Addr, error)

func resolve(heimdallm bool, lookup lookupFunc, out io.Writer) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	env := map[string]string{}
	for _, target := range targets(heimdallm) {
		addrs, err := lookup(ctx, "ip4", target.host+".")
		if err != nil || len(addrs) == 0 {
			return errors.New("failed to resolve " + target.host)
		}
		var ips []string
		for _, a := range addrs {
			ips = append(ips, a.String())
		}
		env[target.key] = strings.Join(ips, ",")
	}
	if _, err := loadPins(func(key string) string { return env[key] }, heimdallm); err != nil {
		return err
	}
	for _, target := range targets(heimdallm) {
		if _, err := fmt.Fprintln(out, target.key+"="+env[target.key]); err != nil {
			return err
		}
	}
	return nil
}
