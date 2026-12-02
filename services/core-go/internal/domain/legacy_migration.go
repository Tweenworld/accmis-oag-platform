package domain

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

var legacyQRRegex = regexp.MustCompile(`^ACC-LEG-\d{4}-\d{5}$`)

var ErrInvalidLegacyBarcode = errors.New("ERR_INVALID_LEGACY_BARCODE: barcode must match ACC-LEG-YYYY-NNNNN")

type LegacyRecordInput struct {
	LegacyRefNumber    string
	LegacyQRBarcode    string
	ComplainantName    string
	AdvocateP105       string
	ClaimedAmountKES   string
	HasScannedBundle   bool
}

type LegacyStagingPlan struct {
	TargetState        string `json:"target_state"` // REGISTERED if complete, LEGACY_STAGED if partial
	NormalizedBarcode  string `json:"normalized_barcode"`
	MissingFieldsCount int    `json:"missing_fields_count"`
}

// EvaluateLegacyMigrationWave classifies imported historical files into active
// REGISTERED dockets or LEGACY_STAGED queue items for physical scanner pairing (R16).
func EvaluateLegacyMigrationWave(in LegacyRecordInput) (LegacyStagingPlan, error) {
	barcode := strings.ToUpper(strings.TrimSpace(in.LegacyQRBarcode))
	if !legacyQRRegex.MatchString(barcode) {
		return LegacyStagingPlan{}, ErrInvalidLegacyBarcode
	}

	missing := 0
	if strings.TrimSpace(in.ComplainantName) == "" {
		missing++
	}
	if strings.TrimSpace(in.AdvocateP105) == "" {
		missing++
	}
	if !in.HasScannedBundle {
		missing++
	}

	state := "REGISTERED"
	if missing > 0 {
		state = "LEGACY_STAGED"
	}

	return LegacyStagingPlan{
		TargetState:        state,
		NormalizedBarcode:  barcode,
		MissingFieldsCount: missing,
	}, nil
}

// FormatLegacyQRBarcode generates deterministic physical folder sticker codes (R16).
func FormatLegacyQRBarcode(year int, seq int64) string {
	return fmt.Sprintf("ACC-LEG-%04d-%05d", year, seq)
}
