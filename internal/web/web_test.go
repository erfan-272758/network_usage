package web

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/erfan-272758/network_usage/internal/metrics"
)

func get(t *testing.T, s *Server, path string) (int, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	b, _ := io.ReadAll(rec.Body)
	return rec.Code, string(b)
}

func server(base string) *Server {
	return &Server{
		Metrics: metrics.New(), Log: slog.New(slog.NewTextHandler(io.Discard, nil)), BasePath: base,
		Brand: Brand{URL: "https://brand.example", AppURL: "https://app.brand.example", BotURL: "https://t.me/example"},
	}
}

func TestHomeHasHeaderAndFooter(t *testing.T) {
	code, body := get(t, server(""), "/")
	if code != http.StatusOK {
		t.Fatal(code)
	}
	for _, want := range []string{"site-hdr", "site-ftr", `href="https://brand.example/"`, "داریفا", `href="/static/app.css?v="`, "https://t.me/example"} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q", want)
		}
	}
}

func TestAssetsAndBasePath(t *testing.T) {
	for _, path := range []string{"/usage/static/app.css", "/static/chart.js", "/usage/static/fonts/Vazirmatn-Regular.woff2"} {
		if code, _ := get(t, server("/usage"), path); code != http.StatusOK {
			t.Errorf("%s: %d", path, code)
		}
	}
	if _, body := get(t, server("/usage"), "/usage/"); !strings.Contains(body, `href="/usage/static/app.css?v="`) {
		t.Error("asset links ignore the base path")
	}
	if code, _ := get(t, server(""), "/static/"); code != http.StatusNotFound {
		t.Errorf("directory listing: %d", code)
	}
}

func TestMetricsOffByDefault(t *testing.T) {
	if code, _ := get(t, server(""), "/metrics"); code != http.StatusNotFound {
		t.Fatal(code)
	}
}

func TestChartTemplateRenders(t *testing.T) {
	rec := httptest.NewRecorder()
	s := server("/usage")
	s.render(rec, chartTpl, pageData{layout: s.layout(), Title: "ایرانسل", Data: `{"from":1}`, Ranges: []rangeLink{{Key: "7d", Label: "x", Active: true}}})
	body := rec.Body.String()
	for _, want := range []string{"site-ftr", `{"from":1}`, `src="/usage/static/chart.js?v="`, `id="c-day"`} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q", want)
		}
	}
}
