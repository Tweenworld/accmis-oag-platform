package domain

import (
	"errors"
	"regexp"
	"strings"

	"github.com/shopspring/decimal"
)

var (
	ErrAmountFormat    = errors.New("ERR_AMOUNT_FORMAT")
	ErrAmountPrecision = errors.New("ERR_AMOUNT_PRECISION")
)

var (
	kesAmountShape  = regexp.MustCompile(`^\d{1,13}(\.\d+)?$`)
	kesAmountStrict = regexp.MustCompile(`^\d{1,13}(\.\d{1,2})?$`)
)

// ParseStrictKES parses a KES amount string for NUMERIC(15,2). More than two decimal places is
// rejected with ErrAmountPrecision rather than rounded; anything else malformed is ErrAmountFormat.
func ParseStrictKES(raw string) (decimal.Decimal, error) {
	value := strings.TrimSpace(raw)
	if !kesAmountShape.MatchString(value) {
		return decimal.Zero, ErrAmountFormat
	}
	if !kesAmountStrict.MatchString(value) {
		return decimal.Zero, ErrAmountPrecision
	}
	parsed, err := decimal.NewFromString(value)
	if err != nil {
		return decimal.Zero, ErrAmountFormat
	}
	return parsed, nil
}

// FormatKES renders a cent-exact amount with exactly two decimal places.
func FormatKES(amount decimal.Decimal) string {
	return amount.StringFixed(2)
}

// SchedulesEqual reports whether a client-supplied schedule matches the server schedule
// entry-for-entry. Client entries are parsed strictly; any malformed entry is a mismatch.
func SchedulesEqual(server []decimal.Decimal, client []string) bool {
	if len(server) != len(client) {
		return false
	}
	for i, raw := range client {
		parsed, err := ParseStrictKES(raw)
		if err != nil || !parsed.Equal(server[i]) {
			return false
		}
	}
	return true
}
