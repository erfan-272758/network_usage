// Package report builds the human-readable usage summary shared by the bot
// and the alert notifications.
package report

import (
	"context"
	"fmt"
	"html"
	"math"
	"strings"
	"time"

	"github.com/erfan-272758/network_usage/internal/jalali"
	"github.com/erfan-272758/network_usage/internal/store"
	"github.com/erfan-272758/network_usage/internal/units"
)

// OperatorLabels maps operator ids to Persian names.
var OperatorLabels = map[string]string{"irancell": "ایرانسل", "mci": "همراه اول", "rightel": "رایتل"}

// Summary is everything the status message shows.
type Summary struct {
	Account store.Account
	Latest  *store.Sample
	Today   float64
	Last24h float64
	Last7d  float64
	Days    []store.Point // last 7 Tehran days, oldest first, zero-filled
	Median  float64
	// Learning is true while the personal baseline for smart alerts is not ready.
	Learning      bool
	LearnDaysLeft int
}

// Build gathers the numbers for one account.
func Build(ctx context.Context, st *store.Store, a store.Account) (Summary, error) {
	now := time.Now()
	s := Summary{Account: a}
	var err error
	if s.Latest, err = st.LatestSample(ctx, a.ID); err != nil {
		return s, err
	}
	mid := store.TehranMidnight(now)
	if s.Today, err = st.UsageBetween(ctx, a.ID, mid, now.Add(time.Minute)); err != nil {
		return s, err
	}
	if s.Last24h, err = st.UsageBetween(ctx, a.ID, now.Add(-24*time.Hour), now.Add(time.Minute)); err != nil {
		return s, err
	}
	from := mid.AddDate(0, 0, -6)
	pts, err := st.UsageBuckets(ctx, a.ID, "day", from, now.Add(time.Minute))
	if err != nil {
		return s, err
	}
	byDay := map[string]float64{}
	for _, p := range pts {
		byDay[p.T.In(jalali.Tehran).Format("2006-01-02")] = p.V
	}
	for i := 0; i < 7; i++ {
		d := from.AddDate(0, 0, i)
		v := byDay[d.In(jalali.Tehran).Format("2006-01-02")]
		s.Days = append(s.Days, store.Point{T: d, V: v})
		s.Last7d += v
	}
	s.Median, _, err = st.DailyMedian(ctx, a.ID, 14)
	if err == nil {
		if b, e := st.Baseline(ctx, a.ID); e == nil && !b.Ready {
			s.Learning = true
			s.LearnDaysLeft = int(store.MinBaselineDays-b.DaysHave) + 1
		}
	}
	return s, err
}

// Spark renders values as a unicode sparkline.
func Spark(vals []float64) string {
	bars := []rune("▁▂▃▄▅▆▇█")
	mx := 0.0
	for _, v := range vals {
		mx = math.Max(mx, v)
	}
	var b strings.Builder
	for _, v := range vals {
		i := 0
		if mx > 0 {
			i = int(math.Round(v / mx * 7))
		}
		b.WriteRune(bars[i])
	}
	return b.String()
}

// Title is «همراه اول ۰۹۱۲…».
func Title(a store.Account) string {
	return fmt.Sprintf("%s <code>%s</code>", OperatorLabels[a.Operator], units.FA(a.MSISDN))
}

// DaysLeft returns whole days until expiry (ceil), or -1.
func DaysLeft(t *time.Time) int {
	if t == nil {
		return -1
	}
	d := time.Until(*t).Hours() / 24
	if d < 0 {
		return 0
	}
	return int(math.Ceil(d))
}

// Text renders the status message (Telegram HTML).
func (s Summary) Text(viewURL string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "📶 %s\n", Title(s.Account))
	if s.Account.Status == "reauth" {
		b.WriteString("⚠️ ورود شما منقضی شده؛ از «➕ افزودن شماره» دوباره وارد شوید.\n")
	}
	if s.Latest == nil {
		b.WriteString("هنوز داده‌ای ثبت نشده؛ چند لحظه دیگر دوباره بزنید.")
		return b.String()
	}
	l := s.Latest
	fmt.Fprintf(&b, "\n📦 باقی‌مانده: <b>%s</b>", units.FormatMB(l.RemainingMB))
	if l.TotalMB != nil && *l.TotalMB > 0 {
		pct := math.Max(0, math.Min(100, l.RemainingMB / *l.TotalMB * 100))
		fmt.Fprintf(&b, " از %s (%s٪)", units.FormatMB(*l.TotalMB), units.FA(fmt.Sprintf("%.0f", pct)))
	}
	b.WriteString("\n")
	if d := DaysLeft(l.ExpiresAt); d >= 0 {
		fmt.Fprintf(&b, "⏳ انقضا: %s روز دیگر (%s)\n", units.FA(fmt.Sprint(d)), units.FA(jalali.Format(*l.ExpiresAt)))
	}
	if len(l.Packages) > 1 {
		b.WriteString("\n🗂 بسته‌ها:\n")
		for _, k := range l.Packages {
			fmt.Fprintf(&b, "• %s: <b>%s</b>", units.Iso(html.EscapeString(k.Name)), units.FormatMB(k.Remaining))
			if k.Total != nil && *k.Total > 0 {
				fmt.Fprintf(&b, " از %s", units.FormatMB(*k.Total))
			}
			if d := DaysLeft(k.Expires); d >= 0 {
				fmt.Fprintf(&b, " · %s روز", units.FA(fmt.Sprint(d)))
			}
			b.WriteString("\n")
		}
	}
	fmt.Fprintf(&b, "\n📅 مصرف امروز: <b>%s</b>\n", units.FormatMB(s.Today))
	fmt.Fprintf(&b, "🕒 ۲۴ ساعت اخیر: %s\n", units.FormatMB(s.Last24h))
	fmt.Fprintf(&b, "🗓 ۷ روز اخیر: %s\n", units.FormatMB(s.Last7d))
	if s.Median > 0 {
		fmt.Fprintf(&b, "📊 میانه مصرف روزانه (۱۴ روز): %s\n", units.FormatMB(s.Median))
	}
	var vs []float64
	for _, p := range s.Days {
		vs = append(vs, p.V)
	}
	fmt.Fprintf(&b, "\n<code>%s</code>\n", Spark(vs))
	fmt.Fprintf(&b, "<i>۷ روز اخیر، از %s تا امروز</i>\n", units.FA(jalali.Short(s.Days[0].T)))
	fmt.Fprintf(&b, "\n🔄 آخرین بروزرسانی: %s", units.FA(l.TS.In(jalali.Tehran).Format("15:04")))
	if s.Account.LastError != nil && *s.Account.LastError != "" {
		fmt.Fprintf(&b, "\n⚠️ آخرین خطا: %s", units.Iso(html.EscapeString(truncate(*s.Account.LastError, 160))))
	}
	if viewURL != "" {
		if s.Learning {
			fmt.Fprintf(&b, "\n🧠 هشدار هوشمند: در حال یادگیری عادت مصرف شما؛ حدود %s روز دیگر فعال می‌شود.", units.FA(fmt.Sprint(s.LearnDaysLeft)))
		}
		fmt.Fprintf(&b, "\n\n📈 <a href=\"%s\">نمودار کامل</a>", html.EscapeString(viewURL))
	}
	return b.String()
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
