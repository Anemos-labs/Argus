package plan

import "example.invalid/challenge/roster"

func Select(day Request) []string {
	out := []string{}
	for _, entry := range day.Entries {
		if entry.Owner != day.Reader && roster.Covers(day.Reader, day.Seats, entry.Zone, entry.Craft) {
			out = append(out, entry.ID)
		}
	}
	return out
}
