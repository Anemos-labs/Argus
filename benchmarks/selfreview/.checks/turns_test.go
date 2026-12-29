package queue

import "testing"

func TestExamples(t *testing.T) {
	var o oracle
	defer o.finish()
	// Simulate a worker dispatch with no races or timing assumptions. Jobs
	// in a running set also have a queued successor at the same key.
	a := key{installation: 11, repository: 10, number: 1}
	b := key{installation: 11, repository: 10, number: 2}
	c := key{installation: 11, repository: 12, number: 1}
	d := key{installation: 22, repository: 10, number: 1}
	e := key{installation: 22, repository: 10, number: 2}
	rows := []struct {
		name             string
		last             int64
		waiting, running []key
		want, alternate  key
	}{
		{"idle", -1, nil, nil, key{}, key{}},
		{"first available", -1, []key{a, b}, nil, a, a},
		{"all busy", -1, []key{a, b, d}, []key{a, b, d}, key{}, key{}},
		{"successor at front", -1, []key{a, b}, []key{a}, b, key{}},
		{"two successors", -1, []key{a, b, c}, []key{a, b}, c, key{}},
		{"other installation waiting", -1, []key{a, b, d}, []key{a}, b, d},
		{"older installation blocked", -1, []key{a, b, d, e}, []key{a, b}, d, d},
		{"new installation gets a turn", 11, []key{a, b, d, e}, nil, d, d},
		{"new installation has one busy successor", 11, []key{a, d, e}, []key{d}, e, a},
		{"blocked across installations", 11, []key{a, b, d}, []key{a, d}, b, key{}},
	}
	for _, r := range rows {
		q := Queue{last: r.last, lanes: map[int64][]key{}, running: map[key]active{}}
		for _, k := range r.waiting {
			if len(q.lanes[k.installation]) == 0 {
				q.turns = append(q.turns, k.installation)
			}
			q.lanes[k.installation] = append(q.lanes[k.installation], k)
		}
		for _, k := range r.running {
			q.running[k] = active{}
		}
		got, ok := q.next()
		if ok != (got != key{}) || ok && q.last != got.installation {
			t.Fatalf("%s inconsistent dispatch", r.name)
		}
		o.compare(t, r.name, got, r.want, r.alternate)
	}
}
