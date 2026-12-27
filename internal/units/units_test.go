package units

import "testing"

func TestFormat(t *testing.T) {
	if got := FormatMB(1536); got != "۱٫۵ گیگابایت" {
		t.Errorf("got %q", got)
	}
	if got := FormatMB(250); got != "۲۵۰ مگابایت" {
		t.Errorf("got %q", got)
	}
	if got := ToMB(2, "GB", "MB"); got != 2048 {
		t.Errorf("got %v", got)
	}
	if got := ASCIIDigits("۱٫۵"); got != "1.5" {
		t.Errorf("got %q", got)
	}
}

func TestBidi(t *testing.T) {
	if got := Iso("180Days 300GB"); got != "\u2068180Days 300GB\u2069" {
		t.Errorf("iso: %q", got)
	}
	in := "📶 همراه اول\n• " + Iso("Internet") + ": ۷۳ مگابایت\nconnect timeout\n\n"
	want := "\u200F📶 همراه اول\n\u200F• " + Iso("Internet") + ": ۷۳ مگابایت\nconnect timeout\n\n"
	if got := RTLLines(in); got != want {
		t.Errorf("rtl lines:\n got %q\nwant %q", got, want)
	}
	if RTLLines(RTLLines(in)) != want {
		t.Error("RTLLines must be idempotent")
	}
}
