package changes

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestPathsSinceIsOneNetChangeAcrossPushes(t *testing.T) {
	t.Parallel()
	r := fixture(t)
	r.put(t, "reverted", "start")
	fork := r.commit(t)
	r.put(t, "reverted", "edit")
	r.put(t, "stay", "v1")
	r.put(t, "old", "content")
	first := r.commit(t)
	r.git(t, "mv", "old", "new")
	r.put(t, "stay", "temporary")
	r.commit(t)
	r.put(t, "reverted", "start")
	r.put(t, "stay", "v1")
	r.put(t, "final", "edit")
	next := r.commit(t)
	r.git(t, "checkout", "-q", "--detach", fork)
	r.put(t, "unrelated", "target advanced")
	target := r.commit(t)
	r.put(t, "reverted", "uncommitted")
	before := Revision{fork, first}
	after := Revision{target, next}
	names, err := PathsSince(t.Context(), string(r), before, after, fork)
	if err != nil || !slices.Equal(names, []string{"final", "new", "old", "reverted"}) {
		t.Fatal(names, err)
	}
	for _, bad := range []struct {
		a, b Revision
		fork string
	}{
		{after, before, fork},
		{before, Revision{fork, target}, fork},
		{before, Revision{first, next}, fork},
		{Revision{fork, strings.Repeat("b", 40)}, after, fork},
		{Revision{"HEAD", first}, after, fork},
		{before, Revision{target, "HEAD"}, fork},
		{before, after, first},
	} {
		if paths, err := PathsSince(t.Context(), string(r), bad.a, bad.b, bad.fork); err == nil || paths != nil {
			t.Fatal("invalid comparison", bad, paths, err)
		}
	}
	canceled, stop := context.WithCancel(t.Context())
	stop()
	if got, err := PathsSince(canceled, string(r), before, after, fork); !errors.Is(err, context.Canceled) || got != nil {
		t.Fatal(got, err)
	}
}

func TestPathsSinceNeverPresentsIncompleteHistoryAsNoEdits(t *testing.T) {
	t.Parallel()
	r := fixture(t)
	r.put(t, "a", "1")
	base := r.commit(t)
	r.put(t, "a", "2")
	first := r.commit(t)
	r.git(t, "commit", "--allow-empty", "-qm", "same files")
	unchanged := r.git(t, "rev-parse", "HEAD")
	changed, err := PathsSince(t.Context(), string(r), Revision{base, first}, Revision{base, unchanged}, base)
	if err != nil || changed == nil || len(changed) > 0 {
		t.Fatal(changed, err)
	}
	r.put(t, "a", "3")
	r.put(t, "omitted\npath", "untouched")
	head := r.commit(t)
	if got, err := PathsSince(t.Context(), string(r), Revision{base, first}, Revision{base, head}, base); err == nil || got != nil {
		t.Fatal("reported incomplete path set", got, err)
	}
}
