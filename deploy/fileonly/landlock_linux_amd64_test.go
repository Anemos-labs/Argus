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
