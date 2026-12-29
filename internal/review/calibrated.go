package review

// Keep F additive so both panels use the same evidence rules and ballot.
// A fresh Config selects the baseline even when the caller selected F.
func calibratedInstructions(cfg Config) string {
	return `Identify the supported inputs and promised behavior from requirements, callers and direct tests. Treat examples as evidence for their specific cases. Require support for broader promises. Do not invent invariants.
For each candidate, compare one supported case from the same initial state on base and HEAD. Trace guards and callers to the observable result. Omit behavior-preserving refactors and changes the contract permits. In claim, briefly give the case, correct base result, incorrect HEAD result and cause. Omit the reasoning narrative.
Use exactly the JSON keys shown. Copy each assessed changed path verbatim into checked once. Each finding must reuse a checked path and the exact positive integer N of the earliest causal +N HEAD line or the surviving deletion anchor.
` + panelInstructions(Config{Restricted: cfg.Restricted})
}
