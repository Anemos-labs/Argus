package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

type watchTransport func(*http.Request) (*http.Response, error)

func (f watchTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type watchReply struct {
	body any
	link string
}

// The test client uses an in-memory read grant and a synthetic transport.
// No server, signing key, configuration, socket or account is involved.
func watchClient(t *testing.T, repo any, pages ...watchReply) *Client {
	t.Helper()
	rt := watchTransport(func(req *http.Request) (*http.Response, error) {
		if req.Method != http.MethodGet || req.URL.Host != "example.invalid" ||
			req.Header.Get("Authorization") != "Bearer synthetic-watch" {
			t.Fatal("unexpected watch operation")
		}
		reply := watchReply{body: repo}
		switch req.URL.Path {
		case "/repos/team/project":
			if req.URL.RawQuery != "" {
				t.Fatal("unexpected repository query")
			}
		case "/repos/team/project/pulls":
			page, err := strconv.Atoi(req.URL.Query().Get("page"))
			if err != nil || page < 1 || page > len(pages) || page > inboxPages ||
				req.URL.RawQuery != fmt.Sprintf("state=open&sort=updated&direction=desc&per_page=25&page=%d", page) {
				t.Fatal("unexpected listing or pagination")
			}
			reply = pages[page-1]
		default:
			t.Fatal("watch requested an unrelated resource")
		}
		raw, literal := reply.body.(string)
		if !literal {
			b, err := json.Marshal(reply.body)
			if err != nil {
				t.Fatal("bad synthetic page")
			}
			raw = string(b)
		}
		header := make(http.Header)
		if reply.link != "" {
			header.Set("Link", reply.link)
		}
		return &http.Response{StatusCode: http.StatusOK, Header: header, Body: io.NopCloser(strings.NewReader(raw))}, nil
	})
	s := scope{7, inboxRepo, inbox}
	a := &App{API: "https://example.invalid", HTTP: &http.Client{Transport: rt}, now: time.Now,
		tokens: map[scope]token{s: {value: "synthetic-watch", expires: time.Now().Add(time.Hour)}}}
	c, err := a.InboxClientFor(t.Context(), 7, inboxRepo)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func watchMetadata() map[string]any {
	return map[string]any{"id": 11, "full_name": "Team/Project", "default_branch": "main",
		"private": true, "fork": false, "visibility": "private", "archived": false, "disabled": false}
}

func TestWatchScopeAndCancellation(t *testing.T) {
	client := watchClient(t, watchMetadata())
	for _, access := range []access{publish, checks, discover, reaction, fetch} {
		other := &Client{app: client.app, scope: scope{7, inboxRepo, access}}
		if _, err := other.WatchPullRequests(t.Context(), inboxRepo, 11); !errors.Is(err, errScope) {
			t.Fatal("accepted a non-inbox grant")
		}
	}
	if _, err := client.WatchPullRequests(t.Context(), "other/project", 11); !errors.Is(err, errScope) {
		t.Fatal("queried outside the repository grant")
	}
	if _, err := client.WatchPullRequests(t.Context(), inboxRepo, 0); !errors.Is(err, errInput) {
		t.Fatal("accepted an unpinned repository")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := client.WatchPullRequests(ctx, inboxRepo, 11); !errors.Is(err, context.Canceled) {
		t.Fatal("ignored cancellation")
	}
}

func watchRow(number int) map[string]any {
	r := inboxRow(number)
	r["user"] = map[string]any{"id": 21, "login": "sample-author", "type": "User"}
	r["author_association"] = "MEMBER"
	for _, side := range []string{"head", "base"} {
		r[side].(map[string]any)["repo"] = watchMetadata()
	}
	return r
}

func TestInboxOriginMatchesWatchWithoutSharingIdentity(t *testing.T) {
	rows := []map[string]any{watchRow(1), watchRow(2), watchRow(3), watchRow(4), watchRow(5)}
	for _, r := range rows {
		r["draft"] = false
	}
	rows[1]["draft"] = true
	rows[2]["user"].(map[string]any)["type"] = "Bot"
	rows[3]["head"].(map[string]any)["repo"].(map[string]any)["fork"] = true
	delete(rows[4], "author_association")
	c := watchClient(t, watchMetadata(), watchReply{body: rows})
	list, err := c.OpenPullRequests(t.Context(), inboxRepo, 11)
	if err != nil || len(list.Pulls) != len(rows) {
		t.Fatalf("open list: %v", err)
	}
	for _, r := range list.Pulls {
		if r.AutomaticOrigin(true) != (r.Number <= 2) || r.AutomaticOrigin(false) != (r.Number <= 2 || r.Number == 4) {
			t.Errorf("wrong origin hint for %d", r.Number)
		}
		raw, err := json.Marshal(r)
		var fields map[string]any
		if err != nil || json.Unmarshal(raw, &fields) != nil || len(fields) != 7 || strings.Contains(string(raw), "sample-author") {
			t.Fatal("origin detail escaped into inbox JSON")
		}
	}
	w, err := c.WatchPullRequests(t.Context(), inboxRepo, 11)
	if err != nil || len(w.Pulls) != len(rows) {
		t.Fatalf("watch list: %v", err)
	}
	for _, r := range w.Pulls {
		if r.Eligible != (r.Number == 1) {
			t.Errorf("watch changed eligibility for PR %d", r.Number)
		}
	}
}

func TestWatchMinimalSnapshotAndInboxCompatibility(t *testing.T) {
	a, b, c := watchRow(1), watchRow(2), watchRow(3)
	a["updated_at"], a["author_association"] = "2026-01-03T12:00:00Z", "OWNER"
	b["author_association"] = "COLLABORATOR"
	c["head"].(map[string]any)["sha"] = strings.Repeat("C", 64)
	c["base"].(map[string]any)["sha"] = strings.Repeat("D", 64)
	client := watchClient(t, watchMetadata(), watchReply{body: []any{a, b, c}})
	got, err := client.WatchPullRequests(t.Context(), inboxRepo, 11)
	want := []WatchPull{{3, strings.Repeat("c", 64), true}, {2, strings.Repeat("a", 40), true}, {1, strings.Repeat("a", 40), true}}
	if err != nil || got.Partial || !slices.Equal(got.Pulls, want) {
		t.Fatalf("unexpected snapshot %v, %v", got, err)
	}
	wire, err := json.Marshal(got)
	if err != nil || strings.ContainsAny(string(wire), "\n\r") {
		t.Fatal("unexpected wire format")
	}
	for _, hidden := range []string{"Change", "title", "sample-author", "author", "redaction-sentinel", "base", "repo", "user", "updated"} {
		if strings.Contains(string(wire), hidden) {
			t.Fatal("non-watch metadata escaped its boundary")
		}
	}
	ui, err := client.OpenPullRequests(t.Context(), inboxRepo, 11)
	if err != nil || len(ui.Pulls) != 3 || ui.Pulls[0].Number != 1 || ui.Pulls[0].Title != "Change 1" ||
		ui.Pulls[0].BaseRef != "releases/v1" || ui.Partial {
		t.Fatal("UI lost its title, branch or update ordering")
	}
}

func TestWatchRetainsIneligibleRevisions(t *testing.T) {
	for name, change := range map[string]func(map[string]any){
		"draft":          func(m map[string]any) { m["draft"] = true },
		"unknown draft":  func(m map[string]any) { delete(m, "draft") },
		"null draft":     func(m map[string]any) { m["draft"] = nil },
		"untrusted":      func(m map[string]any) { m["author_association"] = "CONTRIBUTOR" },
		"no association": func(m map[string]any) { delete(m, "author_association") },
		"ambiguous role": func(m map[string]any) { m["author_association"] = "MEMBER " },
		"deleted":        func(m map[string]any) { m["user"] = nil },
		"ghost":          func(m map[string]any) { m["user"].(map[string]any)["login"] = "GHOST" },
		"app login":      func(m map[string]any) { m["user"].(map[string]any)["login"] = "sample[bot]" },
		"bot":            func(m map[string]any) { m["user"].(map[string]any)["type"] = "Bot" },
		"missing login":  func(m map[string]any) { delete(m["user"].(map[string]any), "login") },
		"missing id":     func(m map[string]any) { m["user"].(map[string]any)["id"] = 0 },
		"deleted head":   func(m map[string]any) { m["head"].(map[string]any)["repo"] = nil },
		"head name": func(m map[string]any) {
			m["head"].(map[string]any)["repo"].(map[string]any)["full_name"] = "other/repo"
		},
		"head id": func(m map[string]any) { m["head"].(map[string]any)["repo"].(map[string]any)["id"] = 22 },
	} {
		t.Run(name, func(t *testing.T) {
			row := watchRow(12)
			change(row)
			checkIneligible(t, row)
		})
	}
	for _, side := range []string{"base", "head"} {
		for name, value := range map[string]any{"private": false, "fork": true, "visibility": "internal", "archived": true, "disabled": true} {
			row := watchRow(12)
			meta := row[side].(map[string]any)["repo"].(map[string]any)
			meta[name] = value
			checkIneligible(t, row)
			meta[name] = nil
			checkIneligible(t, row)
			if name == "private" || name == "fork" {
				delete(meta, name)
				checkIneligible(t, row)
			}
		}
	}
}

func checkIneligible(t *testing.T, row map[string]any) {
	t.Helper()
	client := watchClient(t, watchMetadata(), watchReply{body: []any{row}})
	got, err := client.WatchPullRequests(t.Context(), inboxRepo, 11)
	if err != nil || got.Partial || !slices.Equal(got.Pulls, []WatchPull{{12, strings.Repeat("a", 40), false}}) {
		t.Fatalf("missing or eligible baseline revision %v, %v", got, err)
	}
}

func TestWatchPrivateOriginRequiredBeforePaging(t *testing.T) {
	for key, value := range map[string]any{"private": false, "fork": true, "visibility": "public", "archived": true, "disabled": true,
		"id": 12, "default_branch": "bad..branch", "full_name": "other/project"} {
		meta := watchMetadata()
		meta[key] = value
		if _, err := watchClient(t, meta).WatchPullRequests(t.Context(), inboxRepo, 11); !errors.Is(err, errResponse) {
			t.Errorf("accepted incorrect repository %s", key)
		}
	}
	for _, key := range []string{"private", "fork"} {
		meta := watchMetadata()
		delete(meta, key)
		if _, err := watchClient(t, meta).WatchPullRequests(t.Context(), inboxRepo, 11); !errors.Is(err, errResponse) {
			t.Errorf("accepted missing repository %s", key)
		}
	}
	meta := watchMetadata()
	delete(meta, "visibility")
	got, err := watchClient(t, meta, watchReply{body: "[]"}).WatchPullRequests(t.Context(), inboxRepo, 11)
	if err != nil || got.Partial || got.Pulls == nil || len(got.Pulls) != 0 {
		t.Fatal("empty list lost the verified repository")
	}
}

func TestWatchCompactMetadataAndStatus(t *testing.T) {
	origin := watchMetadata()
	row := watchRow(17)
	delete(row, "title")
	for _, side := range []string{"head", "base"} {
		meta := row[side].(map[string]any)["repo"].(map[string]any)
		for _, key := range []string{"default_branch", "archived", "disabled", "visibility"} {
			delete(meta, key)
		}
	}
	got, err := watchClient(t, origin, watchReply{body: []any{row}}).WatchPullRequests(t.Context(), inboxRepo, 11)
	if err != nil || len(got.Pulls) != 1 || !got.Pulls[0].Eligible {
		t.Fatal("required unrelated title or optional repository fields")
	}
	raw, err := json.Marshal(origin)
	if err != nil {
		t.Fatal(err)
	}
	var r watchRepo
	if r.decodePage(raw, http.StatusPartialContent, nil) == nil ||
		r.decodePage(append(raw, 'x'), http.StatusOK, nil) == nil ||
		r.decodePage([]byte{0xff}, http.StatusOK, nil) == nil {
		t.Fatal("non-complete metadata accepted")
	}
}

const watchNext = `<https://unrelated.invalid/more>; rel="next"`

func TestWatchBoundAndLinkIsolation(t *testing.T) {
	for _, partial := range []bool{false, true} {
		var pages []watchReply
		for p := 0; p < inboxPages; p++ {
			var rows []any
			for i := range inboxPageSize {
				rows = append(rows, watchRow(p*inboxPageSize+i+1))
			}
			link := watchNext
			if p == inboxPages-1 && !partial {
				link = `</first>; rel="prev"`
			}
			pages = append(pages, watchReply{body: rows, link: link})
		}
		result, err := watchClient(t, watchMetadata(), pages...).WatchPullRequests(t.Context(), inboxRepo, 11)
		if err != nil || result.Partial != partial || len(result.Pulls) != MaxWatchPulls {
			t.Fatalf("incorrect watch bounds %v, %d", err, len(result.Pulls))
		}
		for i, p := range result.Pulls {
			if p.Number != MaxWatchPulls-i || !p.Eligible {
				t.Fatal("snapshot order or eligibility changed across pages")
			}
		}
	}
}

func TestWatchFlagsUnstablePages(t *testing.T) {
	first, second := watchRow(1), watchRow(2)
	second["updated_at"] = "2026-01-03T00:00:00Z"
	for _, pages := range [][]watchReply{
		{{body: []any{first, second}}},
		{{body: []any{first}, link: watchNext}, {body: []any{second}}},
	} {
		out, err := watchClient(t, watchMetadata(), pages...).WatchPullRequests(t.Context(), inboxRepo, 11)
		if err != nil || !out.Partial || len(out.Pulls) != 2 || out.Pulls[0].Number != 2 {
			t.Fatal("out-of-order update times not flagged")
		}
	}
	repeated := watchRow(1)
	repeated["updated_at"] = "2026-01-03T00:00:00Z"
	repeated["head"].(map[string]any)["sha"] = strings.Repeat("d", 40)
	out, err := watchClient(t, watchMetadata(), watchReply{body: []any{first}, link: watchNext},
		watchReply{body: []any{repeated}}).WatchPullRequests(t.Context(), inboxRepo, 11)
	if err != nil || !out.Partial || !slices.Equal(out.Pulls, []WatchPull{{1, strings.Repeat("d", 40), false}}) {
		t.Fatal("a duplicate revision appeared eligible or retained its older head")
	}
}

func TestWatchRejectsAmbiguousPagesAtomically(t *testing.T) {
	first := watchReply{body: []any{watchRow(1)}, link: watchNext}
	b, err := json.Marshal([]any{watchRow(2)})
	if err != nil {
		t.Fatal(err)
	}
	pr := string(b)
	for _, bad := range []string{
		"null", "{}", "[", "[{", pr + "[]", "[null]", "[1]", `[{"number":2}]`,
		`[{"` + strings.Repeat("x", 257) + `":1}]`,
		"[{" + strings.Repeat(`"other":0,`, 512) + pr[2:],
		strings.Replace(pr, `"draft":false`, `"draft":true,"draft":false`, 1),
		strings.Replace(pr, `"draft":false`, `"DRAFT":false`, 1),
		strings.Replace(pr, `"draft":false`, `"draft":"false"`, 1),
		strings.Replace(pr, `"private":true`, `"private":false,"pr\u0069vate":true`, 1),
		strings.Replace(pr, `"login":"sample-author"`, `"login":"ghost","login":"sample-author"`, 1),
		strings.Replace(pr, `"id":11`, `"id":12`, 1),
		strings.Replace(pr, `"state":"open"`, `"state":"closed"`, 1),
		strings.Replace(pr, `"number":2`, `"number":2147483648`, 1),
		strings.Replace(pr, strings.Repeat("A", 40), strings.Repeat("0", 40), 1),
		strings.Replace(pr, strings.Repeat("b", 40), strings.Repeat("b", 64), 1),
		strings.Replace(pr, "releases/v1", "bad..base", 1),
		strings.Replace(pr, "2026-01-02", "1969-01-02", 1),
	} {
		out, err := watchClient(t, watchMetadata(), first, watchReply{body: bad}).WatchPullRequests(t.Context(), inboxRepo, 11)
		if !errors.Is(err, errResponse) || out.Pulls != nil || out.Partial {
			t.Fatal("ambiguous second page exposed a partial first page")
		}
	}
	b, err = json.Marshal(watchMetadata())
	if err != nil {
		t.Fatal(err)
	}
	ambiguous := strings.Replace(string(b), `"fork":false`, `"fork":true,"fork":false`, 1)
	if _, err := watchClient(t, ambiguous).WatchPullRequests(t.Context(), inboxRepo, 11); !errors.Is(err, errResponse) {
		t.Fatal("contradictory origin accepted")
	}
}

func BenchmarkWatchDecodePage(b *testing.B) {
	for _, size := range []int{256, 64 << 10} {
		b.Run(fmt.Sprintf("body-%d", size), func(b *testing.B) {
			var rows []any
			for i := range inboxPageSize {
				row := watchRow(i + 1)
				row["body"] = strings.Repeat("x", size)
				rows = append(rows, row)
			}
			data, err := json.Marshal(rows)
			if err != nil {
				b.Fatal(err)
			}
			repo := &Repository{ID: 11, FullName: inboxRepo, Private: true}
			b.SetBytes(int64(len(data)))
			b.ReportAllocs()
			for b.Loop() {
				p := inboxPage{repo: repo, watch: &watchState{eligible: make(map[int]bool)}}
				if p.decodePage(data, http.StatusOK, nil) != nil || len(p.pulls) != inboxPageSize || !p.watch.eligible[1] {
					b.Fatal("missing watch fixture")
				}
			}
		})
	}
}
