package jalali

import (
	"testing"
	"time"
)

func TestKnownDates(t *testing.T) {
	cases := []struct {
		t       time.Time
		y, m, d int
	}{
		{time.Date(2026, 3, 21, 12, 0, 0, 0, Tehran), 1405, 1, 1},
		{time.Date(2026, 12, 21, 12, 0, 0, 0, Tehran), 1405, 9, 30},
		{time.Date(2024, 3, 20, 12, 0, 0, 0, Tehran), 1403, 1, 1},
	}
	for _, c := range cases {
		y, m, d := Date(c.t)
		if y != c.y || m != c.m || d != c.d {
			t.Errorf("%v => %d/%d/%d want %d/%d/%d", c.t, y, m, d, c.y, c.m, c.d)
		}
	}
}
