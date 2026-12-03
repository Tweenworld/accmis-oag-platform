package domain

import (
	"math"
	"time"
)

type TriageDecision struct {
	InitialState          string  `json:"initial_state"`
	IncidentAgeYears      float64 `json:"incident_age_years"`
	IsLimitationFlagged   bool    `json:"is_limitation_flagged"`
	RiskPriorityTier      string  `json:"risk_priority_tier"` // P0_CRITICAL, P1_HIGH, P2_STANDARD
	RequiresFeeTaxation   bool    `json:"requires_fee_taxation"`
}

// EvaluateJurisdictionAndTriage computes Cap 22 limitation age, High Court fee-taxation
// routing, and statutory SLA tier from the pleaded SOPPEC counts (R02, R24).
func EvaluateJurisdictionAndTriage(
	incidentDate time.Time,
	nowUTC time.Time,
	fraudConcealmentPleaded bool,
	soppecCodes []string,
) TriageDecision {
	ageYears := nowUTC.Sub(incidentDate).Hours() / (24.0 * 365.25)
	if ageYears < 0 {
		ageYears = 0
	}

	// Cap 22 s.4 (6-year bar) overridden by s.26 (fraud/concealment discovery)
	limitationFlagged := ageYears > 6.0 && !fraudConcealmentPleaded

	hasCritical := false
	hasOvercharging := false
	for _, code := range soppecCodes {
		switch code {
		case "WITHHOLDING_FUNDS", "NO_PRACTISING_CERT", "DISHONOURED_CHEQUE", "BREACH_UNDERTAKING":
			hasCritical = true
		case "OVERCHARGING":
			hasOvercharging = true
		}
	}

	priority := "P2_STANDARD"
	if hasCritical {
		priority = "P0_CRITICAL"
	} else if len(soppecCodes) > 1 {
		priority = "P1_HIGH"
	}

	// Pure billing/overcharging dispute without misconduct counts routes to HC Taxation first
	pureFeeDispute := hasOvercharging && len(soppecCodes) == 1
	initialState := "PRELIMINARY_INQUIRY"
	if pureFeeDispute {
		initialState = "AWAITING_HC_TAXATION"
	}

	return TriageDecision{
		InitialState:        initialState,
		IncidentAgeYears:    math.Round(ageYears*100) / 100,
		IsLimitationFlagged: limitationFlagged,
		RiskPriorityTier:    priority,
		RequiresFeeTaxation: pureFeeDispute,
	}
}
