//go:build !linux

package main

import "errors"

func policyCommand(string) error {
	return errors.New("namespace egress requires Linux")
}

func waitForPolicy(destinations) error { return policyCommand("") }
