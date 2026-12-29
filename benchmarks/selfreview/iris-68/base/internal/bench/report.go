package bench

import (
	"fmt"
)

func pct(x *float64) string {
	if x == nil {
		return "—"
	}
	return fmt.Sprintf("%.1f%%", *x*100)
}
