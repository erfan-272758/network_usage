package operators

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/erfan-272758/network_usage/internal/units"
)

// Irancell talks to https://my.irancell.ir/api, the API behind MyIrancell
// (web client 4.3.3). Flow: login/otp -> token (grant otp-sms) -> sim/v3/account.
// Irancell needs the web-client secret at runtime; it is configuration, not source.
type Irancell struct {
	c      *client
	o      Options
	mu     sync.Mutex
	grants map[string]string // msisdn -> grant_type of the code last requested
}

const (
	defaultIrancellURL           = "https://my.irancell.ir/api"
	defaultIrancellClientID      = "4725a997e94b372b1c26e425086f4a17" // public web-client id
	defaultIrancellClientVersion = "4.3.3"
)

func (p *Irancell) base() string     { return or(p.o.IrancellURL, defaultIrancellURL) }
func (p *Irancell) clientID() string { return or(p.o.IrancellClientID, defaultIrancellClientID) }

// Every endpoint rejects requests without an Accept-Language header.
var irLang = map[string]string{"Accept-Language": "en"}

func (p *Irancell) ID() string    { return "irancell" }
func (p *Irancell) Label() string { return "ایرانسل" }

func (p *Irancell) NormalizeMSISDN(in string) (string, error) {
	d, err := last10(in)
	if err != nil {
		return "", err
	}
	return "0" + d, nil
}

func irPhone(msisdn string) string { return "98" + strings.TrimPrefix(msisdn, "0") }

type irOption struct {
	Type  string `json:"type"`
	Value string `json:"value"`
}

// irGrants maps the login option a code was sent through to the grant_type the
// token endpoint expects for that code (taken from the web client).
var irGrants = map[string]string{
	"phone_number":             "otp-sms",
	"alternative_phone_number": "otp-sms-alternative",
	"email":                    "otp-email",
}

// irPreferred is the order in which delivery options are tried.
var irPreferred = []string{"phone_number", "alternative_phone_number", "email"}

// irOptions asks which ways the account can receive a login code. Some lines
// (for example fixed/data SIMs with a registered alternative contact) have no
// "phone_number" option, and the code then goes to another number or email.
func (p *Irancell) irOptions(ctx context.Context, msisdn string) []irOption {
	st, body, err := p.c.do(ctx, "irancell options", "POST", p.base()+"/authorization/v1/login/options", irLang, map[string]any{
		"phone_number": irPhone(msisdn),
		"client_id":    p.clientID(),
	})
	if err != nil || st < 200 || st >= 300 {
		return nil
	}
	var opts []irOption
	_ = json.Unmarshal(body, &opts)
	return opts
}

func irMask(v string) string {
	if strings.HasPrefix(v, "98") {
		v = "0" + v[2:]
	}
	return v
}

func (p *Irancell) setGrant(msisdn, grant string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.grants == nil {
		p.grants = map[string]string{}
	}
	p.grants[msisdn] = grant
}

func (p *Irancell) grantFor(msisdn string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if g := p.grants[msisdn]; g != "" {
		return g
	}
	return "otp-sms"
}

func (p *Irancell) RequestOTP(ctx context.Context, msisdn string) (string, error) {
	option, hint := "phone_number", ""
	if opts := p.irOptions(ctx, msisdn); len(opts) > 0 {
		option = ""
		for _, want := range irPreferred {
			for _, o := range opts {
				if o.Type != want {
					continue
				}
				option = want
				switch want {
				case "alternative_phone_number":
					hint = "کد به «شمارهٔ جایگزین» ثبت‌شده برای این خط (" + units.Iso(irMask(o.Value)) + ") فرستاده شد، نه به خود شماره. پیامک را روی آن شماره ببینید."
				case "email":
					hint = "کد به ایمیل ثبت‌شده برای این خط (" + units.Iso(o.Value) + ") فرستاده شد."
				}
				break
			}
			if option != "" {
				break
			}
		}
		if option == "" {
			return "", errors.New("برای این خط ارسال کد از راه پیامک یا ایمیل فعال نیست (فقط تماس یا رمز ثابت)")
		}
	}
	st, body, err := p.c.do(ctx, "irancell otp", "POST", p.base()+"/authorization/v1/login/otp", irLang, map[string]any{
		"phone_number":        irPhone(msisdn),
		"notification_option": option,
		"client_id":           p.clientID(),
	})
	if err != nil {
		return "", err
	}
	if st >= 200 && st < 300 {
		p.setGrant(msisdn, irGrants[option])
		return hint, nil
	}
	var e struct {
		Type   string `json:"type"`
		Params struct {
			BarredFor flexFloat `json:"barred_for"`
		} `json:"params"`
	}
	_ = json.Unmarshal(body, &e)
	if strings.Contains(e.Type, "otp_request/too_many") {
		return "", &RateLimitError{Wait: time.Duration(float64(e.Params.BarredFor)) * time.Second}
	}
	return "", &APIError{Op: "irancell otp", Status: st, Body: string(body)}
}

func (p *Irancell) staticBody(installationID string) map[string]any {
	return map[string]any{
		"device_name":     "Web Linux",
		"client_id":       p.clientID(),
		"client_secret":   p.o.IrancellClientSecret,
		"client_version":  or(p.o.IrancellClientVersion, defaultIrancellClientVersion),
		"installation_id": installationID,
	}
}

type irTokens struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
}

func parseIrTokens(body []byte) (irTokens, error) {
	var one irTokens
	if json.Unmarshal(body, &one) == nil && one.AccessToken != "" {
		return one, nil
	}
	var many []irTokens
	if json.Unmarshal(body, &many) == nil && len(many) > 0 && many[0].AccessToken != "" {
		return many[0], nil
	}
	return irTokens{}, errors.New("no access_token in response")
}

func (p *Irancell) VerifyOTP(ctx context.Context, msisdn, code string) (Session, error) {
	inst := randomUUID()
	b := p.staticBody(inst)
	b["grant_type"] = p.grantFor(msisdn)
	b["password"] = code
	b["phone_number"] = irPhone(msisdn)
	st, body, err := p.c.do(ctx, "irancell verify", "POST", p.base()+"/authorization/v1/token", irLang, b)
	if err != nil {
		return nil, err
	}
	if st == 400 || st == 401 || st == 403 {
		return nil, rejectedOTP(st, string(body), code)
	}
	if st < 200 || st >= 300 {
		return nil, &APIError{Op: "irancell verify", Status: st, Body: string(body)}
	}
	t, err := parseIrTokens(body)
	if err != nil {
		return nil, &APIError{Op: "irancell verify", Status: st, Body: err.Error()}
	}
	return Session{"access": t.AccessToken, "refresh": t.RefreshToken, "installation": inst}, nil
}

func (p *Irancell) refresh(ctx context.Context, s Session) (Session, error) {
	b := p.staticBody(s["installation"])
	b["grant_type"] = "refresh_token"
	b["refresh_token"] = s["refresh"]
	st, body, err := p.c.do(ctx, "irancell refresh", "POST", p.base()+"/authorization/v1/token",
		map[string]string{"Authorization": s["access"], "Accept-Language": "en"}, b)
	if err != nil {
		return nil, err
	}
	if st == 400 || st == 401 || st == 403 {
		return nil, ErrAuth
	}
	if st < 200 || st >= 300 {
		return nil, &APIError{Op: "irancell refresh", Status: st, Body: string(body)}
	}
	t, err := parseIrTokens(body)
	if err != nil {
		return nil, ErrAuth
	}
	n := Session{}
	for k, v := range s {
		n[k] = v
	}
	n["access"] = t.AccessToken
	if t.RefreshToken != "" {
		n["refresh"] = t.RefreshToken
	}
	return n, nil
}

func (p *Irancell) Read(ctx context.Context, msisdn string, s Session) (Reading, Session, error) {
	var updated Session
	if s["access"] == "" || tokenExpired(s["access"]) {
		n, err := p.refresh(ctx, s)
		if err != nil {
			return Reading{}, nil, err
		}
		s, updated = n, n
	}
	st, body, err := p.c.do(ctx, "irancell account", "GET", p.base()+"/sim/v3/account",
		map[string]string{"Authorization": s["access"], "Accept-Language": "en"}, nil)
	if err != nil {
		return Reading{}, updated, err
	}
	if st == 401 || st == 403 {
		n, err := p.refresh(ctx, s)
		if err != nil {
			return Reading{}, updated, err
		}
		s, updated = n, n
		st, body, err = p.c.do(ctx, "irancell account", "GET", p.base()+"/sim/v3/account",
			map[string]string{"Authorization": s["access"], "Accept-Language": "en"}, nil)
		if err != nil {
			return Reading{}, updated, err
		}
		if st == 401 || st == 403 {
			return Reading{}, updated, ErrAuth
		}
	}
	if st < 200 || st >= 300 {
		return Reading{}, updated, &APIError{Op: "irancell account", Status: st, Body: string(body)}
	}
	r, err := parseIrancellAccount(body)
	return r, updated, err
}

type irAmount struct {
	Type          string    `json:"type"`
	Total         flexFloat `json:"total"`
	Remained      flexFloat `json:"remained"`
	RemainedUnit  string    `json:"remained_unit"`
	TotalUnit     string    `json:"total_unit"`
	Unit          string    `json:"unit"`
	hasRemainedFn bool
}

func parseIrancellAccount(body []byte) (Reading, error) {
	var acc struct {
		Cumulative   json.RawMessage `json:"cumulative_amounts"`
		ActiveOffers []struct {
			Type       string     `json:"type"`
			Name       string     `json:"name"`
			OfferCode  flexString `json:"offer_code"`
			ExpiryDate string     `json:"expiry_date"`
			Total      flexFloat  `json:"total_amount"`
			Remained   flexFloat  `json:"remained_amount"`
		} `json:"active_offers"`
	}
	if err := json.Unmarshal(body, &acc); err != nil {
		return Reading{}, err
	}
	var data *irAmount
	var list []irAmount
	if json.Unmarshal(acc.Cumulative, &list) == nil {
		for i := range list {
			if list[i].Type == "data" {
				data = &list[i]
				break
			}
		}
	} else {
		var obj map[string]irAmount
		if json.Unmarshal(acc.Cumulative, &obj) == nil {
			if d, ok := obj["data"]; ok {
				data = &d
			}
		}
	}
	r := Reading{Raw: json.RawMessage(body)}
	if data == nil {
		// No active data package at all: nothing remains.
		z := 0.0
		r.TotalMB = &z
		return r, nil
	}
	ru := firstNonEmpty(data.RemainedUnit, data.Unit)
	tu := firstNonEmpty(data.TotalUnit, data.Unit, ru)
	r.RemainingMB = units.ToMB(float64(data.Remained), ru, "MB")
	t := units.ToMB(float64(data.Total), tu, "MB")
	r.TotalMB = &t
	for _, o := range acc.ActiveOffers {
		if o.Type != "data" {
			continue
		}
		exp := parseTime(o.ExpiryDate)
		r.ExpiresAt = minTime(r.ExpiresAt, exp)
		tot := float64(o.Total)
		key := string(o.OfferCode)
		if key == "" {
			key = o.Name
		}
		r.Packages = append(r.Packages, Package{Key: key, Name: o.Name, RemainingMB: float64(o.Remained), TotalMB: &tot, ExpiresAt: exp})
	}
	return r, nil
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}
