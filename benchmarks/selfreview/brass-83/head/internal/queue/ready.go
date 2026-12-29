package queue

// Called with q.mu held. Removing the job remains the worker's job.
func (q *Queue) firstReady(installation int64) (key, bool) {
	for _, candidate := range q.lanes[installation] {
		if _, busy := q.running[candidate]; busy {
			return key{}, false
		}
		return candidate, true
	}
	return key{}, false
}
