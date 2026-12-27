package store

import (
	"math"
	"sort"
	"time"

	"github.com/erfan-272758/network_usage/internal/jalali"
)

// TehranMidnight returns 00:00 of t's Tehran calendar day.
func TehranMidnight(t time.Time) time.Time {
	l := t.In(jalali.Tehran)
	return time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, jalali.Tehran)
}

// Median of a slice (0 for empty).
func Median(vs []float64) float64 {
	if len(vs) == 0 {
		return 0
	}
	c := append([]float64(nil), vs...)
	sort.Float64s(c)
	n := len(c)
	if n%2 == 1 {
		return c[n/2]
	}
	return (c[n/2-1] + c[n/2]) / 2
}

// Tehran returns the display location.
func Tehran() *time.Location { return jalali.Tehran }

// Percentile (nearest-rank, q in [0,1]) of a slice (0 for empty).
func Percentile(vs []float64, q float64) float64 {
	if len(vs) == 0 {
		return 0
	}
	c := append([]float64(nil), vs...)
	sort.Float64s(c)
	i := int(math.Ceil(q*float64(len(c)))) - 1
	if i < 0 {
		i = 0
	}
	return c[i]
}
