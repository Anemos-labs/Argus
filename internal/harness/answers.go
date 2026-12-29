package harness

import "strings"

const (
	maxAnswers = 64
	answerSize = 64 << 10
)

// Answers returns private, untrusted text for extracting structured reviews.
// Never log or expose this map. Each participant contributes at most one
// complete turn of up to 64 KiB. The coordinator's result supersedes its deltas.
// Read after Summary. Validate the stream and team before using any answers.
func (s *Stream) Answers() map[string]string {
	if !s.finalized || s.err != nil {
		return nil
	}
	out := make(map[string]string, len(s.answers))
	for id, a := range s.answers {
		if len(a.complete) > 0 {
			out[id] = string(a.complete)
		}
	}
	return out
}

func (s *Stream) answer(id string) *answer {
	if s.answers == nil {
		s.answers = map[string]*answer{"main": {}}
	}
	if a := s.answers[id]; a != nil {
		return a
	}
	// Reserve room for the coordinator and replacement workers. A
	// small group does not inherit the capacity of the entire roster.
	if len(s.answers) >= max(maxAnswers, s.mixedWorkers+32) {
		return nil
	}
	a := new(answer)
	s.answers[id] = a
	return a
}

// Keep the last complete answer independent of the next turn's fragments.
// A tool turn, reset or incomplete retry cannot overwrite a prior decision.
// Both buffers are bounded to answerSize bytes per participant.
type answer struct {
	complete []byte
	pending  []byte
	overflow bool
	hasText  bool
}

func (a *answer) append(text string) {
	a.hasText = a.hasText || strings.TrimSpace(text) != ""
	if a.overflow {
		return
	}
	if len(text) > answerSize-len(a.pending) {
		// Never expose the suffix of an oversized answer as a standalone
		// document. It may look like valid JSON with a different meaning.
		clear(a.pending)
		a.pending = nil
		a.overflow = true
		return
	}
	if need := len(a.pending) + len(text); need > cap(a.pending) {
		buf := make([]byte, len(a.pending), min(answerSize, max(256, need, 2*cap(a.pending))))
		copy(buf, a.pending)
		clear(a.pending)
		a.pending = buf
	}
	a.pending = append(a.pending, text...)
}

// A nonempty completed turn supersedes any earlier judgment. An oversized
// completed response invalidates the previous answer instead of reusing it.
func (a *answer) commit() {
	if a.hasText {
		clear(a.complete)
		a.complete, a.pending = a.pending, nil
	}
	a.reset()
}

func (a *answer) reset() {
	clear(a.pending)
	a.pending = nil
	a.overflow, a.hasText = false, false
}
