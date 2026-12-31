package main

const overview = `Argus  ·  Review your work locally

  argus check --tests=first  Find tests to run first
  argus check --staged       Check your next commit
  argus scan                 Look for test gaps, copies and import loops
  argus demo                 Explore a sample review in your browser

Run check and scan in a Git checkout. Neither runs tests or calls a model.
New files enter scope after git add.

For more examples, run argus help check, argus help scan or argus help demo.
`

const checkHelp = `argus check  ·  Find affected tests, callers and review gaps

What to check
  argus check                       Staged and unstaged edits together
  argus check --staged              Your next commit
  argus check --unstaged            Edits since staging
  argus check --base HEAD~1         Last commit against its first parent
  argus check --base main           Branch commits since the split from main
  argus check --base main --staged  Branch commits plus your next commit
  argus check --base main --worktree
                                    Branch commits plus all tracked edits

Tests for these changes
  --tests=first         Show up to eight starting points and explain review gaps
  --tests               Include all test candidates and links

For a pull request
  --base B --head H    Compare commit H from the branch point with B
  --plan plan.json     Follow up on findings using later commits and local edits
  --fail-on-gaps       Exit 1 if Argus could not check part of the change

Use a local branch or commit for B and a full local commit ID for H.
Use --head or --plan without local edit options.
`

const scanHelp = `argus scan  ·  Find test gaps, identical files and import loops

Which version to scan
  argus scan                   Whole project at the current commit
  argus scan --staged          Project as it would be committed
  argus scan --worktree        Project with staged and unstaged edits
  argus scan --head H          Commit H using its full local commit ID

Tests across the project
  --tests                Show where to add tests

Compare two scans
  argus scan --base main       What changed since the split from main
  argus scan --base main --worktree --html branch.html

Replace main with a local branch or commit. Add --base to any version.
`

const outputHelp = `
Results
  --task                Prepare a read-only review for your coding agent
  --html review.html    Save a new offline report or use --html - for stdout
  --json                Print the full report as JSON
  --coverage FILE       Read LCOV, Cobertura, coverage.py JSON or Go results
  --test-coverage T=F   Match a tracked test path T to its own coverage file F

Use --tests, --task, --html or --json separately. Keep reports private.
Run in a Git checkout. Untracked files stay out. No tests or model calls run.
By default, exit 0 for a report or 2 for an error. Use -h or --help for help.
`

const demoHelp = `argus demo  ·  Explore a sample review

Run argus demo and open the local address in your browser.
Choose Try an example to follow a review. Press Ctrl+C to stop the demo.

You don't need a Git checkout, an account or a model.
`

func commandHelp(name string) string {
	switch name {
	case "check":
		return checkHelp + outputHelp
	case "scan":
		return scanHelp + outputHelp
	case "demo":
		return demoHelp
	}
	return ""
}

// Only the known command name may reach the terminal. Flag errors can
// include the user's paths, branch names or coverage data.
func optionAdvice(command, name string) string {
	if command == "scan" {
		switch name {
		case "tests":
			return "Use argus scan --tests for project priorities or argus check --tests=first for your edits."
		case "unstaged":
			return "To see edits since staging, use argus check --unstaged. To scan all tracked edits, use argus scan --worktree."
		case "plan":
			return "Use argus check --plan plan.json to follow up on findings."
		case "fail-on-gaps":
			return "Use argus check --fail-on-gaps to detect gaps in a change."
		}
	}
	switch name {
	case "tests":
		return "Use --tests=first for the short list or --tests for all candidates."
	case "head":
		return "Use --head once with a full local commit ID."
	case "base":
		return "Choose one local branch or commit, such as --base main."
	case "plan":
		return "Use --plan once with a saved fix plan, such as --plan plan.json."
	case "test-coverage":
		return "Use --test-coverage with the tracked test path and its own report, such as tests/cart.test.js=cart.info."
	case "coverage":
		return "Choose a file after --coverage, such as --coverage coverage.xml."
	case "html":
		return "Use --html once with a new filename, such as --html review.html."
	}
	return "Invalid options. Run argus " + command + " --help for examples."
}
