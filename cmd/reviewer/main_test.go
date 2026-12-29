package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoad(t *testing.T) {
	env := map[string]string{"GITHUB_APP_ID": "12", "REVIEWER_TEAM": "16", "REVIEWER_TIMEOUT": "2h"}
	c, err := load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	r := c.service.Review
	if c.appID != 12 || r.Team != 16 || r.Timeout != 2*time.Hour || r.Depth != "standard" || r.Bot != "argus" || c.service.Live || c.admin != "127.0.0.1:7381" {
		t.Fatal("wrong defaults")
	}
	for k, v := range map[string]string{"GITHUB_APP_ID": "x", "REVIEWER_TEAM": "4", "REVIEWER_DEPTH": "huge", "REVIEWER_TIMEOUT": "soon", "REVIEWER_LIVE": "yes", "REVIEWER_ROLE_MODELS": "a=x", "REVIEWER_MODEL": "other", "REVIEWER_ADMIN_ADDR": "0.0.0.0:8080", "REVIEWER_BUDGET_USD": "NaN", "REVIEWER_BOT": "a/b", "REVIEWER_WORK": "relative", "REVIEWER_WORKERS": "20", "REVIEWER_SANDBOX_NETWORK": "true", "REVIEWER_SANDBOX_IMAGE": "untagged"} {
		if _, err := load(func(key string) string {
			if key == k {
				return v
			}
			return ""
		}); err == nil {
			t.Errorf("%s=%s accepted", k, v)
		}
	}
}

func TestFileOnlyConfiguration(t *testing.T) {
	env := map[string]string{"ARGUS_WORKER_MODE": "file-only", "REVIEWER_LIVE": "true"}
	read := func(k string) string { return env[k] }
	c, err := load(read)
	r := c.service.Review
	if err != nil || !r.FileOnly || r.Image != "" || r.Sleipnir != "/usr/local/bin/sleipnir" || !r.Harness().FileOnly {
		t.Fatalf("file-only mode was not selected correctly: %v", err)
	}
	for k, v := range map[string]string{"ARGUS_WORKER_MODE": "unknown", "REVIEWER_LIVE": "false", "SLEIPNIR_BIN": "/tmp/sleipnir", "REVIEWER_SANDBOX_IMAGE": "golang:latest"} {
		prior := env[k]
		env[k] = v
		if _, err := load(read); err == nil {
			t.Errorf("accepted incompatible %s", k)
		}
		env[k] = prior
	}
}

func TestManagedProvidersRequireGuardedConfiguration(t *testing.T) {
	env := map[string]string{
		"ARGUS_MANAGED_PROVIDERS": "1", "ARGUS_WORKER_MODE": "file-only", "REVIEWER_LIVE": "true",
		"REVIEWER_CHATGPT_FILE":  "/run/argus-auth/chatgpt.json",
		"HEIMDALLM_API_KEY_FILE": "/run/argus-providers/heimdallm.key",
		"HTTPS_PROXY":            "http://127.0.0.1:18080",
	}
	read := func(k string) string { return env[k] }
	c, err := load(read)
	if err != nil || !c.service.ManagedProviders {
		t.Fatalf("guarded profile: %v", err)
	}
	for k, prior := range env {
		env[k] = "incompatible"
		if _, err := load(read); err == nil {
			t.Errorf("accepted incompatible %s", k)
		}
		env[k] = prior
	}
	env["ARGUS_MANAGED_PROVIDERS"] = "0"
	if c, err = load(read); err != nil || c.service.ManagedProviders {
		t.Fatal("managed providers must be opt-in")
	}
}

func TestListenUnix(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "service.sock")
	if err := os.WriteFile(file, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := listen("", file); err == nil {
		t.Fatal("overwrote ordinary file")
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	l, err := listen("", file)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	st, err := os.Lstat(file)
	if err != nil || st.Mode().Perm() != 0600 {
		t.Fatal("socket mode")
	}
	if _, err := listen("", file); err == nil {
		t.Fatal("replaced a live socket")
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := listen("", file); err == nil {
		t.Fatal("insecure parent")
	}
}

func TestOfflineStartStop(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(dir, "s")
	for _, k := range []string{"REVIEWER_ADMIN_TOKEN_FILE", "REVIEWER_BENCH_CORPUS", "REVIEWER_MODEL", "REVIEWER_ROLE_MODELS", "REVIEWER_WORK", "REVIEWER_LIVE", "REVIEWER_SANDBOX_NETWORK", "GITHUB_APP_ID", "ARGUS_WORKER_MODE"} {
		t.Setenv(k, "")
	}
	t.Setenv("REVIEWER_ADMIN_TOKEN", strings.Repeat("a", 48))
	t.Setenv("REVIEWER_STATE", filepath.Join(dir, "state"))
	t.Setenv("REVIEWER_SOCKET", socket)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- run(ctx, slog.New(slog.NewTextHandler(io.Discard, nil))) }()
	tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: 10 * time.Second}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Lstat(socket); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("service did not listen")
		}
		select {
		case err := <-done:
			t.Fatal(err)
		case <-time.After(10 * time.Millisecond):
		}
	}
	for path, code := range map[string]int{"/healthz": 200, "/": 200, "/app.js": 200, "/styles.css": 200, "/api/state": 401, "/webhook": 404} {
		resp, err := client.Get("http://127.0.0.1" + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != code {
			t.Errorf("%s status %d", path, resp.StatusCode)
		}
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(socket); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("socket not removed")
	}
}

func TestSecretFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secret")
	t.Setenv("ARGUS_TEST", "fallback")
	t.Setenv("ARGUS_TEST_FILE", path)
	if _, err := secret("ARGUS_TEST"); err == nil {
		t.Fatal("unreadable secret used fallback")
	}
	if err := os.WriteFile(path, []byte("fixture\n"), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := secret("ARGUS_TEST")
	if err != nil || s != "fixture" {
		t.Fatal("secret")
	}
}
