package main

import (
	"bytes"
	_ "embed"
	"errors"
	"go/format"
	"path/filepath"
)

// The embedded files are valid Go, excluded from Argus by their build
// constraint. Only the verified, disposable Sleipnir source tree compiles them.
// All filenames match the existing file-only Docker build context.
//
//go:embed overlay_tools.go
var toolSource []byte

//go:embed overlay_checks.go
var toolChecks []byte

//go:embed overlay_batch.go
var batchSource []byte

//go:embed overlay_batch_checks.go
var batchChecks []byte

func installRestrictedTools(base string) error {
	if err := updateSource(base, "session/session.go", toolChanges()); err != nil {
		return err
	}
	if err := updateSource(filepath.Dir(base), "cmd/sleipnir/run.go", batchChanges()); err != nil {
		return err
	}
	return writeToolSources(filepath.Join(base, "session"))
}

func batchChanges() []change {
	// Once the marker is recognized, every outcome returns from cmdRun.
	// An invalid frame must never reach the normal root model as a prompt.
	const start = "session.Version = version\n\n\ts, err := session.New(ctx, o)"
	return []change{{start, `session.Version = version

	if strings.HasPrefix(prompt, "ARGUS_BATCH_V1") {
		if len(words) != 1 || words[0] != "-" || !*asJSON || *effort != "" || *quiet || *verbose {
			return errors.New("invalid Argus review batch invocation")
		}
		return session.RunArgusBatch(ctx, o, prompt)
	}
	s, err := session.New(ctx, o)`}}
}

func writeToolSources(dir string) error {
	for name, data := range map[string][]byte{
		"argus_restricted.go":      toolSource,
		"argus_restricted_test.go": toolChecks,
		"argus_batch.go":           batchSource,
		"argus_batch_test.go":      batchChecks,
	} {
		source, ok := bytes.CutPrefix(data, []byte("//go:build ignore\n\n"))
		if !ok || !bytes.HasPrefix(source, []byte("package session\n")) {
			return errors.New("invalid restricted tool source")
		}
		formatted, err := format.Source(source)
		if err != nil {
			return err
		}
		if err := create(filepath.Join(dir, name), formatted); err != nil {
			return err
		}
	}
	return nil
}

func toolChanges() []change {
	return []change{
		{"type Session struct {", "type Session struct {\nargusMode argusToolMode"},
		{"func New(ctx context.Context, o Options) (*Session, error) {",
			"func New(ctx context.Context, o Options) (*Session, error) {\nargusSelection, modeErr := argusModeFor(o)\nif modeErr != nil {return nil, modeErr}"},
		{"s := &Session{opts: o,", "s := &Session{argusMode: argusSelection, opts: o,"},
		{"reg.Register(treeTool)\n\treg.Register(compactTool{})", "visible := s.argusVisible(reg, treeTool)"},
		{"held := toolgroups.Hold(reg)", "held := toolgroups.Hold(visible)"},
		{"reg.Register(toolgroups.NewTool(held, s))\n\tspecs, err := reg.Specs()",
			"if s.argusMode == argusOrdinary {visible.Register(toolgroups.NewTool(held, s))}\nspecs, err := visible.Specs()"},
		{"s.Registry, s.Specs = reg, specs", "s.Registry, s.Specs = visible, specs"},
		{"BuildProvider(s.cfg, ref, ProviderOptions{CaptureTokens: s.opts.CaptureTokens, Media: BlobMedia(s.Blobs)})",
			"BuildProvider(s.argusProviderConfig(ref), ref, ProviderOptions{CaptureTokens: s.opts.CaptureTokens, Media: BlobMedia(s.Blobs)})"},
		{"ag, err := agent.New(agent.Config{", "ag, err := s.argusNewAgent(treeTool, agent.Config{"},
		{"func (s *Session) syncToolsTo(ag *agent.Agent, specs []core.ToolSpec, gen uint64, reason string) {",
			"func (s *Session) syncToolsTo(ag *agent.Agent, specs []core.ToolSpec, gen uint64, reason string) {\nif s.argusMode != argusOrdinary {return}"},
	}
}
