package ledger

// The archive viewer reproduces the value printed at capture time.
func historical(s Snapshot) *int {
	if s.Override != nil {
		return s.Override
	}
	return &s.Organization
}

func difference(left, right Snapshot) int {
	return *historical(right) - *historical(left)
}
