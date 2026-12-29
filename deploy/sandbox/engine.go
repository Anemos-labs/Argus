//go:build linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	memoryBytes = 1 << 30
	pidLimit    = 256
	cpuNanos    = 1_000_000_000
	sandboxUID  = "65534:65534"
	ownerLabel  = "io.argus.lease"
)

// invoke is injected in tests. No test requires access to a Docker socket.
type invoke func(context.Context, ...string) result

func engine(bin, socket, config string) invoke {
	return func(ctx context.Context, args ...string) result {
		ctx, stop := context.WithCancel(ctx)
		defer stop()
		out := &capture{stop: stop}
		errOut := &capture{stop: stop}
		cmd := exec.CommandContext(ctx, bin, append([]string{"--config", config, "--host", "unix://" + socket}, args...)...)
		cmd.Dir = "/"
		cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + config, "LANG=C.UTF-8"}
		cmd.Stdout, cmd.Stderr = out, errOut
		cmd.WaitDelay = 3 * time.Second
		err := cmd.Run()
		if ctx.Err() != nil || cmd.ProcessState == nil || (err != nil && cmd.ProcessState.ExitCode() <= 0) {
			return result{Code: -1}
		}
		return result{Code: cmd.ProcessState.ExitCode(), Out: out.b.Bytes(), Err: errOut.b.Bytes()}
	}
}

type capture struct {
	b    bytes.Buffer
	stop context.CancelFunc
}

func (c *capture) Write(p []byte) (int, error) {
	if len(p) > maxOutput-c.b.Len() {
		c.stop()
		return len(p), nil
	}
	return c.b.Write(p)
}

// preflight checks the independent daemon and resolves only an already loaded,
// pinned image. Rootless engines can ignore limits without systemd and cgroup v2.
func (b *broker) preflight(ctx context.Context) (string, error) {
	ctx, stop := context.WithTimeout(ctx, 15*time.Second)
	defer stop()
	b.mu.Lock()
	blocked := b.blocked
	b.mu.Unlock()
	if blocked || b.networkCheck == nil || !b.networkCheck(ctx) {
		return "", errDenied
	}
	var engineInfo struct {
		SecurityOptions                   []string
		CgroupDriver, CgroupVersion       string
		MemoryLimit, SwapLimit, PidsLimit bool
		CpuCfsQuota, CpuCfsPeriod         bool
	}
	info := b.call(ctx, "info", "--format", "{{json .}}")
	if info.Code != 0 || json.Unmarshal(info.Out, &engineInfo) != nil ||
		!slices.Contains(engineInfo.SecurityOptions, "name=rootless") ||
		engineInfo.CgroupDriver != "systemd" || engineInfo.CgroupVersion != "2" ||
		!engineInfo.CpuCfsPeriod || !engineInfo.CpuCfsQuota || !engineInfo.MemoryLimit ||
		!engineInfo.PidsLimit || !engineInfo.SwapLimit {
		return "", errDenied
	}
	var imageInfo struct {
		ID          string
		RepoDigests []string
		Config      struct{ Volumes map[string]json.RawMessage }
	}
	image := b.call(ctx, "image", "inspect", "--format", "{{json .}}", b.image)
	if image.Code != 0 || json.Unmarshal(image.Out, &imageInfo) != nil ||
		!strings.HasPrefix(imageInfo.ID, "sha256:") || !hexRE.MatchString(strings.TrimPrefix(imageInfo.ID, "sha256:")) ||
		len(imageInfo.Config.Volumes) != 0 {
		return "", errDenied
	}
	if b.image != imageInfo.ID {
		_, digest, ok := strings.Cut(b.image, "@")
		if !ok || !slices.ContainsFunc(imageInfo.RepoDigests, func(r string) bool {
			return strings.HasSuffix(r, "@"+digest)
		}) {
			return "", errDenied
		}
	}
	return imageInfo.ID, nil
}

// createArgs reconstructs every Docker option. The only bind source is a
// broker-owned immutable snapshot. The caller cannot select a daemon, network,
// volume, device, UID, entrypoint, environment, caps or isolation profile.
func (l *lease) createArgs() []string {
	return []string{
		"create", "--rm", "--init", "--pull=never",
		"--name", "argus-" + l.owner, "--label", ownerLabel + "=" + l.owner,
		"--network", "none", "--ipc", "private", "--cgroupns", "private",
		"--user", sandboxUID, "--cap-drop", "ALL", "--security-opt", "no-new-privileges",
		"--read-only", "--no-healthcheck", "--log-driver", "none",
		"--memory", "1g", "--memory-swap", "1g", "--pids-limit", "256", "--cpus", "1",
		"--ulimit", "nofile=4096:4096", "--ulimit", "core=0:0", "--shm-size", "32m",
		"--tmpfs", "/tmp:rw,exec,nosuid,nodev,size=512m,mode=1777",
		"--env", "HOME=/tmp/home", "--env", "TMPDIR=/tmp", "--env", "GIT_TERMINAL_PROMPT=0",
		"--env", "GIT_CONFIG_COUNT=3", "--env", "GIT_CONFIG_KEY_0=safe.directory", "--env", "GIT_CONFIG_VALUE_0=" + l.src,
		"--env", "GIT_CONFIG_KEY_1=core.hooksPath", "--env", "GIT_CONFIG_VALUE_1=/dev/null",
		"--env", "GIT_CONFIG_KEY_2=core.fsmonitor", "--env", "GIT_CONFIG_VALUE_2=false",
		"--mount", "type=bind,source=" + filepath.Join(l.snapshot, "src") + ",target=" + l.src + ",readonly,bind-recursive=disabled,bind-propagation=rprivate",
		"--workdir", l.src, "--entrypoint", "/bin/sleep", l.imageID, "7200",
	}
}

type containerInfo struct {
	ID, Image string
	State     struct{ Running bool }
	Config    struct {
		Labels           map[string]string
		User, WorkingDir string
	}
	HostConfig struct {
		NetworkMode, PidMode, IpcMode, CgroupnsMode string
		Privileged, ReadonlyRootfs                  bool
		CapAdd, CapDrop, SecurityOpt, VolumesFrom   []string
		Devices                                     []json.RawMessage
		Memory, MemorySwap, NanoCpus, PidsLimit     int64
	}
	Mounts []struct {
		Type, Source, Destination, Propagation string
		RW                                     bool
	}
}

func (l *lease) inspect(ctx context.Context, call invoke) (containerInfo, bool) {
	var c containerInfo
	if !hexRE.MatchString(l.id) {
		return c, false
	}
	r := call(ctx, "container", "inspect", "--format", "{{json .}}", l.id)
	if r.Code != 0 || json.Unmarshal(r.Out, &c) != nil || c.ID != l.id || c.Config.Labels[ownerLabel] != l.owner {
		return containerInfo{}, false
	}
	return c, true
}

// Recheck ownership and the effective policy immediately before each exec.
// The daemon never receives a caller-supplied container name or prefix.
func (l *lease) allowed(ctx context.Context, call invoke) bool {
	c, owned := l.inspect(ctx, call)
	h := c.HostConfig
	if !owned || !c.State.Running || c.Image != l.imageID || c.Config.User != sandboxUID ||
		c.Config.WorkingDir != l.src || h.Privileged || !h.ReadonlyRootfs ||
		h.NetworkMode != "none" || h.IpcMode != "private" || h.CgroupnsMode != "private" ||
		(h.PidMode != "" && h.PidMode != "private") || len(h.Devices)+len(h.CapAdd)+len(h.VolumesFrom) != 0 ||
		!slices.Contains(h.CapDrop, "ALL") || !slices.Contains(h.SecurityOpt, "no-new-privileges") ||
		h.Memory != memoryBytes || h.MemorySwap != memoryBytes || h.PidsLimit != pidLimit || h.NanoCpus != cpuNanos {
		return false
	}
	bind := false
	for _, m := range c.Mounts {
		if m.Type == "tmpfs" && m.Destination == "/tmp" {
			continue
		}
		if bind || m.Type != "bind" || m.RW || m.Destination != l.src || m.Source != filepath.Join(l.snapshot, "src") ||
			m.Propagation != "rprivate" {
			return false
		}
		bind = true
	}
	return bind
}

// Check the actual delegated cgroups and network namespace before any caller
// program runs. These commands are constant and run only in the pinned image.
const verifyRuntime = `
test "$(id -u)" = 65534
test ! -w "$PWD"
test -w /tmp
test ! -e /var/run/docker.sock
test -d /sys/class/net/lo
for n in /sys/class/net/*; do test "$n" = /sys/class/net/lo; done
grep -Eq '^CapEff:[[:space:]]+0+$' /proc/self/status
grep -Eq '^NoNewPrivs:[[:space:]]+1$' /proc/self/status
grep -Eq '^Seccomp:[[:space:]]+2$' /proc/self/status
test "$(cat /sys/fs/cgroup/pids.max)" = 256
test "$(cat /sys/fs/cgroup/memory.max)" = 1073741824
test "$(cat /sys/fs/cgroup/memory.swap.max)" = 0
read -r quota period < /sys/fs/cgroup/cpu.max
test "$quota" -gt 0
test "$quota" -le "$period"
`

func (l *lease) start(ctx context.Context, call invoke) error {
	created := call(ctx, l.createArgs()...)
	l.id = strings.TrimSpace(string(created.Out))
	if created.Code != 0 || !hexRE.MatchString(l.id) {
		return errDenied
	}
	// Never start a container based only on a returned ID.
	c, owned := l.inspect(ctx, call)
	if !owned || c.State.Running || c.Image != l.imageID || c.Config.User != sandboxUID || c.Config.WorkingDir != l.src {
		return errDenied
	}
	started := call(ctx, "start", l.id)
	if started.Code != 0 || !l.allowed(ctx, call) ||
		call(ctx, "exec", l.id, "/bin/sh", "-ec", verifyRuntime).Code != 0 {
		return errDenied
	}
	return nil
}

func (l *lease) command(ctx context.Context, call invoke, r request) result {
	if !l.allowed(ctx, call) {
		return result{Code: -1}
	}
	args := []string{"exec", "--interactive", "--workdir", r.Dir}
	if r.RunID != "" {
		args = append(args, "--env", "SLEIPNIR_SANDBOX_RUN="+r.RunID)
	}
	args = append(args, "--", l.id)
	return call(ctx, append(args, r.Args...)...)
}
