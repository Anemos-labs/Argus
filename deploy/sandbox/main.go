//go:build linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	args := os.Args[1:]
	if filepath.Base(os.Args[0]) != "docker" && len(args) > 0 && args[0] == "serve" {
		err := serve(ctx, args[1:])
		stop()
		if err != nil {
			fmt.Fprintln(os.Stderr, "sandbox gateway:", err)
			os.Exit(1)
		}
		return
	}
	result := client(ctx, args, socketPath, os.Getenv("SLEIPNIR_HOME"))
	stop()
	_, _ = os.Stdout.Write(result.Out)
	_, _ = os.Stderr.Write(result.Err)
	os.Exit(result.Code)
}

func client(ctx context.Context, args []string, socket, state string) result {
	r, err := translate(args, state, os.Getuid(), os.Getgid())
	if err != nil {
		return failure("unsupported Docker invocation")
	}
	if r.Op == "empty" {
		return result{}
	}
	if r.Name != "" {
		if err := r.capability(filepath.Dir(state)); err != nil {
			return failure("session unavailable")
		}
	}
	reply := send(ctx, socket, r)
	if r.Op == "remove" && reply.Code == 0 {
		_ = os.Remove(filepath.Join(filepath.Dir(state), ".argus-"+r.Name))
	}
	return reply
}

func send(ctx context.Context, socket string, r request) result {
	body, err := json.Marshal(r)
	if err != nil || len(body) > maxRequest {
		return failure("request too large")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://localhost/v1", bytes.NewReader(body))
	if err != nil {
		return failure("invalid request")
	}
	// No DNS, redirects, TCP or proxy lookup. Speaking HTTP only provides
	// request framing, deadlines and cancellation when the client goes away.
	client := &http.Client{
		Timeout: 11 * time.Minute,
		Transport: &http.Transport{
			DisableKeepAlives:  true,
			DisableCompression: true,
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				dialer := &net.Dialer{Timeout: 3 * time.Second}
				conn, err := dialer.DialContext(ctx, "unix", socket)
				if err != nil {
					return nil, errDenied
				}
				if !sameUser(conn.(*net.UnixConn)) {
					conn.Close()
					return nil, errDenied
				}
				return conn, nil
			},
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return errDenied },
	}
	res, err := client.Do(req)
	if err != nil {
		return failure("isolated engine unavailable")
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, maxReply+1))
	reply := result{Code: -1}
	if err != nil || res.StatusCode != http.StatusOK || len(data) > maxReply ||
		json.Unmarshal(data, &reply) != nil || reply.Code < 0 || reply.Code > 255 ||
		len(reply.Out) > maxOutput || len(reply.Err) > maxOutput {
		return failure("invalid server response")
	}
	return reply
}

func (b *broker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || r.RequestURI != "/v1" {
		http.Error(w, "request refused", http.StatusBadRequest)
		return
	}
	var req request
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRequest))
	d.DisallowUnknownFields()
	if d.Decode(&req) != nil || d.Decode(new(any)) != io.EOF {
		http.Error(w, "request refused", http.StatusBadRequest)
		return
	}
	reply := b.handle(r.Context(), req)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(reply)
}

// sameUser verifies OS credentials, independently of socket file permissions.
func sameUser(c *net.UnixConn) bool {
	return peerPID(c) >= 0
}

func peerPID(c *net.UnixConn) int {
	raw, err := c.SyscallConn()
	if err != nil {
		return -1
	}
	pid := -1
	err = raw.Control(func(fd uintptr) {
		cred, err := syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
		if err == nil && int(cred.Uid) == os.Getuid() {
			pid = int(cred.Pid)
		}
	})
	if err != nil {
		return -1
	}
	return pid
}

type localListener struct {
	*net.UnixListener
	slots chan struct{}
}

func (l *localListener) Accept() (net.Conn, error) {
	for {
		c, err := l.AcceptUnix()
		if err != nil {
			return nil, err
		}
		if sameUser(c) {
			select {
			case l.slots <- struct{}{}:
				return &localConn{UnixConn: c, release: sync.OnceFunc(func() { <-l.slots })}, nil
			default:
			}
		}
		_ = c.Close()
	}
}

type localConn struct {
	*net.UnixConn
	release func()
}

func (c *localConn) Close() error {
	defer c.release()
	return c.UnixConn.Close()
}

func privateDir(path string) bool {
	if !absolute(path) {
		return false
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil || resolved != path {
		return false
	}
	fi, err := os.Stat(path)
	return err == nil && fi.IsDir() && fi.Mode().Perm()&0o077 == 0 && int(fi.Sys().(*syscall.Stat_t).Uid) == os.Getuid()
}

func offline() bool {
	interfaces, err := net.Interfaces()
	if err != nil || len(interfaces) == 0 {
		return false
	}
	for _, it := range interfaces {
		if it.Flags&net.FlagLoopback == 0 {
			return false
		}
	}
	return true
}

// Confirm that the configured daemon itself is in a loopback-only network
// namespace. The gateway and engine must share a PID namespace. The client need
// not do so, and may see the gateway as PID 0 inside its own PID namespace.
func offlineEngine(ctx context.Context, socket string) bool {
	d := net.Dialer{Timeout: 3 * time.Second}
	c, err := d.DialContext(ctx, "unix", socket)
	if err != nil {
		return false
	}
	defer c.Close()
	pid := peerPID(c.(*net.UnixConn))
	if pid <= 0 {
		return false
	}
	f, err := os.Open(fmt.Sprintf("/proc/%d/net/dev", pid))
	if err != nil {
		return false
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 4097))
	return err == nil && len(data) <= 4096 && onlyLoopback(string(data))
}

func onlyLoopback(data string) bool {
	found := false
	for line := range strings.SplitSeq(data, "\n") {
		dev, _, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		if strings.TrimSpace(dev) != "lo" {
			return false
		}
		found = true
	}
	return found
}

func disjoint(paths ...string) bool {
	for i, a := range paths {
		for _, b := range paths[i+1:] {
			if a == b || strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/") {
				return false
			}
		}
	}
	return true
}

func emptyStage(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	_, err = f.Readdirnames(1)
	return err == io.EOF
}

func serve(ctx context.Context, args []string) error {
	var b broker
	var socket, daemon string
	flags := flag.NewFlagSet("serve", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&b.work, "work", "", "reviewer work root")
	flags.StringVar(&b.stage, "stage", "", "broker-private scratch root")
	flags.StringVar(&socket, "socket", "", "client RPC socket path")
	flags.StringVar(&daemon, "daemon", "", "dedicated rootless Docker socket path")
	flags.StringVar(&b.image, "image", "", "preloaded image pinned by digest")
	if flags.Parse(args) != nil || flags.NArg() != 0 || !imageRE.MatchString(b.image) {
		return fmt.Errorf("usage: serve --work DIR --stage DIR --socket PATH --daemon PATH --image NAME@sha256:DIGEST")
	}
	if os.Getuid() <= 0 || os.Getgid() <= 0 || os.Getuid() != os.Geteuid() || os.Getgid() != os.Getegid() || !offline() {
		return fmt.Errorf("requires a dedicated nonroot UID and a loopback-only network namespace")
	}
	if !privateDir(b.work) || !privateDir(b.stage) || !absolute(socket) || !privateDir(filepath.Dir(socket)) ||
		!absolute(daemon) || !privateDir(filepath.Dir(daemon)) ||
		!disjoint(b.work, b.stage, filepath.Dir(socket), filepath.Dir(daemon)) {
		return fmt.Errorf("work, stage, RPC and daemon directories must be separate, private and owned by the service UID")
	}
	fi, err := os.Lstat(daemon)
	if err != nil || fi.Mode()&os.ModeSocket == 0 || int(fi.Sys().(*syscall.Stat_t).Uid) != os.Getuid() {
		return fmt.Errorf("independent daemon socket unavailable")
	}
	// A nonempty area may be left by a crashed broker. Never adopt old jobs
	// or silently accumulate snapshots in a replacement worker.
	if !emptyStage(b.stage) {
		return fmt.Errorf("requires an empty disposable staging directory")
	}
	cfg, err := os.MkdirTemp(b.stage, "engine-client-")
	if err != nil {
		return fmt.Errorf("private Docker configuration unavailable")
	}
	defer os.RemoveAll(cfg)
	b.call = engine("/usr/bin/docker", daemon, cfg)
	b.networkCheck = func(ctx context.Context) bool { return offlineEngine(ctx, daemon) }
	if _, err := b.preflight(ctx); err != nil {
		return fmt.Errorf("rootless daemon, cgroup limits or pinned image unavailable")
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Net: "unix", Name: socket})
	if err != nil {
		return fmt.Errorf("cannot bind RPC socket")
	}
	defer listener.Close()
	if os.Chmod(socket, 0o600) != nil {
		return fmt.Errorf("cannot restrict RPC socket")
	}
	srv := &http.Server{
		Handler: &b, ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 8 * time.Second, WriteTimeout: 11 * time.Minute,
		MaxHeaderBytes: 4096, ErrorLog: log.New(io.Discard, "", 0),
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	srv.SetKeepAlivesEnabled(false)
	done := make(chan error, 1)
	go func() { done <- srv.Serve(&localListener{listener, make(chan struct{}, 32)}) }()
	select {
	case <-ctx.Done():
	case err = <-done:
		err = fmt.Errorf("listener stopped")
	}
	_ = srv.Shutdown(context.Background())
	b.shutdown()
	return err
}
