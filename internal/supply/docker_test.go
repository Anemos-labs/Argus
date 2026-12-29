package supply

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestDockerFilenames(t *testing.T) {
	for base, want := range map[string]string{
		"Dockerfile": "Dockerfile", "dockerfile.release": "Dockerfile", "Service.DOCKERFILE": "Dockerfile",
		"Dockerfile-ci": "Dockerfile", "DOCKERFILE_test": "Dockerfile", "Containerfile": "Containerfile",
		"containerfile.debug": "Containerfile", "dev.Containerfile": "Containerfile", "Containerfile_dev": "Containerfile",
	} {
		if got := dockerFilename(base); got != want || filename("nested/"+base) != want || !Supported("nested/"+base) {
			t.Errorf("%q = %q, want %q", base, got, want)
		}
	}
	for _, name := range []string{"", "Dockerfiles", "Dockerfile.md", "Dockerfile.README.MDX", "Containerfile.rst",
		"ContainerfileParser.ts", "customdockerfile", "Dockerfile ", "/Dockerfile", "Dockerfile/x",
		"Dockerfile.⚡", "Dockerfile.\x00", "Dockerfile.x:y", ".dockerignore", "compose.yaml"} {
		if got := dockerFilename(name); got != "" {
			t.Errorf("accepted %q as %s", name, got)
		}
	}
}

func TestDockerMultiStageVersionInventory(t *testing.T) {
	before := []byte("# syntax=docker/dockerfile:1.7\r\n" +
		"# FROM unused:8\r\nARG UNUSED=ignored\r\n" +
		"  fRoM --platform=linux/amd64 node:20-alpine AS Builder\r\n" +
		"RUN printf '%s' \\\r\n# break\r\n   FROM apparent:8.8\r\n" +
		"FROM builder as prepared\r\nCOPY --from=ignored:2 /tmp/source /tmp/artifact\r\n" +
		"FROM python:3.11-slim-bookworm AS app\r\n" +
		"RUN echo 'FROM ignored:1.2.3'\r\nFROM scratch")
	after := []byte("FROM python:3.12-slim-bookworm AS app\n" +
		"FROM node:22-alpine3.20 AS renamed\nFROM renamed AS built\n" +
		"FROM node:22-alpine3.20 AS repeated\nFROM scratch\n")
	a := row("Dockerfile", "FROM", "node", "20-alpine", "22-alpine3.20")
	b := row("Dockerfile", "FROM", "python", "3.11-slim-bookworm", "3.12-slim-bookworm")
	check(t, Compare("build/Dockerfile.test", before, after), false, a, b)
	check(t, Compare("Dockerfile", before, before), false)
	check(t, Compare("Dockerfile", nil, []byte("FROM scratch\n")), false)
	check(t, Compare("Containerfile", nil, []byte("FROM foo/app:v1.2.3-rc.1")), false,
		row("Containerfile", "FROM", "foo/app", "", "v1.2.3-rc.1"))
	check(t, Compare("sample.Containerfile", []byte("FROM foo/app:2"), nil), false,
		row("Containerfile", "FROM", "foo/app", "2", ""))
	check(t, Compare("Dockerfile", []byte("FROM app:2"), []byte("FROM other:3")), false,
		row("Dockerfile", "FROM", "app", "2", ""), row("Dockerfile", "FROM", "other", "", "3"))
}

func TestDockerMetadataIsComparedPrivately(t *testing.T) {
	a, b := strings.Repeat("a", 64), strings.Repeat("b", 64)
	before := []byte("FROM origin.invalid:5000/team/app:1.2.3@sha256:" + a + " AS prior\n" +
		"FROM runtime@sha256:" + a + "\nFROM latestbase:latest@sha256:" + b)
	after := []byte("FROM mirror.invalid:5000/team/app:1.2.4@sha256:" + b + " AS replacement\n" +
		"FROM runtime@sha256:" + b + "\nFROM latestbase:latest@sha256:" + a)
	tag := row("Dockerfile", "FROM", "team/app", "1.2.3", "1.2.4")
	tag.RegistryChanged, tag.ChecksumChanged = true, true
	digest := row("Dockerfile", "FROM", "runtime", "sha256", "sha256")
	digest.ChecksumChanged = true
	latest := row("Dockerfile", "FROM", "latestbase", "latest", "latest")
	latest.ChecksumChanged = true
	result := Compare("hidden/Dockerfile.private", before, after)
	check(t, result, false, latest, digest, tag)
	wire, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	for _, hidden := range []string{a, b, "origin", "mirror", "invalid", "5000", "prior", "replacement", "private", "hidden", "@sha256:"} {
		if bytes.Contains(wire, []byte(hidden)) {
			t.Fatal("private metadata reached the wire")
		}
	}
	check(t, Compare("Dockerfile", before, bytes.ReplaceAll(before, []byte("origin"), []byte("ORIGIN"))), false)
	onlyRegistry := row("Dockerfile", "FROM", "team/app", "1.2.3", "1.2.3")
	onlyRegistry.RegistryChanged = true
	check(t, Compare("Dockerfile", before, bytes.ReplaceAll(before, []byte("5000"), []byte("5001"))), false, onlyRegistry)
	lostPin := row("Dockerfile", "FROM", "team/app", "1.2.3", "1.2.3")
	lostPin.ChecksumChanged = true
	check(t, Compare("Dockerfile", before, bytes.Replace(before, []byte("@sha256:"+a), nil, 1)), false, lostPin)
}

func TestDockerOpaqueTagsNeverProduceRemovals(t *testing.T) {
	old := []byte("FROM base:1\nFROM other:2")
	for _, ref := range []string{"base", "base:latest", "base:nightly", "base:abc123", "base:2025.0001", "base:1.0.0-unknown",
		"base:1.2.3.4", "base:1.0-opaque-tag", "base:" + strings.Repeat("a", 64)} {
		next := []byte("FROM " + ref + "\nFROM other:3")
		check(t, Compare("Dockerfile", old, next), true, row("Dockerfile", "FROM", "other", "2", "3"))
		check(t, Compare("Dockerfile", next, old), true, row("Dockerfile", "FROM", "other", "3", "2"))
	}
}

func TestDockerAmbiguousFilesDiscardBothSides(t *testing.T) {
	valid := []byte("FROM base:1\nFROM other:2")
	for _, bad := range []string{
		"", "# no declaration", "ARG BASE=base:1", "RUN echo start\nFROM base:2",
		"FROM", "FROM  ", "FROM base:2 junk", "FROM base:2 # comments", "FROM base:2 AS", "FROM base:2 AS scratch",
		"FROM base:1 as one\nFROM other:2 as ONE", "FROM base:1\nFROM base:2", "FROM base:1\nFROM alternate.invalid/base:1",
		"FROM --platform=$TARGETPLATFORM base:1", "FROM --bogus base:1", "FROM --platform=linux/arm64",
		"ARG BASE=base:2\nFROM ${BASE}", "ARG TAG=2\nFROM base:$TAG", "FROM $REGISTRY/base:2",
		"FROM user:pass@registry.invalid/base:2", "FROM https://registry.invalid/base:2", "FROM example.invalid:8",
		"FROM reg.invalid:65536/base:2", "FROM registry..invalid/base:2", "FROM x//base:2", "FROM a/b/c/d:2",
		"FROM secret:1", "FROM x/credentials:1", "FROM " + strings.Repeat("a", 65) + ":1",
		"FROM base:", "FROM base:1:2", "FROM base:1@sha256:abc", "FROM base@sha256:" + strings.Repeat("g", 64),
		"FROM base@sha512:" + strings.Repeat("a", 128), "FROM base@sha256:" + strings.Repeat("a", 64) + "@extra",
		"FROM base:1\nCOPY <<EOF /tmp/config\nFROM apparent:2\nEOF", "FROM base:1\nRUN cat <<END\nFROM apparent:2\nEND",
		"FROM base:1\nRUN echo <\\\n<END\nFROM apparent:2\nEND", "FROM base:\\\n1", "FROM base:1\nRUN command \\",
		"# escape=\x60\nFROM base:1", "# syntax=custom.invalid/syntax:1\nFROM base:1",
		"FROM bad\x00:1", "FROM bad\xff:1", "FROM bad\u202e:1", "FROM base:1\n" + strings.Repeat("#", 8193),
	} {
		check(t, Compare("Dockerfile", valid, []byte(bad)), true)
		check(t, Compare("Dockerfile", []byte(bad), valid), true)
	}
}

func dockerDeclarations(n int) []byte {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "FROM image%04d:1.0.0 AS s%d\n", i, i)
	}
	return []byte(b.String())
}

func TestDockerLimits(t *testing.T) {
	many := dockerDeclarations(maxRecords)
	got := Compare("Dockerfile", nil, many)
	if !got.Partial || got.Total != maxRecords || len(got.Changes) != MaxChanges {
		t.Fatalf("unexpected bounded summary: %d total, %d shown", got.Total, len(got.Changes))
	}
	check(t, Compare("Dockerfile", nil, append(many, []byte("FROM scratch")...)), true)
	check(t, Compare("Containerfile", nil, bytes.Repeat([]byte{'x'}, MaxInputBytes+1)), true)
}

func BenchmarkDockerInventory(b *testing.B) {
	for _, n := range []int{8, 256, maxRecords} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			before := dockerDeclarations(n)
			after := bytes.ReplaceAll(before, []byte("1.0.0"), []byte("1.0.1"))
			b.SetBytes(int64(len(before) + len(after)))
			b.ReportAllocs()
			for b.Loop() {
				if got := Compare("Dockerfile", before, after); got.Total != n {
					b.Fatal("wrong number of changes")
				}
			}
		})
	}
}
