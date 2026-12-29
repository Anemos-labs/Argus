// Package providerlogin bridges the fixed file-only sign-in adapter. The
// adapter owns the OAuth exchange. This package never opens a profile.
package providerlogin

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
)

const (
	helperPath = "/usr/local/bin/argus-login"
	proxyURL   = "http://127.0.0.1:18080"
	maxWait    = 5 * time.Minute
)

var errLogin = errors.New("provider login unavailable or incomplete")

// Prompts connects a single sign-in attempt to its operator. Authorize and
// Confirm should stop waiting when the caller's context ends. Install must
// consume the private profile synchronously before its directory is removed.
type Prompts struct {
	Authorize func(url string) (callback string, err error)
	Confirm   func() (email string, err error)
	Install   func(profilePath string) error
}

// Login starts only the bundled adapter, with a port as its sole argument.
// No provider or operator data is returned, including on failure.
func Login(ctx context.Context, port int, p Prompts) error {
	if !validPort(port) || p.Authorize == nil || p.Confirm == nil || p.Install == nil ||
		os.Getenv("HTTPS_PROXY") != proxyURL {
		return errLogin
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	info, err := os.Lstat(helperPath)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&0o022 != 0 || info.Mode()&0o111 == 0 ||
		info.Mode()&(os.ModeSetuid|os.ModeSetgid) != 0 {
		return errLogin
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st.Uid != 0 {
		return errLogin
	}
	ctx, cancel := context.WithTimeout(ctx, maxWait)
	defer cancel()
	return run(ctx, port, p, exec.CommandContext(ctx, helperPath, strconv.Itoa(port)))
}

// Treat any diagnostic output as failure without retaining or printing it.
type rejectDiagnostics struct{}

func (rejectDiagnostics) Write([]byte) (int, error) { return 0, errLogin }

func run(ctx context.Context, port int, p Prompts, cmd *exec.Cmd) (result error) {
	dir, err := os.MkdirTemp("/tmp", "argus-login-")
	if err != nil {
		return errLogin
	}
	defer func() {
		if os.RemoveAll(dir) != nil {
			result = errLogin
		}
		if result != nil && ctx.Err() != nil {
			result = ctx.Err()
		}
	}()
	original, err := os.Lstat(dir)
	if err != nil || original.Mode() != os.ModeDir|0o700 {
		return errLogin
	}
	cmd.Dir = dir
	cmd.Env = []string{
		"HOME=" + dir, "PWD=" + dir, "TMPDIR=" + dir, "PATH=/nonexistent",
		"HTTPS_PROXY=" + proxyURL,
	}
	cmd.Stderr = rejectDiagnostics{}
	cmd.WaitDelay = time.Second
	in, err := cmd.StdinPipe()
	if err != nil {
		return errLogin
	}
	defer in.Close()
	out, err := cmd.StdoutPipe()
	if err != nil {
		return errLogin
	}
	defer out.Close()
	if cmd.Start() != nil {
		return errLogin
	}
	waited := false
	defer func() {
		if !waited {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	// Closing our pipe ends also unblocks I/O if a peer stalls on cancellation.
	stop := context.AfterFunc(ctx, func() {
		_ = in.Close()
		_ = out.Close()
	})
	defer stop()
	reader := bufio.NewReaderSize(out, maxLineBytes)
	if !exchange(ctx, port, p, reader, in) || in.Close() != nil {
		return errLogin
	}
	if _, err := reader.ReadByte(); err != io.EOF {
		return errLogin
	}
	err = cmd.Wait()
	waited = true
	if err != nil || !privateProfile(dir, original) || ctx.Err() != nil {
		return errLogin
	}
	if p.Install(filepath.Join(dir, "chatgpt.json")) != nil {
		return errLogin
	}
	return nil
}

func privateProfile(dir string, original os.FileInfo) bool {
	info, err := os.Lstat(dir)
	if err != nil || info.Mode() != os.ModeDir|0o700 || !os.SameFile(info, original) {
		return false
	}
	d, err := os.Open(dir)
	if err != nil {
		return false
	}
	defer d.Close()
	names, err := d.Readdirnames(2)
	if err != nil || len(names) != 1 || names[0] != "chatgpt.json" {
		return false
	}
	f, err := os.Lstat(filepath.Join(dir, names[0]))
	if err != nil || f.Mode() != 0o600 || f.Size() < 1 || f.Size() > 1<<20 {
		return false
	}
	st, ok := f.Sys().(*syscall.Stat_t)
	return ok && st.Uid == uint32(os.Geteuid()) && st.Nlink == 1
}
