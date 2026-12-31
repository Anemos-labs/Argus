package main

import (
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"html"
	"io"
	"os"
	"strings"

	"github.com/anemos-labs/argus/internal/localcheck"
)

//go:embed report/page.html
var page string

//go:embed report/app.js
var app string

//go:embed report/index.js
var indexJS string

//go:embed report/details.js
var detailsJS string

//go:embed report/measurements.js
var coverageJS string

//go:embed report/groups.js
var groupsJS string

//go:embed report/comparison.js
var comparisonJS string

//go:embed report/tests.js
var testsJS string

//go:embed report/workspace.js
var workspaceJS string

//go:embed report/tasks.js
var tasksJS string

//go:embed report/style.css
var style string

// Hash only the fixed program and style, never data from the repository.
// Browsers normalize newlines before checking inline content.
func inlineAsset(s string) (content, digest string) {
	content = strings.ReplaceAll(s, "\r\n", "\n")
	sum := sha256.Sum256([]byte(content))
	return content, base64.StdEncoding.EncodeToString(sum[:])
}

func writeHTML(out io.Writer, r localcheck.Report) error {
	js, scriptHash := inlineAsset(strings.Join([]string{indexJS, detailsJS, coverageJS, groupsJS, comparisonJS, testsJS, workspaceJS, tasksJS, app}, "\n"))
	css, styleHash := inlineAsset(style)
	omissions := map[string]string{}
	if r.Review != nil {
		for _, o := range r.Review.Omissions {
			// Files can share a reason but need different advice.
			omissions[o.Path] = describe(o)
		}
	}
	// Marshal HTML-escapes paths, including a closing script tag. Keep all
	// report values in a non-executable JSON block. Replacer is single-pass
	// so a filename resembling an asset placeholder stays literal.
	data, err := json.Marshal(struct {
		Report         localcheck.Report   `json:"report"`
		Label          string              `json:"label"`
		Reasons        map[string]string   `json:"reasons"`
		GapSummary     string              `json:"gapSummary,omitempty"`
		PreviewReasons map[string]string   `json:"previewReasons"`
		Next           *nextStep           `json:"next,omitempty"`
		UnchangedTests []localcheck.Impact `json:"unchangedTests,omitempty"`
		Tasks          reviewTasks         `json:"tasks"`
	}{r, label(r), omissions, gapSummary(r.Review), previewReasons, emptyStep(r), unchangedTests(r), prepareTasks(r)})
	if err != nil {
		return err
	}
	document := strings.NewReplacer(
		"@@scriptHash@@", scriptHash, "@@styleHash@@", styleHash,
		"@@script@@", js, "@@style@@", css,
		"@@data@@", string(data), "@@summary@@", html.EscapeString(render(r)),
	)
	_, err = document.WriteString(out, page)
	return err
}

// Only write to a new file, after the snapshot is complete. Keep paths
// out of terminal messages, including operating system errors.
func saveHTML(path string, report localcheck.Report) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if errors.Is(err, os.ErrExist) {
		return errors.New("That file already exists. Choose a new name for the report.")
	}
	if err != nil {
		return errors.New("Could not create the HTML report. Choose a writable folder.")
	}
	opened, statErr := f.Stat()
	writeErr := writeHTML(f, report)
	if closeErr := f.Close(); writeErr != nil || closeErr != nil {
		if current, err := os.Lstat(path); err == nil && statErr == nil && os.SameFile(opened, current) {
			_ = os.Remove(path)
		}
		return errors.New("Could not finish writing the HTML report. Check available space and retry.")
	}
	return nil
}
