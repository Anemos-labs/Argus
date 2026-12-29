package bench

const maxCases = 256

type score struct {
	TruePositives  int `json:"true_positives"`
	FalsePositives int `json:"false_positives"`
	FalseNegatives int `json:"false_negatives"`
	TextMatches    int `json:"text_matches"`
	Duplicates     int `json:"duplicates"`
	Unproven       int `json:"unproven"`
}

type attempt struct {
	score
	Failure string `json:"failure,omitempty"`
}

type archive struct {
	Plan   plan                 `json:"plan"`
	Trials map[string][]attempt `json:"trials"`
}

func (a archive) completed(t task) (attempt, bool) {
	trials := a.Trials[t.key()]
	if len(trials) == 0 {
		return attempt{}, false
	}
	last := trials[len(trials)-1]
	return last, last.Failure == ""
}
