package plan

import "example.invalid/challenge/calendar"

func Select(batch Request) []string {
	days := calendar.Scheduled(batch.Openings, batch.Now)
	ready := make([]string, 0, len(batch.Packets))
	for _, p := range batch.Packets {
		if calendar.OnHold(batch.Now, p.Holds) {
			continue
		}
		if days.Elapsed(p.Closed, p.Holds) >= 4 {
			ready = append(ready, p.ID)
		}
	}
	return ready
}
