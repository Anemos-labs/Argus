package harness

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Version is the Sleipnir release whose delegation, environment and event
// contracts have been checked. New versions require a compatibility review.
const Version = "v1.22.2"

// Capabilities records the identity of a compatible local CLI. These probes
// make no assertion about the availability of the model or the Docker engine.
type Capabilities struct {
	Version string
	Binary  string
}

var (
	versionOutput = regexp.MustCompile(`^sleipnir (v[0-9]+\.[0-9]+\.[0-9]+)( \([a-f0-9]{7,40}\))?$`)
	helpFlag      = regexp.MustCompile(`(?m)^[ \t]*--?([a-z][a-z0-9-]*)(?:[ \t]|$)`)
)

// Preflight runs version and help probes only on the administrator's trusted
// executable. The ephemeral cwd and empty home prevent a PR or user config
// from influencing the probes. Do not pass PR-supplied executable paths.
func Preflight(ctx context.Context, binary string) (Capabilities, error) {
	var result Capabilities
	if binary == "" || (!filepath.IsAbs(binary) && filepath.Base(binary) != binary) {
		return result, errors.New("Sleipnir requires an absolute path or a command name")
	}
	path, err := exec.LookPath(binary)
	if err != nil || !filepath.IsAbs(path) {
		return result, errors.New("Sleipnir executable unavailable")
	}
	home, err := os.MkdirTemp("", "argus-cli-")
	if err != nil {
		return result, errors.New("Sleipnir probe directory unavailable")
	}
	defer os.RemoveAll(home)
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	probe := func(args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, path, args...)
		cmd.WaitDelay = time.Second
		cmd.Dir = home
		cmd.Env = []string{"HOME=" + home, "PATH=/usr/local/bin:/usr/bin:/bin", "SLEIPNIR_HOME=" + filepath.Join(home, "state")}
		var out probeOutput
		cmd.Stdout, cmd.Stderr = &out, &out
		if err := cmd.Run(); err != nil {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			return "", fmt.Errorf("Sleipnir %s probe failed", args[0])
		}
		if out.exceeded {
			return "", errors.New("oversized Sleipnir probe response")
		}
		return strings.TrimSpace(out.String()), nil
	}
	version, err := probe("version")
	if err != nil {
		return result, err
	}
	match := versionOutput.FindStringSubmatch(version)
	if match == nil || match[1] != Version {
		return result, fmt.Errorf("incompatible Sleipnir release, expected %s", Version)
	}
	result = Capabilities{Version: Version, Binary: path}
	help, err := probe("run", "--help")
	if err != nil {
		return result, err
	}
	return result, checkFlags(help)
}

func checkFlags(help string) error {
	flags := make(map[string]string)
	matches := helpFlag.FindAllStringSubmatchIndex(help, -1)
	for i, m := range matches {
		end := len(help)
		if i+1 < len(matches) {
			end = matches[i+1][0]
		}
		flags[help[m[2]:m[3]]] = help[m[1]:end]
	}
	const required = "json model agent-model effort agents-max agents-depth review git sandbox no-mcp no-web no-memory no-agents no-recon mode budget-usd"
	for _, k := range strings.Fields(required) {
		if _, ok := flags[k]; !ok {
			return fmt.Errorf("Sleipnir run lacks --%s", k)
		}
	}
	for _, option := range [][2]string{
		{"effort", Effort}, {"agent-model", "review"}, {"mode", "plan"}, {"git", "local"}, {"sandbox", "docker"},
	} {
		key, value := option[0], option[1]
		if !regexp.MustCompile(`\b` + value + `\b`).MatchString(flags[key]) {
			return fmt.Errorf("Sleipnir run lacks %s support for --%s", value, key)
		}
	}
	return nil
}

type probeOutput struct {
	buf      bytes.Buffer
	exceeded bool
}

// Drain excess input to avoid wedging the child even for a broken installation.
func (b *probeOutput) Write(p []byte) (int, error) {
	if b.buf.Len()+len(p) > 256<<10 {
		b.exceeded = true
	}
	if !b.exceeded {
		return b.buf.Write(p)
	}
	return len(p), nil
}

func (b *probeOutput) String() string { return b.buf.String() }
