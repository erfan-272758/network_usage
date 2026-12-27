package operators

import (
	"context"
	"errors"
	"io"
	"math"
	"net/http"
	"strings"
	"testing"
)

func near(a, b float64) bool { return math.Abs(a-b) < 0.01 }

func TestIrancellAccountArrayShape(t *testing.T) {
	body := []byte(`{"cumulative_amounts":[{"type":"voice","total":10,"remained":5},{"type":"data","total":20480,"remained":5120}],
	"active_offers":[{"type":"data","expiry_date":"2026-12-30 23:59:59"},{"type":"voice","expiry_date":"2026-12-01 00:00:00"}]}`)
	r, err := parseIrancellAccount(body)
	if err != nil {
		t.Fatal(err)
	}
	if !near(r.RemainingMB, 5120) || r.TotalMB == nil || !near(*r.TotalMB, 20480) || r.ExpiresAt == nil || r.ExpiresAt.Day() != 30 {
		t.Fatalf("bad reading: %+v", r)
	}
}

func TestIrancellAccountObjectShapeWithUnits(t *testing.T) {
	body := []byte(`{"cumulative_amounts":{"data":{"total":"20","remained":"1.5","remained_unit":"GB","total_unit":"GB"}}}`)
	r, err := parseIrancellAccount(body)
	if err != nil {
		t.Fatal(err)
	}
	if !near(r.RemainingMB, 1536) || !near(*r.TotalMB, 20480) {
		t.Fatalf("bad reading: %+v", r)
	}
}

func TestIrancellNoDataPackage(t *testing.T) {
	r, err := parseIrancellAccount([]byte(`{"cumulative_amounts":[]}`))
	if err != nil || r.RemainingMB != 0 {
		t.Fatalf("%v %+v", err, r)
	}
}

func TestMCIPackages(t *testing.T) {
	body := []byte(`{"totalInitBytes":10,"totalUnusedBytes":"2.5","bytesInitUnit":"GB","bytesUnusedUnit":"GB",
	"packageItems":[{"type":"INTERNET","packageStatus":"ACTIVE","expireTime":"2026-12-25T10:00:00"},{"type":"INTERNET","packageStatus":"RESERVE","expireTime":"2027-01-01T00:00:00"}]}`)
	r, err := parseMCIPackages(body)
	if err != nil {
		t.Fatal(err)
	}
	if !near(r.RemainingMB, 2560) || !near(*r.TotalMB, 10240) || r.ExpiresAt == nil || r.ExpiresAt.Day() != 25 {
		t.Fatalf("bad reading: %+v", r)
	}
}

func TestMCIPersianUnits(t *testing.T) {
	r, err := parseMCIPackages([]byte(`{"totalInitBytes":500,"totalUnusedBytes":250,"bytesInitUnit":"مگابایت","bytesUnusedUnit":"مگابایت","packageItems":[]}`))
	if err != nil || !near(r.RemainingMB, 250) {
		t.Fatalf("%v %+v", err, r)
	}
}

func TestRightelBalance(t *testing.T) {
	body := []byte(`{"data":{"balance":[{"type":"CREDIT","remaining":1000},{"type":"INTERNET","remaining":"3.2","total":10,"unit":"GB","expireDate":"2026-12-28 00:00:00"}]}}`)
	r, err := parseRightelBalance(body)
	if err != nil {
		t.Fatal(err)
	}
	if !near(r.RemainingMB, 3.2*1024) || !near(*r.TotalMB, 10240) || r.ExpiresAt == nil {
		t.Fatalf("bad reading: %+v", r)
	}
}

func TestRightelUnknownShapeFailsLoudly(t *testing.T) {
	if _, err := parseRightelBalance([]byte(`{"data":{"balance":[{"type":"INTERNET","weird":1}]}}`)); err == nil {
		t.Fatal("expected error for unrecognised field names")
	}
}

func TestNormalizeMSISDN(t *testing.T) {
	cases := map[string]string{"09121234567": "09121234567", "۰۹۱۲۱۲۳۴۵۶۷": "09121234567", "+98 912 123 4567": "09121234567", "9121234567": "09121234567"}
	p := &Irancell{}
	for in, want := range cases {
		got, err := p.NormalizeMSISDN(in)
		if err != nil || got != want {
			t.Errorf("%q => %q, %v", in, got, err)
		}
	}
	if _, err := p.NormalizeMSISDN("12345"); err == nil {
		t.Error("short number accepted")
	}
	if _, err := (&Rightel{}).NormalizeMSISDN("09121234567"); err == nil {
		t.Error("non-rightel number accepted for rightel")
	}
}

func TestRightelSumsMultiplePackages(t *testing.T) {
	body := []byte(`{"data":{"balance":[
	{"type":"INTERNET","remaining":2,"total":5,"unit":"GB","expireDate":"2026-12-28 00:00:00"},
	{"type":"INTERNET","remaining":500,"total":1000,"unit":"MB","expireDate":"2026-12-24 00:00:00"}]}}`)
	r, err := parseRightelBalance(body)
	if err != nil {
		t.Fatal(err)
	}
	if !near(r.RemainingMB, 2*1024+500) || !near(*r.TotalMB, 5*1024+1000) || r.ExpiresAt.Day() != 24 {
		t.Fatalf("bad reading: %+v", r)
	}
}

func TestIrMaskAndGrants(t *testing.T) {
	if got := irMask("9892*****125"); got != "092*****125" {
		t.Fatalf("irMask = %q", got)
	}
	for opt, want := range map[string]string{"phone_number": "otp-sms", "alternative_phone_number": "otp-sms-alternative", "email": "otp-email"} {
		if irGrants[opt] != want {
			t.Fatalf("grant for %s = %q", opt, irGrants[opt])
		}
	}
}

func TestIrancellPerPackage(t *testing.T) {
	body := []byte(`{"cumulative_amounts":[{"type":"data","total":614400,"remained":150000.4,"total_unit":"MB","remained_unit":"MB"}],
	"active_offers":[{"name":"A","type":"data","offer_code":"11111","expiry_date":"2027-06-01 12:00:00","total_amount":307200,"remained_amount":149927.5},
	{"name":"B","type":"data","offer_code":22222,"expiry_date":"2027-11-01 00:00:00","total_amount":307200,"remained_amount":72.9},
	{"name":"V","type":"voice","offer_code":"1","expiry_date":"2027-01-01 00:00:00","total_amount":1,"remained_amount":1}]}`)
	r, err := parseIrancellAccount(body)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Packages) != 2 || r.Packages[0].Key != "11111" || r.Packages[1].Key != "22222" || !near(r.Packages[1].RemainingMB, 72.9) || *r.Packages[1].TotalMB != 307200 {
		t.Fatalf("bad packages: %+v", r.Packages)
	}
}

func TestClassify(t *testing.T) {
	cases := map[string]error{
		"auth":       ErrAuth,
		"bad_code":   ErrBadOTP,
		"rate_limit": &RateLimitError{},
		"http_5xx":   &APIError{Status: 502},
		"http_4xx":   &APIError{Status: 410},
		"parse":      &APIError{Status: 200},
		"timeout":    context.DeadlineExceeded,
		"other":      errors.New("boom"),
	}
	for want, err := range cases {
		if got := Classify(err); got != want {
			t.Fatalf("Classify(%v) = %q, want %q", err, got, want)
		}
	}
}

// Rightel answers HTTP 410 to calls without the web client's identity headers.
func TestRightelHeaders(t *testing.T) {
	h := (&Rightel{o: Options{RightelSignature: "test-signature"}}).headers("tok", nil)
	for _, k := range []string{"language", "signature", "version", "os", "platform", "vp", "market", "client-version"} {
		if h[k] == "" {
			t.Errorf("missing header %s", k)
		}
	}
	if h["Authorization"] != "Bearer tok" {
		t.Error("authorization header")
	}
}

func TestRejectedOTPKeepsReasonWithoutSecrets(t *testing.T) {
	err := rejectedOTP(403, "{\"type\":\"otp/expired\",\n \"msg\":\"code 4821 for 989121234567 / 0912***4567 / ۰۹۱۲۱۲۳۴۵۶۷\", \"t\":\"eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9\"}", "4821")
	if !errors.Is(err, ErrBadOTP) || Classify(err) != "bad_code" {
		t.Fatalf("not a bad code: %v", err)
	}
	got := err.Error()
	for _, want := range []string{"HTTP 403", "otp/expired", "[code]", "[number]", "[token]"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q misses %q", got, want)
		}
	}
	for _, leak := range []string{"4821", "9121234567", "4567", "۰۹۱۲", "eyJ", "\n"} {
		if strings.Contains(got, leak) {
			t.Errorf("%q leaks %q", got, leak)
		}
	}
	if n := len([]rune(rejectedOTP(400, strings.Repeat("خطا ", 500), "1234").(*RejectedOTPError).Reason)); n > maxReason {
		t.Errorf("reason is %d runes", n)
	}
	if got := rejectedOTP(500, `{"code":"00008"}`, "1234").Error(); !strings.Contains(got, "00008") {
		t.Errorf("operator code lost: %q", got)
	}
}

type fakeTransport struct {
	status int
	body   string
}

func (f fakeTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: f.status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(f.body)), Request: r}, nil
}

// Every operator must report a refused code as bad_code and keep its answer.
func TestVerifyOTPRejectedByEveryOperator(t *testing.T) {
	for op, resp := range map[string]fakeTransport{
		"irancell": {403, `{"type":"why-irancell"}`},
		"mci":      {422, `{"message":"why-mci"}`},
		"rightel":  {500, `{"code":"00008","message":"why-rightel"}`},
	} {
		_, err := Registry(&http.Client{Transport: resp}, Options{IrancellClientSecret: "test-secret", RightelSignature: "test-signature"})[op].VerifyOTP(context.Background(), "09121234567", "4821")
		if !errors.Is(err, ErrBadOTP) || !strings.Contains(err.Error(), "why-"+op) {
			t.Errorf("%s: %v", op, err)
		}
	}
}

func TestEnabledNeedsSecrets(t *testing.T) {
	if got := strings.Join(Enabled(Options{}), ","); got != "mci" {
		t.Fatalf("without secrets: %s", got)
	}
	if got := strings.Join(Enabled(Options{IrancellClientSecret: "x", RightelSignature: "y"}), ","); got != "mci,irancell,rightel" {
		t.Fatalf("with secrets: %s", got)
	}
}
