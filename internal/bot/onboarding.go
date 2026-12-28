package bot

import (
	"context"
	_ "embed"
	"regexp"
	"time"

	"github.com/erfan-272758/network_usage/internal/telegram"
)

//go:embed start.jpg
var startPhoto []byte

const onboardingText = "سلام 👋 ببین چقدر نت برات مونده!\n\n" +
	"📊 <b>گزارش روزانه‌ی مصرف:</b> امروز، ۲۴ ساعت و ۷ روز اخیر، با نمودار\n" +
	"🔔 <b>هشدار خودکار:</b> کم شدن حجم، نزدیک شدن انقضا و مصرف غیرعادی، بدون هیچ تنظیمی\n\n" +
	"۳۰ ثانیه طول می‌کشه. اپراتورت کدومه؟ 👇\n" +
	"🔒 کد پیامک ذخیره نمی‌شه و کد ربات متن‌بازه."

const reminderText = "فقط یه قدم مونده 🙂\nشماره‌ات رو اضافه کن تا گزارش روزانه‌ی مصرفت رو نشونت بدم. اپراتورت کدومه؟"

var sourcePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// startSource returns the deep-link payload of "/start <payload>", or "".
func startSource(fields []string) string {
	if len(fields) == 2 && sourcePattern.MatchString(fields[1]) {
		return fields[1]
	}
	return ""
}

func (b *Bot) operatorButtons() telegram.Markup {
	var row []telegram.Button
	for _, id := range b.Operators {
		row = append(row, telegram.Button{Text: b.Providers[id].Label(), Data: "op:" + id})
	}
	return telegram.Inline(row)
}

// sendOnboarding greets a chat that has no number yet. The text alone still
// goes out if the picture cannot be uploaded.
func (b *Bot) sendOnboarding(ctx context.Context, chat int64) {
	if err := b.TG.SendPhoto(ctx, chat, startPhoto, onboardingText, b.operatorButtons()); err != nil {
		b.Log.Warn("send onboarding photo", "chat", chat, "err", err)
		b.send(ctx, chat, onboardingText, b.operatorButtons())
	}
}

// remind nudges, once, chats that stopped half way. Quiet at night in Tehran.
func (b *Bot) remind(ctx context.Context) {
	tehran, err := time.LoadLocation("Asia/Tehran")
	if err != nil {
		b.Log.Error("load time zone", "err", err)
		return
	}
	tick := time.NewTicker(5 * time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			if h := now.In(tehran).Hour(); h < 9 || h >= 22 {
				continue
			}
			chats, err := b.St.ClaimReminders(ctx)
			if err != nil {
				b.Log.Error("claim reminders", "err", err)
				continue
			}
			for _, chat := range chats {
				if b.allowed(chat) {
					b.send(ctx, chat, reminderText, b.operatorButtons())
				}
			}
		}
	}
}
