package main

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
)

func TestChecksum(t *testing.T) {
	tree := fstest.MapFS{
		"b":         &fstest.MapFile{Data: []byte("beta")},
		"a/main.go": &fstest.MapFile{Data: []byte("alpha")},
	}
	first := fmt.Sprintf("%x  %s/a/main.go\n", sha256.Sum256([]byte("alpha")), module)
	second := fmt.Sprintf("%x  %s/b\n", sha256.Sum256([]byte("beta")), module)
	digest := sha256.Sum256([]byte(first + second))
	want := "h1:" + base64.StdEncoding.EncodeToString(digest[:])
	if got, err := checksum(tree); err != nil || got != want {
		t.Fatalf("unexpected digest %s: %v", got, err)
	}
	tree["c"] = &fstest.MapFile{Mode: os.ModeSymlink, Data: []byte("b")}
	if _, err := checksum(tree); err == nil {
		t.Fatal("accepted symbolic link")
	}
}

func TestRefuseUnpinnedAndExistingTrees(t *testing.T) {
	base := t.TempDir()
	src := filepath.Join(base, "original")
	dst := filepath.Join(base, "modified")
	out := filepath.Join(base, "output")
	if err := os.Mkdir(src, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "LICENSE"), []byte("synthetic"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := prepare(src, dst, out); err == nil {
		t.Fatal("accepted unpinned source")
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatal("created output for unverified source")
	}
	if err := prepare(src, dst, out); !os.IsExist(err) {
		t.Fatal("reused staging tree")
	}
	if err := patch(dst); err == nil {
		t.Fatal("accepted missing compatibility targets")
	}
}
