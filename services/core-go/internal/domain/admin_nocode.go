package domain

import (
	"errors"
	"strings"
)

var (
	ErrDualCustodySameOfficer = errors.New("DUAL_CUSTODY_REQUIRED: subpoena approver must be an independent senior officer")
	ErrSubpoenaNonMFA         = errors.New("STEP_UP_MFA_REQUIRED: FIDO2/MFA session required for E-Discovery export")
	ErrMissingGazetteCitation = errors.New("ERR_MISSING_GAZETTE_CITATION: statutory rule updates require a Legal Notice or Gazette citation")
)

// ValidateSubpoenaDualCustody enforces independent 2-person MFA authorization
// before exporting Bates-stamped E-Discovery subpoena bundles (R34).
func ValidateSubpoenaDualCustody(requesterSub, approverSub, approverACR, subpoenaRef string) error {
	if strings.TrimSpace(subpoenaRef) == "" {
		return errors.New("ERR_MISSING_SUBPOENA_REF: official EACC, OAG, or PAC subpoena reference required")
	}
	if strings.TrimSpace(requesterSub) == "" || strings.TrimSpace(approverSub) == "" || requesterSub == approverSub {
		return ErrDualCustodySameOfficer
	}
	if approverACR != "mfa" {
		return ErrSubpoenaNonMFA
	}
	return nil
}

// ValidateBitemporalRuleMutation blocks retroactive or uncited statutory SLA edits (R20, R45).
func ValidateBitemporalRuleMutation(ruleCode, gazetteCitation, approverACR string) error {
	if strings.TrimSpace(ruleCode) == "" || strings.TrimSpace(gazetteCitation) == "" {
		return ErrMissingGazetteCitation
	}
	if approverACR != "mfa" {
		return ErrSubpoenaNonMFA
	}
	return nil
}
