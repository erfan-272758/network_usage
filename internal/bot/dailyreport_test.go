package bot

import (
	"testing"
	"time"

	"github.com/erfan-272758/network_usage/internal/jalali"
)

func TestReportDue(t *testing.T) {
	for hour, want := range map[int]bool{9: false, 20: false, 21: true, 22: true, 23: false} {
		if got := reportDue(time.Date(2026, 1, 1, hour, 30, 0, 0, jalali.Tehran)); got != want {
			t.Errorf("reportDue(%d:30) = %v", hour, got)
		}
	}
}
