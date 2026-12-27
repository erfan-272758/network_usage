package metrics

import (
	"strings"
	"testing"
)

func TestZeroKeepsExistingAndRenders(t *testing.T) {
	r := New()
	r.Zero("x_total", "a", "b")
	r.Inc("x_total", "a", "c")
	r.Zero("x_total", "a", "c") // must not reset
	var b strings.Builder
	r.Render(&b)
	out := b.String()
	if !strings.Contains(out, `x_total{a="b"} 0`) || !strings.Contains(out, `x_total{a="c"} 1`) {
		t.Errorf("unexpected output:\n%s", out)
	}
}
