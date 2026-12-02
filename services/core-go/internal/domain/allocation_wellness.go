package domain

import (
	"errors"
	"time"

	"github.com/google/uuid"
)

var (
	ErrOfficerConflicted      = errors.New("ERR_OFFICER_CONFLICTED: officer holds a declared CoI with respondent advocate or law firm")
	ErrTraumaCapExceeded      = errors.New("ERR_TRAUMA_CAP_EXCEEDED: officer has reached maximum active high-distress trauma caseload")
	ErrOfficerInactive        = errors.New("ERR_OFFICER_INACTIVE: officer is not active")
	ErrCoIAttestationRequired = errors.New("COI_ATTESTATION_REQUIRED: digital non-conflict attestation must be signed before editing case")
)

type OfficerAllocationProfile struct {
	OfficerID               uuid.UUID
	RoleCode                string
	OfficeRegionID          string
	ActiveTraumaCasesCount  int
	MaxTraumaCap            int
	IsActive                bool
	ConflictedAdvocateIDs   map[uuid.UUID]bool
	ConflictedLawFirmRegNos map[string]bool
}

type CaseAllocationTarget struct {
	RespondentAdvocateID *uuid.UUID
	LawFirmRegNo         string
	OfficeRegionID       string
	IsHighDistressCase   bool
}

// ValidateOfficerAllocation enforces CoI graph exclusions and Vicarious Trauma caps (R31).
func ValidateOfficerAllocation(officer OfficerAllocationProfile, target CaseAllocationTarget) error {
	if !officer.IsActive {
		return ErrOfficerInactive
	}
	if target.RespondentAdvocateID != nil && officer.ConflictedAdvocateIDs[*target.RespondentAdvocateID] {
		return ErrOfficerConflicted
	}
	if target.LawFirmRegNo != "" && officer.ConflictedLawFirmRegNos[target.LawFirmRegNo] {
		return ErrOfficerConflicted
	}
	if target.IsHighDistressCase && officer.ActiveTraumaCasesCount >= officer.MaxTraumaCap {
		return ErrTraumaCapExceeded
	}
	return nil
}

// RequireCoIAttestationSigned blocks State Counsel file edits until the non-conflict
// declaration timestamp is persisted on the complaint record (R31).
func RequireCoIAttestationSigned(attestedAt *time.Time) error {
	if attestedAt == nil || attestedAt.IsZero() {
		return ErrCoIAttestationRequired
	}
	return nil
}
