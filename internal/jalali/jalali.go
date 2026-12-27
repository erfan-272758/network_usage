// Package jalali converts Gregorian dates to the Persian (Jalali) calendar.
package jalali

import (
	"fmt"
	"time"
)

// Tehran is the display time zone for every user-facing date.
var Tehran = mustLoc("Asia/Tehran")

func mustLoc(n string) *time.Location {
	l, err := time.LoadLocation(n)
	if err != nil {
		return time.FixedZone("IRST", 3*3600+1800)
	}
	return l
}

// Date returns the Jalali year, month and day of t in Tehran time.
func Date(t time.Time) (int, int, int) {
	t = t.In(Tehran)
	return fromGregorian(t.Year(), int(t.Month()), t.Day())
}

// Format renders «۱۴۰۵/۰۹/۳۰».
func Format(t time.Time) string {
	y, m, d := Date(t)
	return fmt.Sprintf("%04d/%02d/%02d", y, m, d)
}

// Short renders «۰۹/۳۰».
func Short(t time.Time) string {
	_, m, d := Date(t)
	return fmt.Sprintf("%02d/%02d", m, d)
}

func fromGregorian(gy, gm, gd int) (int, int, int) {
	gdm := []int{0, 31, 59, 90, 120, 151, 181, 212, 243, 273, 304, 334}
	var gy2 int
	if gm > 2 {
		gy2 = gy + 1
	} else {
		gy2 = gy
	}
	days := 355666 + 365*gy + (gy2+3)/4 - (gy2+99)/100 + (gy2+399)/400 + gd + gdm[gm-1]
	jy := -1595 + 33*(days/12053)
	days %= 12053
	jy += 4 * (days / 1461)
	days %= 1461
	if days > 365 {
		jy += (days - 1) / 365
		days = (days - 1) % 365
	}
	var jm, jd int
	if days < 186 {
		jm = 1 + days/31
		jd = 1 + days%31
	} else {
		jm = 7 + (days-186)/30
		jd = 1 + (days-186)%30
	}
	return jy, jm, jd
}
