package harness

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"time"
)

// The deployment can opt into the kernel-confined launcher. Its executable
// and target are fixed in the read-only image. Neither is provider supplied.
const (
	FileOnlyLauncher = "/usr/local/bin/argus-fileonly"
	FileOnlyBinary   = "/usr/local/bin/sleipnir"
)

// CheckFileOnly runs a synthetic, uncredentialed capability check inside the
// real worker container. Failure never falls back to the unconfined CLI.
func CheckFileOnly(ctx context.Context) error {
	const msg = "the file-only worker did not pass kernel and executable checks"
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		return errors.New(msg)
	}
	for _, path := range []string{FileOnlyLauncher, FileOnlyBinary} {
		st, err := os.Lstat(path)
		if err != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0o022 != 0 {
			return errors.New(msg)
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, FileOnlyLauncher, "check")
	cmd.Dir = "/"
	cmd.Env = []string{"HOME=/nonexistent", "PATH=/nonexistent"}
	cmd.WaitDelay = time.Second
	if err := cmd.Run(); err != nil {
		return errors.New(msg)
	}
	return nil
}

// Command routes the fixed review argv to exactly one isolated execution
// path. RunArgs always constructs a shell-sandboxed command. Only the pinned
// file-only launcher may receive an invocation without a Docker sandbox.
func (c Config) Command(ctx context.Context, binary string, args []string) *exec.Cmd {
	if !c.FileOnly {
		// Protect direct callers too. The ordinary worker cannot enforce
		// the restricted tool registry or empty workspace.
		if c.EvidenceOnly {
			return &exec.Cmd{Err: errors.New("evidence-only reviews require the file-only launcher")}
		}
		return exec.CommandContext(ctx, binary, args...)
	}
	safe := make([]string, 0, len(args))
	if c.EvidenceOnly {
		safe = append(safe, "--evidence-only")
	}
	for i := 0; i < len(args); i++ {
		if args[i] == "--" {
			safe = append(safe, args[i:]...)
			break
		}
		if args[i] == "--sandbox" {
			i++
			continue
		}
		safe = append(safe, args[i])
	}
	return exec.CommandContext(ctx, FileOnlyLauncher, safe...)
}
