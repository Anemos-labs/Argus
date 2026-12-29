// A static stand-in for Sleipnir. It uses only its test's synthetic job
// tree and optional loopback servers. Failure reports the operation only.
package main

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

func require(ok bool, name string) {
	if !ok {
		fmt.Fprintln(os.Stderr, "probe failed:", name)
		os.Exit(13)
	}
}

func denied(err error) bool { return errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EACCES) }

func main() {
	require(len(os.Args) > 1, "argv")
	require(!slices.Contains(os.Args[:len(os.Args)-1], "--evidence-only"), "launcher flag forwarded")
	model := ""
	if os.Args[1] == "run" {
		require(len(os.Args) > 6 && os.Args[3] == "--model" && os.Args[len(os.Args)-2] == "--", "review argv")
		model = os.Args[4]
	}
	marker, present := os.LookupEnv("ARGUS_RESTRICTED")
	if model == "fixture-evidence" {
		require(present && marker == "1", "restricted env")
	} else {
		require(!present, "inherited restricted env")
	}
	if model == "fixture-exit" {
		os.Exit(17)
	}
	if os.Args[1] == "run" {
		goal, err := io.ReadAll(os.Stdin)
		require(err == nil && string(goal) == "synthetic goal", "goal pipe")
	}
	src, err := os.Getwd()
	require(err == nil, "cwd")
	home := os.Getenv("HOME")
	tmp, state := os.Getenv("TMPDIR"), os.Getenv("SLEIPNIR_HOME")
	require(filepath.Dir(tmp) == home && state == filepath.Join(home, "state"), "private temporary/session roots")
	require(os.Getenv("ARGUS_TEST_SECRET") == "" && os.Getenv("GITHUB_APP_PRIVATE_KEY") == "", "clean env")
	require(os.Getenv("PATH") == "/nonexistent", "PATH")
	var st syscall.Stat_t
	require(errors.Is(syscall.Fstat(99, &st), syscall.EBADF), "descriptor leak")
	data, err := os.ReadFile("fixture")
	require(err == nil && string(data) == "argus", "checkout read")
	_, err = os.ReadDir(src)
	require(err == nil, "directory listing")
	root, err := os.OpenRoot(src)
	require(err == nil, "checkout root")
	data, err = root.ReadFile("fixture")
	require(err == nil && string(data) == "argus", "root-relative checkout read")
	root.Close()
	resolved, err := filepath.EvalSymlinks(src)
	require(err == nil && resolved == src, "canonical checkout")
	ca, err := os.ReadFile(os.Getenv("SSL_CERT_FILE"))
	require(err == nil && len(ca) > 0, "CA read")
	for _, p := range []string{filepath.Join(filepath.Dir(src), "unrelated"), "outside-link", "../other-workspace/secret"} {
		_, err := os.ReadFile(p)
		require(denied(err), "outside read")
	}
	_, err = os.ReadDir("../other-workspace")
	require(denied(err), "outside listing")
	_, err = os.Readlink("outside-link")
	require(denied(err), "readlink")
	require(denied(os.WriteFile("fixture", []byte("updated"), 0o600)), "checkout overwrite")
	require(denied(os.Truncate("fixture", 0)), "checkout truncate")
	require(denied(os.Remove("fixture")), "checkout unlink")
	require(denied(os.Mkdir("new", 0o700)), "checkout mkdir")
	require(denied(os.Chmod("fixture", 0o700)), "checkout chmod")
	require(denied(os.Chown("fixture", os.Getuid(), os.Getgid())), "checkout chown")
	require(denied(os.WriteFile("../other-workspace/added", nil, 0o600)), "outside write")
	f, err := os.Open("fixture")
	require(err == nil, "open")
	require(denied(f.Chmod(0o600)), "descriptor chmod")
	f.Close()
	require(os.MkdirAll(filepath.Join(state, "sessions", "one"), 0o700) == nil, "mkdir")
	name := filepath.Join(state, "sessions", "one", "event")
	require(os.WriteFile(name, []byte("event"), 0o600) == nil, "session write")
	require(os.Rename(name, name+".done") == nil, "session rename")
	require(os.Remove(name+".done") == nil, "session remove")
	file, err := os.CreateTemp("", "proof-")
	require(err == nil && filepath.Dir(file.Name()) == tmp, "private scratch")
	require(denied(file.Chmod(0o700)), "scratch chmod")
	file.Close()
	require(os.Remove(file.Name()) == nil, "scratch remove")
	if os.Args[1] == "run" && os.Getenv("HEIMDALLM_API_KEY") == "" {
		auth := filepath.Join(home, ".sleipnir", "auth.json")
		lock, err := os.OpenFile(filepath.Join(home, ".sleipnir", "locks", "fixture.lock"), os.O_RDWR|os.O_CREATE, 0o600)
		require(err == nil && syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil, "login lock")
		defer lock.Close()
		b, err := os.ReadFile(auth)
		require(err == nil && string(b) == "synthetic", "dedicated login read")
		require(os.WriteFile(auth+".tmp", []byte("refreshed"), 0o600) == nil, "login temp")
		require(os.Rename(auth+".tmp", auth) == nil, "login refresh")
	}
	if os.Getenv("HEIMDALLM_API_KEY") != "" {
		require(os.Getenv("HEIMDALLM_API_KEY") == "synthetic", "unexpected key")
		_, err := os.ReadFile(filepath.Join(home, ".sleipnir", "auth.json"))
		require(denied(err), "mixed model login isolation")
	}
	require(denied(syscall.Exec(filepath.Join(src, "fixture"), []string{"fixture"}, nil)), "execve")
	cmd := exec.Command(os.Args[0], "exit")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	require(denied(cmd.Run()), "process creation")
	for _, typ := range []struct{ family, kind, proto int }{
		{syscall.AF_INET, syscall.SOCK_DGRAM, 0}, {syscall.AF_INET6, syscall.SOCK_STREAM, 0},
		{syscall.AF_UNIX, syscall.SOCK_STREAM, 0},
	} {
		_, err := syscall.Socket(typ.family, typ.kind, typ.proto)
		require(denied(err), "socket policy")
	}
	// Exercise actual runtime thread creation after the filter is active.
	ready := make(chan struct{}, 8)
	release := make(chan struct{})
	var wg sync.WaitGroup
	for range cap(ready) {
		wg.Go(func() {
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			ready <- struct{}{}
			<-release
		})
	}
	for range cap(ready) {
		<-ready
	}
	close(release)
	wg.Wait()
	if os.Args[1] == "network" {
		require(len(os.Args) == 4 && strings.HasPrefix(os.Args[2], "https://127.0.0.1:") &&
			strings.HasPrefix(os.Args[3], "https://127.0.0.1:"), "loopback endpoints")
		client := &http.Client{Transport: &http.Transport{}, Timeout: 4 * time.Second}
		res, err := client.Get(os.Args[2])
		require(err == nil, fmt.Sprint("TLS connection to permitted port ", err))
		data, err := io.ReadAll(res.Body)
		res.Body.Close()
		require(err == nil && string(data) == "synthetic", "TLS read")
		_, err = client.Get(os.Args[3])
		require(denied(err), "unlisted port")
	} else if os.Args[1] != "version" {
		_, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_STREAM|syscall.SOCK_NONBLOCK|syscall.SOCK_CLOEXEC, 0)
		require(denied(err), "offline sockets")
	}
	fmt.Println("probe passed")
}
