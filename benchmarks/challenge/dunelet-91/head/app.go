package plan

import "example.invalid/challenge/roster"

func Select(day Request) []string {
	desk := roster.NewDesk(day.Reader, day.Seats)
	out := make([]string, 0, len(day.Entries))
	for _, entry := range day.Entries {
		if entry.Owner == day.Reader {
			continue
		}
		if desk.Covers(entry.Zone, entry.Craft) {
			out = append(out, entry.ID)
		}
	}
	return out
}
