package operators

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"

	"github.com/erfan-272758/network_usage/internal/units"
)

// MCI (Hamrah-e Aval) talks to https://my.mci.ir/api, the API behind "همراه من".
// Flow: idm/v1/auth/send-otp -> idm/v1/auth (OTP) -> unit/v1/packages/details.
type MCI struct {
	c *client
	o Options
}

const (
	defaultMCIURL           = "https://my.mci.ir/api"
	defaultMCIClientVersion = "1.34.3"
)

func (p *MCI) base() string { return or(p.o.MCIURL, defaultMCIURL) }

func (p *MCI) ID() string    { return "mci" }
func (p *MCI) Label() string { return "همراه اول" }

func (p *MCI) NormalizeMSISDN(in string) (string, error) {
	d, err := last10(in)
	if err != nil {
		return "", err
	}
	return "0" + d, nil
}

func (p *MCI) headers(token string) map[string]string {
	h := map[string]string{
		"platform":        "WEB",
		"version":         or(p.o.MCIClientVersion, defaultMCIClientVersion),
		"Accept-Language": "en-GB",
		"Origin":          origin(p.base()),
		"Referer":         origin(p.base()) + "/",
	}
	if token != "" {
		h["Authorization"] = "Bearer " + token
	}
	return h
}

func mciUser(msisdn string) string { return strings.TrimPrefix(msisdn, "0") }

func (p *MCI) RequestOTP(ctx context.Context, msisdn string) (string, error) {
	st, body, err := p.c.do(ctx, "mci otp", "POST", p.base()+"/idm/v1/auth/send-otp", p.headers(""),
		map[string]string{"username": mciUser(msisdn)})
	if err != nil {
		return "", err
	}
	if st >= 200 && st < 300 {
		return "", nil
	}
	if st == 429 {
		return "", &RateLimitError{}
	}
	return "", &APIError{Op: "mci otp", Status: st, Body: string(body)}
}

func (p *MCI) login(ctx context.Context, op string, body map[string]string) (Session, int, error) {
	st, rb, err := p.c.do(ctx, op, "POST", p.base()+"/idm/v1/auth", p.headers(""), body)
	if err != nil {
		return nil, 0, err
	}
	if st < 200 || st >= 300 {
		return nil, st, &APIError{Op: op, Status: st, Body: string(rb)}
	}
	var t struct {
		Access  string `json:"access_token"`
		Refresh string `json:"refresh_token"`
	}
	if err := json.Unmarshal(rb, &t); err != nil || t.Access == "" {
		return nil, st, &APIError{Op: op, Status: st, Body: "no access_token in response"}
	}
	return Session{"access": t.Access, "refresh": t.Refresh}, st, nil
}

func (p *MCI) VerifyOTP(ctx context.Context, msisdn, code string) (Session, error) {
	s, st, err := p.login(ctx, "mci verify", map[string]string{
		"username": mciUser(msisdn), "credential": code, "credential_type": "OTP",
	})
	if err != nil {
		if st == 400 || st == 401 || st == 403 || st == 422 {
			var api *APIError
			if errors.As(err, &api) {
				return nil, rejectedOTP(st, api.Body, code)
			}
			return nil, ErrBadOTP
		}
		return nil, err
	}
	return s, nil
}

func (p *MCI) refresh(ctx context.Context, msisdn string, s Session) (Session, error) {
	if s["refresh"] == "" {
		return nil, ErrAuth
	}
	n, st, err := p.login(ctx, "mci refresh", map[string]string{
		"username": mciUser(msisdn), "credential": s["refresh"], "credential_type": "REFRESH_TOKEN",
	})
	if err != nil {
		if st == 400 || st == 401 || st == 403 {
			return nil, ErrAuth
		}
		return nil, err
	}
	if n["refresh"] == "" {
		n["refresh"] = s["refresh"]
	}
	return n, nil
}

func (p *MCI) Read(ctx context.Context, msisdn string, s Session) (Reading, Session, error) {
	var updated Session
	if s["access"] == "" || tokenExpired(s["access"]) {
		n, err := p.refresh(ctx, msisdn, s)
		if err != nil {
			return Reading{}, nil, err
		}
		s, updated = n, n
	}
	get := func() (int, []byte, error) {
		return p.c.do(ctx, "mci packages", "GET", p.base()+"/unit/v1/packages/details", p.headers(s["access"]), nil)
	}
	st, body, err := get()
	if err != nil {
		return Reading{}, updated, err
	}
	if st == 401 || st == 403 {
		n, err := p.refresh(ctx, msisdn, s)
		if err != nil {
			return Reading{}, updated, err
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
		return Reading{}, updated, &APIError{Op: "mci packages", Status: st, Body: string(body)}
	}
	r, err := parseMCIPackages(body)
	return r, updated, err
}

func parseMCIPackages(body []byte) (Reading, error) {
	var d struct {
		TotalInitBytes   flexFloat `json:"totalInitBytes"`
		TotalUnusedBytes flexFloat `json:"totalUnusedBytes"`
		BytesInitUnit    string    `json:"bytesInitUnit"`
		BytesUnusedUnit  string    `json:"bytesUnusedUnit"`
		PackageItems     []struct {
			Type          string     `json:"type"`
			PackageStatus string     `json:"packageStatus"`
			ExpireTime    string     `json:"expireTime"`
			OfferName     string     `json:"offerName"`
			OfferingID    flexString `json:"offeringId"`
			TotalInit     flexFloat  `json:"totalInitValue"`
			TotalUnused   flexFloat  `json:"totalUnusedValue"`
			UnusedUnit    string     `json:"unUsedUnitName"`
			TotalUnit     string     `json:"totalUnitName"`
		} `json:"packageItems"`
	}
	if err := json.Unmarshal(body, &d); err != nil {
		return Reading{}, err
	}
	if d.PackageItems == nil && d.TotalInitBytes == 0 && d.TotalUnusedBytes == 0 && d.BytesInitUnit == "" {
		var probe map[string]json.RawMessage
		if json.Unmarshal(body, &probe) != nil || len(probe) == 0 {
			return Reading{}, errors.New("unexpected package response")
		}
	}
	r := Reading{Raw: json.RawMessage(body)}
	r.RemainingMB = units.ToMB(float64(d.TotalUnusedBytes), d.BytesUnusedUnit, "B")
	t := units.ToMB(float64(d.TotalInitBytes), firstNonEmpty(d.BytesInitUnit, d.BytesUnusedUnit), "B")
	r.TotalMB = &t
	for _, it := range d.PackageItems {
		if strings.EqualFold(it.Type, "internet") && strings.EqualFold(it.PackageStatus, "active") {
			exp := parseTime(it.ExpireTime)
			r.ExpiresAt = minTime(r.ExpiresAt, exp)
			if it.UnusedUnit != "" || it.TotalUnit != "" {
				tot := units.ToMB(float64(it.TotalInit), firstNonEmpty(it.TotalUnit, it.UnusedUnit), "B")
				key := string(it.OfferingID)
				if key == "" {
					key = it.OfferName
				}
				r.Packages = append(r.Packages, Package{Key: key, Name: it.OfferName,
					RemainingMB: units.ToMB(float64(it.TotalUnused), firstNonEmpty(it.UnusedUnit, it.TotalUnit), "B"), TotalMB: &tot, ExpiresAt: exp})
			}
		}
	}
	return r, nil
}

// origin returns scheme://host of an API base URL.
func origin(u string) string {
	if p, err := url.Parse(u); err == nil && p.Host != "" {
		return p.Scheme + "://" + p.Host
	}
	return u
}
