package memory

import (
	"crypto/sha256"
	"encoding/json"
	"strings"
	"time"
)

// Summary returns only the counters suitable for progress callbacks and run
// history. Keep the original live result until the publication check finishes.
func (r Result) Summary() Result {
	r.Context = ""
	r.selectedIDs = ""
	r.proof = [32]byte{}
	return r
}

// Current checks the exact notes supplied by ValidateFor just before a live
// review publishes. The caller must independently recheck the repository's
// default branch and pass its current full commit ID. A changed baseline,
// expired, revoked or reconfirmed note invalidates the earlier review. Adding
// unrelated notes or refreshing unchanged evidence does not. No Git queries
// or storage writes occur here.
func (s *Store) Current(sc Scope, trustedSHA string, result Result) (bool, error) {
	sc, err := sc.canonical()
	if err != nil {
		return false, err
	}
	if !shaPattern.MatchString(trustedSHA) {
		return false, ErrInvalid
	}
	if result.Included == 0 {
		return result.Context == "", nil
	}
	entries, err := s.List(sc)
	if err != nil {
		return false, err
	}
	current, ok := result.publicationProof(sc, trustedSHA, entries)
	return ok && current == result.proof, nil
}

// This digest is an in-process equality check, never a credential. Bind it to
// the scope, revision, rendered prompt and the confirmations actually used.
// Proof timestamps can advance while the underlying evidence stays identical.
func (r Result) publicationProof(sc Scope, trustedSHA string, entries []Entry) ([32]byte, bool) {
	var proof [32]byte
	if r.Included < 1 || r.Included > 2*MaxEntries || r.selectedIDs == "" ||
		r.Context == "" || len(r.Context) > MaxContext {
		return proof, false
	}
	active := make(map[string]*Entry, len(entries))
	for i := range entries {
		e := &entries[i]
		if e.Status == Active && (e.Org || e.BaseSHA == trustedSHA) {
			active[e.ID] = e
		}
	}
	h := sha256.New()
	encoder := json.NewEncoder(h)
	if encoder.Encode(sc) != nil || encoder.Encode(trustedSHA) != nil || encoder.Encode(r.Context) != nil {
		return proof, false
	}
	count := 0
	for id := range strings.SplitSeq(r.selectedIDs, ",") {
		item := active[id]
		if item == nil {
			return proof, false
		}
		delete(active, id)
		e := *item
		e.VerifiedAt = time.Time{}
		if encoder.Encode(e) != nil || encoder.Encode(e.renewals) != nil {
			return proof, false
		}
		count++
	}
	copy(proof[:], h.Sum(nil))
	return proof, count == r.Included
}
