package plan

import "example.invalid/challenge/calendar"

func Select(batch Request) []string {
	ready := []string{}
	for _, p := range batch.Packets {
		if calendar.OnHold(batch.Now, p.Holds) {
			continue
		}
		units := calendar.Age(p.Closed, batch.Now, batch.Openings, p.Holds)
		if units >= 4 {
			ready = append(ready, p.ID)
		}
	}
	return ready
}
