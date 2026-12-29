//go:build linux && amd64

package main

import "testing"

func TestABICapability(t *testing.T) {
	abi, err := landlockABI()
	if err != nil {
		t.Skip(err)
	}
	t.Logf("Landlock ABI %d", abi)
}

func TestRulesetABI(t *testing.T) {
	for _, tc := range []struct {
		abi, size      uintptr
		fs, net, scope uint64
	}{
		{4, 16, 0x7fff, 3, 0},
		{5, 16, 0xffff, 3, 0},
		{6, 24, 0xffff, 3, 3},
		{8, 24, 0xffff, 3, 3},
		{9, 24, 0x1ffff, 3, 3},
		{10, 24, 0x1ffff, 15, 3},
	} {
		rule, size := rulesetFor(tc.abi)
		if size != tc.size || rule.FS != tc.fs || rule.Net != tc.net || rule.Scoped != tc.scope {
			t.Errorf("wrong restrictions for ABI %d: %+v, size %d", tc.abi, rule, size)
		}
	}
}
