package bench

import (
	"strconv"
	"time"
)

type arm struct {
	ID     string `json:"id"`
	Depth  string `json:"depth"`
	Team   int    `json:"team"`
	Impact bool   `json:"impact"`
}

type sample struct {
	ID       string `json:"id"`
	Pair     string `json:"pair"`
	Suite    string `json:"suite"`
	Split    string `json:"split"`
	Language string `json:"language"`
	Expected int    `json:"expected"`
	Digest   string `json:"digest"`
	Image    string `json:"image"`
}

type plan struct {
	Assessment string        `json:"assessment"`
	Protocol   string        `json:"protocol"`
	Model      string        `json:"model"`
	Effort     string        `json:"effort"`
	Version    string        `json:"sleipnir_version"`
	Corpus     string        `json:"corpus"`
	Arms       []arm         `json:"arms"`
	Samples    []sample      `json:"samples"`
	Repeat     int           `json:"repeat"`
	BudgetUSD  float64       `json:"budget_usd"`
	Timeout    time.Duration `json:"timeout_ns"`
}

type task struct {
	arm    arm
	sample sample
	round  int
}

func (t task) key() string { return t.arm.ID + "/" + t.sample.ID + "/" + strconv.Itoa(t.round) }

func (p plan) tasks() []task {
	tasks := make([]task, 0, len(p.Arms)*len(p.Samples)*p.Repeat)
	for round := 1; round <= p.Repeat; round++ {
		for i, c := range p.Samples {
			for j := range p.Arms {
				a := p.Arms[(i+j+round-1)%len(p.Arms)]
				tasks = append(tasks, task{a, c, round})
			}
		}
	}
	return tasks
}
