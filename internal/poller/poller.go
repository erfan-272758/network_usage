// Package poller reads every active account on a fixed interval, stores the
// samples, and fires usage alerts.
package poller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/erfan-272758/network_usage/internal/metrics"
	"log/slog"
	"sync"
	"time"

	"github.com/erfan-272758/network_usage/internal/operators"
	"github.com/erfan-272758/network_usage/internal/report"
	"github.com/erfan-272758/network_usage/internal/secrets"
	"github.com/erfan-272758/network_usage/internal/store"
	"github.com/erfan-272758/network_usage/internal/telegram"
	"github.com/erfan-272758/network_usage/internal/units"
)

// Notifier delivers a message to a chat.
type Notifier interface {
	Send(ctx context.Context, chatID int64, text string, markup telegram.Markup) (int64, error)
}

// Poller drives the periodic reads.
type Poller struct {
	St        *store.Store
	Box       *secrets.Box
	Providers map[string]operators.Provider
	Notify    Notifier
	Interval  time.Duration
	Conc      int
	BaseURL   string
	Retention int
	Metrics   *metrics.Registry
	Log       *slog.Logger
}

// Run blocks until ctx ends.
func (p *Poller) Run(ctx context.Context) {
	t := time.NewTicker(p.Interval)
	defer t.Stop()
	purge := time.NewTicker(6 * time.Hour)
	defer purge.Stop()
	p.cycle(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			p.cycle(ctx)
		case <-purge.C:
			if err := p.St.Purge(ctx, p.Retention); err != nil {
				p.Log.Warn("purge failed", "err", err)
			}
		}
	}
}

func (p *Poller) cycle(ctx context.Context) {
	accts, err := p.St.ActiveAccounts(ctx)
	if err != nil {
		p.Log.Error("list accounts", "err", err)
		return
	}
	sem := make(chan struct{}, p.Conc)
	var wg sync.WaitGroup
	for _, a := range accts {
		wg.Add(1)
		sem <- struct{}{}
		go func(a store.Account) {
			defer wg.Done()
			defer func() { <-sem }()
			cctx, cancel := context.WithTimeout(ctx, 90*time.Second)
			defer cancel()
			p.PollOne(cctx, a)
		}(a)
	}
	wg.Wait()
}

// PollOne reads one account now. It is also used right after login.
func (p *Poller) PollOne(ctx context.Context, a store.Account) {
	prov := p.Providers[a.Operator]
	if prov == nil {
		return
	}
	plain, err := p.Box.Open(a.SessionEnc)
	if err != nil {
		p.fail(ctx, a, fmt.Errorf("decrypt session: %w", err))
		return
	}
	var sess operators.Session
	if err := json.Unmarshal(plain, &sess); err != nil {
		p.fail(ctx, a, errors.New("decode session"))
		return
	}
	t0 := time.Now()
	rd, upd, err := prov.Read(ctx, a.MSISDN, sess)
	p.Metrics.Observe("netusage_poll_duration_seconds", time.Since(t0).Seconds(), "operator", a.Operator)
	if upd != nil {
		if enc, e := p.seal(upd); e == nil {
			_ = p.St.SaveSession(ctx, a.ID, enc)
		}
	}
	if err != nil {
		if errors.Is(err, operators.ErrAuth) {
			p.Metrics.Inc("netusage_polls_total", "operator", a.Operator, "result", "auth")
			p.Metrics.Inc("netusage_errors_total", "stage", "poll", "operator", a.Operator, "reason", "auth")
			first, _ := p.St.MarkReauth(ctx, a.ID)
			_ = p.St.MarkPoll(ctx, a.ID, false, "نشست منقضی شده")
			if first {
				_, _ = p.Notify.Send(ctx, a.ChatID, fmt.Sprintf("⚠️ ورود %s منقضی شد و دیگر نمی‌توانم مصرف را بخوانم.\nاز «➕ افزودن شماره» دوباره با کد پیامکی وارد شوید.", report.Title(a)), nil)
			}
			return
		}
		p.fail(ctx, a, err)
		return
	}
	p.Metrics.Inc("netusage_polls_total", "operator", a.Operator, "result", "ok")
	_ = p.St.MarkPoll(ctx, a.ID, true, "")
	if a.FailNotifiedAt != nil {
		_ = p.St.SetFailNotified(ctx, a.ID, false)
		p.send(ctx, a.ChatID, fmt.Sprintf("✅ خواندن مصرف %s دوباره برقرار شد.", report.Title(a)), nil)
	}
	prev, _, err := p.St.AddSample(ctx, a.ID, rd.RemainingMB, rd.TotalMB, rd.ExpiresAt, packageRows(rd), rd.Raw, 10*time.Minute)
	if err != nil {
		p.Log.Error("store sample", "account", a.ID, "err", err)
		return
	}
	if prev != nil && prev.RemainingMB > rd.RemainingMB && (rd.TotalMB == nil || prev.TotalMB == nil || *rd.TotalMB == *prev.TotalMB) {
		p.Metrics.Add("netusage_usage_mb_total", prev.RemainingMB-rd.RemainingMB, "operator", a.Operator)
	}
	p.evaluate(ctx, a, prev, rd)
}

func (p *Poller) seal(s operators.Session) ([]byte, error) {
	b, _ := json.Marshal(s)
	return p.Box.Seal(b)
}

// SealSession is used by the bot after a successful login.
func (p *Poller) SealSession(s operators.Session) ([]byte, error) { return p.seal(s) }

func (p *Poller) fail(ctx context.Context, a store.Account, cause error) {
	msg := cause.Error()
	p.Metrics.Inc("netusage_errors_total", "stage", "poll", "operator", a.Operator, "reason", operators.Classify(cause))
	p.Metrics.Inc("netusage_polls_total", "operator", a.Operator, "result", "error")
	p.Log.Warn("poll failed", "account", a.ID, "operator", a.Operator, "err", msg)
	_ = p.St.MarkPoll(ctx, a.ID, false, msg)
	// Tell the user once if nothing has worked for 30 minutes.
	since := a.CreatedAt
	if a.LastOKAt != nil {
		since = *a.LastOKAt
	}
	if a.FailNotifiedAt == nil && time.Since(since) > 30*time.Minute {
		_ = p.St.SetFailNotified(ctx, a.ID, true)
		p.send(ctx, a.ChatID, fmt.Sprintf("⚠️ ۳۰ دقیقه است نمی‌توانم مصرف %s را بخوانم (احتمالاً اپراتور در دسترس نیست یا پاسخش عوض شده). خودم دوباره تلاش می‌کنم و وقتی درست شد خبر می‌دهم.", report.Title(a)), nil)
	}
}

func (p *Poller) viewURL(a store.Account) string { return p.BaseURL + "/u/" + a.ViewToken }

func (p *Poller) evaluate(ctx context.Context, a store.Account, prev *store.Sample, rd operators.Reading) {
	now := time.Now()
	mid := store.TehranMidnight(now)
	link := telegram.Inline([]telegram.Button{{Text: "📈 نمودار", URL: p.viewURL(a)}})

	// Package events (always on).
	if prev != nil {
		switch {
		case prev.RemainingMB > 1 && rd.RemainingMB <= 1:
			p.send(ctx, a.ChatID, fmt.Sprintf("🚨 بسته اینترنت %s تمام شد.", report.Title(a)), link)
		case rd.RemainingMB-prev.RemainingMB > 100:
			p.send(ctx, a.ChatID, fmt.Sprintf("🎁 بسته %s تمدید/خریداری شد.\nباقی‌مانده: <b>%s</b>", report.Title(a), units.FormatMB(rd.RemainingMB)), link)
		}
	}

	alerts, err := p.St.Alerts(ctx, a.ID)
	if err != nil {
		return
	}
	var base store.Baseline
	for _, al := range alerts {
		if al.Enabled && (al.Kind == "smart_day" || al.Kind == "smart_hour") {
			base, _ = p.St.Baseline(ctx, a.ID)
			break
		}
	}

	for _, al := range alerts {
		if !al.Enabled {
			continue
		}
		firedToday := al.LastFiredAt != nil && al.LastFiredAt.After(mid)
		switch al.Kind {
		case "daily":
			used, _ := p.St.UsageBetween(ctx, a.ID, mid, now.Add(time.Minute))
			if used >= al.Threshold && !firedToday {
				p.fire(ctx, a, al, fmt.Sprintf("🔔 مصرف امروز %s به <b>%s</b> رسید (آستانه: %s).", report.Title(a), units.FormatMB(used), units.FormatMB(al.Threshold)), link)
			}
		case "hourly":
			used, _ := p.St.UsageBetween(ctx, a.ID, now.Add(-time.Hour), now.Add(time.Minute))
			if used >= al.Threshold && cooled(al, time.Hour) {
				p.fire(ctx, a, al, fmt.Sprintf("🔔 مصرف %s در یک ساعت اخیر <b>%s</b> بوده (آستانه: %s).", report.Title(a), units.FormatMB(used), units.FormatMB(al.Threshold)), link)
			}
		case "low":
			if rd.RemainingMB <= al.Threshold && al.Armed {
				p.fire(ctx, a, al, fmt.Sprintf("🪫 حجم باقی‌مانده %s فقط <b>%s</b> است.", report.Title(a), units.FormatMB(rd.RemainingMB)), link)
				_ = p.St.SetAlertState(ctx, al.ID, false, true)
			} else if !al.Armed && rd.RemainingMB > al.Threshold*1.2 {
				_ = p.St.SetAlertState(ctx, al.ID, true, false)
			}
		case "expiry":
			d := report.DaysLeft(rd.ExpiresAt)
			if d >= 0 && float64(d) <= al.Threshold && !firedToday {
				p.fire(ctx, a, al, fmt.Sprintf("⏳ بسته %s %s روز دیگر منقضی می‌شود (باقی‌مانده: %s).", report.Title(a), units.FA(fmt.Sprint(d)), units.FormatMB(rd.RemainingMB)), link)
			}
		case "smart_day":
			// Personal trend only: silent until enough history exists.
			if !base.Ready {
				continue
			}
			used, _ := p.St.UsageBetween(ctx, a.ID, mid, now.Add(time.Minute))
			if used >= base.DailyLimit && !firedToday {
				p.fire(ctx, a, al, fmt.Sprintf("🧠 مصرف امروز %s غیرعادی است: <b>%s</b> تا همین الان؛ میانهٔ روزانهٔ شما %s و سقف عادی شما حدود %s است.", report.Title(a), units.FormatMB(used), units.FormatMB(base.DailyMed), units.FormatMB(base.DailyLimit)), link)
			}
		case "smart_hour":
			if !base.Ready {
				continue
			}
			used, _ := p.St.UsageBetween(ctx, a.ID, now.Add(-time.Hour), now.Add(time.Minute))
			if used >= base.HourLimit && cooled(al, 3*time.Hour) {
				p.fire(ctx, a, al, fmt.Sprintf("🧠 مصرف ناگهانی روی %s: <b>%s</b> در یک ساعت اخیر؛ بیشتر از الگوی معمول شما (سقف عادی ساعتی حدود %s).\nاگر خودتان نیستید، ممکن است برنامه‌ای در پس‌زمینه دانلود می‌کند.", report.Title(a), units.FormatMB(used), units.FormatMB(base.HourLimit)), link)
			}
		}
	}
}

func cooled(al store.Alert, d time.Duration) bool {
	return al.LastFiredAt == nil || time.Since(*al.LastFiredAt) >= d
}

func (p *Poller) fire(ctx context.Context, a store.Account, al store.Alert, text string, m telegram.Markup) {
	p.Metrics.Inc("netusage_alerts_sent_total", "kind", al.Kind)
	p.send(ctx, a.ChatID, text, m)
	if al.Kind != "low" {
		_ = p.St.SetAlertState(ctx, al.ID, al.Armed, true)
	}
}

func (p *Poller) send(ctx context.Context, chat int64, text string, m telegram.Markup) {
	if _, err := p.Notify.Send(ctx, chat, text, m); err != nil {
		p.Metrics.Inc("netusage_notifications_total", "result", "error")
		p.Log.Warn("notify failed", "chat", chat, "err", err)
		return
	}
	p.Metrics.Inc("netusage_notifications_total", "result", "ok")
}

func packageRows(rd operators.Reading) []store.PackageRow {
	if len(rd.Packages) == 0 {
		return nil
	}
	out := make([]store.PackageRow, 0, len(rd.Packages))
	for _, k := range rd.Packages {
		out = append(out, store.PackageRow{Key: k.Key, Name: k.Name, Remaining: k.RemainingMB, Total: k.TotalMB, Expires: k.ExpiresAt})
	}
	return out
}
