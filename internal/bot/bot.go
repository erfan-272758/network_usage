// Package bot is the Telegram conversation: onboarding with OTP, status,
// charts and alert management.
package bot

import (
	"context"
	"errors"
	"fmt"
	"github.com/erfan-272758/network_usage/internal/metrics"
	"html"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/erfan-272758/network_usage/internal/operators"
	"github.com/erfan-272758/network_usage/internal/poller"
	"github.com/erfan-272758/network_usage/internal/report"
	"github.com/erfan-272758/network_usage/internal/secrets"
	"github.com/erfan-272758/network_usage/internal/store"
	"github.com/erfan-272758/network_usage/internal/telegram"
	"github.com/erfan-272758/network_usage/internal/units"
)

const (
	btnStatus  = "📊 وضعیت"
	btnChart   = "📈 نمودار"
	btnAlerts  = "🔔 هشدارها"
	btnNumbers = "📱 شماره‌ها"
	btnAdd     = "➕ افزودن شماره"
	btnHelp    = "ℹ️ راهنما"
)

// Bot handles Telegram updates.
type Bot struct {
	TG        *telegram.Client
	St        *store.Store
	Providers map[string]operators.Provider
	Operators []string // operators offered to users, in menu order
	Poller    *poller.Poller
	BaseURL   string
	Allowed   map[int64]bool
	Metrics   *metrics.Registry
	Log       *slog.Logger
}

var menu = telegram.Reply(
	[]string{btnStatus, btnChart},
	[]string{btnAlerts, btnNumbers},
	[]string{btnAdd, btnHelp},
)

// Commands registered with Telegram.
var Commands = [][2]string{
	{"status", "وضعیت و مصرف فعلی"},
	{"chart", "نمودار مصرف"},
	{"alerts", "هشدارهای مصرف"},
	{"numbers", "شماره‌های من"},
	{"add", "افزودن شماره جدید"},
	{"cancel", "لغو عملیات جاری"},
	{"help", "راهنما"},
}

// Run long-polls Telegram until ctx ends.
func (b *Bot) Run(ctx context.Context) {
	off, _ := b.St.GetOffset(ctx)
	backoff := time.Second
	for ctx.Err() == nil {
		ups, err := b.TG.GetUpdates(ctx, off, 50)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			b.Metrics.Inc("netusage_telegram_errors_total", "method", "getUpdates")
			b.Log.Warn("getUpdates failed", "err", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
			if backoff < 30*time.Second {
				backoff *= 2
			}
			continue
		}
		backoff = time.Second
		for _, u := range ups {
			off = u.UpdateID + 1
			b.Metrics.Inc("netusage_telegram_updates_total")
			func() {
				defer func() {
					if r := recover(); r != nil {
						b.Log.Error("handler panic", "recover", r)
					}
				}()
				hctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
				defer cancel()
				b.handle(hctx, u)
			}()
		}
		if len(ups) > 0 {
			_ = b.St.SetOffset(ctx, off)
		}
	}
}

func (b *Bot) allowed(chat int64) bool { return len(b.Allowed) == 0 || b.Allowed[chat] }

func (b *Bot) handle(ctx context.Context, u telegram.Update) {
	switch {
	case u.Message != nil && u.Message.Chat.Type == "private":
		if !b.allowed(u.Message.Chat.ID) {
			_, _ = b.TG.Send(ctx, u.Message.Chat.ID, fmt.Sprintf("این ربات برای استفاده عمومی فعال نیست.\nشناسه گفتگوی شما: <code>%d</code>", u.Message.Chat.ID), nil)
			return
		}
		b.onMessage(ctx, u.Message)
	case u.CallbackQuery != nil && u.CallbackQuery.Message != nil:
		cq := u.CallbackQuery
		if !b.allowed(cq.Message.Chat.ID) {
			return
		}
		_ = b.TG.Answer(ctx, cq.ID, "")
		b.onCallback(ctx, cq)
	}
}

func (b *Bot) onMessage(ctx context.Context, m *telegram.Message) {
	chat := m.Chat.ID
	text := strings.TrimSpace(m.Text)
	if st, err := b.St.GetState(ctx, chat); err == nil {
		// Never log message text: it may be an OTP.
		b.Log.Info("message", "chat", chat, "state", st.State, "len", len(text))
	}
	if text == "" {
		return
	}
	cmd := ""
	if strings.HasPrefix(text, "/") {
		cmd = strings.ToLower(strings.TrimPrefix(strings.Fields(text)[0], "/"))
		if i := strings.Index(cmd, "@"); i >= 0 {
			cmd = cmd[:i]
		}
	}
	switch {
	case cmd == "start" || cmd == "help" || text == btnHelp:
		_ = b.St.SetState(ctx, chat, "", nil)
		b.sendHelp(ctx, chat)
		return
	case cmd == "cancel":
		_ = b.St.SetState(ctx, chat, "", nil)
		b.send(ctx, chat, "لغو شد.", menu)
		return
	case cmd == "status" || text == btnStatus:
		_ = b.St.SetState(ctx, chat, "", nil)
		b.sendStatus(ctx, chat)
		return
	case cmd == "chart" || text == btnChart:
		_ = b.St.SetState(ctx, chat, "", nil)
		b.sendChart(ctx, chat)
		return
	case cmd == "alerts" || text == btnAlerts:
		_ = b.St.SetState(ctx, chat, "", nil)
		b.sendAlertsPicker(ctx, chat)
		return
	case cmd == "numbers" || text == btnNumbers:
		_ = b.St.SetState(ctx, chat, "", nil)
		b.sendNumbers(ctx, chat)
		return
	case cmd == "add" || text == btnAdd:
		_ = b.St.SetState(ctx, chat, "", nil)
		b.sendOperatorPicker(ctx, chat)
		return
	}

	st, err := b.St.GetState(ctx, chat)
	if err != nil {
		b.Log.Error("get state", "err", err)
		return
	}
	switch st.State {
	case "await_phone":
		b.onPhone(ctx, chat, text, str(st.Data["operator"]))
	case "await_otp":
		b.onOTP(ctx, m, text, str(st.Data["operator"]), str(st.Data["msisdn"]))
	case "await_alert":
		b.onAlertValue(ctx, chat, text, int64(num(st.Data["account"])), str(st.Data["kind"]))
	default:
		b.send(ctx, chat, "از دکمه‌های پایین استفاده کنید 👇", menu)
	}
}

func (b *Bot) onCallback(ctx context.Context, cq *telegram.Callback) {
	chat := cq.Message.Chat.ID
	parts := strings.Split(cq.Data, ":")
	switch parts[0] {
	case "op":
		if len(parts) == 2 && slices.Contains(b.Operators, parts[1]) {
			_ = b.St.SetState(ctx, chat, "await_phone", map[string]any{"operator": parts[1]})
			b.send(ctx, chat, fmt.Sprintf("شماره موبایل <b>%s</b> را بفرستید (مثل ۰۹۱۲۱۲۳۴۵۶۷).\nبرای لغو: /cancel", report.OperatorLabels[parts[1]]), nil)
		}
	case "st":
		if a, ok := b.account(ctx, chat, parts); ok {
			b.sendOneStatus(ctx, chat, a)
		}
	case "ch":
		if a, ok := b.account(ctx, chat, parts); ok {
			b.sendOneChart(ctx, chat, a)
		}
	case "al":
		if a, ok := b.account(ctx, chat, parts); ok {
			b.sendAlerts(ctx, chat, a)
		}
	case "aa": // add alert: aa:<acct>:<kind>
		if a, ok := b.account(ctx, chat, parts); ok && len(parts) == 3 {
			b.startAlert(ctx, chat, a, parts[2])
		}
	case "ad": // delete alert
		if len(parts) == 3 {
			id, _ := strconv.ParseInt(parts[2], 10, 64)
			_, _ = b.St.DeleteAlert(ctx, id, chat)
			if a, ok := b.account(ctx, chat, parts); ok {
				b.sendAlerts(ctx, chat, a)
			}
		}
	case "at": // toggle alert
		if len(parts) == 3 {
			id, _ := strconv.ParseInt(parts[2], 10, 64)
			_ = b.St.ToggleAlert(ctx, id, chat)
			if a, ok := b.account(ctx, chat, parts); ok {
				b.sendAlerts(ctx, chat, a)
			}
		}
	case "dl": // ask to delete number
		if a, ok := b.account(ctx, chat, parts); ok {
			b.send(ctx, chat, fmt.Sprintf("حذف %s و تمام تاریخچه‌اش؟", report.Title(a)), telegram.Inline([]telegram.Button{
				{Text: "✅ بله، حذف شود", Data: fmt.Sprintf("dy:%d", a.ID)}, {Text: "انصراف", Data: "no"},
			}))
		}
	case "dy":
		if a, ok := b.account(ctx, chat, parts); ok {
			_, _ = b.St.DeleteAccount(ctx, a.ID, chat)
			b.send(ctx, chat, "حذف شد. توکن ورود و تاریخچه این شماره پاک شد.", menu)
		}
	case "no":
		b.send(ctx, chat, "باشه.", menu)
	}
}

func (b *Bot) account(ctx context.Context, chat int64, parts []string) (store.Account, bool) {
	if len(parts) < 2 {
		return store.Account{}, false
	}
	id, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return store.Account{}, false
	}
	a, err := b.St.AccountByID(ctx, id, chat)
	if err != nil {
		return store.Account{}, false
	}
	return a, true
}

// ---------- onboarding ----------

func (b *Bot) sendOperatorPicker(ctx context.Context, chat int64) {
	var row []telegram.Button
	for _, id := range b.Operators {
		row = append(row, telegram.Button{Text: b.Providers[id].Label(), Data: "op:" + id})
	}
	b.send(ctx, chat, "اپراتور خودتان را انتخاب کنید:", telegram.Inline(row))
}

func (b *Bot) onPhone(ctx context.Context, chat int64, text, op string) {
	prov := b.Providers[op]
	if prov == nil {
		_ = b.St.SetState(ctx, chat, "", nil)
		return
	}
	msisdn, err := prov.NormalizeMSISDN(text)
	if err != nil {
		b.send(ctx, chat, html.EscapeString(err.Error()), nil)
		return
	}
	ok, why, err := b.St.AllowOTP(ctx, chat, msisdn)
	if err != nil {
		b.Log.Error("allow otp", "err", err)
		b.send(ctx, chat, "خطای داخلی؛ کمی بعد دوباره تلاش کنید.", nil)
		return
	}
	if !ok {
		b.Metrics.Inc("netusage_otp_requests_total", "operator", op, "result", "local_limit")
		b.Metrics.Inc("netusage_errors_total", "stage", "otp_request", "operator", op, "reason", "local_limit")
		b.Log.Info("otp request refused locally", "operator", op, "chat", chat)
		b.send(ctx, chat, why, nil)
		return
	}
	hint, err := prov.RequestOTP(ctx, msisdn)
	if err != nil {
		var rl *operators.RateLimitError
		if errors.As(err, &rl) {
			b.Metrics.Inc("netusage_otp_requests_total", "operator", op, "result", "operator_limit")
			b.Metrics.Inc("netusage_errors_total", "stage", "otp_request", "operator", op, "reason", "rate_limit")
			b.Log.Info("otp request rate limited by operator", "operator", op, "chat", chat, "wait", rl.Wait.String())
			msg := "اپراتور فعلاً کد جدید نمی‌دهد."
			if rl.Wait > 0 {
				msg = fmt.Sprintf("اپراتور اجازه نمی‌دهد؛ %s ثانیه دیگر دوباره تلاش کنید.", units.FA(fmt.Sprint(int(rl.Wait.Seconds()))))
			}
			b.send(ctx, chat, msg, nil)
			return
		}
		b.Metrics.Inc("netusage_otp_requests_total", "operator", op, "result", "error")
		b.Metrics.Inc("netusage_errors_total", "stage", "otp_request", "operator", op, "reason", operators.Classify(err))
		b.Log.Warn("request otp", "operator", op, "err", err)
		b.send(ctx, chat, "ارسال کد ناموفق بود:\n<code>"+html.EscapeString(trunc(err.Error(), 300))+"</code>", nil)
		return
	}
	b.Metrics.Inc("netusage_otp_requests_total", "operator", op, "result", "sent")
	_ = b.St.SetState(ctx, chat, "await_otp", map[string]any{"operator": op, "msisdn": msisdn})
	extra := ""
	if hint != "" {
		extra = "\n\n⚠️ " + html.EscapeString(hint)
	}
	b.send(ctx, chat, fmt.Sprintf("کد پیامکی‌ای که %s برای <code>%s</code> فرستاد را اینجا بفرستید. می‌توانید کل متن پیامک را هم بفرستید.%s\n\n🔒 کد فقط یک بار، برای ورود به حساب اپراتور و خواندن حجم بسته، استفاده می‌شود. خود کد ذخیره نمی‌شود و پیامتان بعد از خواندن پاک می‌شود. توکن ورود رمزنگاری‌شده می‌ماند و هر وقت بخواهید از «📱 شماره‌ها» با حذف شماره پاک می‌شود.\n\nلغو: /cancel", prov.Label(), units.FA(msisdn), extra), nil)
}

func (b *Bot) onOTP(ctx context.Context, m *telegram.Message, text, op, msisdn string) {
	chat := m.Chat.ID
	prov := b.Providers[op]
	if prov == nil || msisdn == "" {
		_ = b.St.SetState(ctx, chat, "", nil)
		return
	}
	code, why := extractOTP(op, text)
	if code == "" {
		b.Metrics.Inc("netusage_logins_total", "operator", op, "result", "bad_format")
		b.Metrics.Inc("netusage_errors_total", "stage", "login", "operator", op, "reason", "bad_format")
		b.Log.Info("login code not recognised", "operator", op, "chat", chat, "reason", why, "len", len(text))
		msg := "کد را در این پیام پیدا نکردم. فقط عدد کد داخل پیامک را بفرستید (مثل ۱۲۳۴۵)."
		if why == otpLooksLikePhone {
			msg = "این شبیه شماره موبایل است، نه کد. عدد کوتاهی را بفرستید که " + prov.Label() + " پیامک کرده است."
		}
		b.send(ctx, chat, msg+"\nبرای شماره یا کد جدید: /add  لغو: /cancel", nil)
		return
	}
	_ = b.TG.Delete(ctx, chat, m.MessageID)
	sess, err := prov.VerifyOTP(ctx, msisdn, code)
	if err != nil {
		if errors.Is(err, operators.ErrBadOTP) {
			b.Metrics.Inc("netusage_logins_total", "operator", op, "result", "bad_otp")
			b.Metrics.Inc("netusage_errors_total", "stage", "login", "operator", op, "reason", "bad_code")
			b.Log.Info("login rejected: bad or expired code", "operator", op, "chat", chat, "code_len", len(code), "err", err)
			b.send(ctx, chat, "کد اشتباه یا منقضی است. اگر چند بار کد گرفته‌اید فقط آخرین پیامک معتبر است. دوباره بفرستید یا برای کد جدید /add بزنید.", nil)
			return
		}
		b.Metrics.Inc("netusage_logins_total", "operator", op, "result", "error")
		b.Metrics.Inc("netusage_errors_total", "stage", "login", "operator", op, "reason", operators.Classify(err))
		b.Log.Warn("verify otp", "operator", op, "err", strings.ReplaceAll(err.Error(), code, "[code]"))
		b.send(ctx, chat, "ورود ناموفق بود:\n<code>"+html.EscapeString(trunc(err.Error(), 300))+"</code>", nil)
		return
	}
	enc, err := b.Poller.SealSession(sess)
	if err != nil {
		b.send(ctx, chat, "خطای داخلی در ذخیره‌سازی.", nil)
		return
	}
	tok, _ := secrets.RandomToken()
	a, inserted, err := b.St.UpsertAccount(ctx, chat, op, msisdn, enc, tok)
	if err != nil {
		b.Log.Error("upsert account", "err", err)
		b.send(ctx, chat, "خطای داخلی در ذخیره‌سازی.", nil)
		return
	}
	b.Metrics.Inc("netusage_logins_total", "operator", op, "result", "ok")
	b.Log.Info("login ok", "operator", op, "chat", chat, "new_account", inserted)
	_ = b.St.SetState(ctx, chat, "", nil)
	if inserted {
		_ = b.St.AddAlert(ctx, a.ID, "smart_day", 0)
		_ = b.St.AddAlert(ctx, a.ID, "smart_hour", 0)
		_ = b.St.AddAlert(ctx, a.ID, "low", 512)
		_ = b.St.AddAlert(ctx, a.ID, "expiry", 2)
	}
	b.send(ctx, chat, fmt.Sprintf("✅ وارد شدید. از این به بعد هر %s ثانیه حجم باقی‌مانده %s را می‌خوانم و مصرف را از اختلاف آن حساب می‌کنم.\nهشدارهای پیش‌فرض (کمبود حجم، نزدیک شدن انقضا، مصرف غیرعادی) فعال شد. هشدار «مصرف غیرعادی» بر اساس الگوی خودتان است، پس تا ۵ روز اول که دارم عادت مصرفتان را یاد می‌گیرم ساکت می‌ماند. از «🔔 هشدارها» تنظیمشان کنید.",
		units.FA(fmt.Sprint(int(b.Poller.Interval.Seconds()))), report.Title(a)), menu)
	b.Poller.PollOne(ctx, a)
	b.sendOneStatus(ctx, chat, a)
}

// ---------- views ----------

func (b *Bot) sendHelp(ctx context.Context, chat int64) {
	accts, _ := b.St.AccountsForChat(ctx, chat)
	txt := "سلام 👋\nمن مصرف اینترنت بسته‌ات را (ایرانسل، همراه اول، رایتل) هر دقیقه می‌خوانم، تاریخچه نگه می‌دارم، نمودار می‌کشم و اگر مصرف غیرعادی شد خبر می‌دهم.\n\n" +
		"• «➕ افزودن شماره»: شماره را می‌دهی، کد پیامکی را می‌فرستی، تمام.\n" +
		"• «📊 وضعیت»: باقی‌مانده، مصرف امروز، ۲۴ ساعت و ۷ روز اخیر.\n" +
		"• «📈 نمودار»: لینک صفحه نمودار.\n" +
		"• «🔔 هشدارها»: سقف مصرف روزانه/ساعتی، کمبود حجم، انقضا و هشدار هوشمند.\n\n" +
		"مصرف از روی اختلاف دو خوانش پشت‌سرهم حساب می‌شود؛ خرید یا تمدید بسته مصرف حساب نمی‌شود. توکن ورود شما رمزنگاری‌شده نگه‌داری می‌شود و با «📱 شماره‌ها ← حذف» پاک می‌شود."
	if len(accts) == 0 {
		txt += "\n\nبرای شروع «➕ افزودن شماره» را بزن."
	}
	b.send(ctx, chat, txt, menu)
}

func (b *Bot) sendStatus(ctx context.Context, chat int64) {
	accts, _ := b.St.AccountsForChat(ctx, chat)
	if len(accts) == 0 {
		b.send(ctx, chat, "هنوز شماره‌ای اضافه نکرده‌اید. «➕ افزودن شماره» را بزنید.", menu)
		return
	}
	for _, a := range accts {
		b.sendOneStatus(ctx, chat, a)
	}
}

func (b *Bot) sendOneStatus(ctx context.Context, chat int64, a store.Account) {
	// Refresh the account row (status may have changed).
	if fresh, err := b.St.AccountByID(ctx, a.ID, chat); err == nil {
		a = fresh
	}
	s, err := report.Build(ctx, b.St, a)
	if err != nil {
		b.Log.Error("build report", "err", err)
		b.send(ctx, chat, "خطا در ساخت گزارش.", nil)
		return
	}
	b.send(ctx, chat, s.Text(b.viewURL(a)), telegram.Inline(
		[]telegram.Button{{Text: "📈 نمودار", URL: b.viewURL(a)}, {Text: "🔔 هشدارها", Data: fmt.Sprintf("al:%d", a.ID)}},
	))
}

func (b *Bot) viewURL(a store.Account) string { return b.BaseURL + "/u/" + a.ViewToken }

func (b *Bot) sendChart(ctx context.Context, chat int64) {
	accts, _ := b.St.AccountsForChat(ctx, chat)
	if len(accts) == 0 {
		b.send(ctx, chat, "هنوز شماره‌ای اضافه نکرده‌اید.", menu)
		return
	}
	for _, a := range accts {
		b.sendOneChart(ctx, chat, a)
	}
}

func (b *Bot) sendOneChart(ctx context.Context, chat int64, a store.Account) {
	b.send(ctx, chat, fmt.Sprintf("📈 نمودار مصرف %s\nاین لینک اختصاصی شماست؛ آن را با کسی به اشتراک نگذارید.", report.Title(a)),
		telegram.Inline([]telegram.Button{{Text: "باز کردن نمودار", URL: b.viewURL(a)}}))
}

func (b *Bot) sendNumbers(ctx context.Context, chat int64) {
	accts, _ := b.St.AccountsForChat(ctx, chat)
	if len(accts) == 0 {
		b.send(ctx, chat, "هنوز شماره‌ای اضافه نکرده‌اید.", menu)
		return
	}
	for _, a := range accts {
		state := "فعال ✅"
		if a.Status == "reauth" {
			state = "نیازمند ورود دوباره ⚠️"
		}
		b.send(ctx, chat, fmt.Sprintf("%s — %s", report.Title(a), state), telegram.Inline(
			[]telegram.Button{{Text: "📊 وضعیت", Data: fmt.Sprintf("st:%d", a.ID)}, {Text: "🗑 حذف", Data: fmt.Sprintf("dl:%d", a.ID)}}))
	}
}

// ---------- alerts ----------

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

func describe(al store.Alert) string {
	switch al.Kind {
	case "daily":
		return "مصرف روزانه ≥ " + units.FormatMB(al.Threshold)
	case "hourly":
		return "مصرف یک ساعت ≥ " + units.FormatMB(al.Threshold)
	case "low":
		return "باقی‌مانده ≤ " + units.FormatMB(al.Threshold)
	case "expiry":
		return units.FA(fmt.Sprintf("%.0f", al.Threshold)) + " روز تا انقضا"
	case "smart_day":
		return "🧠 مصرف روزانه غیرعادی (نسبت به الگوی شخصی شما؛ بعد از ۵ روز داده)"
	case "smart_hour":
		return "🧠 جهش ناگهانی مصرف ساعتی (نسبت به الگوی شخصی شما؛ بعد از ۵ روز داده)"
	}
	return al.Kind
}

func (b *Bot) sendAlerts(ctx context.Context, chat int64, a store.Account) {
	als, _ := b.St.Alerts(ctx, a.ID)
	var sb strings.Builder
	fmt.Fprintf(&sb, "🔔 هشدارهای %s\n", report.Title(a))
	var rows [][]telegram.Button
	if len(als) == 0 {
		sb.WriteString("\nهنوز هشداری ندارید.\n")
	}
	for _, al := range als {
		mark := "🟢"
		if !al.Enabled {
			mark = "⚪️"
		}
		fmt.Fprintf(&sb, "\n%s %s", mark, describe(al))
		tog := "غیرفعال"
		if !al.Enabled {
			tog = "فعال"
		}
		rows = append(rows, []telegram.Button{
			{Text: tog + " · " + trunc(describe(al), 22), Data: fmt.Sprintf("at:%d:%d", a.ID, al.ID)},
			{Text: "🗑", Data: fmt.Sprintf("ad:%d:%d", a.ID, al.ID)},
		})
	}
	rows = append(rows,
		[]telegram.Button{{Text: "➕ سقف روزانه", Data: fmt.Sprintf("aa:%d:daily", a.ID)}, {Text: "➕ سقف ساعتی", Data: fmt.Sprintf("aa:%d:hourly", a.ID)}},
		[]telegram.Button{{Text: "➕ کمبود حجم", Data: fmt.Sprintf("aa:%d:low", a.ID)}, {Text: "➕ نزدیک انقضا", Data: fmt.Sprintf("aa:%d:expiry", a.ID)}},
		[]telegram.Button{{Text: "🧠 هشدار هوشمند", Data: fmt.Sprintf("aa:%d:smart", a.ID)}},
	)
	b.send(ctx, chat, sb.String(), telegram.Inline(rows...))
}

func (b *Bot) startAlert(ctx context.Context, chat int64, a store.Account, kind string) {
	if kind == "smart" {
		_ = b.St.AddAlert(ctx, a.ID, "smart_day", 0)
		_ = b.St.AddAlert(ctx, a.ID, "smart_hour", 0)
		b.sendAlerts(ctx, chat, a)
		return
	}
	prompt := map[string]string{
		"daily":  "سقف مصرف روزانه را به <b>گیگابایت</b> بفرستید (مثلاً ۲ یا ۱.۵).",
		"hourly": "سقف مصرف در یک ساعت را به <b>گیگابایت</b> بفرستید (مثلاً ۱).",
		"low":    "وقتی حجم باقی‌مانده از چند <b>گیگابایت</b> کمتر شد خبر بدهم؟ (مثلاً ۱).",
		"expiry": "چند <b>روز</b> مانده به انقضا خبر بدهم؟ (مثلاً ۳).",
	}[kind]
	if prompt == "" {
		return
	}
	_ = b.St.SetState(ctx, chat, "await_alert", map[string]any{"account": a.ID, "kind": kind})
	b.send(ctx, chat, prompt+"\nلغو: /cancel", nil)
}

func (b *Bot) onAlertValue(ctx context.Context, chat int64, text string, accountID int64, kind string) {
	v, err := strconv.ParseFloat(strings.TrimSpace(units.ASCIIDigits(text)), 64)
	if err != nil || v <= 0 || v > 100000 {
		b.send(ctx, chat, "یک عدد مثبت بفرستید (مثلاً ۲ یا ۱.۵) یا /cancel بزنید.", nil)
		return
	}
	a, err := b.St.AccountByID(ctx, accountID, chat)
	if err != nil {
		_ = b.St.SetState(ctx, chat, "", nil)
		return
	}
	thr := v * 1024 // GB -> MB
	if kind == "expiry" {
		thr = float64(int(v))
	}
	if err := b.St.AddAlert(ctx, a.ID, kind, thr); err != nil {
		b.Log.Error("add alert", "err", err)
		b.send(ctx, chat, "خطای داخلی.", nil)
		return
	}
	_ = b.St.SetState(ctx, chat, "", nil)
	b.sendAlerts(ctx, chat, a)
}

// ---------- helpers ----------

func (b *Bot) send(ctx context.Context, chat int64, text string, m telegram.Markup) {
	if _, err := b.TG.Send(ctx, chat, text, m); err != nil {
		b.Log.Warn("send failed", "chat", chat, "err", err)
	}
}

func str(v any) string { s, _ := v.(string); return s }

func num(v any) float64 { f, _ := v.(float64); return f }

func trunc(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
