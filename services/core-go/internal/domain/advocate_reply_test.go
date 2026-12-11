package domain

import (
	"errors"
	"testing"

	"github.com/shopspring/decimal"
)

func TestParseStrictKES(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		input   string
		want    string
		wantErr error
	}{
		{name: "whole shillings", input: "100", want: "100"},
		{name: "two decimal places", input: "100.50", want: "100.5"},
		{name: "one decimal place", input: "100.5", want: "100.5"},
		{name: "surrounding whitespace", input: "  24794270.00  ", want: "24794270"},
		{name: "zero", input: "0.00", want: "0"},
		{name: "empty", input: "", wantErr: ErrAmountFormat},
		{name: "negative", input: "-1.00", wantErr: ErrAmountFormat},
		{name: "thousands separator", input: "1,000.00", wantErr: ErrAmountFormat},
		{name: "currency prefix", input: "KES 100.00", wantErr: ErrAmountFormat},
		{name: "three decimal places", input: "1.005", wantErr: ErrAmountPrecision},
		{name: "four decimal places", input: "1.0001", wantErr: ErrAmountPrecision},
		{name: "too many integer digits", input: "12345678901234", wantErr: ErrAmountFormat},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, err := ParseStrictKES(tc.input)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("ParseStrictKES(%q) error = %v, want %v", tc.input, err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseStrictKES(%q) unexpected error: %v", tc.input, err)
			}
			if got.String() != tc.want {
				t.Fatalf("ParseStrictKES(%q) = %q, want %q", tc.input, got.String(), tc.want)
			}
		})
	}
}

func TestFormatKESIsCentExact(t *testing.T) {
	t.Parallel()

	cases := []struct {
		input string
		want  string
	}{
		{input: "24794270", want: "24794270.00"},
		{input: "0", want: "0.00"},
		{input: "0.1", want: "0.10"},
		{input: "33.33", want: "33.33"},
	}

	for _, tc := range cases {
		amount := decimal.RequireFromString(tc.input)
		if got := FormatKES(amount); got != tc.want {
			t.Fatalf("FormatKES(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestSchedulesEqual(t *testing.T) {
	t.Parallel()

	server := []decimal.Decimal{
		decimal.RequireFromString("33.33"),
		decimal.RequireFromString("33.33"),
		decimal.RequireFromString("33.34"),
	}

	cases := []struct {
		name   string
		client []string
		want   bool
	}{
		{name: "matching schedule", client: []string{"33.33", "33.33", "33.34"}, want: true},
		{name: "three-decimal zero padding rejected", client: []string{"33.330", "33.33", "33.34"}, want: false},
		{name: "wrong length", client: []string{"100.00"}, want: false},
		{name: "different amount", client: []string{"33.33", "33.33", "33.35"}, want: false},
		{name: "malformed entry", client: []string{"33.33", "33.33", "nope"}, want: false},
		{name: "three decimal places", client: []string{"33.33", "33.33", "33.340"}, want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := SchedulesEqual(server, tc.client); got != tc.want {
				t.Fatalf("SchedulesEqual(%v) = %v, want %v", tc.client, got, tc.want)
			}
		})
	}
}

func TestGenerateSafeHarborScheduleInRange(t *testing.T) {
	t.Parallel()

	t.Run("remainder lands on final installment", func(t *testing.T) {
		t.Parallel()

		schedule, err := GenerateSafeHarborScheduleInRange(decimal.RequireFromString("100.00"), 3, 1, 12)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		want := []string{"33.33", "33.33", "33.34"}
		if len(schedule) != len(want) {
			t.Fatalf("got %d installments, want %d", len(schedule), len(want))
		}
		total := decimal.Zero
		for i, installment := range schedule {
			if installment.StringFixed(2) != want[i] {
				t.Fatalf("installment %d = %s, want %s", i, installment.StringFixed(2), want[i])
			}
			total = total.Add(installment)
		}
		if total.StringFixed(2) != "100.00" {
			t.Fatalf("schedule total = %s, want 100.00", total.StringFixed(2))
		}
	})

	t.Run("single month carries the whole principal", func(t *testing.T) {
		t.Parallel()

		schedule, err := GenerateSafeHarborScheduleInRange(decimal.RequireFromString("1.00"), 1, 1, 12)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(schedule) != 1 || schedule[0].StringFixed(2) != "1.00" {
			t.Fatalf("schedule = %v, want [1.00]", schedule)
		}
	})

	errorCases := []struct {
		name   string
		total  string
		months int
		min    int
		max    int
	}{
		{name: "zero principal", total: "0.00", months: 3, min: 1, max: 12},
		{name: "negative principal", total: "-10.00", months: 3, min: 1, max: 12},
		{name: "months below range", total: "100.00", months: 0, min: 1, max: 12},
		{name: "months above range", total: "100.00", months: 13, min: 1, max: 12},
		{name: "invalid month range", total: "100.00", months: 3, min: 0, max: 12},
		{name: "inverted month range", total: "100.00", months: 3, min: 12, max: 1},
		{name: "sub-cent principal", total: "100.001", months: 3, min: 1, max: 12},
	}

	for _, tc := range errorCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if _, err := GenerateSafeHarborScheduleInRange(decimal.RequireFromString(tc.total), tc.months, tc.min, tc.max); err == nil {
				t.Fatalf("expected error for total=%s months=%d range=%d..%d", tc.total, tc.months, tc.min, tc.max)
			}
		})
	}
}
