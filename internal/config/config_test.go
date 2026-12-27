package config

import (
	"strings"
	"testing"
)

const testKey = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="

func setRequired(t *testing.T) {
	t.Helper()
	t.Setenv("DATABASE_URL", "postgres://u:p@localhost/db")
	t.Setenv("TELEGRAM_BOT_TOKEN", "1:test")
	t.Setenv("ENCRYPTION_KEY", testKey)
}

func TestDefaultBaseURLIsHostIPAndPort(t *testing.T) {
	setRequired(t)
	t.Setenv("PUBLIC_BASE_URL", "")
	t.Setenv("HTTP_ADDR", ":9999")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !c.BaseURLDetected || !strings.HasPrefix(c.PublicBaseURL, "http://") || !strings.HasSuffix(c.PublicBaseURL, ":9999") || c.BasePath != "" {
		t.Fatalf("base = %q path = %q", c.PublicBaseURL, c.BasePath)
	}
}

func TestExplicitBaseURLWithPath(t *testing.T) {
	setRequired(t)
	t.Setenv("PUBLIC_BASE_URL", "https://example.com/usage/")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.PublicBaseURL != "https://example.com/usage" || c.BasePath != "/usage" || c.BaseURLDetected {
		t.Fatalf("base = %q path = %q", c.PublicBaseURL, c.BasePath)
	}
}

func TestInvalidValuesAreRejected(t *testing.T) {
	for key, val := range map[string]string{
		"PUBLIC_BASE_URL": "example.com", "ENCRYPTION_KEY": "short", "ALLOWED_CHAT_IDS": "12,x", "POLL_INTERVAL": "soon",
	} {
		t.Run(key, func(t *testing.T) {
			setRequired(t)
			t.Setenv(key, val)
			if _, err := Load(); err == nil {
				t.Fatalf("%s=%q accepted", key, val)
			}
		})
	}
}

func TestProxyAndChatIDs(t *testing.T) {
	setRequired(t)
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:3128")
	t.Setenv("TELEGRAM_PROXY_URL", "")
	t.Setenv("ALLOWED_CHAT_IDS", " 11, -22 ,")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.TelegramProxyURL != "http://127.0.0.1:3128" || !c.AllowedChatIDs[11] || !c.AllowedChatIDs[-22] || len(c.AllowedChatIDs) != 2 {
		t.Fatalf("%+v", c)
	}
}
