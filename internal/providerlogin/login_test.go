package providerlogin

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The test binary is its own private adapter. Its sole argument is the fixture
// port. No network listener, provider, real adapter or login data is involved.
const (
	childOK = fixturePort + iota
	childExit
	childExtra
	childStderr
	childNoFile
	childEmpty
	childLink
	childExtraFile
	childLoose
	childHang
)

func TestMain(m *testing.M) {
	if len(os.Args) == 2 {
		port, err := strconv.Atoi(os.Args[1])
		if err == nil && port >= childOK && port <= childHang {
			// A coverage-instrumented test binary can print diagnostics at
			// normal test shutdown. Only the fake adapter owns these pipes.
			syscall.Exit(fakeAdapter(port))
		}
	}
	os.Exit(m.Run())
}

func fakeAdapter(port int) int {
	dir, err := os.Getwd()
	if err != nil || filepath.Dir(dir) != "/tmp" || !strings.HasPrefix(filepath.Base(dir), "argus-login-") {
		return 1
	}
	want := map[string]string{
		"HOME": dir, "PWD": dir, "TMPDIR": dir, "PATH": "/nonexistent", "HTTPS_PROXY": "http://127.0.0.1:18080",
	}
	if len(os.Environ()) != len(want) {
		return 2
	}
	for key, value := range want {
		if os.Getenv(key) != value {
			return 3
		}
	}
	if info, err := os.Lstat(dir); err != nil || info.Mode() != os.ModeDir|0o700 {
		return 4
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		return 5
	}
	in := bufio.NewReader(os.Stdin)
	fmt.Print(line(map[string]string{"event": "authorize", "url": authAddress(port)}))
	if data, err := in.ReadString('\n'); err != nil || data != line(map[string]string{"callback": callbackAddress(port)}) {
		return 6
	}
	fmt.Print(line(map[string]string{"event": "confirm"}))
	if data, err := in.ReadString('\n'); err != nil || data != line(map[string]string{"email": fixtureEmail}) {
		return 7
	}
	const file = "chatgpt.json"
	switch port {
	case childNoFile:
	case childLink:
		err = os.Symlink("missing", file)
	case childEmpty:
		err = os.WriteFile(file, nil, 0o600)
	default:
		err = os.WriteFile(file, []byte("{}"), 0o600)
	}
	if err != nil {
		return 8
	}
	switch port {
	case childExtraFile:
		if os.WriteFile("other", []byte("fixture"), 0o600) != nil {
			return 9
		}
	case childLoose:
		if os.Chmod(file, 0o644) != nil {
			return 10
		}
	case childHang:
		time.Sleep(time.Minute)
		return 11
	}
	fmt.Print(line(map[string]string{"event": "saved"}))
	switch port {
	case childExit:
		return 12
	case childExtra:
		fmt.Println("fixture diagnostic")
	case childStderr:
		fmt.Fprintln(os.Stderr, "fixture diagnostic")
	}
	return 0
}

func fakeCommand(t *testing.T, ctx context.Context, port int) *exec.Cmd {
	t.Helper()
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, binary, strconv.Itoa(port))
	cmd.Env = []string{"SYNTHETIC_PARENT_DATA=do-not-forward"}
	return cmd
}

func assertCleaned(t *testing.T, cmd *exec.Cmd) {
	t.Helper()
	if cmd.ProcessState == nil {
		t.Fatal("child process was not reaped")
	}
	if _, err := os.Lstat(cmd.Dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("temporary home survived adapter cleanup")
	}
}

func TestPrivateChild(t *testing.T) {
	for name, port := range map[string]int{
		"success": childOK, "nonzero": childExit, "extra output": childExtra, "diagnostic": childStderr,
		"missing profile": childNoFile, "empty profile": childEmpty, "symlink": childLink,
		"extra file": childExtraFile, "loose mode": childLoose, "install failure": childOK,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			cmd := fakeCommand(t, ctx, port)
			p := fixturePrompts(port)
			installs := 0
			p.Install = func(file string) error {
				installs++
				if cmd.ProcessState == nil || !cmd.ProcessState.Success() ||
					file != filepath.Join(cmd.Dir, "chatgpt.json") || !filepath.IsAbs(file) {
					t.Error("installation outside the successful child profile")
				}
				if f, err := os.Lstat(file); err != nil || f.Mode() != 0o600 || f.Size() == 0 {
					t.Error("profile was unavailable during installation")
				}
				if name == "install failure" {
					return errors.New("synthetic operator data")
				}
				return nil
			}
			err := run(ctx, port, p, cmd)
			if name == "success" && err != nil || name != "success" && err != errLogin {
				t.Error("unexpected success, failure, or unsanitized diagnostic")
			}
			if port == childOK && installs != 1 || port != childOK && installs != 0 {
				t.Errorf("unexpected install count %d", installs)
			}
			assertCleaned(t, cmd)
		})
	}
}

func TestCancellationReapsChild(t *testing.T) {
	for _, stage := range []string{"authorize", "confirm", "saved"} {
		t.Run(stage, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			port := childHang
			p := fixturePrompts(port)
			ready, release := make(chan struct{}), make(chan struct{})
			defer close(release)
			if stage == "authorize" {
				p.Authorize = func(string) (string, error) {
					close(ready)
					<-release
					return callbackAddress(port), nil
				}
			} else {
				p.Confirm = func() (string, error) {
					close(ready)
					if stage == "confirm" {
						<-release
					}
					return fixtureEmail, nil
				}
			}
			p.Install = func(string) error {
				t.Error("installation attempted after cancellation")
				return nil
			}
			cmd := fakeCommand(t, ctx, port)
			done := make(chan error, 1)
			go func() { done <- run(ctx, port, p, cmd) }()
			select {
			case <-ready:
			case <-done:
				t.Fatal("child failed before expected prompt")
			case <-ctx.Done():
				t.Fatal("prompt never started")
			}
			if stage == "saved" {
				// The fake has written its private output but has not emitted
				// the final event. Cancel while the reader awaits that event.
				tick := time.NewTicker(time.Millisecond)
				defer tick.Stop()
				for {
					if _, err := os.Lstat(filepath.Join(cmd.Dir, "chatgpt.json")); err == nil {
						break
					}
					select {
					case <-tick.C:
					case <-ctx.Done():
						t.Fatal("fake profile never appeared")
					}
				}
			}
			cancel()
			select {
			case err := <-done:
				if err != context.Canceled {
					t.Error("expected sanitized cancellation")
				}
			case <-time.After(3 * time.Second):
				t.Fatal("cancellation leaked a blocked adapter or prompt")
			}
			assertCleaned(t, cmd)
		})
	}
}

func TestLoginFailsBeforeLaunch(t *testing.T) {
	p := fixturePrompts(fixturePort)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, value := range []string{"", "http://127.0.0.1:18081", "http://user@127.0.0.1:18080", "https://other.invalid"} {
		t.Setenv("HTTPS_PROXY", value)
		if Login(ctx, fixturePort, p) != errLogin {
			t.Fatal("unexpected proxy accepted")
		}
	}
	t.Setenv("HTTPS_PROXY", proxyURL)
	if Login(ctx, fixturePort, p) != context.Canceled || Login(ctx, 80, p) != errLogin ||
		Login(ctx, fixturePort, Prompts{}) != errLogin {
		t.Fatal("invalid, incomplete or pre-canceled invocation accepted")
	}
}

func TestPrivateProfileRequiresSingleOwnedFile(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "home")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	initial, err := os.Lstat(dir)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "chatgpt.json")
	other := filepath.Join(root, "other")
	if err := os.WriteFile(other, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(other, file); err != nil {
		t.Fatal(err)
	}
	if privateProfile(dir, initial) {
		t.Fatal("hard-linked output accepted")
	}
	if err := os.Remove(other); err != nil {
		t.Fatal(err)
	}
	if !privateProfile(dir, initial) {
		t.Fatal("private output rejected")
	}
	if err := os.Truncate(file, 1<<20+1); err != nil {
		t.Fatal(err)
	}
	if privateProfile(dir, initial) {
		t.Fatal("excessive output accepted")
	}
	if err := os.Rename(dir, filepath.Join(root, "moved")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if privateProfile(dir, initial) {
		t.Fatal("replacement output directory accepted")
	}
}
