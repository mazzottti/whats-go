package ui

import (
	"testing"
	"time"
)

func TestParseWhen(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.Local)
	start := time.Date(2026, 12, 20, 12, 0, 0, 0, time.Local)
	for _, c := range []struct {
		in   string
		day  time.Time
		want time.Time
		ok   bool
	}{
		{"20/12/2026 12:00", time.Time{}, start, true},
		{"20/12/26 12h", time.Time{}, start, true},
		{"20/12 às 12h00", time.Time{}, start, true},
		{"20/12/2026, 12:00", time.Time{}, start, true},
		{"01/01 9:05", time.Time{}, time.Date(2026, 1, 1, 9, 5, 0, 0, time.Local).AddDate(1, 0, 0), true}, // sem ano e já passou: ano que vem
		{"18:00", start, time.Date(2026, 12, 20, 18, 0, 0, 0, time.Local), true},
		{"18:00", time.Time{}, time.Time{}, false},
		{"20/12/2026", time.Time{}, time.Time{}, false},
		{"31/02/2027 12:00", time.Time{}, time.Time{}, false},
		{"20/13/2026 12:00", time.Time{}, time.Time{}, false},
		{"20/12/2026 25:00", time.Time{}, time.Time{}, false},
		{"20/12/2026 12:7", time.Time{}, time.Time{}, false},
		{"amanhã", time.Time{}, time.Time{}, false},
		{"", time.Time{}, time.Time{}, false},
	} {
		got, err := parseWhen(c.in, now, c.day)
		if (err == nil) != c.ok || (c.ok && !got.Equal(c.want)) {
			t.Errorf("parseWhen(%q) = %v, %v; quer %v ok=%v", c.in, got, err, c.want, c.ok)
		}
	}
}
