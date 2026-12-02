package acl

import (
	"context"
	"encoding/json"
	"fmt"
)

type IntegrationMode string

const (
	ModeRealtimeREST    IntegrationMode = "MODE_1_REALTIME_REST"
	ModeBatchSFTP       IntegrationMode = "MODE_2_BATCH_SFTP"
	ModeLiaisonPortal   IntegrationMode = "MODE_3_LIAISON_PORTAL"
)

type AgencyDispatchEnvelope struct {
	TargetAgency    string          `json:"target_agency"`
	Mode            IntegrationMode `json:"mode"`
	IdempotencyKey  string          `json:"idempotency_key"`
	CanonicalJSON   []byte          `json:"canonical_json"`
}

// DispatchToExternalAgency routes canonical domain events through the appropriate
// 3-Mode ACL adapter wrapped by ResilientAgencyGateway (R03, R04).
func DispatchToExternalAgency(
	ctx context.Context,
	gw *ResilientAgencyGateway,
	env AgencyDispatchEnvelope,
	transportFn func(ctx context.Context, payload []byte) error,
) error {
	if !json.Valid(env.CanonicalJSON) {
		return fmt.Errorf("ERR_INVALID_ACL_PAYLOAD: malformed JSON for agency %s", env.TargetAgency)
	}
	return gw.ExecuteOutbound(ctx, env.TargetAgency, env.IdempotencyKey, env.CanonicalJSON, transportFn)
}
