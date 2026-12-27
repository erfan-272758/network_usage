package telegram

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSendFallsBackToTextLinkWhenButtonURLRefused(t *testing.T) {
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(b))
		if len(bodies) == 1 {
			_, _ = w.Write([]byte(`{"ok":false,"error_code":400,"description":"Bad Request: wrong HTTP URL"}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":7}}`))
	}))
	defer srv.Close()
	c, err := New(srv.URL, "1:test", "")
	if err != nil {
		t.Fatal(err)
	}
	id, err := c.Send(context.Background(), 1, "hi", Inline([]Button{{Text: "chart", URL: "http://localhost:8080/u/x"}, {Text: "a", Data: "al:1"}}))
	if err != nil || id != 7 || len(bodies) != 2 {
		t.Fatalf("id=%d err=%v calls=%d", id, err, len(bodies))
	}
	if !strings.Contains(bodies[1], "chart: http://localhost:8080/u/x") || strings.Contains(bodies[1], `"url"`) || !strings.Contains(bodies[1], "al:1") {
		t.Fatalf("retry body: %s", bodies[1])
	}
}
