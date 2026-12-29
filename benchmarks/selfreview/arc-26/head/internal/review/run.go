package review

type Config struct {
	Models []string
	Team   int
}

type Outcome struct {
	Teams []TeamEvidence `json:"teams,omitempty"`
}
