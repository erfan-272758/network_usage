package bot

import (
	"strings"
	"testing"
	"time"

	"github.com/erfan-272758/network_usage/internal/jalali"
	"github.com/erfan-272758/network_usage/internal/store"
	"github.com/erfan-272758/network_usage/internal/telegram"
)

func TestAlertsView(t *testing.T) {
	now := time.Date(2026, 12, 27, 15, 0, 0, 0, jalali.Tehran)
	fired := now.Add(-2 * time.Hour)
	text, m := alertsView(store.Account{ID: 1, Operator: "irancell", MSISDN: "09350000000"}, []store.Alert{
		{ID: 7, Kind: "low", Threshold: 512, Enabled: true, LastFiredAt: &fired},
		{ID: 8, Kind: "smart_day"},
	}, true, now)

	for _, want := range []string{"۱) کمبود حجم</b> — ✅ روشن", "۲) 🧠 مصرف روزانهٔ غیرعادی</b> — 🔕 خاموش", "امروز ساعت ۱۳:۰۰", "هنوز فرستاده نشده"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
	if strings.Contains(text, "یادگیری") {
		t.Error("learning note shown while every smart alert is off")
	}
	rows := m["inline_keyboard"].([][]telegram.Button)
	if rows[0][0].Text != "🔕 خاموش کردن ۱" || rows[1][0].Text != "✅ روشن کردن ۲" {
		t.Errorf("toggle buttons: %q, %q", rows[0][0].Text, rows[1][0].Text)
	}
	// smart_hour is missing, so it can still be added.
	if last := rows[len(rows)-1][0]; last.Data != "aa:1:smart" {
		t.Errorf("last button: %+v", last)
	}
}
