package operators

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/erfan-272758/network_usage/internal/units"
)

// Rightel talks to https://myrightel-api.rightel.ir/v2/, the API behind
// "مای رایتل" (web 15.10.4). Flow: auth/otp/send/ -> auth/otp/check/ -> balance/.
type Rightel struct {
	c *client
	o Options
}

const (
	defaultRightelURL           = "https://myrightel-api.rightel.ir/v2"
	defaultRightelAppVersion    = "0.13.0"
	defaultRightelClientVersion = "15.10.4"
)

func (p *Rightel) base() string { return or(p.o.RightelURL, defaultRightelURL) + "/" }

func (p *Rightel) ID() string    { return "rightel" }
func (p *Rightel) Label() string { return "رایتل" }

func (p *Rightel) NormalizeMSISDN(in string) (string, error) {
	d, err := last10(in)
	if err != nil {
		return "", err
	}
	// Rightel numbers are 0921 / 0922 / 0920.
	if !strings.HasPrefix(d, "92") {
		return "", errors.New("این شماره رایتل نیست (شماره‌های رایتل با ۰۹۲۰، ۰۹۲۱ یا ۰۹۲۲ شروع می‌شوند)")
	}
	return "0" + d, nil
}

func (p *Rightel) headers(token string, extra map[string]string) map[string]string {
	// The API answers HTTP 410 "خطا در انجام عملیات" to any call (verified on
	// otp/check/ and balance/) that lacks the web client's identity headers,
	// so they are sent on every request exactly as the web app does.
	h := map[string]string{
		"Accept": "application/json", "language": "fa", "signature": p.o.RightelSignature,
		"version": or(p.o.RightelAppVersion, defaultRightelAppVersion), "os": "WEB", "platform": "WEB", "vp": "DESKTOP",
		"market": "googleplay", "client-version": or(p.o.RightelClientVersion, defaultRightelClientVersion),
	}
	if token != "" {
		h["Authorization"] = "Bearer " + token
	}
	for k, v := range extra {
		h[k] = v
	}
	return h
}

func (p *Rightel) RequestOTP(ctx context.Context, msisdn string) (string, error) {
	st, body, err := p.c.do(ctx, "rightel otp", "POST", p.base()+"auth/otp/send/", p.headers("", nil),
		map[string]string{"msisdn": msisdn})
	if err != nil {
		return "", err
	}
	if st >= 200 && st < 300 {
		return "", nil
	}
	if st == 429 {
		return "", &RateLimitError{}
	}
	return "", &APIError{Op: "rightel otp", Status: st, Body: string(body)}
}

type rtToken struct {
	Access  string `json:"accessToken"`
	Refresh string `json:"refreshToken"`
}

func parseRtTokens(body []byte) (rtToken, error) {
	var env struct {
		Data []rtToken `json:"data"`
	}
	if json.Unmarshal(body, &env) == nil && len(env.Data) > 0 && env.Data[0].Access != "" {
		return env.Data[0], nil
	}
	var arr []rtToken
	if json.Unmarshal(body, &arr) == nil && len(arr) > 0 && arr[0].Access != "" {
		return arr[0], nil
	}
	return rtToken{}, errors.New("no accessToken in response")
}

func (p *Rightel) VerifyOTP(ctx context.Context, msisdn, code string) (Session, error) {
	st, body, err := p.c.do(ctx, "rightel verify", "POST", p.base()+"auth/otp/check/", p.headers("", nil),
		map[string]string{"msisdn": msisdn, "otp": code})
	if err != nil {
		return nil, err
	}
	// Rightel answers a wrong code with HTTP 500 and code 00008.
	if st == 400 || st == 401 || st == 403 || st == 422 || strings.Contains(string(body), `"00008"`) {
		return nil, rejectedOTP(st, string(body), code)
	}
	if st < 200 || st >= 300 {
		return nil, &APIError{Op: "rightel verify", Status: st, Body: string(body)}
	}
	t, err := parseRtTokens(body)
	if err != nil {
		return nil, &APIError{Op: "rightel verify", Status: st, Body: err.Error()}
	}
	return Session{"access": t.Access, "refresh": t.Refresh}, nil
}

func (p *Rightel) refresh(ctx context.Context, s Session) (Session, error) {
	st, body, err := p.c.do(ctx, "rightel refresh", "POST", p.base()+"auth/token/refresh/",
		p.headers("", map[string]string{"Refresh": s["refresh"]}), map[string]string{})
	if err != nil {
		return nil, err
	}
	if st == 400 || st == 401 || st == 403 {
		return nil, ErrAuth
	}
	if st < 200 || st >= 300 {
		return nil, &APIError{Op: "rightel refresh", Status: st, Body: string(body)}
	}
	t, err := parseRtTokens(body)
	if err != nil {
		return nil, ErrAuth
	}
	return Session{"access": t.Access, "refresh": firstNonEmpty(t.Refresh, s["refresh"])}, nil
}

func (p *Rightel) Read(ctx context.Context, msisdn string, s Session) (Reading, Session, error) {
	var updated Session
	get := func() (int, []byte, error) {
		return p.c.do(ctx, "rightel balance", "GET", p.base()+"balance/", p.headers(s["access"], nil), nil)
	}
	st, body, err := get()
	if err != nil {
		return Reading{}, nil, err
	}
	if st == 401 || st == 403 {
		n, err := p.refresh(ctx, s)
		if err != nil {
			return Reading{}, nil, err
		}
		s, updated = n, n
		if st, body, err = get(); err != nil {
			return Reading{}, updated, err
		}
		if st == 401 || st == 403 {
			return Reading{}, updated, ErrAuth
		}
	}
	if st < 200 || st >= 300 {
		return Reading{}, updated, &APIError{Op: "rightel balance", Status: st, Body: string(body)}
	}
	r, err := parseRightelBalance(body)
	return r, updated, err
}

// parseRightelBalance is deliberately tolerant: the item field names of the
// balance list are not documented, so it looks for the internet entry by type
// and takes the first matching numeric keys. The raw body is always kept.
func parseRightelBalance(body []byte) (Reading, error) {
	var env struct {
		Data struct {
			Balance []map[string]json.RawMessage `json:"balance"`
		} `json:"data"`
		Balance []map[string]json.RawMessage `json:"balance"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		return Reading{}, err
	}
	items := env.Data.Balance
	if len(items) == 0 {
		items = env.Balance
	}
	r := Reading{Raw: json.RawMessage(body)}
	found := false
	var total float64
	haveTotal := true
	// A subscriber can hold several internet packages at once: sum them all.
	for _, it := range items {
		typ := strings.ToLower(rawString(it["type"]))
		if !strings.Contains(typ, "internet") && !strings.Contains(typ, "data") {
			continue
		}
		unit := rawString(firstRaw(it, "unit", "unitName", "unitTitle"))
		rem, ok := rawNumber(firstRaw(it, "remaining", "remain", "remained", "remainAmount", "balance", "amount", "value"))
		if !ok {
			return Reading{}, errors.New("rightel: internet balance has no recognised remaining field")
		}
		found = true
		r.RemainingMB += units.ToMB(rem, unit, "MB")
		if tot, ok := rawNumber(firstRaw(it, "total", "totalAmount", "initial", "initialAmount", "max", "size")); ok {
			total += units.ToMB(tot, unit, "MB")
		} else {
			haveTotal = false
		}
		for _, k := range []string{"expireDate", "expireTime", "expiry", "expiryDate", "endDate"} {
			if s := rawString(it[k]); s != "" {
				r.ExpiresAt = minTime(r.ExpiresAt, parseTime(s))
			}
		}
	}
	if found {
		if haveTotal {
			r.TotalMB = &total
		}
		return r, nil
	}
	if len(items) == 0 {
		return Reading{}, errors.New("rightel: empty balance list")
	}
	// Logged in but no internet entry: no data package.
	z := 0.0
	r.TotalMB = &z
	return r, nil
}

func firstRaw(m map[string]json.RawMessage, keys ...string) json.RawMessage {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			return v
		}
	}
	return nil
}

func rawString(b json.RawMessage) string {
	var s string
	if json.Unmarshal(b, &s) == nil {
		return s
	}
	return ""
}

func rawNumber(b json.RawMessage) (float64, bool) {
	if len(b) == 0 {
		return 0, false
	}
	var f flexFloat
	if f.UnmarshalJSON(b) != nil {
		return 0, false
	}
	return float64(f), true
}
