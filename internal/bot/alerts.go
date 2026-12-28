package bot

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/erfan-272758/network_usage/internal/jalali"
	"github.com/erfan-272758/network_usage/internal/report"
	"github.com/erfan-272758/network_usage/internal/store"
	"github.com/erfan-272758/network_usage/internal/telegram"
	"github.com/erfan-272758/network_usage/internal/units"
)

func (b *Bot) sendAlertsPicker(ctx context.Context, chat int64) {
	accts, _ := b.St.AccountsForChat(ctx, chat)
	switch len(accts) {
	case 0:
		b.send(ctx, chat, "هنوز شماره‌ای اضافه نکرده‌اید.", menu)
	case 1:
		b.sendAlerts(ctx, chat, accts[0])
	default:
		var rows [][]telegram.Button
		for _, a := range accts {
			rows = append(rows, []telegram.Button{{Text: fmt.Sprintf("%s %s", report.OperatorLabels[a.Operator], units.FA(a.MSISDN)), Data: fmt.Sprintf("al:%d", a.ID)}})
		}
		b.send(ctx, chat, "هشدارهای کدام شماره؟", telegram.Inline(rows...))
	}
}

// sendAlerts posts the alert list as a new message.
func (b *Bot) sendAlerts(ctx context.Context, chat int64, a store.Account) {
	text, m := b.alertsMessage(ctx, a)
	b.send(ctx, chat, text, m)
}

// updateAlerts redraws the alert list in place after a button press.
func (b *Bot) updateAlerts(ctx context.Context, chat, msgID int64, a store.Account) {
	text, m := b.alertsMessage(ctx, a)
	if err := b.TG.Edit(ctx, chat, msgID, text, m); err != nil {
		b.Log.Warn("edit failed", "chat", chat, "err", err)
	}
}

func (b *Bot) alertsMessage(ctx context.Context, a store.Account) (string, telegram.Markup) {
	als, err := b.St.Alerts(ctx, a.ID)
	if err != nil {
		b.Log.Error("list alerts", "err", err)
		return "خطا در خواندن هشدارها؛ کمی بعد دوباره تلاش کنید.", nil
	}
	base, err := b.St.Baseline(ctx, a.ID)
	learning := err == nil && !base.Ready
	return alertsView(a, als, learning, time.Now())
}

// alertName is the short title of an alert.
func alertName(al store.Alert) string {
	switch al.Kind {
	case "daily":
		return "سقف مصرف روزانه"
	case "hourly":
		return "سقف مصرف ساعتی"
	case "low":
		return "کمبود حجم"
	case "expiry":
		return "نزدیک شدن انقضا"
	case "smart_day":
		return "🧠 مصرف روزانهٔ غیرعادی"
	case "smart_hour":
		return "🧠 جهش ناگهانی مصرف"
	}
	return al.Kind
}

// alertWhen says in a full sentence when an alert fires.
func alertWhen(al store.Alert) string {
	switch al.Kind {
	case "daily":
		return "وقتی مصرف امروز به " + units.FormatMB(al.Threshold) + " برسد."
	case "hourly":
		return "وقتی در یک ساعت " + units.FormatMB(al.Threshold) + " یا بیشتر مصرف شود."
	case "low":
		return "وقتی حجم باقی‌مانده به " + units.FormatMB(al.Threshold) + " یا کمتر برسد."
	case "expiry":
		return "وقتی " + units.FA(fmt.Sprintf("%.0f", al.Threshold)) + " روز یا کمتر به پایان بسته مانده باشد."
	case "smart_day":
		return "وقتی مصرف امروز خیلی بیشتر از عادت خودتان شود."
	case "smart_hour":
		return "وقتی در یک ساعت خیلی بیشتر از معمول خودتان مصرف شود."
	}
	return ""
}

func lastFired(t *time.Time, now time.Time) string {
	if t == nil {
		return "هنوز فرستاده نشده"
	}
	day := units.FA(jalali.Format(*t))
	switch mid := store.TehranMidnight(now); {
	case !t.Before(mid):
		day = "امروز"
	case !t.Before(mid.AddDate(0, 0, -1)):
		day = "دیروز"
	}
	return day + " ساعت " + units.FA(t.In(jalali.Tehran).Format("15:04"))
}

// alertsView renders the alert list and its buttons. The number in front of
// each alert is the one its buttons carry.
func alertsView(a store.Account, als []store.Alert, learning bool, now time.Time) (string, telegram.Markup) {
	var sb strings.Builder
	fmt.Fprintf(&sb, "🔔 <b>هشدارهای</b> %s\n", report.Title(a))

	var rows [][]telegram.Button
	have := map[string]bool{}
	smartOn := false
	for i, al := range als {
		have[al.Kind] = true
		n := units.FA(fmt.Sprint(i + 1))
		state, action := "✅ روشن", "🔕 خاموش کردن "
		if !al.Enabled {
			state, action = "🔕 خاموش", "✅ روشن کردن "
		}
		if al.Enabled && strings.HasPrefix(al.Kind, "smart_") {
			smartOn = true
		}
		fmt.Fprintf(&sb, "\n<b>%s) %s</b> — %s\n%s\nآخرین ارسال: %s\n", n, alertName(al), state, alertWhen(al), lastFired(al.LastFiredAt, now))
		rows = append(rows, []telegram.Button{
			{Text: action + n, Data: fmt.Sprintf("at:%d:%d", a.ID, al.ID)},
			{Text: "🗑 حذف " + n, Data: fmt.Sprintf("ad:%d:%d", a.ID, al.ID)},
		})
	}

	night, nightButton := "✅ روشن", "🔕 خاموش کردن گزارش شبانه"
	if !a.DailyReport {
		night, nightButton = "🔕 خاموش", "✅ روشن کردن گزارش شبانه"
	}
	fmt.Fprintf(&sb, "\n<b>🌙 گزارش شبانهٔ مصرف</b> — %s\nهر شب ساعت ۹ خلاصهٔ مصرف برایتان فرستاده می‌شود.\n", night)
	rows = append(rows, []telegram.Button{{Text: nightButton, Data: fmt.Sprintf("dr:%d", a.ID)}})

	if len(als) == 0 {
		sb.WriteString("\nهنوز هشداری ندارید. با دکمه‌های پایین یکی اضافه کنید.\n")
	} else {
		sb.WriteString("\n👇 دکمهٔ هم‌شمارهٔ هر هشدار آن را روشن، خاموش یا حذف می‌کند. با دکمه‌های ➕ هشدار تازه بسازید.\n")
	}
	if smartOn && learning {
		sb.WriteString("🧠 هشدارهای هوشمند هنوز در حال یادگیری عادت مصرف شما هستند و بعد از حدود ۵ روز کار می‌کنند.\n")
	}
	sb.WriteString("ℹ️ تمام شدن بسته و خرید یا تمدید آن همیشه خبر داده می‌شود.")

	rows = append(rows,
		[]telegram.Button{{Text: "➕ سقف روزانه", Data: fmt.Sprintf("aa:%d:daily", a.ID)}, {Text: "➕ سقف ساعتی", Data: fmt.Sprintf("aa:%d:hourly", a.ID)}},
		[]telegram.Button{{Text: "➕ کمبود حجم", Data: fmt.Sprintf("aa:%d:low", a.ID)}, {Text: "➕ نزدیک انقضا", Data: fmt.Sprintf("aa:%d:expiry", a.ID)}},
	)
	if !have["smart_day"] || !have["smart_hour"] {
		rows = append(rows, []telegram.Button{{Text: "➕ هشدار هوشمند 🧠", Data: fmt.Sprintf("aa:%d:smart", a.ID)}})
	}
	return sb.String(), telegram.Inline(rows...)
}
