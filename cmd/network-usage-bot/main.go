// Command network-usage-bot is the Telegram bot that tracks mobile data
// package consumption for Iranian operators.
package main

import (
	"context"
	"errors"
	"fmt"
	"github.com/erfan-272758/network_usage/internal/metrics"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
	_ "time/tzdata" // Asia/Tehran on hosts without tzdata

	"github.com/erfan-272758/network_usage/internal/bot"
	"github.com/erfan-272758/network_usage/internal/config"
	"github.com/erfan-272758/network_usage/internal/operators"
	"github.com/erfan-272758/network_usage/internal/poller"
	"github.com/erfan-272758/network_usage/internal/secrets"
	"github.com/erfan-272758/network_usage/internal/store"
	"github.com/erfan-272758/network_usage/internal/telegram"
	"github.com/erfan-272758/network_usage/internal/web"
)

// version is set at build time: -ldflags "-X main.version=v1.2.3".
var version = "dev"

func main() {
	if len(os.Args) > 1 && (os.Args[1] == "-version" || os.Args[1] == "--version") {
		fmt.Println(version)
		return
	}
	if err := run(); err != nil {
		slog.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	lvl := slog.LevelInfo
	if cfg.LogLevel == "debug" {
		lvl = slog.LevelDebug
	}
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: lvl}))
	slog.SetDefault(log)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	box, err := secrets.New(cfg.EncryptionKey)
	if err != nil {
		return err
	}
	st, err := store.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer st.Pool.Close()

	tg, err := telegram.New(cfg.TelegramAPIURL, cfg.BotToken, cfg.TelegramProxyURL)
	if err != nil {
		return err
	}
	for i := 0; ; i++ {
		name, err := tg.Me(ctx)
		if err == nil {
			log.Info("telegram connected", "bot", name)
			break
		}
		if i >= 5 {
			return err
		}
		log.Warn("telegram not reachable yet", "err", err)
		time.Sleep(3 * time.Second)
	}
	_ = tg.SetCommands(ctx, bot.Commands)

	hc, err := operators.NewHTTPClient(cfg.OperatorProxyURL)
	if err != nil {
		return err
	}
	providers := operators.Registry(hc, cfg.Operators)
	enabled := operators.Enabled(cfg.Operators)
	if len(enabled) < len(operators.Order) {
		log.Warn("some operators are hidden: set IRANCELL_CLIENT_SECRET and/or RIGHTEL_SIGNATURE to offer them", "offered", enabled)
	}
	if len(cfg.AllowedChatIDs) == 0 {
		log.Warn("ALLOWED_CHAT_IDS is empty: anyone who finds the bot can use it")
	}
	if cfg.BaseURLDetected {
		log.Info("PUBLIC_BASE_URL not set, using the host address", "url", cfg.PublicBaseURL)
	}
	metrics := metrics.New()
	preRegisterMetrics(metrics, providers)
	p := &poller.Poller{
		St: st, Box: box, Providers: providers, Notify: tg, Interval: cfg.PollInterval, Conc: cfg.PollConcurrency,
		BaseURL: cfg.PublicBaseURL, Retention: cfg.RetentionDays, Metrics: metrics, Log: log,
	}
	b := &bot.Bot{TG: tg, St: st, Providers: providers, Operators: enabled, Poller: p, BaseURL: cfg.PublicBaseURL, Allowed: cfg.AllowedChatIDs, Metrics: metrics, Log: log}
	srv := &http.Server{Addr: cfg.HTTPAddr, Handler: (&web.Server{
		St: st, Metrics: metrics, Log: log, BasePath: cfg.BasePath, MetricsEnabled: cfg.MetricsEnabled,
		Brand: web.Brand{URL: cfg.BrandURL, AppURL: cfg.BrandAppURL, BotURL: cfg.BotURL}, Version: version,
	}).Handler(), ReadHeaderTimeout: 10 * time.Second}

	go p.Run(ctx)
	go b.Run(ctx)
	go func() {
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("http server", "err", err)
			stop()
		}
	}()
	log.Info("network-usage-bot started", "version", version, "public_url", cfg.PublicBaseURL, "poll_interval", cfg.PollInterval.String(), "http", cfg.HTTPAddr)
	<-ctx.Done()
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return srv.Shutdown(shutdown)
}

// preRegisterMetrics creates every known error/outcome series at 0 so the
// first real event is visible to increase() in Grafana.
func preRegisterMetrics(m *metrics.Registry, providers map[string]operators.Provider) {
	reasons := []string{"auth", "bad_code", "bad_format", "rate_limit", "local_limit", "http_4xx", "http_5xx", "parse", "timeout", "network", "other"}
	for op := range providers {
		for _, stage := range []string{"otp_request", "login", "poll"} {
			for _, r := range reasons {
				m.Zero("netusage_errors_total", "stage", stage, "operator", op, "reason", r)
			}
		}
		for _, r := range []string{"sent", "local_limit", "operator_limit", "error"} {
			m.Zero("netusage_otp_requests_total", "operator", op, "result", r)
		}
		for _, r := range []string{"ok", "bad_otp", "bad_format", "error"} {
			m.Zero("netusage_logins_total", "operator", op, "result", r)
		}
		for _, r := range []string{"ok", "auth", "error"} {
			m.Zero("netusage_polls_total", "operator", op, "result", r)
		}
	}
	m.Zero("netusage_telegram_errors_total", "method", "getUpdates")
	m.Zero("netusage_notifications_total", "result", "error")
	m.Zero("netusage_notifications_total", "result", "ok")
}
