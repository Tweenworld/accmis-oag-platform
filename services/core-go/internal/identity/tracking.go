package identity

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/google/uuid"
)

// DevTrackingCodeKey is the fallback used only outside production.
const DevTrackingCodeKey = "accmis-dev-only-tracking-code-key-not-for-prod-32b"

// ErrWeakTrackingKey is returned when TRACKING_CODE_KEY is missing, too short, or a dev default in production.
var ErrWeakTrackingKey = errors.New("ERR_WEAK_TRACKING_CODE_KEY")

// 31-character alphabet without look-alike characters (no 0/O, 1/I/L).
// 10 characters gives 31^10 (~49.54 bits) of entropy.
const trackingAlphabet = "23456789ABCDEFGHJKMNPQRSTUVWXYZ"
const trackingCodeLen = 10

// TrackingCodeDeriver derives deterministic, non-stored public tracking codes via HMAC-SHA256.
type TrackingCodeDeriver struct {
	key     []byte
	version int16
}

// NewTrackingCodeDeriver builds a deriver from a >=32-byte key and positive key version.
func NewTrackingCodeDeriver(key string, version int16) (*TrackingCodeDeriver, error) {
	trimmed := strings.TrimSpace(key)
	if len(trimmed) < 32 {
		return nil, fmt.Errorf("%w: TRACKING_CODE_KEY must be at least 32 bytes", ErrWeakTrackingKey)
	}
	if version < 1 {
		return nil, fmt.Errorf("%w: tracking key version must be >= 1", ErrWeakTrackingKey)
	}
	return &TrackingCodeDeriver{key: []byte(trimmed), version: version}, nil
}

// NewTrackingCodeDeriverFromEnv reads TRACKING_CODE_KEY and TRACKING_CODE_KEY_VERSION.
// In production a missing, short, or development key is a hard startup error.
func NewTrackingCodeDeriverFromEnv(isProduction bool) (*TrackingCodeDeriver, error) {
	key := os.Getenv("TRACKING_CODE_KEY")
	if strings.TrimSpace(key) == "" {
		if isProduction {
			return nil, fmt.Errorf("%w: TRACKING_CODE_KEY is required in production", ErrWeakTrackingKey)
		}
		key = DevTrackingCodeKey
	}
	if isProduction && strings.TrimSpace(key) == DevTrackingCodeKey {
		return nil, fmt.Errorf("%w: the development tracking key must not be used in production", ErrWeakTrackingKey)
	}
	version := int16(1)
	if raw := strings.TrimSpace(os.Getenv("TRACKING_CODE_KEY_VERSION")); raw != "" {
		parsed, err := strconv.ParseInt(raw, 10, 16)
		if err != nil || parsed < 1 {
			return nil, fmt.Errorf("%w: TRACKING_CODE_KEY_VERSION must be a positive integer", ErrWeakTrackingKey)
		}
		version = int16(parsed)
	}
	return NewTrackingCodeDeriver(key, version)
}

// Version returns the configured tracking key version.
func (d *TrackingCodeDeriver) Version() int16 {
	return d.version
}

// RawCode computes the unformatted 10-character tracking code for a complaint ID.
func (d *TrackingCodeDeriver) RawCode(complaintID uuid.UUID) string {
	mac := hmac.New(sha256.New, d.key)
	mac.Write([]byte(complaintID.String()))
	sum := mac.Sum(nil)

	// Extract 64 bits and encode 10 base-31 digits (~49.54 bits).
	val := binary.BigEndian.Uint64(sum[:8])
	var buf [trackingCodeLen]byte
	base := uint64(len(trackingAlphabet))
	for i := trackingCodeLen - 1; i >= 0; i-- {
		buf[i] = trackingAlphabet[val%base]
		val /= base
	}
	return string(buf[:])
}

// Code returns the grouped display form (e.g. K7M2-9QXD-4H).
func (d *TrackingCodeDeriver) Code(complaintID uuid.UUID) string {
	raw := d.RawCode(complaintID)
	return raw[0:4] + "-" + raw[4:8] + "-" + raw[8:10]
}

// NormaliseTrackingCode strips hyphens/spaces and uppercases user input.
func NormaliseTrackingCode(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	for _, r := range strings.ToUpper(strings.TrimSpace(raw)) {
		if r == '-' || r == ' ' || r == '\t' {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// Verify compares a user-supplied tracking code against the derived code in constant time.
func (d *TrackingCodeDeriver) Verify(complaintID uuid.UUID, supplied string) bool {
	expected := d.RawCode(complaintID)
	actual := NormaliseTrackingCode(supplied)
	if len(actual) != len(expected) {
		// Still run hmac.Equal over equal-length slices so timing is uniform.
		_ = hmac.Equal([]byte(expected), []byte(expected))
		return false
	}
	return hmac.Equal([]byte(expected), []byte(actual))
}
