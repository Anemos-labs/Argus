package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const inboxRepo = "team/project"

func inboxRow(n int) map[string]any {
	return map[string]any{
		"state": "open", "number": n, "title": fmt.Sprintf("Change %d", n), "draft": false,
		"updated_at": "2026-01-02T12:34:56Z", "body": "redaction-sentinel",
		"user": map[string]any{"login": "redaction-sentinel"},
		"head": map[string]any{"sha": strings.Repeat("A", 40), "ref": "redaction-sentinel",
			"repo": map[string]any{"id": 99, "full_name": "fork/redaction-sentinel"}},
		"base": map[string]any{"sha": strings.Repeat("b", 40), "ref": "releases/v1",
			"repo": map[string]any{"id": 11, "full_name": "Team/Project"}},
	}
}

func inboxReadFixture(t *testing.T, read http.HandlerFunc) *Client {
	t.Helper()
	a := apiFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && r.URL.Path == "/app/installations/7/access_tokens" {
			var in struct {
				Permissions  map[string]string
				Repositories []string
			}
			if json.NewDecoder(r.Body).Decode(&in) != nil || !slices.Equal(in.Repositories, []string{"project"}) ||
				!maps.Equal(in.Permissions, map[string]string{"metadata": "read", "pull_requests": "read"}) {
				t.Error("unexpected inbox permissions")
			}
			issueFixture(w, "inbox-test", time.Now())
			return
		}
		if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer inbox-test" {
			t.Error("inbox attempted a write or used the wrong credentials")
			w.WriteHeader(403)
			return
		}
		read(w, r)
	})
	c, err := a.InboxClientFor(t.Context(), 7, inboxRepo)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func inboxFixture(t *testing.T, list func(http.ResponseWriter, int)) *Client {
	t.Helper()
	return inboxReadFixture(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/team/project":
			_ = json.NewEncoder(w).Encode(Repository{ID: 11, FullName: inboxRepo, DefaultBranch: "main"})
		case "/repos/team/project/pulls":
			page, err := strconv.Atoi(r.URL.Query().Get("page"))
			want := url.Values{"state": {"open"}, "sort": {"updated"}, "direction": {"desc"}, "per_page": {"25"}, "page": {strconv.Itoa(page)}}
			if err != nil || page < 1 || page > 4 || !reflect.DeepEqual(r.URL.Query(), want) {
				t.Error("incorrect inbox pagination")
				w.WriteHeader(400)
				return
			}
			list(w, page)
		default:
			t.Error("unexpected GitHub resource requested")
			w.WriteHeader(400)
		}
	})
}

func TestInboxReadOnlyContract(t *testing.T) {
	c := inboxFixture(t, func(w http.ResponseWriter, page int) {
		draft := inboxRow(3)
		draft["title"] = "  Widget\n\t\u202e <title> 🧰"
		draft["updated_at"], draft["draft"] = "2026-01-03T10:00:00+03:00", true
		_ = json.NewEncoder(w).Encode([]any{inboxRow(1), draft, inboxRow(2)})
	})
	ctx := t.Context()
	list, err := c.OpenPullRequests(ctx, inboxRepo, 11)
	if err != nil || list.Partial || len(list.Pulls) != 3 {
		t.Fatalf("unexpected inbox: %v", err)
	}
	first := list.Pulls[0]
	if first.Number != 3 || first.Title != "Widget <title> 🧰" || !first.Draft || first.BaseRef != "releases/v1" ||
		first.Head != strings.Repeat("a", 40) || first.Base != strings.Repeat("b", 40) ||
		first.UpdatedAt.Format(time.RFC3339) != "2026-01-03T07:00:00Z" || list.Pulls[1].Number != 2 {
		t.Fatal("incorrect metadata, order or time normalization")
	}
	b, err := json.Marshal(list)
	if err != nil || strings.Contains(string(b), "redaction-sentinel") {
		t.Fatal("non-inbox content escaped its response")
	}
	var wire struct {
		Pulls []map[string]any
	}
	want := []string{"base", "baseRef", "draft", "head", "number", "title", "updatedAt"}
	if err := json.Unmarshal(b, &wire); err != nil || !slices.Equal(slices.Sorted(maps.Keys(wire.Pulls[0])), want) {
		t.Fatal("unexpected public inbox fields")
	}
	_, fetchErr := c.FetchToken(ctx)
	_, prErr := c.PR(ctx, inboxRepo, 3)
	_, commentsErr := c.Comments(ctx, inboxRepo, 3)
	_, reviewErr := c.Comment(ctx, inboxRepo, 3, "not allowed")
	_, checkErr := c.StartCheck(ctx, inboxRepo, first.Head)
	_, crossErr := c.OpenPullRequests(ctx, "other/project", 11)
	other := &Client{app: c.app, scope: scope{7, inboxRepo, publish}}
	_, broadErr := other.OpenPullRequests(ctx, inboxRepo, 11)
	for _, err := range []error{fetchErr, prErr, commentsErr, reviewErr, checkErr, crossErr, broadErr} {
		if !errors.Is(err, errScope) {
			t.Fatal("inbox or publishing privilege crossed client scope")
		}
	}
}

func TestInboxEmptyStillNeedsIdentity(t *testing.T) {
	var requests atomic.Int32
	c := inboxFixture(t, func(w http.ResponseWriter, page int) {
		requests.Add(1)
		fmt.Fprint(w, "[]")
	})
	for _, id := range []int64{0, 12} {
		if _, err := c.OpenPullRequests(t.Context(), inboxRepo, id); err == nil {
			t.Error("wrong repository ID accepted")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := c.OpenPullRequests(ctx, inboxRepo, 11); !errors.Is(err, context.Canceled) {
		t.Error("cancellation ignored")
	}
	list, err := c.OpenPullRequests(t.Context(), inboxRepo, 11)
	raw, _ := json.Marshal(list)
	if err != nil || string(raw) != `{"pulls":[],"partial":false}` || requests.Load() != 1 {
		t.Error("unexpected empty inbox or missing identity check")
	}
}

func TestInboxPageLimitAndLinkIsolation(t *testing.T) {
	var followed atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { followed.Add(1) }))
	t.Cleanup(other.Close)
	for _, tc := range []struct {
		name    string
		partial bool
	}{
		{"next", true}, {"last", false}, {"stripped", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			c := inboxFixture(t, func(w http.ResponseWriter, page int) {
				if page != int(calls.Add(1)) {
					t.Error("page sequence did not advance")
				}
				if tc.name != "stripped" {
					w.Header().Add("Link", "<"+other.URL+">; rel=\"prev\"")
					if page != 4 || tc.name != "last" {
						w.Header().Add("Link", "<"+other.URL+">; rel=\"next\", <"+other.URL+">; rel=\"last\"")
					}
				}
				var rows []any
				for i := range 25 {
					rows = append(rows, inboxRow((page-1)*25+i+1))
				}
				_ = json.NewEncoder(w).Encode(rows)
			})
			result, err := c.OpenPullRequests(t.Context(), inboxRepo, 11)
			if err != nil || calls.Load() != 4 || result.Partial != tc.partial || len(result.Pulls) != 100 {
				t.Fatalf("unexpected page count or truncation: %v", err)
			}
		})
	}
	if followed.Load() != 0 {
		t.Error("client followed a URL from Link")
	}
}

func TestInboxMovingRows(t *testing.T) {
	c := inboxFixture(t, func(w http.ResponseWriter, page int) {
		if page == 1 {
			w.Header().Set("Link", `</next>; rel="next"`)
			_ = json.NewEncoder(w).Encode([]any{inboxRow(1), inboxRow(2)})
			return
		}
		newer := inboxRow(1)
		newer["updated_at"], newer["title"] = "2026-02-01T00:00:00Z", "Latest"
		_ = json.NewEncoder(w).Encode([]any{newer, inboxRow(3)})
	})
	result, err := c.OpenPullRequests(t.Context(), inboxRepo, 11)
	if err != nil || !result.Partial || len(result.Pulls) != 3 || result.Pulls[0].Title != "Latest" {
		t.Errorf("changing page not marked partial or incorrectly deduplicated: %v", err)
	}
}

func TestInboxChangingPageBoundary(t *testing.T) {
	c := inboxFixture(t, func(w http.ResponseWriter, page int) {
		row := inboxRow(page)
		if page == 1 {
			w.Header().Set("Link", `</next>; rel="next"`)
		} else {
			row["updated_at"] = "2026-01-04T12:00:00Z"
		}
		_ = json.NewEncoder(w).Encode([]any{row})
	})
	result, err := c.OpenPullRequests(t.Context(), inboxRepo, 11)
	if err != nil || !result.Partial || len(result.Pulls) != 2 || result.Pulls[0].Number != 2 {
		t.Errorf("moving page boundary was not detected: %v", err)
	}
}

func TestInboxFailedPageReturnsNoRows(t *testing.T) {
	for _, mode := range []string{"wrong-id", "wrong-name", "archived", "disabled", "gone", "malformed",
		"overflow", "partial-content", "empty-next", "unknown-link", "wrong-shape", "invalid-utf8"} {
		t.Run(mode, func(t *testing.T) {
			c := inboxFixture(t, func(w http.ResponseWriter, page int) {
				if page == 1 {
					w.Header().Set("Link", `</next>; rel="next"`)
					_ = json.NewEncoder(w).Encode([]any{inboxRow(1)})
					return
				}
				row := inboxRow(2)
				base := row["base"].(map[string]any)["repo"].(map[string]any)
				switch mode {
				case "wrong-id":
					base["id"] = 12
				case "wrong-name":
					base["full_name"] = "other/project"
				case "archived", "disabled":
					base[mode] = true
				case "gone":
					http.Error(w, "redaction-sentinel", 404)
					return
				case "partial-content":
					w.WriteHeader(http.StatusPartialContent)
				case "empty-next":
					w.Header().Set("Link", `</next>; rel="next"`)
					fmt.Fprint(w, "[]")
					return
				case "unknown-link":
					w.Header().Set("Link", `</redaction-sentinel>; rel="unknown"`)
				case "wrong-shape":
					fmt.Fprint(w, `{"pulls":[]}`)
					return
				case "invalid-utf8":
					raw, _ := json.Marshal([]any{row})
					_, _ = w.Write(bytes.Replace(raw, []byte("Change 2"), []byte{0xff}, 1))
					return
				case "malformed":
					row["updated_at"] = "redaction-sentinel"
				case "overflow":
					items := make([]any, 26)
					for i := range items {
						items[i] = inboxRow(i + 2)
					}
					_ = json.NewEncoder(w).Encode(items)
					return
				}
				_ = json.NewEncoder(w).Encode([]any{row})
			})
			result, err := c.OpenPullRequests(t.Context(), inboxRepo, 11)
			if err == nil || len(result.Pulls) != 0 || strings.Contains(err.Error(), "redaction-sentinel") {
				t.Error("failed page leaked rows or diagnostics")
			}
		})
	}
}

// The GitHub list endpoint includes descriptions that the picker discards.
// Keep a realistic and a large-body case so changes to the decoder can be
// compared locally without access to any installation.
func BenchmarkInboxDecodePage(b *testing.B) {
	for _, size := range []int{256, 64 << 10} {
		b.Run(fmt.Sprintf("body-%d", size), func(b *testing.B) {
			var rows []map[string]any
			for n := 1; n <= inboxPageSize; n++ {
				row := inboxRow(n)
				row["body"] = strings.Repeat("x", size)
				rows = append(rows, row)
			}
			raw, err := json.Marshal(rows)
			if err != nil {
				b.Fatal(err)
			}
			repo := &Repository{ID: 11, FullName: inboxRepo}
			b.SetBytes(int64(len(raw)))
			b.ReportAllocs()
			for b.Loop() {
				p := inboxPage{repo: repo}
				if err := p.decodePage(raw, http.StatusOK, nil); err != nil || len(p.pulls) != inboxPageSize {
					b.Fatal("failed to decode the fixture")
				}
			}
		})
	}
}

func TestInboxRequiresCompleteOpenPullSchema(t *testing.T) {
	for name, mutate := range map[string]func(map[string]any){
		"closed":  func(m map[string]any) { m["state"] = "closed" },
		"number":  func(m map[string]any) { m["number"] = 0 },
		"range":   func(m map[string]any) { m["number"] = int64(1 << 31) },
		"draft":   func(m map[string]any) { delete(m, "draft") },
		"null":    func(m map[string]any) { m["draft"] = nil },
		"missing": func(m map[string]any) { delete(m, "updated_at") },
		"title":   func(m map[string]any) { m["title"] = "\n\t " },
		"long":    func(m map[string]any) { m["title"] = strings.Repeat("a", 1025) },
		"base":    func(m map[string]any) { m["base"].(map[string]any)["sha"] = "abc" },
		"head":    func(m map[string]any) { m["head"].(map[string]any)["sha"] = strings.Repeat("0", 40) },
		"lengths": func(m map[string]any) { m["head"].(map[string]any)["sha"] = strings.Repeat("a", 64) },
		"ref":     func(m map[string]any) { m["base"].(map[string]any)["ref"] = "heads/../branch" },
	} {
		t.Run(name, func(t *testing.T) {
			row := inboxRow(1)
			mutate(row)
			raw, err := json.Marshal([]any{row})
			if err != nil {
				t.Fatal(err)
			}
			page := inboxPage{repo: &Repository{ID: 11, FullName: inboxRepo}}
			if err := page.decodePage(raw, http.StatusOK, nil); err == nil {
				t.Fatal("invalid inbox row accepted")
			}
		})
	}
}

func TestInboxRequiresOneCompleteArray(t *testing.T) {
	row, err := json.Marshal(inboxRow(1))
	if err != nil {
		t.Fatal(err)
	}
	truncated := "[" + string(row)
	for _, body := range []string{"", "null", "[", truncated, truncated + ",]", "[] []", "[]\u00a0", "[]x"} {
		page := inboxPage{repo: &Repository{ID: 11, FullName: inboxRepo}}
		if page.decodePage([]byte(body), http.StatusOK, nil) == nil {
			t.Error("accepted invalid array or trailing content")
		}
	}
}
