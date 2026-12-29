package main

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"go/format"
	"os"
	"path/filepath"
)

// Only go commands with -overlay=argus-login.json see the alternate LoginIO,
// the adapter command or its offline tests. The stock login source is intact.
//
//go:embed overlay_login.go
var loginSource []byte

//go:embed overlay_login_checks.go
var loginChecks []byte

//go:embed overlay_native_checks.go
var nativeChecks []byte

func installLogin(dst string) error {
	const stage = "_argus-login"
	dir := filepath.Join(dst, stage)
	if err := os.Mkdir(dir, 0o700); err != nil {
		return err
	}
	// go vet and the test runner need a real working directory even for
	// event handlers supplied entirely through the build overlay.
	if err := os.Mkdir(filepath.Join(dst, "cmd", "argus-login"), 0o700); err != nil {
		return err
	}
	orig, err := os.ReadFile(filepath.Join(dst, "internal", "chatgptauth", "login.go"))
	if err != nil {
		return err
	}
	if err := create(filepath.Join(dir, "login.go"), orig); err != nil {
		return err
	}
	if err := updateSource(dir, "login.go", loginChanges()); err != nil {
		return err
	}
	replace := map[string]string{"internal/chatgptauth/login.go": stage + "/login.go"}
	for _, f := range []struct {
		name, pkg string
		data      []byte
	}{
		{"cmd/argus-login/main.go", "main", loginSource},
		{"cmd/argus-login/main_test.go", "main", loginChecks},
		{"internal/chatgptauth/argus_login_test.go", "chatgptauth", nativeChecks},
	} {
		b, ok := bytes.CutPrefix(f.data, []byte("//go:build ignore\n\n"))
		if !ok || !bytes.HasPrefix(b, []byte("package "+f.pkg+"\n")) {
			return errors.New("invalid login adapter source")
		}
		formatted, err := format.Source(b)
		if err != nil {
			return err
		}
		name := filepath.Base(f.name)
		if err := create(filepath.Join(dir, name), formatted); err != nil {
			return err
		}
		replace[f.name] = stage + "/" + name
	}
	b, err := json.Marshal(struct{ Replace map[string]string }{replace})
	if err != nil {
		return err
	}
	return create(filepath.Join(dst, "argus-login.json"), b)
}

func loginChanges() []change {
	return []change{
		{"type LoginIO struct {", "var argusListen = net.Listen\n\ntype LoginIO struct {\nArgusRedirectPort int"},
		{`ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("a port of this machine is needed to receive the sign-in: %w", err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port`,
			`port := lio.ArgusRedirectPort
	var ln net.Listener
	if port == 0 {
		ln, err = argusListen("tcp", "127.0.0.1:0")
		if err != nil {
			return nil, fmt.Errorf("a port of this machine is needed to receive the sign-in: %w", err)
		}
		defer ln.Close()
		port = ln.Addr().(*net.TCPAddr).Port
	} else if port < 1024 || port > 65535 || lio.Open == nil || lio.Paste == nil || lio.Confirm == nil {
		return nil, errors.New("incomplete managed login")
	}`},
		{"go func() { _ = srv.Serve(ln) }()\n\tdefer srv.Close()", "if ln != nil {\ngo func() { _ = srv.Serve(ln) }()\ndefer srv.Close()\n}"},
		{"if lio.Paste != nil && !opened {", "if lio.Paste != nil && (!opened || lio.ArgusRedirectPort != 0) {"},
	}
}
