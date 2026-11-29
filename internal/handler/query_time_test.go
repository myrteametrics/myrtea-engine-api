package handler

import (
	"net/http"
	"net/url"
	"testing"
	"time"
)

func TestQueryParamToOptionalTime(t *testing.T) {
	paris := time.FixedZone("", 3600)
	accepted := map[string]time.Time{
		// Accepted before, same meaning
		"2026-01-05T08:30:00.000+01:00": time.Date(2026, 1, 5, 8, 30, 0, 0, paris),
		"2026-01-05T08:30:00.000Z":      time.Date(2026, 1, 5, 8, 30, 0, 0, time.UTC),
		"2026-01-05T08:30:00.120-05:00": time.Date(2026, 1, 5, 8, 30, 0, 120e6, time.FixedZone("", -5*3600)),
		// RFC3339 without or with other fractional seconds
		"2026-01-05T08:30:00Z":           time.Date(2026, 1, 5, 8, 30, 0, 0, time.UTC),
		"2026-01-05T08:30:00+01:00":      time.Date(2026, 1, 5, 8, 30, 0, 0, paris),
		"2026-01-05T08:30:00.5+01:00":    time.Date(2026, 1, 5, 8, 30, 0, 5e8, paris),
		"2026-01-05T08:30:00.123456789Z": time.Date(2026, 1, 5, 8, 30, 0, 123456789, time.UTC),
	}
	for value, expected := range accepted {
		req, _ := http.NewRequest("GET", "/x?time="+url.QueryEscape(value), nil)
		got, err := QueryParamToOptionalTime(req, "time", time.Time{})
		if err != nil || !got.Equal(expected) {
			t.Errorf("%s: got %v (%v), want %v", value, got, err, expected)
		}
	}

	for _, raw := range []string{"2026-01-05", "yesterday", "2026-01-05T08:30", "2026-01-05T08:30:00.000+01:00"} {
		// The last one is not escaped: its + is read as a space
		req, _ := http.NewRequest("GET", "/x?time="+raw, nil)
		if got, err := QueryParamToOptionalTime(req, "time", time.Time{}); err == nil {
			t.Errorf("%s: accepted as %v", raw, got)
		}
	}

	req, _ := http.NewRequest("GET", "/x", nil)
	fallback := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	if got, err := QueryParamToOptionalTime(req, "time", fallback); err != nil || !got.Equal(fallback) {
		t.Errorf("missing parameter: got %v (%v)", got, err)
	}

	req, _ = http.NewRequest("GET", "/x?referencedate="+url.QueryEscape("2026-01-05T08:30:00Z"), nil)
	if got, err := QueryParamToTime(req, "referencedate"); err != nil || !got.Equal(time.Date(2026, 1, 5, 8, 30, 0, 0, time.UTC)) {
		t.Errorf("QueryParamToTime: got %v (%v)", got, err)
	}
}
