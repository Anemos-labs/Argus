// Command reviewer serves the local Argus console and, when explicitly
// enabled, the GitHub webhook on a separate listener.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/anemos-labs/argus/internal/appconfig"
	"github.com/anemos-labs/argus/internal/console"
	"github.com/anemos-labs/argus/internal/harness"
	"github.com/anemos-labs/argus/internal/review"
)

var version = "dev"

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx, log); err != nil {
		log.Error("argus", "err", err)
		os.Exit(1)
	}
}

type config struct {
	admin, socket, addr, hookSocket string
	appID                           int64
	service                         console.Config
}

func run(ctx context.Context, log *slog.Logger) error {
	cfg, err := load(os.Getenv)
	if err != nil {
		return err
	}
	token, err := secret("REVIEWER_ADMIN_TOKEN")
	if err != nil {
		return err
	}
	if cfg.appID != 0 {
		key, err := secret("GITHUB_APP_PRIVATE_KEY")
		if err != nil {
			return err
		}
		sig, err := secret("GITHUB_WEBHOOK_SECRET")
		if err != nil {
			return err
		}
		cfg.service.Credentials = &appconfig.Input{AppID: cfg.appID, PrivateKey: key, WebhookSecret: sig}
	}
	cfg.service.Log = log
	admin, err := listen(cfg.admin, cfg.socket)
	if err != nil {
		return err
	}
	defer admin.Close()
	service, err := console.Open(ctx, cfg.service)
	if err != nil {
		return err
	}
	defer service.Close()
	ui, err := service.Admin(token)
	if err != nil {
		return err
	}
	endpoints := []endpoint{{listener: admin, handler: ui}}
	if cfg.service.Live {
		hook, err := listen(cfg.addr, cfg.hookSocket)
		if err != nil {
			return err
		}
		defer hook.Close()
		endpoints = append(endpoints, endpoint{listener: hook, handler: service.Webhook()})
	}
	log.Info("Argus ready", "admin", admin.Addr().String(), "live", cfg.service.Live, "workers", cfg.service.Workers)
	return serve(ctx, endpoints)
}

type endpoint struct {
	listener net.Listener
	handler  http.Handler
}

func serve(ctx context.Context, endpoints []endpoint) error {
	servers := make([]*http.Server, len(endpoints))
	done := make(chan error, len(endpoints))
	for i, e := range endpoints {
		srv := &http.Server{Handler: e.handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 20 * time.Second, WriteTimeout: 150 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 32 << 10}
		servers[i] = srv
		go func() { done <- srv.Serve(e.listener) }()
	}
	var err error
	select {
	case <-ctx.Done():
	case err = <-done:
	}
	drain, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, srv := range servers {
		if srv.Shutdown(drain) != nil {
			_ = srv.Close()
		}
	}
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func listen(addr, socket string) (net.Listener, error) {
	if socket == "" {
		return net.Listen("tcp", addr)
	}
	if !filepath.IsAbs(socket) || filepath.Clean(socket) != socket {
		return nil, errors.New("choose an absolute socket path")
	}
	dir := filepath.Dir(socket)
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("socket directory must be private (0700)")
	}
	if fi, e := os.Lstat(socket); e == nil {
		if fi.Mode()&os.ModeSocket == 0 {
			return nil, errors.New("refusing to replace a non-socket")
		}
		probe, dialErr := net.DialTimeout("unix", socket, time.Second)
		if dialErr == nil {
			probe.Close()
			return nil, errors.New("another service is listening on the socket")
		}
		if !errors.Is(dialErr, syscall.ECONNREFUSED) {
			return nil, errors.New("could not check the existing socket")
		}
		if e = os.Remove(socket); e != nil {
			return nil, e
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return nil, e
	}
	l, err := net.Listen("unix", socket)
	if err != nil {
		return nil, err
	}
	if err = os.Chmod(socket, 0600); err != nil {
		l.Close()
		return nil, err
	}
	return l, nil
}

func load(get func(string) string) (config, error) {
	def := func(k, d string) string {
		if v := strings.TrimSpace(get(k)); v != "" {
			return v
		}
		return d
	}
	var c config
	var err error
	if app := def("GITHUB_APP_ID", ""); app != "" {
		if c.appID, err = strconv.ParseInt(app, 10, 64); err != nil || c.appID <= 0 {
			return c, errors.New("GITHUB_APP_ID must be a positive integer")
		}
	}
	c.admin, c.socket = def("REVIEWER_ADMIN_ADDR", "127.0.0.1:7381"), def("REVIEWER_SOCKET", "")
	if c.socket == "" {
		host, _, e := net.SplitHostPort(c.admin)
		if e != nil || host != "127.0.0.1" && host != "::1" {
			return c, errors.New("REVIEWER_ADMIN_ADDR must be loopback")
		}
	}
	c.addr, c.hookSocket = def("REVIEWER_ADDR", "127.0.0.1:8080"), def("REVIEWER_WEBHOOK_SOCKET", "")
	if c.socket != "" && c.socket == c.hookSocket {
		return c, errors.New("admin and webhook sockets must be separate")
	}
	s := &c.service
	s.Version = version
	s.State = def("REVIEWER_STATE", "/var/lib/argus/state")
	s.API = def("GITHUB_API_URL", "")
	s.Corpus = def("REVIEWER_BENCH_CORPUS", "")
	switch def("REVIEWER_LIVE", "false") {
	case "true":
		s.Live = true
	case "false":
	default:
		return c, errors.New("REVIEWER_LIVE must be true or false")
	}
	if s.Workers, err = strconv.Atoi(def("REVIEWER_WORKERS", "1")); err != nil || s.Workers < 1 || s.Workers > 16 {
		return c, errors.New("REVIEWER_WORKERS must be 1 to 16")
	}
	r := review.Config{Work: def("REVIEWER_WORK", filepath.Join(s.State, "work")), Sleipnir: def("SLEIPNIR_BIN", "sleipnir"), ChatGPTFile: def("REVIEWER_CHATGPT_FILE", ""), HeimdallmKey: def("HEIMDALLM_API_KEY_FILE", ""), Bot: def("REVIEWER_BOT", "argus"), Image: def("REVIEWER_SANDBOX_IMAGE", harness.DefaultImage), Depth: def("REVIEWER_DEPTH", "standard")}
	switch def("ARGUS_WORKER_MODE", "docker") {
	case "docker":
	case "file-only":
		if !s.Live || def("SLEIPNIR_BIN", harness.FileOnlyBinary) != harness.FileOnlyBinary || def("REVIEWER_SANDBOX_IMAGE", "") != "" {
			return c, errors.New("file-only workers require live mode, packaged Sleipnir and no sandbox image")
		}
		r.FileOnly, r.Sleipnir, r.Image = true, harness.FileOnlyBinary, ""
	default:
		return c, errors.New("ARGUS_WORKER_MODE must be docker or file-only")
	}
	switch def("ARGUS_MANAGED_PROVIDERS", "0") {
	case "0":
	case "1":
		if !r.FileOnly || r.ChatGPTFile != "/run/argus-auth/chatgpt.json" ||
			r.HeimdallmKey != "/run/argus-providers/heimdallm.key" || def("HTTPS_PROXY", "") != "http://127.0.0.1:18080" {
			return c, errors.New("managed providers require the guarded file-only profile")
		}
		s.ManagedProviders = true
	default:
		return c, errors.New("ARGUS_MANAGED_PROVIDERS must be 0 or 1")
	}
	if !regexp.MustCompile("^[a-zA-Z0-9_-]{1,64}$").MatchString(r.Bot) {
		return c, errors.New("invalid bot name")
	}
	if !filepath.IsAbs(s.State) || !filepath.IsAbs(r.Work) || filepath.Clean(s.State) == filepath.Clean(r.Work) {
		return c, errors.New("state and work must be distinct absolute directories")
	}
	if r.Team, err = strconv.Atoi(def("REVIEWER_TEAM", "8")); err != nil {
		return c, errors.New("invalid team size")
	}
	if r.Budget, err = strconv.ParseFloat(def("REVIEWER_BUDGET_USD", "4"), 64); err != nil || r.Budget < .1 || r.Budget > 100 {
		return c, errors.New("review budget must be 0.10 to 100 USD")
	}
	if r.Timeout, err = time.ParseDuration(def("REVIEWER_TIMEOUT", "90m")); err != nil || r.Timeout < time.Minute || r.Timeout > 4*time.Hour || r.Timeout%time.Minute != 0 {
		return c, errors.New("review timeout must be 1 to 240 whole minutes")
	}
	if err = r.Harness().Validate(); err != nil {
		return c, err
	}
	if def("REVIEWER_SANDBOX_NETWORK", "false") != "false" {
		return c, errors.New("networked review sandboxes are not supported")
	}
	if model := def("REVIEWER_MODEL", harness.Model); model != harness.Model || def("REVIEWER_ROLE_MODELS", "") != "" {
		return c, errors.New("configure models per project in Argus and remove legacy model overrides")
	}
	s.Review = r
	return c, nil
}

func secret(name string) (string, error) {
	if path := os.Getenv(name + "_FILE"); path != "" {
		b, err := os.ReadFile(path)
		if err != nil || len(b) > 96<<10 {
			return "", fmt.Errorf("could not load %s_FILE", name)
		}
		return strings.TrimSpace(string(b)), nil
	}
	if v := os.Getenv(name); v != "" {
		return strings.TrimSpace(strings.ReplaceAll(v, `\n`, "\n")), nil
	}
	return "", fmt.Errorf("set %s_FILE or %s", name, name)
}
