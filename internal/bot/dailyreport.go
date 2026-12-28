package bot

import (
	"context"
	"fmt"
	"time"

	"github.com/erfan-272758/network_usage/internal/jalali"
	"github.com/erfan-272758/network_usage/internal/report"
	"github.com/erfan-272758/network_usage/internal/store"
	"github.com/erfan-272758/network_usage/internal/telegram"
)

// Reports go out in this Tehran-time window; a restart inside it catches up.
const reportFromHour, reportToHour = 21, 23

func reportDue(now time.Time) bool {
	h := now.In(jalali.Tehran).Hour()
	return h >= reportFromHour && h < reportToHour
}

// dailyReports sends each number its usage summary once every evening.
func (b *Bot) dailyReports(ctx context.Context) {
	tick := time.NewTicker(5 * time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			if !reportDue(now) {
				continue
			}
			accts, err := b.St.ClaimDailyReports(ctx, now.In(jalali.Tehran).Format("2006-01-02"))
			if err != nil {
				b.Log.Error("claim daily reports", "err", err)
				continue
			}
			for _, a := range accts {
				if b.allowed(a.ChatID) {
					b.sendDailyReport(ctx, a)
					time.Sleep(100 * time.Millisecond) // stay under Telegram's send rate
				}
			}
		}
	}
}

func (b *Bot) sendDailyReport(ctx context.Context, a store.Account) {
	s, err := report.Build(ctx, b.St, a)
	if err != nil {
		b.Log.Error("build daily report", "err", err)
		return
	}
	b.send(ctx, a.ChatID, "🌙 <b>گزارش امشب</b>\n"+s.Text(b.viewURL(a)), telegram.Inline(
		[]telegram.Button{{Text: "📈 نمودار", URL: b.viewURL(a)}, {Text: "🔔 هشدارها", Data: fmt.Sprintf("al:%d", a.ID)}},
		[]telegram.Button{{Text: "🔕 دیگه گزارش شبانه نفرست", Data: fmt.Sprintf("dx:%d", a.ID)}},
	))
}
