package harness

import "unicode/utf8"

const (
	maxAnswers = 64
	answerSize = 64 << 10
)

// Answers returns private, untrusted text for extracting structured reviews.
// Never log or expose this map. Only the last 64 KiB of each of at most 64
// participants is retained. The coordinator's result supersedes its deltas.
// Read after Summary. Validate the stream and team before using any answers.
func (s *Stream) Answers() map[string]string {
	if !s.finalized || s.err != nil {
		return nil
	}
	out := make(map[string]string, len(s.answers))
	for id, a := range s.answers {
		if text := a.text(); text != "" {
			out[id] = text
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
	if len(s.answers) >= maxAnswers {
		return nil
	}
	a := new(answer)
	s.answers[id] = a
	return a
}

// A bounded byte ring avoids copying an entire answer on every small text
// delta after it fills up. pending tracks only the current provider attempt.
type answer struct {
	data    []byte
	start   int
	n       int
	pending int
}

func (a *answer) append(text string) {
	if len(a.data) == 0 {
		a.data = make([]byte, answerSize)
	}
	if len(text) >= answerSize {
		text = text[len(text)-answerSize:]
		a.start, a.n, a.pending = 0, 0, 0
	}
	i := (a.start + a.n) % answerSize
	written := copy(a.data[i:], text)
	copy(a.data, text[written:])
	if overflow := a.n + len(text) - answerSize; overflow > 0 {
		a.start = (a.start + overflow) % answerSize
	}
	a.n = min(answerSize, a.n+len(text))
	a.pending = min(answerSize, a.pending+len(text))
}

// A retry discards its uncommitted text only. A reset after the last complete
// response never deletes the agent's final answer.
func (a *answer) reset() {
	a.n -= a.pending
	a.pending = 0
}

func (a *answer) text() string {
	out := make([]byte, a.n)
	n := copy(out, a.data[a.start:])
	copy(out[n:], a.data[:a.n-n])
	for len(out) > 0 && !utf8.RuneStart(out[0]) {
		out = out[1:]
	}
	return string(out)
}
