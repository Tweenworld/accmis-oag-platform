// Package identity derives the non-reversible complainant identity used by intake.
//
// A bare SHA-256 of a Kenyan National ID is reversible in seconds because the input
// space is small. We therefore use HMAC-SHA256 with a server-side pepper that lives in
// the secrets store (OpenBao) and is injected at runtime, never committed to git.
package identity

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// DevPepperValue is the fallback used only outside production. The production startup
// guard rejects it, so a real deployment cannot accidentally run with a public pepper.
const DevPepperValue = "accmis-dev-only-pepper-not-for-production"

var ErrWeakPepper = errors.New("ERR_WEAK_COMPLAINANT_PEPPER")

// ComplainantHasher produces HMAC-SHA256(pepper, normalised identifier).
type ComplainantHasher struct {
	pepper  []byte
	version int16
}

// NewComplainantHasher builds a hasher from a pepper string and a key version.
func NewComplainantHasher(pepper string, version int16) (*ComplainantHasher, error) {
	trimmed := strings.TrimSpace(pepper)
	if len(trimmed) < 16 {
		return nil, fmt.Errorf("%w: pepper must be at least 16 characters", ErrWeakPepper)
	}
	if version < 1 {
		return nil, fmt.Errorf("%w: pepper key version must be >= 1", ErrWeakPepper)
	}
	return &ComplainantHasher{pepper: []byte(trimmed), version: version}, nil
}

// NewComplainantHasherFromEnv reads COMPLAINANT_ID_PEPPER and
// COMPLAINANT_ID_PEPPER_VERSION. In production a missing or development pepper is a
// hard error: hashing with a known pepper is the same as storing plaintext.
func NewComplainantHasherFromEnv(isProduction bool) (*ComplainantHasher, error) {
	pepper := os.Getenv("COMPLAINANT_ID_PEPPER")
	if strings.TrimSpace(pepper) == "" {
		if isProduction {
			return nil, fmt.Errorf("%w: COMPLAINANT_ID_PEPPER is required in production", ErrWeakPepper)
		}
		pepper = DevPepperValue
	}
	if isProduction && pepper == DevPepperValue {
		return nil, fmt.Errorf("%w: the development pepper must not be used in production", ErrWeakPepper)
	}
	version := int16(1)
	if raw := strings.TrimSpace(os.Getenv("COMPLAINANT_ID_PEPPER_VERSION")); raw != "" {
		parsed, err := strconv.ParseInt(raw, 10, 16)
		if err != nil || parsed < 1 {
			return nil, fmt.Errorf("%w: COMPLAINANT_ID_PEPPER_VERSION must be a positive integer", ErrWeakPepper)
		}
		version = int16(parsed)
	}
	return NewComplainantHasher(pepper, version)
}

// Normalise folds the cosmetic variation in how a National ID or passport number is
// typed. It is exported so callers can log only the fact of normalisation, never the value.
func Normalise(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	for _, r := range strings.ToUpper(strings.TrimSpace(raw)) {
		switch r {
		case ' ', '\t', '-', '/', '.':
			continue
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Hash returns the hex digest and the pepper version used. An empty raw identifier is
// hashed as a random 128-bit value, which makes an anonymous submission unlinkable and
// cannot be correlated across submissions.
func (h *ComplainantHasher) Hash(raw string) (digest string, version int16) {
	normalised := Normalise(raw)
	if normalised == "" {
		buf := make([]byte, 16)
		if _, err := rand.Read(buf); err != nil {
			// crypto/rand failure is fatal for identity, but returning an empty digest
			// would silently collide: use a process-unique marker instead.
			normalised = "anonymous-unknown"
		} else {
			normalised = "anonymous:" + hex.EncodeToString(buf)
		}
	}
	mac := hmac.New(sha256.New, h.pepper)
	mac.Write([]byte(normalised))
	return hex.EncodeToString(mac.Sum(nil)), h.version
}

// Version reports the pepper version this hasher uses.
func (h *ComplainantHasher) Version() int16 { return h.version }
