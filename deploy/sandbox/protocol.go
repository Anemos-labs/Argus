//go:build linux

// Command sandbox is a constrained adapter for the Docker invocations made by
// Sleipnir v1.22.2. The reviewer gets only the client, installed as "docker".
// The server runs outside the reviewer, next to an isolated rootless engine.
package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"unicode/utf8"
)

const (
	socketPath = "/run/argus-engine/review.sock"
	maxArgs    = 128 << 10
	maxOutput  = 1 << 20 // per stream
	maxRequest = 1 << 20
	maxReply   = 3 << 20
)

// No raw Docker options, environment variables, mount specifications,
// container IDs or engine addresses travel across this interface.
type request struct {
	Op    string   `json:"op"`
	Image string   `json:"image,omitempty"`
	Name  string   `json:"name,omitempty"`
	Token string   `json:"token,omitempty"`
	Src   string   `json:"src,omitempty"`
	Dir   string   `json:"dir,omitempty"`
	RunID string   `json:"runID,omitempty"`
	Args  []string `json:"args,omitempty"`
}

type result struct {
	Code int    `json:"code"`
	Out  []byte `json:"out,omitempty"`
	Err  []byte `json:"err,omitempty"`
}

var (
	errDenied = errors.New("sandbox request refused")
	nameRE    = regexp.MustCompile(`^sleipnir-sbx-[0-9a-f]{12}$`)
	hexRE     = regexp.MustCompile(`^[0-9a-f]{64}$`)
	imageRE   = regexp.MustCompile(`^([a-z0-9][a-z0-9._:/-]{0,180}@)?sha256:[0-9a-f]{64}$`)
	jobRE     = regexp.MustCompile(`^job-[A-Za-z0-9_-]{1,64}$`)
	homeRE    = regexp.MustCompile(`^argus-home-[A-Za-z0-9_-]{1,64}$`)
	sessionRE = regexp.MustCompile(`^[0-9]{8}-[0-9]{6}-[0-9a-f]{6}$`)
	pathRE    = regexp.MustCompile(`^/[a-zA-Z0-9._/-]+$`)
	runRE     = regexp.MustCompile(`^[0-9a-f]{16}$`)
	ownerRE   = regexp.MustCompile(`^io\.sleipnir\.sandbox\.owner=[1-9][0-9]{0,9}$`)
	hostRE    = regexp.MustCompile(`^io\.sleipnir\.sandbox\.host=[A-Za-z0-9._-]{1,255}$`)
	envRE     = regexp.MustCompile(`^(TERM|LANG|LC_ALL|LC_CTYPE|TZ|NO_COLOR|FORCE_COLOR|CLICOLOR|CI|PAGER|GIT_PAGER|GIT_TERMINAL_PROMPT|DEBIAN_FRONTEND|PYTHONUNBUFFERED|GIT_CONFIG_(COUNT|KEY_[0-9]+|VALUE_[0-9]+))$`)
)

func nonce() string {
	var b [32]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func absolute(path string) bool {
	return len(path) <= 1024 && pathRE.MatchString(path) && filepath.Clean(path) == path
}

func sourcePath(root, src string) bool {
	job := filepath.Dir(src)
	return absolute(src) && filepath.Base(src) == "src" &&
		jobRE.MatchString(filepath.Base(job)) && filepath.Dir(job) == root
}

func validExec(src, dir, runID string, argv []string) bool {
	if len(argv) == 0 || len(argv) > 1024 || argv[0] == "" || strings.HasPrefix(argv[0], "-") ||
		len(dir) > 4096 || strings.ContainsRune(dir, 0) ||
		filepath.Clean(dir) != dir || (dir != src && !strings.HasPrefix(dir, src+"/")) {
		return false
	}
	remaining := maxArgs
	for _, s := range argv {
		remaining -= len(s) + 1
		if remaining < 0 || strings.ContainsRune(s, 0) || !utf8.ValidString(s) {
			return false
		}
	}
	if runID == "" {
		// Sleipnir's bootstrap, shell capability check and stop helper.
		return dir == src && (slices.Equal(argv, []string{"mkdir", "-p", "/tmp/home"}) ||
			(len(argv) >= 3 && argv[0] == "sh" && argv[1] == "-c"))
	}
	return runRE.MatchString(runID)
}

// valid is checked in the server independently of all client parsing.
func (r request) valid(root, image string) bool {
	if r.Op == "ready" || r.Op == "image" {
		return ((r.Op == "ready" && r.Image == "") || (r.Op == "image" && r.Image == image)) &&
			r.Name == "" && r.Token == "" && r.Src == "" && r.Dir == "" && r.RunID == "" && len(r.Args) == 0
	}
	if !nameRE.MatchString(r.Name) || !hexRE.MatchString(r.Token) || !sourcePath(root, r.Src) {
		return false
	}
	if r.Op == "exec" {
		return r.Image == "" && validExec(r.Src, r.Dir, r.RunID, r.Args)
	}
	return ((r.Op == "create" && r.Image == image) || (r.Op == "remove" && r.Image == "")) &&
		r.Dir == "" && r.RunID == "" && len(r.Args) == 0
}

// translate permits only the exact CLI subset used by the pinned upstream.
// A different release or resource profile must be reviewed explicitly.
func translate(args []string, state string, uid, gid int) (request, error) {
	if slices.Equal(args, []string{"version", "--format", "{{.Server.Version}}"}) {
		return request{Op: "ready"}, nil
	}
	if len(args) == 5 && slices.Equal(args[:4], []string{"image", "inspect", "--format", "{{.Id}}"}) && imageRE.MatchString(args[4]) {
		return request{Op: "image", Image: args[4]}, nil
	}
	// The server owns lease cleanup. Never enumerate a daemon's containers.
	if len(args) == 8 && slices.Equal(args[:5], []string{"ps", "--all", "--filter", "label=io.sleipnir.sandbox=1", "--filter"}) &&
		strings.HasPrefix(args[5], "label=") && hostRE.MatchString(strings.TrimPrefix(args[5], "label=")) &&
		args[6] == "--format" && args[7] == `{{.Names}} {{.Label "io.sleipnir.sandbox.owner"}}` {
		return request{Op: "empty"}, nil
	}
	home := filepath.Dir(state)
	job := filepath.Dir(home)
	if len(args) < 3 || !absolute(state) || filepath.Base(state) != "state" || !homeRE.MatchString(filepath.Base(home)) ||
		!jobRE.MatchString(filepath.Base(job)) || uid <= 0 || gid <= 0 {
		return request{}, errDenied
	}
	src := filepath.Join(job, "src")
	switch args[0] {
	case "run":
		return translateRun(args, state, src, uid, gid)
	case "exec":
		return translateExec(args[1:], src)
	case "rm":
		if len(args) == 3 && args[1] == "--force" && nameRE.MatchString(args[2]) {
			return request{Op: "remove", Src: src, Name: args[2]}, nil
		}
	}
	return request{}, errDenied
}

func translateRun(args []string, state, src string, uid, gid int) (request, error) {
	if len(args) < 11 || !nameRE.MatchString(args[4]) || !ownerRE.MatchString(args[8]) || !hostRE.MatchString(args[10]) {
		return request{}, errDenied
	}
	prefix := []string{
		"run", "--detach", "--rm", "--name", args[4],
		"--label", "io.sleipnir.sandbox=1", "--label", args[8], "--label", args[10],
		"--init", "--network", "none", "--cap-drop", "ALL", "--security-opt", "no-new-privileges",
		"--pids-limit", "2048", "--memory", "8g", "--tmpfs", "/tmp:rw,exec,nosuid,size=4g",
		"--env", "HOME=/tmp/home", "--env", "TMPDIR=/tmp",
		"--user", fmt.Sprintf("%d:%d", uid, gid), "--volume", src + ":" + src, "--volume",
	}
	if len(args) < len(prefix)+6 || !slices.Equal(args[:len(prefix)], prefix) {
		return request{}, errDenied
	}

	// Even without isolated children Sleipnir requests a worktree directory
	// and git guard mounts. Recognize their syntax, but never mount any of them.
	rest := args[len(prefix):]
	tree, dst, ok := strings.Cut(rest[0], ":")
	if !ok || tree != dst || filepath.Dir(tree) != filepath.Join(state, "worktrees") ||
		filepath.Clean(tree) != tree || !sessionRE.MatchString(filepath.Base(tree)) {
		return request{}, errDenied
	}
	rest = rest[1:]
	git := src + "/.git"
	for _, guard := range []string{"", "/config", "/config.worktree", "/hooks", "/info"} {
		opt := git + guard + ":" + git + guard
		if guard != "" {
			opt += ":ro"
		}
		if len(rest) >= 2 && rest[0] == "--volume" && rest[1] == opt {
			rest = rest[2:]
		}
	}
	if len(rest) != 6 || !slices.Equal(rest[:4], []string{"--workdir", src, "--entrypoint", "sleep"}) ||
		!imageRE.MatchString(rest[4]) || rest[5] != "infinity" {
		return request{}, errDenied
	}
	return request{Op: "create", Name: args[4], Image: rest[4], Src: src}, nil
}

func translateExec(args []string, src string) (request, error) {
	r := request{Op: "exec", Src: src, Dir: src}
	if len(args) >= 3 && args[0] == "--interactive" && args[1] == "--workdir" {
		r.Dir, args = args[2], args[3:]
		for len(args) >= 2 && args[0] == "--env" {
			name, value, ok := strings.Cut(args[1], "=")
			if !ok || len(value) > 4096 || r.RunID != "" {
				return request{}, errDenied
			}
			if name == "SLEIPNIR_SANDBOX_RUN" {
				if !runRE.MatchString(value) {
					return request{}, errDenied
				}
				r.RunID = value
			} else if !envRE.MatchString(name) {
				return request{}, errDenied
			}
			// No host environment values are forwarded, even from permitted keys.
			args = args[2:]
		}
		if r.RunID == "" {
			return request{}, errDenied
		}
	}
	if len(args) < 2 || !nameRE.MatchString(args[0]) || !validExec(src, r.Dir, r.RunID, args[1:]) {
		return request{}, errDenied
	}
	r.Name, r.Args = args[0], args[1:]
	return r, nil
}

// The capability lives under the private harness home, outside the snapshot.
// It never appears in argv or in the container. The server also checks peer UID.
func (r *request) capability(home string) error {
	dir, err := os.OpenRoot(home)
	if err != nil {
		return errDenied
	}
	defer dir.Close()
	name := ".argus-" + r.Name
	if r.Op == "create" {
		r.Token = nonce()
		f, err := dir.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY|syscall.O_NOFOLLOW, 0o600)
		if err != nil {
			return errDenied
		}
		_, err = f.WriteString(r.Token)
		if cerr := f.Close(); err != nil || cerr != nil {
			return errDenied
		}
		return nil
	}
	f, err := dir.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return errDenied
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 || info.Size() != 64 {
		return errDenied
	}
	var b [64]byte
	if n, err := f.Read(b[:]); err != nil || n != len(b) || !hexRE.Match(b[:]) {
		return errDenied
	}
	r.Token = string(b[:])
	return nil
}
