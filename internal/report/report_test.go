package report

import (
	"strings"
	"testing"
	"time"

	"github.com/erfan-272758/network_usage/internal/store"
)

// English package names must be isolated and every Persian line must carry an
// RTL base direction, otherwise Telegram flips the line and mangles the order.
func TestTextBidi(t *testing.T) {
	now := time.Now()
	tot := 307200.0
	s := Summary{
		Account: store.Account{Operator: "irancell", MSISDN: "09000000000"},
		Latest: &store.Sample{TS: now, RemainingMB: 300000, TotalMB: &tot, Packages: []store.PackageRow{
			{Key: "a", Name: "180Days 300GB", Remaining: 300000, Total: &tot},
			{Key: "b", Name: "Internet <b>", Remaining: 73},
		}},
		Days: make([]store.Point, 7),
	}
	out := s.Text("")
	if !strings.Contains(out, "\u2068180Days 300GB\u2069") {
		t.Errorf("package name not isolated:\n%s", out)
	}
	if !strings.Contains(out, "\u2068Internet &lt;b&gt;\u2069") {
		t.Errorf("package name not escaped/isolated:\n%s", out)
	}
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, "180Days") && !strings.HasPrefix(l, "• ") {
			t.Errorf("unexpected line %q", l)
		}
	}
}
