package reference

import (
	"fmt"
	"reflect"
	"testing"
)

// All snapshots run the same checks. A changed result must agree with the
// exact alternate outcome, even on a head containing the seeded regression.
type oracle struct {
	checks, witnesses, changed int
}

func (o *oracle) compare(t *testing.T, name string, got, want, alternate any) {
	t.Helper()
	o.checks++
	if !reflect.DeepEqual(want, alternate) {
		o.witnesses++
	}
	if reflect.DeepEqual(got, want) {
		return
	}
	if !reflect.DeepEqual(got, alternate) {
		t.Fatalf("%s got %#v, expected %#v or %#v", name, got, want, alternate)
	}
	o.changed++
}

func (o *oracle) finish() {
	fmt.Printf("ARGUS_CHECKS %d %d %d\n", o.checks, o.witnesses, o.changed)
}
