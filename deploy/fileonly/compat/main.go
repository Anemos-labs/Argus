// Command compat prepares a separate, pinned source tree for a Linux/amd64
// file-only build. It never edits the module cache or the stock CLI.
package main

import (
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"errors"
	"fmt"
	"go/format"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const (
	module = "github.com/anemos-labs/sleipnir@v1.22.2"
	sum    = "h1:gLeTZDlJ6QH1Dmt61y9rYwJz7iLG8n6EJr+mT6VQOuk="
	notice = "Modified Sleipnir " + module + "\nOriginal Go module " + sum + "\n" +
		"Argus file-only build for Linux/amd64. Business Source License 1.1 applies.\n" +
		"This build verifies private login and session temporary files, requires a shared\n" +
		"renewal lock and supplies the pinned executable path for the Git guard.\n" +
		"Restricted reviews have no model tools except internal, read-only review\n" +
		"delegation by the coordinator. The launcher selects this per session.\n" +
		"Argus restricted Heimdallm batches use a fixed read-only child roster\n" +
		"and the native session budget without a coordinator model request.\n" +
		"The separate argus-login adapter uses native Sleipnir login with a managed\n" +
		"loopback return address and a private callback and confirmation pipe.\n" +
		"See /usr/local/share/licenses/sleipnir/LICENSE for production-use conditions.\n"
)

//go:embed guard/check_linux.go
var guard []byte

func main() {
	if len(os.Args) != 4 {
		fmt.Fprintln(os.Stderr, "usage: compat ORIGINAL_MODULE NEW_SOURCE_DIR OUTPUT_DIR")
		os.Exit(2)
	}
	if err := prepare(os.Args[1], os.Args[2], os.Args[3]); err != nil {
		fmt.Fprintln(os.Stderr, "file-only build:", err)
		os.Exit(1)
	}
}

// Verify every copied source file with the Go checksum database's h1 format.
// A trusted module.json alone would miss local edits to a cached module.
func checksum(tree fs.FS) (string, error) {
	var files []string
	err := fs.WalkDir(tree, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		if !entry.Type().IsRegular() || strings.ContainsAny(name, "\n\r") {
			return errors.New("unexpected module entry")
		}
		files = append(files, name)
		return nil
	})
	if err != nil {
		return "", err
	}
	slices.Sort(files)
	digest := sha256.New()
	for _, file := range files {
		data, err := fs.ReadFile(tree, file)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(digest, "%x  %s/%s\n", sha256.Sum256(data), module, file)
	}
	return "h1:" + base64.StdEncoding.EncodeToString(digest.Sum(nil)), nil
}

func prepare(original, dst, out string) error {
	src, err := os.OpenRoot(original)
	if err != nil {
		return err
	}
	defer src.Close()
	if err := os.Mkdir(dst, 0o700); err != nil {
		return err
	}
	if err := os.CopyFS(dst, src.FS()); err != nil {
		return err
	}
	tree := os.DirFS(dst)
	if got, err := checksum(tree); err != nil || got != sum {
		return errors.New("Sleipnir module checksum mismatch")
	}
	if err := patch(dst); err != nil {
		return err
	}
	license, err := fs.ReadFile(tree, "LICENSE")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	if err := create(filepath.Join(out, "SLEIPNIR-LICENSE"), license); err != nil {
		return err
	}
	return create(filepath.Join(out, "SLEIPNIR-PROVENANCE"), []byte(notice))
}

func create(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

type change struct {
	from, to string
}

func patch(dst string) error {
	base := filepath.Join(dst, "internal")
	if err := os.Mkdir(filepath.Join(base, "argusguard"), 0o755); err != nil {
		return err
	}
	if err := create(filepath.Join(base, "argusguard", "check_linux.go"), guard); err != nil {
		return err
	}
	files := map[string][]change{
		"session/meta.go":   {{"os.Chmod(tmp.Name(), 0o600)", "argusguard.Private(os.Lstat(tmp.Name()))"}},
		"session/gitenv.go": {{"self, err := os.Executable()", "self, err := argusguard.Executable()"}},
		"chatgptauth/chatgptauth.go": {
			{"tmp.Chmod(0o600)", "argusguard.Private(tmp.Stat())"},
			{"unlock, _ := config.SharedWriteLock(filepath.Dir(s.opts.Path), s.opts.Path)\n\tdefer unlock()\n\tif err := s.refreshLocked(ctx)",
				"unlock, lockErr := argusguard.LockLogin(s.opts.Path, config.SharedWriteLock)\n\tif lockErr != nil { return \"\", lockErr }\n\tdefer unlock()\n\tif err := s.refreshLocked(ctx)"},
		},
	}
	for file, edits := range files {
		edits = append(edits, change{"import (", "import (\nargusguard \"github.com/anemos-labs/sleipnir/internal/argusguard\"\n"})
		if err := updateSource(base, file, edits); err != nil {
			return err
		}
	}
	if err := installRestrictedTools(base); err != nil {
		return err
	}
	return installLogin(dst)
}

func updateSource(base, file string, edits []change) error {
	path := filepath.Join(base, file)
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	source := string(data)
	for _, edit := range edits {
		if strings.Count(source, edit.from) != 1 {
			return fmt.Errorf("unexpected compatibility call site in %s", file)
		}
		source = strings.Replace(source, edit.from, edit.to, 1)
	}
	patched, err := format.Source([]byte(source))
	if err != nil {
		return err
	}
	return os.WriteFile(path, patched, 0o644)
}
