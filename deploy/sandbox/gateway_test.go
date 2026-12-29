//go:build linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// A deterministic, in-memory engine double. None of these tests inspects a
// configured daemon, the host's Docker resources, or a real checkout.
type fakeEngine struct {
	mu          sync.Mutex
	containers  map[string]containerInfo
	creates     [][]string
	execs       [][]string
	inspectFail func(*containerInfo)
	limits      string
	badImage    bool
	badProbe    bool
	interrupt   bool
	failRemove  bool
	removes     int
}

const readyInfo = `{"SecurityOptions":["name=rootless"],"CgroupDriver":"systemd","CgroupVersion":"2","MemoryLimit":true,"PidsLimit":true,"SwapLimit":true,"CpuCfsQuota":true,"CpuCfsPeriod":true}`

func asJSON(value any) result {
	data, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return result{Out: data}
}

func arg(args []string, flag string) string {
	i := slices.Index(args, flag)
	if i < 0 || i+1 >= len(args) {
		return ""
	}
	return args[i+1]
}

func (d *fakeEngine) invoke(ctx context.Context, args ...string) result {
	if ctx.Err() != nil {
		return result{Code: -1}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	switch args[0] {
	case "info":
		if d.limits != "" {
			return result{Out: []byte(d.limits)}
		}
		return result{Out: []byte(readyInfo)}
	case "image":
		cfg := map[string]any{}
		if d.badImage {
			cfg["Volumes"] = map[string]any{"/data": map[string]any{}}
		}
		return asJSON(map[string]any{"Id": testID, "Config": cfg, "RepoDigests": []string{testImage}})
	case "create":
		d.creates = append(d.creates, args)
		if d.containers == nil {
			d.containers = map[string]containerInfo{}
		}
		c := containerInfo{ID: fmt.Sprintf("%064x", len(d.creates)), Image: testID}
		c.Config.User = arg(args, "--user")
		c.Config.WorkingDir = arg(args, "--workdir")
		c.Config.Labels = map[string]string{ownerLabel: strings.TrimPrefix(arg(args, "--label"), ownerLabel+"=")}
		h := &c.HostConfig
		h.ReadonlyRootfs, h.CgroupnsMode, h.IpcMode = slices.Contains(args, "--read-only"), arg(args, "--cgroupns"), arg(args, "--ipc")
		h.NetworkMode, h.CapDrop, h.SecurityOpt = arg(args, "--network"), []string{arg(args, "--cap-drop")}, []string{arg(args, "--security-opt")}
		h.PidsLimit, h.Memory, h.MemorySwap, h.NanoCpus = pidLimit, memoryBytes, memoryBytes, cpuNanos
		bind := strings.Split(arg(args, "--mount"), ",")
		_ = json.Unmarshal(asJSON([]map[string]string{{
			"Type": "bind", "Source": strings.TrimPrefix(bind[1], "source="),
			"Destination": strings.TrimPrefix(bind[2], "target="), "Propagation": "rprivate",
		}}).Out, &c.Mounts)
		d.containers[c.ID] = c
		return result{Out: []byte(c.ID + "\n")}
	case "start":
		c := d.containers[args[1]]
		c.State.Running = true
		d.containers[c.ID] = c
		return result{}
	case "container":
		c, ok := d.containers[args[len(args)-1]]
		if !ok {
			return result{Code: 1}
		}
		if d.inspectFail != nil {
			d.inspectFail(&c)
		}
		return asJSON(c)
	case "exec":
		if args[len(args)-1] == verifyRuntime {
			if d.badProbe {
				return result{Code: 1}
			}
			return result{}
		}
		d.execs = append(d.execs, args)
		if d.interrupt {
			return result{Code: -1}
		}
		return result{Out: []byte("example\n"), Err: []byte("stderr\n"), Code: 3}
	case "rm":
		if d.failRemove {
			return result{Code: 1}
		}
		if _, ok := d.containers[args[2]]; !ok || args[1] != "--force" || !hexRE.MatchString(args[2]) {
			return result{Code: 1}
		}
		delete(d.containers, args[2])
		d.removes++
		return result{}
	}
	return result{Code: 1}
}

func testBroker(t *testing.T, d *fakeEngine) (*broker, fixture, request) {
	t.Helper()
	f := setup(t)
	b := &broker{work: f.root, stage: f.stage, image: testImage, call: d.invoke, networkCheck: func(context.Context) bool { return true }}
	t.Cleanup(b.shutdown)
	return b, f, request{Op: "create", Name: testName, Src: f.src, Image: testImage, Token: nonce()}
}

func command(r request) request {
	r.Op, r.Image, r.Dir, r.RunID = "exec", "", r.Src, "0123456789abcdef"
	r.Args = []string{"bash", "-lc", "echo example"}
	return r
}

func TestGatewayLifecycle(t *testing.T) {
	d := &fakeEngine{}
	b, f, r := testBroker(t, d)
	socket := filepath.Join(t.TempDir(), "test.sock")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Net: "unix", Name: socket})
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: b}
	go func() { _ = srv.Serve(&localListener{listener, make(chan struct{}, 8)}) }()
	defer srv.Close()
	ctx := t.Context()
	if got := client(ctx, []string{"version", "--format", "{{.Server.Version}}"}, socket, f.state); got.Code != 0 {
		t.Fatal("readiness check failed")
	}
	if got := client(ctx, []string{"image", "inspect", "--format", "{{.Id}}", testImage}, socket, f.state); got.Code != 0 {
		t.Fatal("image inspection failed")
	}
	// Direct RPC exercises the full wire protocol even in root CI runners,
	// where the production CLI must refuse user-controlled commands.
	var run, out, remove result
	if os.Getuid() != 0 && os.Getgid() != 0 {
		run = client(ctx, runArgs(f.src, f.state, os.Getuid(), os.Getgid()), socket, f.state)
		out = client(ctx, execArgs(f.src), socket, f.state)
		remove = client(ctx, []string{"rm", "--force", testName}, socket, f.state)
	} else {
		run = send(ctx, socket, r)
		out = send(ctx, socket, command(r))
		r.Op, r.Image = "remove", ""
		remove = send(ctx, socket, r)
	}
	if run.Code != 0 || remove.Code != 0 || out.Code != 3 || string(out.Out) != "example\n" || string(out.Err) != "stderr\n" {
		t.Fatalf("unexpected create/exec/remove responses %d %d %d", run.Code, out.Code, remove.Code)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.creates) != 1 || len(d.execs) != 1 || d.removes != 1 || len(d.containers) != 0 {
		t.Fatal("unexpected engine calls or container left behind")
	}
	args := d.creates[0]
	for key, value := range map[string]string{
		"--network": "none", "--cap-drop": "ALL", "--security-opt": "no-new-privileges",
		"--memory": "1g", "--memory-swap": "1g", "--pids-limit": "256", "--cpus": "1",
		"--user": "65534:65534", "--entrypoint": "/bin/sleep", "--log-driver": "none",
	} {
		if arg(args, key) != value {
			t.Errorf("missing mandatory %s", key)
		}
	}
	for _, required := range []string{"--pull=never", "--read-only", "--no-healthcheck", "--rm", testID} {
		if !slices.Contains(args, required) {
			t.Errorf("missing %s", required)
		}
	}
	mount := arg(args, "--mount")
	if !strings.HasPrefix(mount, "type=bind,source="+f.stage+"/job-") ||
		!strings.HasSuffix(mount, "/src,target="+f.src+",readonly,bind-recursive=disabled,bind-propagation=rprivate") {
		t.Fatal("incorrect bind policy")
	}
	for _, forbidden := range []string{f.state, "argus-home-", "discard-me", "docker.sock", "privileged", r.Token, r.Name, "--volume"} {
		if strings.Contains(strings.Join(args, " "), forbidden) || strings.Contains(strings.Join(d.execs[0], " "), forbidden) {
			t.Errorf("forwarded forbidden host input")
		}
	}
	if !hexRE.MatchString(arg(d.execs[0], "--")) {
		t.Fatal("exec not restricted to a full container ID")
	}
	if files, err := os.ReadDir(f.stage); err != nil || len(files) != 0 {
		t.Fatal("staging retained data")
	}
}

func TestBrokerRefusesInvalidRPC(t *testing.T) {
	d := &fakeEngine{}
	b, f, r := testBroker(t, d)
	for _, mutate := range []func(*request){
		func(r *request) { r.Src = f.state },
		func(r *request) { r.Src = f.src + "/../src" },
		func(r *request) { r.Src = "/unrelated/job-1/src" },
		func(r *request) { r.Name = "unowned" },
		func(r *request) { r.Image = "mutable:latest" },
		func(r *request) { r.Token = "" },
		func(r *request) { r.Args = []string{"--network", "bridge"} },
		func(r *request) { r.Op = "pull" },
	} {
		bad := r
		mutate(&bad)
		if b.handle(t.Context(), bad).Code == 0 {
			t.Fatal("invalid create request accepted")
		}
	}
	for _, body := range []string{`{"op":"ready","extra":1}`, `{"op":"ready"}{}`, strings.Repeat(" ", maxRequest+1)} {
		w := httptest.NewRecorder()
		b.ServeHTTP(w, httptest.NewRequest("POST", "/v1", strings.NewReader(body)))
		if w.Code != http.StatusBadRequest {
			t.Fatal("invalid envelope accepted")
		}
	}
	if len(d.creates) != 0 || b.handle(t.Context(), r).Code != 0 || b.handle(t.Context(), r).Code == 0 {
		t.Fatal("unexpected session admission")
	}
	for _, mutate := range []func(*request){
		func(r *request) { r.Token = nonce() },
		func(r *request) { r.Src, r.Dir = f.root+"/job-2/src", f.root+"/job-2/src" },
		func(r *request) { r.Name = "sleipnir-sbx-bbccddeeff00" },
		func(r *request) { r.Dir = f.state },
		func(r *request) { r.Args = []string{"--user", "0"} },
		func(r *request) { r.Args = []string{"bash", strings.Repeat("x", maxArgs)} },
		func(r *request) { r.Args = []string{"foo\x00"} },
		func(r *request) { r.RunID = "invalid" },
	} {
		bad := command(r)
		mutate(&bad)
		if b.handle(t.Context(), bad).Code != 125 {
			t.Fatal("invalid exec request accepted")
		}
	}
	if len(d.execs) > 0 {
		t.Fatal("unowned command reached engine")
	}
}

func TestBrokerEnforcesIsolation(t *testing.T) {
	for _, tc := range []struct {
		name string
		d    *fakeEngine
	}{
		{"rootful", &fakeEngine{limits: strings.ReplaceAll(readyInfo, "rootless", "other")}},
		{"cpu", &fakeEngine{limits: strings.Replace(readyInfo, `"CpuCfsQuota":true`, `"CpuCfsQuota":false`, 1)}},
		{"cgroups", &fakeEngine{limits: strings.Replace(readyInfo, `"2"`, `"1"`, 1)}},
		{"volumes", &fakeEngine{badImage: true}},
		{"runtime", &fakeEngine{badProbe: true}},
		{"network", &fakeEngine{inspectFail: func(c *containerInfo) { c.HostConfig.NetworkMode = "bridge" }}},
		{"caps", &fakeEngine{inspectFail: func(c *containerInfo) { c.HostConfig.CapAdd = []string{"EXTRA"} }}},
		{"memory", &fakeEngine{inspectFail: func(c *containerInfo) { c.HostConfig.Memory = 0 }}},
		{"mount", &fakeEngine{inspectFail: func(c *containerInfo) { c.Mounts[0].RW = true }}},
		{"privileged", &fakeEngine{inspectFail: func(c *containerInfo) { c.HostConfig.Privileged = true }}},
		{"wrong-owner", &fakeEngine{inspectFail: func(c *containerInfo) { c.Config.Labels[ownerLabel] = "other" }}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, _, r := testBroker(t, tc.d)
			if b.handle(t.Context(), r).Code == 0 || len(tc.d.execs) != 0 {
				t.Fatal("created a session without isolation")
			}
			if tc.name == "wrong-owner" && tc.d.removes != 0 {
				t.Fatal("removed another owner's container")
			}
			if files, err := os.ReadDir(b.stage); err != nil || len(files) != 0 {
				t.Fatal("checkout retained after failed start")
			}
		})
	}
}

func TestConcurrentSwarms(t *testing.T) {
	d := &fakeEngine{}
	b, _, r := testBroker(t, d)
	var ready, failed atomic.Int32
	var wg sync.WaitGroup
	for i := range maxLeases + 3 {
		wg.Go(func() {
			j := r
			j.Name = fmt.Sprintf("sleipnir-sbx-%012x", i)
			j.Token = nonce()
			if b.handle(t.Context(), j).Code != 0 {
				failed.Add(1)
				return
			}
			if b.handle(t.Context(), command(j)).Code != 3 {
				t.Error("command failed in own lease")
			}
			ready.Add(1)
		})
	}
	wg.Wait()
	if ready.Load() != maxLeases || failed.Load() != 3 || len(d.creates) != maxLeases {
		t.Fatal("session cap not respected")
	}
	b.shutdown()
	if len(b.jobs) != 0 || len(d.containers) != 0 {
		t.Fatal("shutdown left leases")
	}
}

func TestDisconnectOrExcessOutputEndsLease(t *testing.T) {
	d := &fakeEngine{interrupt: true}
	b, _, r := testBroker(t, d)
	if b.handle(t.Context(), r).Code != 0 || b.handle(t.Context(), command(r)).Code != 125 || d.removes != 1 {
		t.Fatal("interruption did not stop container")
	}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	w := capture{stop: stop}
	_, _ = w.Write(bytes.Repeat([]byte("x"), maxOutput+1))
	if ctx.Err() == nil || w.b.Len() > maxOutput {
		t.Fatal("output limit did not abort command")
	}
}

func TestCleanupFailureStopsAdmission(t *testing.T) {
	d := &fakeEngine{failRemove: true}
	b, f, r := testBroker(t, d)
	if !emptyStage(f.stage) || b.handle(t.Context(), r).Code != 0 || emptyStage(f.stage) {
		t.Fatal("unexpected staging state")
	}
	remove := r
	remove.Op, remove.Image = "remove", ""
	if b.handle(t.Context(), remove).Code == 0 {
		t.Fatal("reported success before confirming cleanup")
	}
	if b.handle(t.Context(), r).Code == 0 || b.handle(t.Context(), request{Op: "ready"}).Code == 0 {
		t.Fatal("broker admitted work with unresolved cleanup")
	}
	if !emptyStage(f.stage) {
		t.Fatal("staging left behind after engine failure")
	}
}

func TestEngineNetworkBoundary(t *testing.T) {
	for _, data := range []string{"", "unreadable", "eth0: 00\n lo: 00", "lo: 00\n docker0: 00"} {
		if onlyLoopback(data) {
			t.Error("accepted unknown or networked engine namespace")
		}
	}
	if !onlyLoopback("Inter-| Receive | Transmit\n face | bytes | bytes\n    lo: 0 0 0 0\n") {
		t.Fatal("rejected loopback-only namespace")
	}
	d := &fakeEngine{}
	b, _, r := testBroker(t, d)
	b.networkCheck = func(context.Context) bool { return false }
	if b.handle(t.Context(), r).Code == 0 || len(d.creates) != 0 {
		t.Fatal("used a networked engine")
	}
}

func TestEngineSubprocessContract(t *testing.T) {
	// Execute a test fixture under the same stripped environment as Docker.
	// Its synthetic arguments do not name any real socket.
	t.Setenv("ARGUS_TEST_SECRET", "must-not-reach-child")
	t.Setenv("DOCKER_HOST", "invalid")
	dir := t.TempDir()
	bin := filepath.Join(dir, "test-command")
	script := `#!/bin/sh
set -eu
test -z "${ARGUS_TEST_SECRET:-}"
test -z "${DOCKER_HOST:-}"
test "$1" = --config
test "$2" = "$HOME"
test "$3" = --host
test "$4" = unix:///synthetic.sock
test "$5" = fixture
printf sample
printf diagnostic >&2
exit 7
`
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	call := engine(bin, "/synthetic.sock", dir)
	r := call(t.Context(), "fixture")
	if r.Code != 7 || string(r.Out) != "sample" || string(r.Err) != "diagnostic" {
		t.Fatal("environment, argument or output contract changed")
	}
	ctx, stop := context.WithCancel(t.Context())
	stop()
	if call(ctx, "fixture").Code >= 0 {
		t.Fatal("canceled process started")
	}
}
