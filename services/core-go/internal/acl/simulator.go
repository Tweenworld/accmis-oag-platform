package acl

import "time"

type SimulatedAgencyEvent struct {
	EventID         string    `json:"event_id"`
	SourceAgency    string    `json:"source_agency"` // LSK_ROLL, JUDICIARY_HC, ECITIZEN_PAY
	EventType       string    `json:"event_type"`    // DT_SANCTION_ENFORCED, HC_S62_STAY_GRANTED, PAUPERIS_VOUCHER_ISSUED
	AdvocateP105    string    `json:"advocate_p105"`
	OrderReference  string    `json:"order_reference"`
	DispatchedAtUTC time.Time `json:"dispatched_at_utc"`
}

// BuildDemoAgencyEvent generates deterministic, realistic Kenyan agency payloads
// for live demonstration and circuit-breaker resilience testing (R03, R04, R21).
func BuildDemoAgencyEvent(eventType, p105, orderRef string) SimulatedAgencyEvent {
	agency := "LSK_ROLL"
	if eventType == "HC_S62_STAY_GRANTED" {
		agency = "JUDICIARY_HC"
	} else if eventType == "PAUPERIS_VOUCHER_ISSUED" {
		agency = "ECITIZEN_PAY"
	}

	return SimulatedAgencyEvent{
		EventID:         "SIM-" + time.Now().UTC().Format("20060102T150405Z"),
		SourceAgency:    agency,
		EventType:       eventType,
		AdvocateP105:    p105,
		OrderReference:  orderRef,
		DispatchedAtUTC: time.Now().UTC(),
	}
}
