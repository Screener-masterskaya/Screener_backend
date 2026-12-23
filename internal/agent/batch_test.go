package agent

import (
	"testing"
	"time"
)

func TestFormatQuarter(t *testing.T) {
	tests := []struct {
		name string
		from time.Time
		to   time.Time
		want string
	}{
		{
			name: "exact Q1",
			from: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
			to:   time.Date(2026, 3, 31, 0, 0, 0, 0, time.UTC),
			want: "2026-Q1",
		},
		{
			name: "exact Q3",
			from: time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC),
			to:   time.Date(2026, 9, 30, 0, 0, 0, 0, time.UTC),
			want: "2026-Q3",
		},
		{
			name: "arbitrary date range returns nil",
			from: time.Date(2026, 7, 5, 0, 0, 0, 0, time.UTC),
			to:   time.Date(2026, 9, 30, 0, 0, 0, 0, time.UTC),
			want: "",
		},
		{
			name: "two quarters span returns nil",
			from: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
			to:   time.Date(2026, 6, 30, 0, 0, 0, 0, time.UTC),
			want: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := FormatQuarter(tt.from, tt.to)
			if tt.want == "" {
				if got != nil {
					t.Fatalf("FormatQuarter() = %q, want nil", *got)
				}
				return
			}
			if got == nil || *got != tt.want {
				t.Fatalf("FormatQuarter() = %v, want %q", got, tt.want)
			}
		})
	}
}

func TestIsValidSourceURL(t *testing.T) {
	valid := []string{
		"https://github.com/org/repo/pull/123",
		"http://jira.internal.local/browse/BILL-77",
	}
	for _, raw := range valid {
		if !isValidSourceURL(raw) {
			t.Errorf("isValidSourceURL(%q) = false, want true", raw)
		}
	}

	invalid := []string{
		"",
		"not a url",
		"/relative/path",
		"https://github.com/with space",
		" https://github.com/leading-space",
	}
	for _, raw := range invalid {
		if isValidSourceURL(raw) {
			t.Errorf("isValidSourceURL(%q) = true, want false", raw)
		}
	}
}
