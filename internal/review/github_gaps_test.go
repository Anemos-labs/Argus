package review

import (
	"strings"
	"testing"
)

func TestReportExplainsOneGapWithoutPublishingInputs(t *testing.T) {
	for _, tc := range []struct {
		reason, cause, want string
		coverage            ReviewCoverage
	}{
		{"unverified", "search", "looking for related code", ReviewCoverage{}},
		{"unverified", "review", "independent answers", ReviewCoverage{}},
		{"unverified", "final", "after reviewers answered", ReviewCoverage{}},
		{"unverified", "line", "cited line", ReviewCoverage{}},
		{"unverified", "outside_edit", "outside the reviewed edits", ReviewCoverage{}},
		{"unverified", "blank_quote", "cited a blank line", ReviewCoverage{}},
		{"unverified", "long_quote", "too long to quote", ReviewCoverage{}},
		{"unverified", "panel", "Too few independent", ReviewCoverage{}},
		{"unverified", "readers", "Too few independent", ReviewCoverage{}},
		{"unverified", "lead", "left a file unchecked", ReviewCoverage{}},
		{"unverified", "wrong_path", "named a different file", ReviewCoverage{}},
		{"wide", "", "single line", ReviewCoverage{Excluded: 1, OverLimit: 1}},
		{"size", "", "same size limits", ReviewCoverage{Excluded: 1, OverLimit: 1}},
		{"binary", "", "original format", ReviewCoverage{Binary: 1}},
		{"missing", "", "fetching the missing code", ReviewCoverage{Excluded: 1, Missing: 1}},
		{"unsupported", "", "unsupported files", ReviewCoverage{Excluded: 1, Unsupported: 1}},
		{"redacted", "private", "hidden changes locally", ReviewCoverage{Excluded: 1, Redacted: 1}},
		{"withheld", "private", "same privacy filter", ReviewCoverage{Excluded: 1, Withheld: 1}},
	} {
		t.Run(tc.reason+tc.cause, func(t *testing.T) {
			report := savedReportExample()
			c := tc.coverage
			c.Paths, c.Verified = 2, 1
			c.Omissions = []ReviewOmission{{Path: "private.txt", Reason: tc.reason, Cause: tc.cause, Line: 66150, Source: "private"}}
			c.Stop = "private provider detail"
			report.Coverage = &c
			if report.walkthroughNotice() != "Partial review." {
				t.Fatal("restricted check exposed a cause")
			}
			summary, _, _, err := GitHubReportBody("o/r", 4, report, "summary")
			if err != nil {
				t.Fatal(err)
			}
			report.Restricted = false
			for _, text := range []string{summary, report.walkthroughNotice()} {
				if strings.Count(text, tc.want) != 1 || strings.Contains(text, "private") || strings.Contains(text, "66150") {
					t.Fatal("missing or unsafe guidance")
				}
			}
		})
	}
}

func TestGapActionDoesNotInferCauses(t *testing.T) {
	report := savedReportExample()
	report.Coverage = &ReviewCoverage{Paths: 2, Verified: 1, Omissions: []ReviewOmission{
		{Path: "a", Reason: "unverified", Cause: "unknown reason"},
		{Path: "b", Reason: "other", Cause: "search"},
		{Path: "c", Reason: "wide"},
	}}
	if report.Coverage.gapAction() != "" {
		t.Fatal("inferred cause")
	}
	report.Coverage.Omissions[0].Cause = "search"
	report.Coverage.Verified = 2
	if report.Coverage.gapAction() != "" {
		t.Fatal("no gap")
	}
	report.Coverage = nil
	if report.Coverage.gapAction() != "" {
		t.Fatal("no coverage")
	}
}
