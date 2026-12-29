// Package operators talks to the self-service web APIs of Iranian mobile
// operators (the same APIs their own web apps call) to read a subscriber's
// remaining data package after an OTP login.
package operators

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/erfan-272758/network_usage/internal/units"
)

// Session is the opaque, provider-specific login state (tokens). It is
// serialised to JSON and stored encrypted.
type Session map[string]string

// Package is one active internet package of the subscriber.
type Package struct {
	Key         string
	Name        string
	RemainingMB float64
	TotalMB     *float64
	ExpiresAt   *time.Time
}

// Reading is one observation of the subscriber's internet package.
type Reading struct {
	RemainingMB float64
	TotalMB     *float64
	ExpiresAt   *time.Time
	Packages    []Package // per-package breakdown when the operator exposes it
	Raw         json.RawMessage
}

// Provider is one operator.
type Provider interface {
	ID() string
	Label() string
	// NormalizeMSISDN validates user input and returns the canonical 09xxxxxxxxx form.
	NormalizeMSISDN(input string) (string, error)
	// RequestOTP asks the operator to send a code. hint, when not empty, tells the
	// user where the code went if that is not the number itself.
	RequestOTP(ctx context.Context, msisdn string) (hint string, err error)
	VerifyOTP(ctx context.Context, msisdn, code string) (Session, error)
	// Read returns the current package state. It may return an updated
	// Session (refreshed tokens); callers must persist it when non-nil.
	Read(ctx context.Context, msisdn string, s Session) (Reading, Session, error)
}

// Errors callers react to.
var (
	// ErrAuth means the stored session is no longer valid and the user must log in again.
	ErrAuth = errors.New("operator session expired")
	// ErrBadOTP means the code was rejected.
	ErrBadOTP = errors.New("otp rejected")
	// ErrNoCodeChannel means the line cannot receive a login code. Its text is
	// shown to the user.
	ErrNoCodeChannel = errors.New("برای این خط ارسال کد از راه پیامک یا ایمیل فعال نیست (فقط تماس یا رمز ثابت)")
)

// RejectedOTPError is an ErrBadOTP that keeps the operator's own answer, because
// a 4xx on the login call can also mean an expired code or a refused request.
// Reason never contains the code or a phone number, so it is safe to log.
type RejectedOTPError struct {
	Status int
	Reason string
}

func (e *RejectedOTPError) Error() string {
	return fmt.Sprintf("%s: HTTP %d %s", ErrBadOTP, e.Status, e.Reason)
}

func (e *RejectedOTPError) Is(target error) bool { return target == ErrBadOTP }

const maxReason = 200

var (
	secretToken = regexp.MustCompile(`[A-Za-z0-9_\-.+/=]{32,}`)
	// Seven or more digits or mask characters: phone numbers, also partly masked ones.
	longNumber = regexp.MustCompile(`[0-9*]{7,}`)
)

func rejectedOTP(status int, body, code string) error {
	r := units.ASCIIDigits(body)
	r = secretToken.ReplaceAllString(r, "[token]")
	r = longNumber.ReplaceAllString(r, "[number]")
	if code != "" {
		r = strings.ReplaceAll(r, code, "[code]")
	}
	r = strings.Join(strings.Fields(r), " ")
	if rs := []rune(r); len(rs) > maxReason {
		r = string(rs[:maxReason])
	}
	return &RejectedOTPError{Status: status, Reason: r}
}

// RateLimitError means the operator refuses another OTP for a while.
type RateLimitError struct{ Wait time.Duration }

func (e *RateLimitError) Error() string { return fmt.Sprintf("otp rate limited for %s", e.Wait) }

// APIError carries an unexpected operator response.
type APIError struct {
	Op     string
	Status int
	Body   string
}

func (e *APIError) Error() string {
	b := e.Body
	if len(b) > 300 {
		b = b[:300]
	}
	return fmt.Sprintf("%s: HTTP %d %s", e.Op, e.Status, b)
}

// Options is the operator configuration. Empty values fall back to what the
// operators' own web apps use. The two secrets have no default on purpose.
type Options struct {
	UserAgent             string
	IrancellURL           string
	IrancellClientID      string
	IrancellClientSecret  string
	IrancellClientVersion string
	MCIURL                string
	MCIClientVersion      string
	RightelURL            string
	RightelSignature      string
	RightelAppVersion     string
	RightelClientVersion  string
}

func or(v, d string) string {
	if v != "" {
		return v
	}
	return d
}

// Registry builds every provider with one shared HTTP client.
func Registry(hc *http.Client, o Options) map[string]Provider {
	c := &client{hc: hc, userAgent: or(o.UserAgent, defaultUserAgent)}
	return map[string]Provider{
		"irancell": &Irancell{c: c, o: o},
		"mci":      &MCI{c: c, o: o},
		"rightel":  &Rightel{c: c, o: o},
	}
}

// Enabled lists, in menu order, the operators that are configured well enough
// to log in.
func Enabled(o Options) []string {
	var out []string
	for _, id := range Order {
		if (id == "irancell" && o.IrancellClientSecret == "") || (id == "rightel" && o.RightelSignature == "") {
			continue
		}
		out = append(out, id)
	}
	return out
}

// Order is the order operators appear in menus.
var Order = []string{"mci", "irancell", "rightel"}

// ---------- shared plumbing ----------

const defaultUserAgent = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0 Safari/537.36"

type client struct {
	hc        *http.Client
	userAgent string
}

// do sends a JSON request and returns status and body. Redirects on POST are
// not followed (Go would downgrade them to GET).
func (c *client) do(ctx context.Context, op, method, u string, headers map[string]string, body any) (int, []byte, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("User-Agent", c.userAgent)
	req.Header.Set("Accept", "application/json, text/plain, */*")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	ctx2, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	resp, err := c.hc.Do(req.WithContext(ctx2))
	if err != nil {
		return 0, nil, fmt.Errorf("%s: %w", op, err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return resp.StatusCode, nil, fmt.Errorf("%s: %w", op, err)
	}
	return resp.StatusCode, b, nil
}

var nonDigit = regexp.MustCompile(`\D`)

// last10 extracts the 10-digit national part of an Iranian mobile number.
func last10(input string) (string, error) {
	d := nonDigit.ReplaceAllString(units.ASCIIDigits(input), "")
	switch {
	case strings.HasPrefix(d, "0098"):
		d = d[4:]
	case strings.HasPrefix(d, "98") && len(d) == 12:
		d = d[2:]
	case strings.HasPrefix(d, "0") && len(d) == 11:
		d = d[1:]
	}
	if len(d) != 10 || d[0] != '9' {
		return "", errors.New("شماره موبایل معتبر نیست؛ مثل ۰۹۱۲۱۲۳۴۵۶۷ بفرستید")
	}
	return d, nil
}

// flexFloat decodes numbers that may arrive as JSON numbers or strings.
type flexFloat float64

func (f *flexFloat) UnmarshalJSON(b []byte) error {
	s := strings.Trim(strings.TrimSpace(string(b)), `"`)
	if s == "" || s == "null" {
		*f = 0
		return nil
	}
	s = strings.ReplaceAll(units.ASCIIDigits(s), ",", "")
	// "1.5 GB" style strings: take the numeric prefix.
	end := 0
	for end < len(s) && (s[end] == '.' || s[end] == '-' || (s[end] >= '0' && s[end] <= '9')) {
		end++
	}
	v, err := strconv.ParseFloat(s[:end], 64)
	if err != nil {
		return fmt.Errorf("not a number: %q", s)
	}
	*f = flexFloat(v)
	return nil
}

// flexString decodes identifiers that may arrive as JSON strings or numbers.
type flexString string

func (f *flexString) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if s == "null" {
		*f = ""
		return nil
	}
	if len(s) > 1 && s[0] == '"' {
		var v string
		if err := json.Unmarshal(b, &v); err != nil {
			return err
		}
		s = v
	}
	*f = flexString(s)
	return nil
}

// jwtExpiry returns the exp claim of a JWT, or zero.
func jwtExpiry(tok string) time.Time {
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		return time.Time{}
	}
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return time.Time{}
	}
	var c struct {
		Exp int64 `json:"exp"`
	}
	if json.Unmarshal(b, &c) != nil || c.Exp == 0 {
		return time.Time{}
	}
	return time.Unix(c.Exp, 0)
}

func tokenExpired(tok string) bool {
	e := jwtExpiry(tok)
	return !e.IsZero() && time.Until(e) < 90*time.Second
}

func httpProxyClient(proxy string) (*http.Client, error) {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if proxy != "" {
		u, err := url.Parse(proxy)
		if err != nil {
			return nil, err
		}
		tr.Proxy = http.ProxyURL(u)
	} else {
		tr.Proxy = nil
	}
	return &http.Client{
		Transport: tr,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 4 {
				return errors.New("too many redirects")
			}
			return nil
		},
	}, nil
}

// NewHTTPClient builds the client shared by all operators.
func NewHTTPClient(proxy string) (*http.Client, error) { return httpProxyClient(proxy) }

func rawOf(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

func parseTime(s string) *time.Time {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	loc := time.FixedZone("IRST", 3*3600+1800)
	for _, l := range []string{time.RFC3339, "2006-01-02 15:04:05", "2006-01-02T15:04:05", "2006-01-02"} {
		if t, err := time.ParseInLocation(l, s, loc); err == nil {
			return &t
		}
	}
	return nil
}

func minTime(a *time.Time, b *time.Time) *time.Time {
	switch {
	case a == nil:
		return b
	case b == nil:
		return a
	case b.Before(*a):
		return b
	}
	return a
}

// Classify turns an error into a short, low-cardinality reason for metrics.
func Classify(err error) string {
	var rl *RateLimitError
	var api *APIError
	var ne net.Error
	switch {
	case err == nil:
		return "none"
	case errors.Is(err, ErrAuth):
		return "auth"
	case errors.Is(err, ErrBadOTP):
		return "bad_code"
	case errors.As(err, &rl):
		return "rate_limit"
	case errors.As(err, &api):
		switch {
		case api.Status >= 500:
			return "http_5xx"
		case api.Status >= 400:
			return "http_4xx"
		}
		return "parse"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.As(err, &ne) && ne.Timeout():
		return "timeout"
	case errors.As(err, &ne):
		return "network"
	}
	return "other"
}
