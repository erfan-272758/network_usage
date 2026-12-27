// Package units converts operator-reported data amounts to megabytes and
// formats them for people.
package units

import (
	"fmt"
	"math"
	"strings"
)

// ToMB converts value expressed in the given unit label (English or Persian)
// to mebibyte-ish megabytes (1 GB = 1024 MB, matching what operators show).
// An empty unit is treated as defaultUnit.
func ToMB(value float64, unit, defaultUnit string) float64 {
	u := strings.ToLower(strings.TrimSpace(unit))
	if u == "" {
		u = strings.ToLower(defaultUnit)
	}
	switch {
	case strings.Contains(u, "tb"), strings.Contains(u, "ترا"):
		return value * 1024 * 1024
	case strings.Contains(u, "gb"), strings.Contains(u, "گیگ"), strings.Contains(u, "گیگا"):
		return value * 1024
	case strings.Contains(u, "mb"), strings.Contains(u, "مگ"):
		return value
	case strings.Contains(u, "kb"), strings.Contains(u, "کیلو"):
		return value / 1024
	case u == "b", u == "byte", u == "bytes", strings.Contains(u, "بایت"):
		return value / (1024 * 1024)
	default:
		return value
	}
}

// FA converts ASCII digits (and the decimal point) to Persian digits.
func FA(s string) string {
	r := strings.NewReplacer("0", "۰", "1", "۱", "2", "۲", "3", "۳", "4", "۴",
		"5", "۵", "6", "۶", "7", "۷", "8", "۸", "9", "۹", ".", "٫")
	return r.Replace(s)
}

// ASCIIDigits converts Persian and Arabic-Indic digits to ASCII.
func ASCIIDigits(s string) string {
	r := strings.NewReplacer("۰", "0", "۱", "1", "۲", "2", "۳", "3", "۴", "4",
		"۵", "5", "۶", "6", "۷", "7", "۸", "8", "۹", "9",
		"٠", "0", "١", "1", "٢", "2", "٣", "3", "٤", "4",
		"٥", "5", "٦", "6", "٧", "7", "٨", "8", "٩", "9",
		"٫", ".", "،", ".", ",", ".")
	return r.Replace(s)
}

// FormatMB renders a megabyte amount in Persian, e.g. «۱٫۵ گیگابایت».
func FormatMB(mb float64) string {
	neg := mb < 0
	mb = math.Abs(mb)
	var s string
	switch {
	case mb >= 1024:
		s = FA(trim(fmt.Sprintf("%.2f", mb/1024))) + " گیگابایت"
	default:
		s = FA(fmt.Sprintf("%.0f", mb)) + " مگابایت"
	}
	if neg {
		return "−" + s
	}
	return s
}

func trim(s string) string {
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	return s
}
