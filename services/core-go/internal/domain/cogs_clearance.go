package domain

import "accmis-oag-platform/core-go/internal/db/sqlcgen"

type CoGSStatus string

const (
	CoGSApproved      CoGSStatus = "APPROVED"
	CoGSPendingReview CoGSStatus = "PENDING_REVIEW"
	CoGSDenied        CoGSStatus = "DENIED"
)

type CoGSClearanceDecision struct {
	Status           CoGSStatus `json:"status"`
	DenialReasonCode string     `json:"denial_reason_code,omitempty"`
	Rationale        string     `json:"rationale"`
}

// AdjudicateCoGS evaluates the 4-factor Constitution Art. 47 clearance matrix (R09, R21).
func AdjudicateCoGS(f sqlcgen.GetAdvocateCoGSClearanceFactsRow) CoGSClearanceDecision {
	if f.HasEnforcedSanction {
		return CoGSClearanceDecision{
			Status:           CoGSDenied,
			DenialReasonCode: "ACTIVE_DT_SANCTION",
			Rationale:        "Denied under Advocates Act Cap 16: active Disciplinary Tribunal suspension or strike-off with no High Court s.62 stay.",
		}
	}
	if f.LskPractisingStatus != "ACTIVE" {
		return CoGSClearanceDecision{
			Status:           CoGSDenied,
			DenialReasonCode: "LSK_ROLL_INACTIVE",
			Rationale:        "Denied: advocate does not hold an active current-year LSK Practising Certificate.",
		}
	}
	if f.HasUnansweredS53Contempt {
		return CoGSClearanceDecision{
			Status:           CoGSDenied,
			DenialReasonCode: "UNANSWERED_S53_CONTEMPT",
			Rationale:        "Denied: advocate is in statutory default of a Section 53 Notice to Respond.",
		}
	}
	if f.HasPendingTribunalProsecution {
		return CoGSClearanceDecision{
			Status:    CoGSPendingReview,
			Rationale: "Routed to Senior State Counsel: pending Tribunal prosecution requires manual clearance review.",
		}
	}
	return CoGSClearanceDecision{
		Status:    CoGSApproved,
		Rationale: "Cleared under Constitution Art. 47: active LSK Roll status, zero enforced sanctions, and zero statutory defaults.",
	}
}

