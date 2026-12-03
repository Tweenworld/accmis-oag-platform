package domain

import (
	"errors"
	"fmt"
	"strings"
)

var (
	ErrMissingGrantRef     = errors.New("ERR_MISSING_GRANT_REF: Grant of Letters of Administration or Probate reference required (Cap 160)")
	ErrMissingExecutorHash = errors.New("ERR_MISSING_EXECUTOR_HASH: legal representative identity hash is required")
	ErrAdvocateNotOrphaned = errors.New("ERR_ADVOCATE_NOT_ORPHANED: bulk receivership requires STRUCK_OFF, SUSPENDED, or DECEASED status")
)

type SuccessionSubstitutionInput struct {
	GrantType            string // PROBATE, LETTERS_OF_ADMINISTRATION, AD_COLLIGENDA_BONA
	CourtGrantReference  string // e.g. "HC SUCC CAUSE NO. E142 OF 2026"
	RepresentativeIDHash string
}

type OrphanedReceivershipPlan struct {
	MasterDocketRef string   `json:"master_docket_ref"`
	AdvocateP105    string   `json:"advocate_p105"`
	TriggerStatus   string   `json:"trigger_status"`
	ClusterType     string   `json:"cluster_type"`
	ImpactedRefs    []string `json:"impacted_refs"`
}

// ValidateEstateSubstitution enforces Cap 160 statutory proof before substituting
// an estate administrator into a pending financial complaint (R25).
func ValidateEstateSubstitution(in SuccessionSubstitutionInput) error {
	switch strings.ToUpper(strings.TrimSpace(in.GrantType)) {
	case "PROBATE", "LETTERS_OF_ADMINISTRATION", "AD_COLLIGENDA_BONA":
	default:
		return fmt.Errorf("ERR_INVALID_SUCCESSION_GRANT_TYPE: %q", in.GrantType)
	}
	if strings.TrimSpace(in.CourtGrantReference) == "" {
		return ErrMissingGrantRef
	}
	if len(strings.TrimSpace(in.RepresentativeIDHash)) != 64 {
		return ErrMissingExecutorHash
	}
	return nil
}

// BuildOrphanedReceivershipCluster groups all open complaints against a deceased,
// suspended, or struck-off advocate into a single Master Receivership Docket (R26).
func BuildOrphanedReceivershipCluster(
	year int,
	sequence int,
	advocateP105 string,
	lskStatus string,
	openAccRefs []string,
) (OrphanedReceivershipPlan, error) {
	switch lskStatus {
	case "STRUCK_OFF", "SUSPENDED", "DECEASED":
	default:
		return OrphanedReceivershipPlan{}, ErrAdvocateNotOrphaned
	}
	// N17: Validate year and sequence before constructing docket reference
	if year < 2000 || year > 2100 {
		return OrphanedReceivershipPlan{}, fmt.Errorf("ERR_INVALID_YEAR: year must be between 2000 and 2100")
	}
	if sequence < 0 || sequence > 999 {
		return OrphanedReceivershipPlan{}, fmt.Errorf("ERR_INVALID_SEQUENCE: sequence must be 0-999 (3-digit format)")
	}
	return OrphanedReceivershipPlan{
		MasterDocketRef: fmt.Sprintf("MASTER-ACC/%04d/%03d", year, sequence),
		AdvocateP105:    advocateP105,
		TriggerStatus:   lskStatus,
		ClusterType:     "ORPHANED_RECEIVERSHIP",
		ImpactedRefs:    openAccRefs,
	}, nil
}
