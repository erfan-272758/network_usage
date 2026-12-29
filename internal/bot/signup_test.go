package bot

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/erfan-272758/network_usage/internal/operators"
	"github.com/erfan-272758/network_usage/internal/telegram"
)

func TestSendFailedTextHidesRawError(t *testing.T) {
	got := sendFailedText("همراه اول", errors.New("mci otp: HTTP 404 {}"))
	if strings.Contains(got, "HTTP") || !strings.Contains(got, "همراه اول") {
		t.Errorf("text = %q", got)
	}
	if got := sendFailedText("ایرانسل", operators.ErrNoCodeChannel); got != operators.ErrNoCodeChannel.Error() {
		t.Errorf("text = %q", got)
	}
}

func TestContactKeyboard(t *testing.T) {
	b, _ := json.Marshal(telegram.AskContact(btnShareNumber))
	if !strings.Contains(string(b), `"request_contact":true`) {
		t.Errorf("markup = %s", b)
	}
	var m telegram.Message
	if err := json.Unmarshal([]byte(`{"contact":{"phone_number":"989121234567"}}`), &m); err != nil || m.Contact == nil {
		t.Fatal("contact not decoded", err)
	}
	got, err := (&operators.MCI{}).NormalizeMSISDN(m.Contact.PhoneNumber)
	if err != nil || got != "09121234567" {
		t.Errorf("number = %q, %v", got, err)
	}
}
