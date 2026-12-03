package domain

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

var (
	ErrInsufficientCommissionQuorum = errors.New("ERR_INSUFFICIENT_QUORUM: Advocates Act s.53(2) requires at least 3 distinct Commissioners")
	ErrInvalidCommissionResolution  = errors.New("ERR_INVALID_RESOLUTION: unrecognized Commission sitting order")
	ErrInvalidSuspensionDates       = errors.New("ERR_INVALID_SUSPENSION_DATES: effective_until must be after effective_from")
)

type GazetteNoticePayload struct {
	NoticeHeader    string `json:"notice_header"`
	StatutoryBasis  string `json:"statutory_basis"`
	AdvocateName    string `json:"advocate_name"`
	P105RollNumber  string `json:"p105_roll_number"`
	LawFirmName     string `json:"law_firm_name"`
	DTCCaseNumber   string `json:"dtc_case_number"`
	SanctionType    string `json:"sanction_type"`
	EffectiveFrom   string `json:"effective_from"`
	EffectiveUntil  string `json:"effective_until,omitempty"`
}

// ValidateGazetteNoticePayload validates the gazette notice payload including date ordering (N19).
func ValidateGazetteNoticePayload(p GazetteNoticePayload) error {
	if p.SanctionType == "SUSPENSION" && p.EffectiveUntil != "" {
		from, err := time.Parse("2006-01-02", p.EffectiveFrom)
		if err != nil {
			return fmt.Errorf("ERR_INVALID_EFFECTIVE_FROM: %w", err)
		}
		until, err := time.Parse("2006-01-02", p.EffectiveUntil)
		if err != nil {
			return fmt.Errorf("ERR_INVALID_EFFECTIVE_UNTIL: %w", err)
		}
		if !until.After(from) {
			return ErrInvalidSuspensionDates
		}
	}
	return nil
}

// ValidateCommissionQuorum enforces >=3 unique authenticated Commissioner subjects (R01).
func ValidateCommissionQuorum(commissionerSubs []string, resolutionType string) error {
	switch resolutionType {
	case "DISMISS_NO_PRIMA_FACIE", "REFER_TO_TRIBUNAL", "ISSUE_S53_ORDER", "APPROVE_SUA_SPONTE":
	default:
		return ErrInvalidCommissionResolution
	}

	seen := make(map[string]struct{}, len(commissionerSubs))
	for _, sub := range commissionerSubs {
		clean := strings.TrimSpace(sub)
		if clean != "" {
			seen[clean] = struct{}{}
		}
	}
	if len(seen) < 3 {
		return ErrInsufficientCommissionQuorum
	}
	return nil
}

// FormatKenyaGazetteNotice constructs the canonical Government Printer text block (R32).
func FormatKenyaGazetteNotice(p GazetteNoticePayload) string {
	actionVerb := "SUSPENDED FROM PRACTICE"
	if p.SanctionType == "STRIKE_OFF" {
		actionVerb = "STRUCK OFF THE ROLL OF ADVOCATES"
	}
	return fmt.Sprintf(
		"GAZETTE NOTICE — THE ADVOCATES ACT (Cap. 16)\n"+
			"IN THE MATTER OF %s (%s) OF %s\n"+
			"TAKE NOTICE that pursuant to orders of the Advocates Disciplinary Tribunal in %s, "+
			"the above-named Advocate has been %s effective %s.",
		strings.ToUpper(p.AdvocateName), p.P105RollNumber, p.LawFirmName, p.DTCCaseNumber, actionVerb, p.EffectiveFrom,
	)
}
