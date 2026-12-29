package bot

import (
	"context"
	"errors"

	"github.com/erfan-272758/network_usage/internal/operators"
	"github.com/erfan-272758/network_usage/internal/telegram"
)

// The steps between picking an operator and being logged in.

const btnShareNumber = "📱 ارسال شماره‌ی من"

const verifyFailedText = "ورود انجام نشد؛ اپراتور جواب نداد 😕\nهمان کد را دوباره بفرستید یا کد جدید بگیرید."

func phonePrompt(operator string) string {
	return "شماره‌ی <b>" + operator + "</b>‌ات را بفرست 👇\n" +
		"اگر همان شماره‌ی تلگرامت است دکمه‌ی «" + btnShareNumber + "» را بزن؛ وگرنه تایپش کن (مثل ۰۹۱۲۱۲۳۴۵۶۷).\n\n" +
		"🔒 یک کد برایت پیامک می‌شود که فقط برای خواندن حجم بسته است. خود کد ذخیره نمی‌شود و هر وقت بخواهی می‌توانی شماره‌ات را حذف کنی.\n\n" +
		"لغو: /cancel"
}

// sendFailedText explains a failed code request without the operator's raw
// answer, which only goes to the log.
func sendFailedText(operator string, err error) string {
	if errors.Is(err, operators.ErrNoCodeChannel) {
		return operators.ErrNoCodeChannel.Error()
	}
	return operator + " الان جواب نداد و کد ارسال نشد 😕\nکمی بعد دوباره تلاش کنید. اگر این شماره مال " + operator + " نیست، اپراتور را عوض کنید."
}

func retryButtons() telegram.Markup {
	return telegram.Inline(
		[]telegram.Button{{Text: "🔄 دوباره تلاش کن", Data: "rt"}},
		[]telegram.Button{{Text: "تغییر اپراتور", Data: "ops"}},
	)
}

func newCodeButton() telegram.Markup {
	return telegram.Inline([]telegram.Button{{Text: "🔄 کد جدید", Data: "rt"}})
}

// onContact takes a shared number exactly like a typed one.
func (b *Bot) onContact(ctx context.Context, chat int64, phone string) {
	st, err := b.St.GetState(ctx, chat)
	if err != nil {
		b.Log.Error("get state", "err", err)
		return
	}
	if op := str(st.Data["operator"]); op != "" && (st.State == "await_phone" || st.State == "await_otp") {
		b.onPhone(ctx, chat, phone, op)
		return
	}
	b.sendOperatorPicker(ctx, chat)
}

func (b *Bot) retryOTP(ctx context.Context, chat int64) {
	st, err := b.St.GetState(ctx, chat)
	if err != nil {
		b.Log.Error("get state", "err", err)
		return
	}
	op, msisdn := str(st.Data["operator"]), str(st.Data["msisdn"])
	if op == "" || msisdn == "" {
		b.sendOperatorPicker(ctx, chat)
		return
	}
	b.onPhone(ctx, chat, msisdn, op)
}
