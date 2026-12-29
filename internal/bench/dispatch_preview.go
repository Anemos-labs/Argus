package bench

import (
	"errors"
	"os"
)

// DispatchPreview describes the next eligible prefix of a requested matrix.
// A mismatched checkpoint contributes its two IDs only. Retryable counts all
// failures with attempts left, even when retries are disabled.
type DispatchPreview struct {
	PlanID           string
	CheckpointID     string
	CheckpointPlanID string
	Planned          int
	Completed        int
	Retryable        int
	Exhausted        int
	Unattempted      int
	Eligible         int
	Selected         int
	SelectedRetries  int
}

// PreviewDispatch reads fixtures and a locked snapshot of saved counters.
// Even with Live set it runs no subprocesses, checks no credentials and
// reserves no jobs. The preview describes a point in time, not a lease.
func PreviewDispatch(o Options) (DispatchPreview, error) {
	if err := o.validate(); err != nil {
		return DispatchPreview{}, err
	}
	matrix, _, err := o.prepareMatrix()
	if err != nil {
		return DispatchPreview{}, errors.New("cannot prepare benchmark matrix")
	}
	saved, exists, err := dispatchCheckpoint(o.Out)
	if err != nil {
		return DispatchPreview{}, err
	}

	p := DispatchPreview{PlanID: digest(matrix)}
	current := archive{Plan: matrix}
	if exists {
		p.CheckpointID = digest(saved)
		p.CheckpointPlanID = digest(saved.Plan)
		if p.CheckpointPlanID == p.PlanID {
			current.Trials = saved.Trials
		}
	}
	for _, job := range matrix.tasks() {
		p.Planned++
		rows := current.Trials[job.key()]
		switch {
		case len(rows) == 0:
			p.Unattempted++
		case rows[len(rows)-1].Failure == "":
			p.Completed++
		case len(rows) < maxAttempts:
			p.Retryable++
		default:
			p.Exhausted++
		}
	}
	eligible := current.pending(o.RetryFailed)
	p.Eligible = len(eligible)
	p.Selected = o.batchSize(p.Eligible)
	for _, job := range eligible[:p.Selected] {
		if len(current.Trials[job.key()]) != 0 {
			p.SelectedRetries++
		}
	}
	return p, nil
}

func dispatchCheckpoint(dir string) (archive, bool, error) {
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return archive{}, false, nil
	}
	if err != nil || !info.IsDir() {
		return archive{}, false, errors.New("expected a benchmark output directory")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return archive{}, false, errors.New("cannot open benchmark output directory")
	}
	defer root.Close()
	lock, err := lockDirectory(root)
	if err != nil {
		return archive{}, false, errors.New("benchmark output directory is busy or locking is unavailable")
	}
	defer lock.Close()
	if opened, err := lock.Stat(); err != nil || !os.SameFile(info, opened) {
		return archive{}, false, errors.New("benchmark output directory changed during open")
	}
	a, err := readCounters(root)
	if errors.Is(err, os.ErrNotExist) {
		return archive{}, false, nil
	}
	if err != nil || a.validateCounters() != nil {
		return archive{}, false, errors.New("cannot validate benchmark checkpoint")
	}
	return a, true, nil
}
