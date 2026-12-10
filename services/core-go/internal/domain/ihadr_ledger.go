package domain

import (
	"errors"
	"fmt"
	"strings"

	"github.com/shopspring/decimal"
)

var (
	ErrInvalidCurrencyAmount = errors.New("ERR_INVALID_CURRENCY_AMOUNT: amount must be > 0.00")
	ErrMissingTxReference    = errors.New("ERR_MISSING_TX_REFERENCE: non-custodial M-Pesa/RTGS reference required")
	ErrOverRecoveryExceeded  = errors.New("ERR_OVER_RECOVERY_EXCEEDED: verified credits exceed total agreed liability")
	ErrInvalidCurrency       = errors.New("ERR_INVALID_CURRENCY: supported currencies are KES, USD, GBP, EUR")
)

var supportedCurrencies = map[string]bool{
	"KES": true,
	"USD": true,
	"GBP": true,
	"EUR": true,
}

type LedgerEntryInput struct {
	EntryType           string
	OriginalCurrency    string
	OriginalAmount      decimal.Decimal
	CBKExchangeRate     decimal.Decimal
	ExternalTxRef       string
	ComplainantVerified bool
}

type ComputedLedgerLine struct {
	EntryType         string
	OriginalCurrency  string
	OriginalAmount    decimal.Decimal
	CBKExchangeRate   decimal.Decimal
	KESEquivalent     decimal.Decimal
	CountsAsRecovered bool
}

// ComputeNonCustodialLedgerEntry applies CBK/PFM Act 2012 commercial half-up rounding
// and enforces bilateral confirmation rules before crediting KES recovered (R17, R23).
func ComputeNonCustodialLedgerEntry(in LedgerEntryInput, totalLiabilityKES, priorCreditedKES decimal.Decimal) (ComputedLedgerLine, error) {
	if !in.OriginalAmount.GreaterThan(decimal.Zero) {
		return ComputedLedgerLine{}, ErrInvalidCurrencyAmount
	}

	ccy := strings.ToUpper(strings.TrimSpace(in.OriginalCurrency))
	if !supportedCurrencies[ccy] {
		return ComputedLedgerLine{}, ErrInvalidCurrency
	}

	rate := in.CBKExchangeRate
	if ccy == "KES" {
		rate = decimal.NewFromInt(1)
	} else if !rate.GreaterThan(decimal.Zero) {
		return ComputedLedgerLine{}, fmt.Errorf("ERR_MISSING_CBK_RATE: positive CBK rate required for %s", ccy)
	}

	if in.EntryType == "INSTALLMENT_VERIFIED" && strings.TrimSpace(in.ExternalTxRef) == "" {
		return ComputedLedgerLine{}, ErrMissingTxReference
	}

	// Standard commercial half-up rounding matching CBK & KRA accounting standards
	kesEq := in.OriginalAmount.Mul(rate).Round(2)
	countsAsRecovered := in.EntryType == "INSTALLMENT_VERIFIED" && in.ComplainantVerified

	// Prevent accidental double-crediting beyond total agreed principal + interest
	if (countsAsRecovered || in.EntryType == "COURT_OFFSET") && totalLiabilityKES.GreaterThan(decimal.Zero) {
		if priorCreditedKES.Add(kesEq).GreaterThan(totalLiabilityKES) {
			return ComputedLedgerLine{}, ErrOverRecoveryExceeded
		}
	}

	return ComputedLedgerLine{
		EntryType:         in.EntryType,
		OriginalCurrency:  ccy,
		OriginalAmount:    in.OriginalAmount.Round(2),
		CBKExchangeRate:   rate.Round(6),
		KESEquivalent:     kesEq,
		CountsAsRecovered: countsAsRecovered,
	}, nil
}

// GenerateSafeHarborSchedule splits an agreed principal into N cent-exact monthly
// installments with remainder absorption on the final payment (R19).
func GenerateSafeHarborSchedule(totalPrincipalKES decimal.Decimal, months int) ([]decimal.Decimal, error) {
	return GenerateSafeHarborScheduleInRange(totalPrincipalKES, months, 1, 36)
}

// GenerateSafeHarborScheduleInRange is GenerateSafeHarborSchedule with the allowed month range
// supplied by the caller (the advocate reply reads it from SAFE_HARBOR_MONTHS_RANGE).
func GenerateSafeHarborScheduleInRange(totalPrincipalKES decimal.Decimal, months, minMonths, maxMonths int) ([]decimal.Decimal, error) {
	if minMonths < 1 || maxMonths < minMonths {
		return nil, fmt.Errorf("ERR_INVALID_INSTALLMENT_PLAN: invalid month range %d..%d", minMonths, maxMonths)
	}
	if !totalPrincipalKES.GreaterThan(decimal.Zero) || months < minMonths || months > maxMonths {
		return nil, fmt.Errorf("ERR_INVALID_INSTALLMENT_PLAN: principal must be >0 and months %d..%d", minMonths, maxMonths)
	}

	// N16: Reject principals that are not whole cents (exactly 2 decimal places)
	if totalPrincipalKES.Mul(decimal.NewFromInt(100)).Truncate(0).Cmp(totalPrincipalKES.Mul(decimal.NewFromInt(100))) != 0 {
		return nil, fmt.Errorf("ERR_INVALID_INSTALLMENT_PLAN: principal must be whole cents (exactly 2 decimal places)")
	}

	n := decimal.NewFromInt(int64(months))
	base := totalPrincipalKES.Div(n).Truncate(2)
	schedule := make([]decimal.Decimal, months)

	allocated := decimal.Zero
	for i := 0; i < months-1; i++ {
		schedule[i] = base
		allocated = allocated.Add(base)
	}
	schedule[months-1] = totalPrincipalKES.Sub(allocated).Round(2)
	return schedule, nil
}
