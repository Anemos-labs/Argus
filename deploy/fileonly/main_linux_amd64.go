//go:build linux && amd64

// Command fileonly launches one pinned static Sleipnir process. It does not
// execute a shell, invoke a general command runner, or fall back to direct
// execution when kernel isolation is unavailable.
package main

import (
	"context"
	"crypto/sha256"
	"debug/elf"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

// Set with go build -ldflags "-X main.sleipnirSHA256=<sha256 of static binary>".
var sleipnirSHA256 string

const (
	sleipnirPath = "/usr/local/bin/sleipnir"
	certPath     = "/etc/ssl/certs/ca-certificates.crt"
	loginPath    = "/run/argus-auth"
	proxyURL     = "http://127.0.0.1:18080"
	proxyPort    = 18080
	bootstrap    = "__argus_isolation_check"
	evidenceOnly = "--evidence-only"
)

type target struct {
	program, digest, cert, login string
	owner                        uint32
}

var (
	jobName  = regexp.MustCompile(`^job-[A-Za-z0-9_-]{1,64}$`)
	homeName = regexp.MustCompile(`^argus-home-[A-Za-z0-9_-]{1,64}$`)
	badPaths = errors.New("requires a private job checkout, session and temporary directory")
	badImage = errors.New("trusted static executable or SHA-256 pin unavailable")
	badLogin = errors.New("requires one dedicated authentication method")
	badRun   = errors.New("expected check or a supported read-only JSON review command")
)

func main() {
	args := os.Args[1:]
	trusted := target{program: sleipnirPath, digest: sleipnirSHA256, cert: certPath, login: loginPath}
	var err error
	switch {
	case slices.Equal(args, []string{"check"}):
		err = check()
		if err == nil {
			fmt.Println("file-only isolation verified")
			return
		}
	case slices.Equal(args, []string{bootstrap}):
		err = launch(trusted, []string{"version"}, true)
	default:
		err = launch(trusted, args, false)
	}
	fmt.Fprintln(os.Stderr, "argus file-only:", err)
	os.Exit(125)
}

func validRun(args []string) bool {
	restricted := len(args) > 0 && args[0] == evidenceOnly
	if restricted {
		args = args[1:]
	}
	if len(args) < 3 || args[0] != "run" || args[len(args)-2] != "--" || strings.TrimSpace(args[len(args)-1]) == "" {
		return false
	}
	// The harness passes a single, delimited prompt. Never accept command,
	// configuration, trust, plugin or session-directory overrides here.
	flags := map[string]string{}
	for i := 1; i < len(args)-2; i++ {
		flag := args[i]
		if flags[flag] != "" {
			return false
		}
		switch flag {
		case "--json", "--no-mcp", "--no-web", "--no-memory", "--no-agents", "--no-recon":
			flags[flag] = "true"
		case "--model", "--git", "--mode", "--agent-model", "--effort", "--agents-max", "--agents-depth", "--review", "--budget-usd":
			i++
			if i >= len(args)-2 || strings.TrimSpace(args[i]) == "" || strings.HasPrefix(args[i], "-") {
				return false
			}
			flags[flag] = args[i]
		default:
			return false
		}
	}
	standard := flags["--json"] != "" && flags["--model"] != "" && flags["--git"] == "local" && flags["--mode"] == "plan" &&
		flags["--no-mcp"] != "" && flags["--no-web"] != "" && flags["--no-memory"] != ""
	if !standard || !restricted {
		return standard
	}
	if flags["--no-recon"] == "" {
		return false
	}
	if flags["--no-agents"] != "" {
		return flags["--agent-model"] == "" && flags["--agents-depth"] == "" &&
			flags["--agents-max"] == "" && flags["--review"] == ""
	}
	maxAgents, err := strconv.ParseUint(flags["--agents-max"], 10, 31)
	return err == nil && maxAgents > 0 && flags["--agents-depth"] == "1" &&
		flags["--agent-model"] == flags["--model"]+"=review"
}

// The check supervisor has no provider login. Only a synthetic job directory
// is passed to the restricted bootstrap, which execs "sleipnir version".
func check() error {
	dir, err := os.MkdirTemp("/tmp", "job-")
	if err != nil {
		return badPaths
	}
	defer os.RemoveAll(dir)
	src := filepath.Join(dir, "src")
	home := filepath.Join(dir, "argus-home-check")
	for _, d := range []string{src, home, filepath.Join(dir, "check-login")} {
		if os.Mkdir(d, 0o700) != nil {
			return badPaths
		}
	}
	for _, file := range []string{filepath.Join(src, "fixture"), filepath.Join(dir, "unrelated")} {
		if os.WriteFile(file, []byte("argus"), 0o600) != nil {
			return badPaths
		}
	}
	self, err := os.Executable()
	if err != nil {
		return errors.New("launcher identity unavailable")
	}
	ctx, stop := context.WithTimeout(context.Background(), 15*time.Second)
	defer stop()
	cmd := exec.CommandContext(ctx, self, bootstrap)
	cmd.Dir = src
	cmd.Env = []string{"HOME=" + home, "SLEIPNIR_HOME=" + filepath.Join(home, "state")}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, io.Discard, io.MultiWriter(os.Stderr)
	if cmd.Run() != nil {
		return errors.New("kernel policy, loopback namespace or executable check failed")
	}
	return nil
}

func unprivileged() bool {
	if os.Getuid() <= 0 || os.Getgid() <= 0 || os.Getuid() != os.Geteuid() || os.Getgid() != os.Getegid() {
		return false
	}
	// Linux capability v3 returns two sets of 32-bit fields.
	header := [2]uint32{0x20080522, 0}
	var data [6]uint32
	_, _, errno := syscall.RawSyscall(syscall.SYS_CAPGET, uintptr(unsafe.Pointer(&header)), uintptr(unsafe.Pointer(&data)), 0)
	return errno == 0 && data == [6]uint32{}
}

func safeStreams() bool {
	nul, err := os.Stat(os.DevNull)
	if err != nil {
		return false
	}
	for _, stream := range []*os.File{os.Stdin, os.Stdout, os.Stderr} {
		info, err := stream.Stat()
		if err != nil || (info.Mode()&os.ModeNamedPipe == 0 && !os.SameFile(nul, info)) {
			return false
		}
	}
	return true
}

func onlyLoopback() bool {
	list, err := net.Interfaces()
	if err != nil || len(list) != 1 {
		return false
	}
	addrs, err := list[0].Addrs()
	return err == nil && isolatedLoopback(list, addrs)
}

func isolatedLoopback(list []net.Interface, addrs []net.Addr) bool {
	const required = net.FlagLoopback | net.FlagUp
	if len(list) != 1 || list[0].Flags&required != required {
		return false
	}
	hasIPv4 := false
	for _, addr := range addrs {
		ip, _, err := net.ParseCIDR(addr.String())
		if err != nil || !ip.IsLoopback() {
			return false
		}
		hasIPv4 = hasIPv4 || ip.Equal(net.IPv4(127, 0, 0, 1))
	}
	return hasIPv4
}

func canonical(path string) bool {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return false
	}
	real, err := filepath.EvalSymlinks(path)
	return err == nil && real == path
}

func private(path string) bool {
	fi, err := os.Lstat(path)
	return err == nil && fi.Mode() == os.ModeDir|0o700 &&
		fi.Sys().(*syscall.Stat_t).Uid == uint32(os.Getuid()) && canonical(path)
}

func ensureLocks(login string) error {
	if !private(login) {
		return badLogin
	}
	dir := filepath.Join(login, "locks")
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return badLogin
	}
	if !private(dir) {
		return badLogin
	}
	return nil
}

func trustedFile(path string, owner uint32) (*os.File, error) {
	if !canonical(path) {
		return nil, badImage
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, badImage
	}
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() || fi.Mode()&(os.ModeSetgid|os.ModeSetuid|0o022) != 0 ||
		fi.Sys().(*syscall.Stat_t).Uid != owner || fi.Size() <= 0 || fi.Size() > 512<<20 {
		_ = f.Close()
		return nil, badImage
	}
	return f, nil
}

func binaryFor(t target) (*os.File, error) {
	f, err := trustedFile(t.program, t.owner)
	if err != nil {
		return nil, err
	}
	fail := func() (*os.File, error) { _ = f.Close(); return nil, badImage }
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil || hex.EncodeToString(h.Sum(nil)) != t.digest {
		return fail()
	}
	e, err := elf.NewFile(f)
	if err != nil || e.Type != elf.ET_EXEC || e.Machine != elf.EM_X86_64 || e.Class != elf.ELFCLASS64 {
		return fail()
	}
	defer e.Close()
	for _, segment := range e.Progs {
		if segment.Type == elf.PT_INTERP || segment.Type == elf.PT_DYNAMIC {
			return fail()
		}
	}
	return f, nil
}

type paths struct{ src, home, state, tmp, login string }

func jobPaths(src, home, state string) (paths, error) {
	p := paths{src: src, home: home, state: state}
	job := filepath.Dir(src)
	if filepath.Base(src) != "src" || !jobName.MatchString(filepath.Base(job)) || !private(job) ||
		!canonical(src) || filepath.Dir(home) != job || !homeName.MatchString(filepath.Base(home)) ||
		!private(home) || state != filepath.Join(home, "state") {
		return paths{}, badPaths
	}
	if err := os.Mkdir(state, 0o700); err != nil && !os.IsExist(err) {
		return paths{}, badPaths
	}
	if !private(state) {
		return paths{}, badPaths
	}
	tmp, err := os.MkdirTemp(home, "tmp-")
	if err != nil || !private(tmp) {
		return paths{}, badPaths
	}
	p.tmp = tmp
	return p, nil
}

func (p paths) env(t target, key string, proxy, restricted bool) []string {
	out := []string{
		"PATH=/nonexistent", "HOME=" + p.home, "PWD=" + p.src, "SLEIPNIR_HOME=" + p.state,
		"TMPDIR=" + p.tmp, "TMP=" + p.tmp, "TEMP=" + p.tmp, "GIT_TERMINAL_PROMPT=0",
		"GIT_OPTIONAL_LOCKS=0", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null",
		"SSL_CERT_FILE=" + t.cert, "SSL_CERT_DIR=/nonexistent", "NO_COLOR=1", "TZ=UTC",
	}
	if key != "" {
		out = append(out, "HEIMDALLM_API_KEY="+key)
	}
	if proxy {
		out = append(out, "HTTPS_PROXY="+proxyURL, "HTTP_PROXY="+proxyURL)
	}
	if restricted {
		out = append(out, "ARGUS_RESTRICTED=1")
	}
	return out
}

func launch(t target, args []string, checking bool) error {
	// Only the validated prefix selects the marker. Ignore any inherited
	// value or matching prompt text and consume the flag before exec.
	restricted := false
	if !checking {
		if !validRun(args) {
			return badRun
		}
		restricted = args[0] == evidenceOnly
		if restricted {
			args = args[1:]
		}
	}
	if !unprivileged() || !safeStreams() {
		return errors.New("requires nonroot UID, no capabilities, and pipes or /dev/null for standard streams")
	}
	if err := syscall.Setrlimit(syscall.RLIMIT_CORE, &syscall.Rlimit{}); err != nil {
		return errors.New("failed to disable core files")
	}
	syscall.Umask(0o077)
	proxy := os.Getenv("HTTPS_PROXY")
	if (proxy != "" && proxy != proxyURL) || ((proxy != "" || checking) && !onlyLoopback()) {
		return errors.New("proxy requires an isolated loopback namespace")
	}
	src, err := syscall.Getwd()
	if err != nil {
		return badPaths
	}
	p, err := jobPaths(src, os.Getenv("HOME"), os.Getenv("SLEIPNIR_HOME"))
	if err != nil {
		return err
	}
	key := os.Getenv("HEIMDALLM_API_KEY")
	if checking {
		key = ""
		p.login = filepath.Join(filepath.Dir(src), "check-login")
	} else if key == "" {
		link, err := os.Readlink(filepath.Join(p.home, ".sleipnir"))
		if err != nil || link != t.login {
			return badLogin
		}
		p.login = t.login
	}
	if p.login != "" {
		if err := ensureLocks(p.login); err != nil {
			return err
		}
	}
	port := uint16(0)
	if proxy != "" || checking {
		port = proxyPort
	}
	return enter(t, p, args, p.env(t, key, proxy != "" && !checking, restricted), port, checking)
}

func enter(t target, p paths, args, env []string, port uint16, checking bool) error {
	image, err := binaryFor(t)
	if err != nil {
		return err
	}
	defer image.Close()
	cert, err := trustedFile(t.cert, t.owner)
	if err != nil {
		return errors.New("trusted CA bundle unavailable")
	}
	defer cert.Close()
	grants := []grant{{image, fsExecute | fsReadFile}, {cert, fsReadFile}}
	for _, item := range []struct {
		path   string
		access uint64
	}{{p.src, fsReadOnly}, {p.home, fsHome}, {p.login, fsLogin}} {
		if item.path == "" {
			continue
		}
		d, err := os.OpenFile(item.path, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
		if err != nil {
			return badPaths
		}
		defer d.Close()
		grants = append(grants, grant{d, item.access})
	}
	argv, err := syscall.SlicePtrFromStrings(append([]string{t.program}, args...))
	if err != nil {
		return errors.New("invalid arguments")
	}
	envp, err := syscall.SlicePtrFromStrings(env)
	if err != nil {
		return errors.New("invalid environment")
	}
	// Linux applies these APIs to the calling thread. Stay pinned until the
	// kernel replaces this process, including its other Go runtime threads.
	// On any error the caller immediately exits with status 125.
	runtime.LockOSThread()
	if err := noPrivileges(); err != nil {
		return err
	}
	if err := restrict(grants, port); err != nil {
		return err
	}
	fd := image.Fd()
	if err := confine(int(fd), port != 0); err != nil {
		return err
	}
	if checking {
		if err := verifyBoundary(p); err != nil {
			return err
		}
	}
	var empty byte
	_, _, errno := syscall.RawSyscall6(sysExecveat, fd, uintptr(unsafe.Pointer(&empty)),
		uintptr(unsafe.Pointer(&argv[0])), uintptr(unsafe.Pointer(&envp[0])), atEmptyPath, 0)
	runtime.KeepAlive(argv)
	runtime.KeepAlive(envp)
	runtime.KeepAlive(image)
	return fmt.Errorf("static bootstrap failed: %w", errno)
}

// Only synthetic files created by check are used for these checks.
func verifyBoundary(p paths) error {
	fixture := filepath.Join(p.src, "fixture")
	outside := filepath.Join(filepath.Dir(p.src), "unrelated")
	denied := func(err error) bool { return errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EPERM) }
	if data, err := os.ReadFile(fixture); err != nil || string(data) != "argus" {
		return errors.New("checkout read failed")
	}
	if _, err := os.ReadFile(outside); !denied(err) {
		return errors.New("filesystem confinement failed")
	}
	if !denied(os.WriteFile(fixture, nil, 0o600)) || !denied(os.Chmod(fixture, 0o600)) {
		return errors.New("checkout protection failed")
	}
	for _, dir := range []string{p.tmp, p.state, p.login, filepath.Join(p.login, "locks")} {
		tmp, err := os.CreateTemp(dir, "probe-")
		if err != nil {
			return errors.New("private storage check failed")
		}
		lockErr := syscall.Flock(int(tmp.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if tmp.Close() != nil || lockErr != nil || os.Remove(tmp.Name()) != nil {
			return errors.New("private storage check failed")
		}
	}
	if fd, err := syscall.Socket(syscall.AF_UNIX, syscall.SOCK_STREAM, 0); !denied(err) {
		_ = syscall.Close(fd)
		return errors.New("socket policy failed")
	}
	return nil
}
