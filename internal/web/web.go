// Package web serves the public chart page, health and metrics.
package web

import (
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/erfan-272758/network_usage/internal/jalali"
	"github.com/erfan-272758/network_usage/internal/metrics"
	"github.com/erfan-272758/network_usage/internal/report"
	"github.com/erfan-272758/network_usage/internal/store"
	"github.com/erfan-272758/network_usage/internal/units"
	assets "github.com/erfan-272758/network_usage/web"
)

// Server is the HTTP surface.
type Server struct {
	St             *store.Store
	Metrics        *metrics.Registry
	Log            *slog.Logger
	BasePath       string // path of the public URL; "" at the domain root
	MetricsEnabled bool
	Brand          Brand
	Version        string
}

// Brand is where the shared header and footer point.
type Brand struct{ URL, AppURL, BotURL string }

// layout is what every page needs besides its own data.
type layout struct {
	Version string // busts CDN caches of static files after an upgrade
	Base    string
	Brand   Brand
	Year    string
}

func (s *Server) layout() layout {
	y, _, _ := jalali.Date(time.Now())
	return layout{Version: s.Version, Base: s.BasePath, Brand: s.Brand, Year: units.FA(fmt.Sprint(y))}
}

func (s *Server) render(w http.ResponseWriter, t *template.Template, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'")
	if err := t.ExecuteTemplate(w, "layout", data); err != nil {
		s.Log.Error("render", "err", err)
	}
}

var (
	chartTpl = parse("chart.html")
	homeTpl  = parse("home.html")
)

func parse(page string) *template.Template {
	return template.Must(template.ParseFS(assets.Templates, "templates/layout.html", "templates/"+page))
}

// Handler builds the mux. It answers both with and without BasePath, so a
// reverse proxy may strip the prefix or pass it through.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		if err := s.St.Pool.Ping(ctx); err != nil {
			http.Error(w, "db down", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte("ok"))
	})
	if s.MetricsEnabled {
		mux.HandleFunc("GET /metrics", s.metrics)
	}
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) { s.render(w, homeTpl, s.layout()) })
	static := http.FileServerFS(assets.Static)
	mux.HandleFunc("GET /static/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/") {
			http.NotFound(w, r)
			return
		}
		// Assets change only with a release, which changes the version.
		w.Header().Set("Cache-Control", "public, max-age=3600")
		w.Header().Set("ETag", `"`+s.Version+`"`)
		static.ServeHTTP(w, r)
	})
	mux.HandleFunc("GET /u/{token}", s.page)
	mux.HandleFunc("GET /robots.txt", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("User-agent: *\nDisallow: /\n"))
	})
	if s.BasePath == "" {
		return mux
	}
	stripped := http.StripPrefix(s.BasePath, mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, s.BasePath+"/") {
			stripped.ServeHTTP(w, r)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func (s *Server) metrics(w http.ResponseWriter, r *http.Request) {
	var b strings.Builder
	s.Metrics.Render(&b)
	if m, err := s.St.CountAccounts(r.Context()); err == nil {
		b.WriteString("# TYPE netusage_accounts gauge\n")
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			parts := strings.SplitN(k, "/", 2)
			fmt.Fprintf(&b, "netusage_accounts{operator=%q,status=%q} %d\n", parts[0], parts[1], m[k])
		}
	}
	if g, err := s.St.Gauges(r.Context()); err == nil {
		fmt.Fprintf(&b, "# TYPE netusage_users gauge\nnetusage_users %d\n# TYPE netusage_samples gauge\nnetusage_samples %d\n", g.Users, g.Samples)
		b.WriteString("# TYPE netusage_stalest_account_age_seconds gauge\n")
		for op, v := range g.OldestOKAge {
			fmt.Fprintf(&b, "netusage_stalest_account_age_seconds{operator=%q} %.0f\n", op, v)
		}
		b.WriteString("# TYPE netusage_consumed_mb_24h gauge\n")
		for op, v := range g.Consumed24h {
			fmt.Fprintf(&b, "netusage_consumed_mb_24h{operator=%q} %.1f\n", op, v)
		}
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	_, _ = w.Write([]byte(b.String()))
}

type pageData struct {
	layout
	Title, Phone, Operator string
	Summary                report.Summary
	Remaining              string
	RemainingTotal         string
	Percent                string
	Expiry                 string
	Today, Last24h, Last7d string
	Median                 string
	UpdatedAt              string
	Range                  string
	Ranges                 []rangeLink
	Data                   template.JS
	Packages               []pkgInfo
	TopDays                []topDay
	Stale                  bool
	Reauth                 bool
}

type rangeLink struct {
	Key, Label string
	Active     bool
}

type pkgInfo struct {
	Idx             int
	Name, Remaining string
	Total, Expiry   string
}

type topDay struct{ Date, Amount string }

var ranges = []struct {
	Key, Label string
	D          time.Duration
}{{"24h", "۲۴ ساعت", 24 * time.Hour}, {"7d", "۷ روز", 7 * 24 * time.Hour}, {"30d", "۳۰ روز", 30 * 24 * time.Hour}}

func (s *Server) page(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	if len(token) < 20 || len(token) > 100 {
		http.NotFound(w, r)
		return
	}
	ctx := r.Context()
	a, err := s.St.AccountByToken(ctx, token)
	if err != nil {
		s.Metrics.Inc("netusage_page_views_total", "result", "not_found")
		http.NotFound(w, r)
		return
	}
	s.Metrics.Inc("netusage_page_views_total", "result", "ok")
	s.Log.Info("page view", "account", a.ID, "operator", a.Operator, "range", r.URL.Query().Get("r"))
	rk := r.URL.Query().Get("r")
	rng := ranges[1]
	for _, x := range ranges {
		if x.Key == rk {
			rng = x
		}
	}
	now := time.Now()
	sum, err := report.Build(ctx, s.St, a)
	if err != nil {
		s.Log.Error("page build", "err", err)
		http.Error(w, "error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	w.Header().Set("Referrer-Policy", "no-referrer")

	if r.URL.Query().Get("format") == "json" {
		pts, _ := s.St.RemainingSeries(ctx, a.ID, now.Add(-rng.D))
		daily, _ := s.St.UsageBuckets(ctx, a.ID, "day", store.TehranMidnight(now).AddDate(0, 0, -29), now.Add(time.Minute))
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"operator": a.Operator, "msisdn": a.MSISDN, "remaining": pts, "daily_usage_mb": daily,
		})
		return
	}

	d := pageData{
		layout: s.layout(),
		Title:  report.OperatorLabels[a.Operator], Phone: units.FA(a.MSISDN), Operator: a.Operator, Summary: sum,
		Today: units.FormatMB(sum.Today), Last24h: units.FormatMB(sum.Last24h), Last7d: units.FormatMB(sum.Last7d),
		Range: rng.Key, Reauth: a.Status == "reauth",
	}
	if sum.Median > 0 {
		d.Median = units.FormatMB(sum.Median)
	}
	if l := sum.Latest; l != nil {
		d.Remaining = units.FormatMB(l.RemainingMB)
		if l.TotalMB != nil && *l.TotalMB > 0 {
			d.RemainingTotal = units.FormatMB(*l.TotalMB)
			p := l.RemainingMB / *l.TotalMB * 100
			if p < 0 {
				p = 0
			}
			if p > 100 {
				p = 100
			}
			d.Percent = units.FA(fmt.Sprintf("%.0f", p))
		}
		if dl := report.DaysLeft(l.ExpiresAt); dl >= 0 {
			d.Expiry = fmt.Sprintf("%s روز دیگر (%s)", units.FA(fmt.Sprint(dl)), units.FA(jalali.Format(*l.ExpiresAt)))
		}
		d.UpdatedAt = units.FA(l.TS.In(jalali.Tehran).Format("15:04")) + " — " + units.FA(jalali.Format(l.TS))
		d.Stale = time.Since(l.TS) > 15*time.Minute
	}
	for _, x := range ranges {
		d.Ranges = append(d.Ranges, rangeLink{Key: x.Key, Label: x.Label, Active: x.Key == rng.Key})
	}

	from := now.Add(-rng.D)
	cd := chartData{From: from.UnixMilli(), To: now.UnixMilli(), Rem: [][3]float64{}, Hour: [][3]float64{}, Day: [][3]float64{}}
	if pts, err := s.St.RemainingSeries(ctx, a.ID, from); err == nil {
		// Carry the value in force at the left edge so the line starts at the axis.
		if len(pts) > 0 && pts[0].T.After(from) {
			if prev, e2 := s.St.RemainingSeries(ctx, a.ID, from.Add(-30*24*time.Hour)); e2 == nil {
				for i := len(prev) - 1; i >= 0; i-- {
					if prev[i].T.Before(from) {
						pts = append([]store.Point{{T: from, V: prev[i].V}}, pts...)
						break
					}
				}
			}
		}
		for _, p := range pts {
			cd.Rem = append(cd.Rem, [3]float64{float64(p.T.UnixMilli()), p.V, 0})
		}
	}
	hourFrom := now.Add(-47 * time.Hour).Truncate(time.Hour)
	if pts, err := s.St.UsageBuckets(ctx, a.ID, "hour", hourFrom, now.Add(time.Minute)); err == nil {
		for _, p := range fillBuckets(pts, hourFrom, 48, time.Hour) {
			hot := sum.Median > 0 && p.V >= maxF(700, 0.6*sum.Median)
			cd.Hour = append(cd.Hour, [3]float64{float64(p.T.UnixMilli()), p.V, b2f(hot)})
		}
	}
	dayFrom := store.TehranMidnight(now).AddDate(0, 0, -29)
	if pts, err := s.St.UsageBuckets(ctx, a.ID, "day", dayFrom, now.Add(time.Minute)); err == nil {
		pts = fillDays(pts, dayFrom, 30)
		for _, p := range pts {
			hot := sum.Median > 0 && p.V >= maxF(1024, 2.5*sum.Median)
			cd.Day = append(cd.Day, [3]float64{float64(p.T.UnixMilli()), p.V, b2f(hot)})
		}
		top := append([]store.Point(nil), pts...)
		sort.Slice(top, func(i, j int) bool { return top[i].V > top[j].V })
		for i := 0; i < len(top) && i < 5; i++ {
			if top[i].V <= 0 {
				break
			}
			d.TopDays = append(d.TopDays, topDay{units.FA(jalali.Format(top[i].T)), units.FormatMB(top[i].V)})
		}
	}
	if l := sum.Latest; l != nil && len(l.Packages) > 1 {
		pkRem, _ := s.St.PackageSeries(ctx, a.ID, from)
		pkRemPrev, _ := s.St.PackageSeries(ctx, a.ID, from.Add(-30*24*time.Hour))
		pkHour, _ := s.St.PackageUsageBuckets(ctx, a.ID, "hour", hourFrom, now.Add(time.Minute))
		pkDay, _ := s.St.PackageUsageBuckets(ctx, a.ID, "day", dayFrom, now.Add(time.Minute))
		for i, k := range l.Packages {
			ps := pkgSeries{Key: k.Key, Name: k.Name, Rem: [][3]float64{}}
			pts := pkRem[k.Key]
			if len(pts) > 0 && pts[0].T.After(from) {
				for j := len(pkRemPrev[k.Key]) - 1; j >= 0; j-- {
					if pr := pkRemPrev[k.Key][j]; pr.T.Before(from) {
						pts = append([]store.Point{{T: from, V: pr.V}}, pts...)
						break
					}
				}
			}
			for _, p := range pts {
				ps.Rem = append(ps.Rem, [3]float64{float64(p.T.UnixMilli()), p.V, 0})
			}
			for _, p := range fillBuckets(pkHour[k.Key], hourFrom, 48, time.Hour) {
				ps.Hour = append(ps.Hour, p.V)
			}
			for _, p := range fillDays(pkDay[k.Key], dayFrom, 30) {
				ps.Day = append(ps.Day, p.V)
			}
			cd.Pk = append(cd.Pk, ps)
			info := pkgInfo{Idx: i, Name: k.Name, Remaining: units.FormatMB(k.Remaining)}
			if k.Total != nil && *k.Total > 0 {
				info.Total = units.FormatMB(*k.Total)
			}
			if dl := report.DaysLeft(k.Expires); dl >= 0 {
				info.Expiry = fmt.Sprintf("%s روز دیگر (%s)", units.FA(fmt.Sprint(dl)), units.FA(jalali.Format(*k.Expires)))
			}
			d.Packages = append(d.Packages, info)
		}
	}
	if cd.Pk == nil {
		cd.Pk = []pkgSeries{}
	}
	if raw, err := json.Marshal(cd); err == nil {
		d.Data = template.JS(raw)
	}
	s.render(w, chartTpl, d)
}

type pkgSeries struct {
	Key  string       `json:"k"`
	Name string       `json:"n"`
	Rem  [][3]float64 `json:"rem"`
	Hour []float64    `json:"hour"`
	Day  []float64    `json:"day"`
}

type chartData struct {
	Pk   []pkgSeries  `json:"pk"`
	From int64        `json:"from"`
	To   int64        `json:"to"`
	Rem  [][3]float64 `json:"rem"`
	Hour [][3]float64 `json:"hour"`
	Day  [][3]float64 `json:"day"`
}

func b2f(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

func maxF(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}

func fillBuckets(pts []store.Point, from time.Time, n int, step time.Duration) []store.Point {
	m := map[int64]float64{}
	for _, p := range pts {
		m[p.T.Truncate(time.Hour).Unix()] = p.V
	}
	out := make([]store.Point, 0, n)
	for i := 0; i < n; i++ {
		t := from.Add(time.Duration(i) * step)
		out = append(out, store.Point{T: t, V: m[t.Unix()]})
	}
	return out
}

func fillDays(pts []store.Point, from time.Time, n int) []store.Point {
	m := map[string]float64{}
	for _, p := range pts {
		m[p.T.In(jalali.Tehran).Format("2006-01-02")] = p.V
	}
	out := make([]store.Point, 0, n)
	for i := 0; i < n; i++ {
		t := from.AddDate(0, 0, i)
		out = append(out, store.Point{T: t, V: m[t.In(jalali.Tehran).Format("2006-01-02")]})
	}
	return out
}
