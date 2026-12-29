package bench

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"

	"github.com/anemos-labs/argus/internal/harness"
)

// ReadFrozen reads one immutable snapshot for cross-corpus analysis. It
// accepts historical numeric assessment and CLI revisions but requires the
// known scoring rules and model. Callers must still match experiment controls.
// Paths and decoded values are never included in errors.
func ReadFrozen(ctx context.Context, dir string) (archive, error) {
	if err := ctx.Err(); err != nil {
		return archive{}, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return archive{}, errors.New("cannot open benchmark output directory")
	}
	defer root.Close()
	lock, err := lockDirectory(root)
	if err != nil {
		return archive{}, errors.New("output directory is busy or locking is unavailable")
	}
	defer lock.Close()
	raw, err := readRegular(root, "results.json", 32<<20)
	if err != nil {
		return archive{}, errors.New("expected a bounded regular results.json")
	}
	var a archive
	if decode(raw, &a) != nil || a.validateCounters() != nil || !exactArchive(raw, a) {
		return archive{}, errors.New("invalid or incomplete checkpoint schema")
	}
	if a.Plan.Protocol != protocol || a.Plan.Model != harness.Model || a.Plan.Effort != harness.Effort {
		return archive{}, errors.New("unsupported scoring protocol or review route")
	}
	if err := ctx.Err(); err != nil {
		return archive{}, err
	}
	return a, nil
}

// A zero in a comparison must be recorded explicitly. Compare the input
// against the validated wire shape, ignoring key order and whitespace while
// rejecting duplicate, missing or case-aliased keys, including in trial maps.
func exactArchive(raw []byte, a archive) bool {
	canonical, err := json.Marshal(a)
	var want any
	if err != nil || json.Unmarshal(canonical, &want) != nil {
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	var matches func(any) bool
	matches = func(v any) bool {
		token, err := dec.Token()
		if err != nil {
			return false
		}
		switch x := v.(type) {
		case map[string]any:
			if token != json.Delim('{') {
				return false
			}
			for dec.More() {
				k, err := dec.Token()
				key, str := k.(string)
				item, ok := x[key]
				if err != nil || !str || !ok || !matches(item) {
					return false
				}
				delete(x, key)
			}
			end, err := dec.Token()
			return err == nil && end == json.Delim('}') && len(x) == 0
		case []any:
			if token != json.Delim('[') {
				return false
			}
			for _, elem := range x {
				if !matches(elem) {
					return false
				}
			}
			end, err := dec.Token()
			return err == nil && end == json.Delim(']')
		default:
			return token == v
		}
	}
	return matches(want) // decode has already rejected trailing data
}

func (a archive) Identity() Identity { return identity(a.Plan) }

func (a archive) Attempts(arm arm, sample sample, round int) []attempt {
	return a.Trials[task{arm: arm, sample: sample, round: round}.key()]
}
