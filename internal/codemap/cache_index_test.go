package codemap

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestReadCacheData(t *testing.T) {
	frame := func(n uint32) []byte {
		data := binary.BigEndian.AppendUint32(nil, n)
		data = append(data, "indexmetadata"...)
		sum := sha256.Sum256(data)
		return append(sum[:], data...)
	}
	raw := frame(5)
	size := int64(len(raw))
	for _, mode := range []cacheRead{loadSnapshot, loadGraph, checkIndex} {
		want := ""
		if mode == loadSnapshot {
			want = "metadata"
		}
		index, metadata, err := readCacheData(bytes.NewReader(raw), size, mode)
		if err != nil || string(index) != "index" || string(metadata) != want {
			t.Fatalf("unexpected read for cache mode %d", mode)
		}
		for _, n := range []uint32{0, 13, 14, ^uint32(0)} {
			index, metadata, err := readCacheData(bytes.NewReader(frame(n)), size, mode)
			if err != nil || index != nil || metadata != nil {
				t.Fatal("corrupt index length accepted")
			}
		}
		for _, n := range []int{1, sha256.Size + 5, len(raw) - 1} {
			index, metadata, err := readCacheData(bytes.NewReader(raw[:n]), size, mode)
			if err == nil || index != nil || metadata != nil {
				t.Fatal("truncated cache accepted")
			}
		}
	}
}

func TestSearchIndexValidation(t *testing.T) {
	c := cache{key: "sample"}
	valid := func() searchIndex {
		return searchIndex{Version: cacheVersion, Scope: c.key, Base: strings.Repeat("a", 40), Paths: []string{"a.java", "b.java"}, Links: []byte{0, 0, 0, 1, 1}}
	}
	encode := func(v searchIndex) []byte {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	out := c.decodeIndex(encode(valid()), loadGraph)
	if out == nil || !slices.Equal(out.resolved.links, []Link{{"a.java", "b.java", "uses"}}) {
		t.Fatalf("did not recover compact link %+v", out)
	}
	if checked := c.decodeIndex(encode(valid()), checkIndex); checked == nil || checked.resolved.links != nil {
		t.Fatal("maintenance should check the compact links without expanding them")
	}
	for _, change := range []func(*searchIndex){
		func(v *searchIndex) { v.Version-- },
		func(v *searchIndex) { v.Scope = "other" },
		func(v *searchIndex) { v.Base = "main" },
		func(v *searchIndex) { v.Paths[0] = "../lib.java" },
		func(v *searchIndex) { v.Paths[0] = v.Paths[1] },
		func(v *searchIndex) { v.Paths[1] = "unsupported.rb" },
		func(v *searchIndex) { v.Links[0] = 5 },
		func(v *searchIndex) { v.Links[3] = 0 },
		func(v *searchIndex) { v.Links[4] = 255 },
		func(v *searchIndex) { v.Links = v.Links[:3] },
	} {
		view := valid()
		change(&view)
		for _, mode := range []cacheRead{loadGraph, checkIndex} {
			if got := c.decodeIndex(encode(view), mode); got != nil {
				t.Fatalf("invalid snapshot loaded %+v", view)
			}
		}
	}
}

func TestIndexScopeAndColdRecovery(t *testing.T) {
	r := synthetic(t)
	r.req.Base = r.commit(rustMonorepo())
	report := readReport(t, r.req)
	c, err := openCache(r.req, "")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	pristine, err := c.ReadFile(c.filename())
	if err != nil {
		t.Fatal(err)
	}
	other := r.req
	other.Installation++
	dest, err := openCache(other, "")
	if err != nil {
		t.Fatal(err)
	}
	defer dest.Close()
	if err := dest.WriteFile(dest.filename(), pristine, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Lookup(t.Context(), other, "lib.rs"); !errors.Is(err, ErrNoMap) {
		t.Fatalf("cross-installation file served %v", err)
	}
	if got := readReport(t, other); got.Parsed != report.Files || got.Reused != 0 {
		t.Fatal("copied map was trusted")
	}
	// A previous-format file with a valid checksum must force a cold build.
	legacy := []byte("{\"version\":1}")
	sum := sha256.Sum256(legacy)
	if err := c.WriteFile(c.filename(), append(sum[:], legacy...), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Lookup(t.Context(), r.req, "lib.rs"); !errors.Is(err, ErrNoMap) {
		t.Fatalf("old-version file served %v", err)
	}
	if got := readReport(t, r.req); got.Parsed != report.Files || got.Reused != 0 {
		t.Fatal("obsolete map was trusted")
	}
	rebuilt, err := c.ReadFile(c.filename())
	if err != nil || !bytes.Equal(rebuilt, pristine) {
		t.Fatalf("rebuilding changed snapshot %v", err)
	}
}
