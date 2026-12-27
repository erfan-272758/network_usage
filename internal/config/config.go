// Package config reads the whole service configuration from the environment.
// Nothing deployment-specific is compiled in; see .env.example for every key.
package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/erfan-272758/network_usage/internal/operators"
)

// Config is the full runtime configuration.
type Config struct {
	DatabaseURL      string
	BotToken         string
	TelegramAPIURL   string
	TelegramProxyURL string // HTTP proxy used for the Telegram Bot API
	OperatorProxyURL string // optional, operators are normally reachable directly
	Operators        operators.Options
	EncryptionKey    string
	PublicBaseURL    string // where users open chart pages
	BasePath         string // path part of PublicBaseURL, "" at the domain root
	BaseURLDetected  bool   // PublicBaseURL was derived from the host IP
	HTTPAddr         string
	PollInterval     time.Duration
	PollConcurrency  int
	AllowedChatIDs   map[int64]bool // empty = open to everyone
	RetentionDays    int
	MetricsEnabled   bool
	BrandURL         string // site the header and footer link to
	BrandAppURL      string
	BotURL           string // shown on the landing page, optional
	LogLevel         string
}

// Load reads and validates the environment.
func Load() (Config, error) {
	c := Config{
		DatabaseURL:      os.Getenv("DATABASE_URL"),
		BotToken:         os.Getenv("TELEGRAM_BOT_TOKEN"),
		TelegramAPIURL:   trimSlash(env("TELEGRAM_API_URL", "https://api.telegram.org")),
		TelegramProxyURL: env("TELEGRAM_PROXY_URL", os.Getenv("HTTP_PROXY")),
		OperatorProxyURL: os.Getenv("OPERATOR_PROXY_URL"),
		Operators: operators.Options{
			UserAgent:             os.Getenv("OPERATOR_USER_AGENT"),
			IrancellURL:           trimSlash(os.Getenv("IRANCELL_API_URL")),
			IrancellClientID:      os.Getenv("IRANCELL_CLIENT_ID"),
			IrancellClientSecret:  os.Getenv("IRANCELL_CLIENT_SECRET"),
			IrancellClientVersion: os.Getenv("IRANCELL_CLIENT_VERSION"),
			MCIURL:                trimSlash(os.Getenv("MCI_API_URL")),
			MCIClientVersion:      os.Getenv("MCI_CLIENT_VERSION"),
			RightelURL:            trimSlash(os.Getenv("RIGHTEL_API_URL")),
			RightelSignature:      os.Getenv("RIGHTEL_SIGNATURE"),
			RightelAppVersion:     os.Getenv("RIGHTEL_APP_VERSION"),
			RightelClientVersion:  os.Getenv("RIGHTEL_CLIENT_VERSION"),
		},
		EncryptionKey:  os.Getenv("ENCRYPTION_KEY"),
		HTTPAddr:       env("HTTP_ADDR", ":8080"),
		BrandURL:       trimSlash(env("BRAND_URL", "https://darifa.ir")),
		BrandAppURL:    trimSlash(env("BRAND_APP_URL", "https://app.darifa.ir")),
		BotURL:         os.Getenv("BOT_URL"),
		LogLevel:       env("LOG_LEVEL", "info"),
		AllowedChatIDs: map[int64]bool{},
	}
	var err error
	if c.PollInterval, err = time.ParseDuration(env("POLL_INTERVAL", "60s")); err != nil {
		return c, fmt.Errorf("POLL_INTERVAL: %w", err)
	}
	if c.PollInterval < 15*time.Second {
		c.PollInterval = 15 * time.Second
	}
	c.PollConcurrency = atoi(os.Getenv("POLL_CONCURRENCY"), 4)
	c.RetentionDays = atoi(os.Getenv("RETENTION_DAYS"), 180)
	c.MetricsEnabled, _ = strconv.ParseBool(os.Getenv("METRICS_ENABLED"))
	for _, p := range strings.Split(os.Getenv("ALLOWED_CHAT_IDS"), ",") {
		if p = strings.TrimSpace(p); p != "" {
			id, err := strconv.ParseInt(p, 10, 64)
			if err != nil {
				return c, fmt.Errorf("ALLOWED_CHAT_IDS: %w", err)
			}
			c.AllowedChatIDs[id] = true
		}
	}
	switch {
	case c.DatabaseURL == "":
		return c, errors.New("DATABASE_URL is required")
	case c.BotToken == "":
		return c, errors.New("TELEGRAM_BOT_TOKEN is required")
	case c.EncryptionKey == "":
		return c, errors.New("ENCRYPTION_KEY is required")
	}
	if k, err := base64.StdEncoding.DecodeString(c.EncryptionKey); err != nil || len(k) != 32 {
		return c, errors.New("ENCRYPTION_KEY must be 32 random bytes in base64 (openssl rand -base64 32)")
	}
	raw := os.Getenv("PUBLIC_BASE_URL")
	if raw == "" {
		c.BaseURLDetected = true
		if raw, err = hostBaseURL(c.HTTPAddr, hostIP()); err != nil {
			return c, fmt.Errorf("HTTP_ADDR: %w", err)
		}
	}
	u, err := url.Parse(trimSlash(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.RawQuery != "" || u.Fragment != "" {
		return c, fmt.Errorf("PUBLIC_BASE_URL must look like http(s)://host[:port][/path], got %q", raw)
	}
	c.PublicBaseURL, c.BasePath = u.String(), u.EscapedPath()
	return c, nil
}

// hostBaseURL builds http://<ip>:<port> from the listen address. A listen
// address bound to a specific host keeps that host.
func hostBaseURL(listen, ip string) (string, error) {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return "", err
	}
	if host != "" && host != "0.0.0.0" && host != "::" {
		ip = host
	}
	return "http://" + net.JoinHostPort(ip, port), nil
}

// hostIP returns the address of the interface holding the default route.
// Connecting a UDP socket only selects a route; no packet is sent. The target
// is a reserved documentation address (RFC 5737).
func hostIP() string {
	if conn, err := net.Dial("udp4", "192.0.2.1:9"); err == nil {
		defer conn.Close()
		if a, ok := conn.LocalAddr().(*net.UDPAddr); ok {
			return a.IP.String()
		}
	}
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && !n.IP.IsLoopback() && n.IP.To4() != nil {
			return n.IP.String()
		}
	}
	return "127.0.0.1"
}

func trimSlash(s string) string { return strings.TrimRight(s, "/") }

func env(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

func atoi(s string, d int) int {
	if n, err := strconv.Atoi(s); err == nil && n > 0 {
		return n
	}
	return d
}
