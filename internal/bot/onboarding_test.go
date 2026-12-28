package bot

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestStartSource(t *testing.T) {
	for in, want := range map[string]string{
		"/start": "", "/start ad9": "ad9", "/start bad!": "", "/start a b": "",
		"/start " + strings.Repeat("a", 65): "",
	} {
		if got := startSource(strings.Fields(in)); got != want {
			t.Errorf("startSource(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestOnboardingFitsCaption(t *testing.T) {
	if n := utf8.RuneCountInString(onboardingText); n > 900 {
		t.Fatalf("caption too long: %d", n)
	}
	if len(startPhoto) == 0 {
		t.Fatal("start photo missing")
	}
}
