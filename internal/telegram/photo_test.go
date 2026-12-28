package telegram

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSendPhoto(t *testing.T) {
	var path, caption, markup string
	var size int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		caption, markup = r.FormValue("caption"), r.FormValue("reply_markup")
		if f, _, err := r.FormFile("photo"); err == nil {
			b, _ := io.ReadAll(f)
			size = len(b)
		}
		_, _ = w.Write([]byte(`{"ok":true,"result":{}}`))
	}))
	defer srv.Close()
	c, err := New(srv.URL, "t", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.SendPhoto(context.Background(), 1, []byte("abc"), "سلام", Inline([]Button{{Text: "x", Data: "op:mci"}})); err != nil {
		t.Fatal(err)
	}
	if path != "/bott/sendPhoto" || size != 3 || !strings.Contains(caption, "سلام") || !strings.Contains(markup, "op:mci") {
		t.Fatalf("path=%q size=%d caption=%q markup=%q", path, size, caption, markup)
	}
}
