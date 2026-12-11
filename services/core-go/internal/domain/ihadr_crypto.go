package domain

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

const (
	LocalFallbackKeyVersion = "local-fallback-v1"
	openBaoKeyVersionPrefix = "openbao-transit:"
)

var (
	ErrTransitRequiredInProd = errors.New("openbao transit (OPENBAO_ADDR and OPENBAO_TOKEN) is required when ENV=production")
	ErrNoIHADRKeyWrapper     = errors.New("neither OpenBao Transit nor non-production IHADR_WRAP_KEY is configured")
	ErrNoteDecryptFailed     = errors.New("ihadr note decryption failed")
)

// IHADRKeyWrapper wraps and unwraps per-note 256-bit data encryption keys (DEKs).
type IHADRKeyWrapper interface {
	Wrap(ctx context.Context, dek []byte) (wrapped string, keyVersion string, err error)
	Unwrap(ctx context.Context, wrapped string, keyVersion string) ([]byte, error)
}

// BuildIHADRAAD constructs length-prefixed associated data from
// (complaintID, noteID, createdBySub, keyVersion). Length-prefixing prevents
// delimiter-collision ambiguity that a `|`-joined string would allow.
func BuildIHADRAAD(complaintID, noteID, createdBySub, keyVersion string) []byte {
	fields := []string{complaintID, noteID, createdBySub, keyVersion}
	total := 0
	for _, f := range fields {
		total += 4 + len(f)
	}
	buf := make([]byte, 0, total)
	var lenBuf [4]byte
	for _, f := range fields {
		binary.BigEndian.PutUint32(lenBuf[:], uint32(len(f)))
		buf = append(buf, lenBuf[:]...)
		buf = append(buf, f...)
	}
	return buf
}

// AADSHA256Hex returns the lowercase SHA-256 hex digest of the encoded AAD.
func AADSHA256Hex(aad []byte) string {
	sum := sha256.Sum256(aad)
	return hex.EncodeToString(sum[:])
}

// SealedIHADRNote holds the envelope-encrypted columns persisted to ihadr_mediation_notes.
type SealedIHADRNote struct {
	WrappedDEK string
	KeyVersion string
	Nonce      []byte
	Ciphertext []byte
	AADSHA256  string
}

// SealIHADRNote generates a fresh 256-bit DEK, wraps it via wrapper, builds
// length-prefixed AAD, and encrypts plaintext with AES-256-GCM and a random 96-bit nonce.
func SealIHADRNote(ctx context.Context, wrapper IHADRKeyWrapper, complaintID, noteID, createdBySub string, plaintext []byte) (SealedIHADRNote, error) {
	if wrapper == nil {
		return SealedIHADRNote{}, ErrNoIHADRKeyWrapper
	}
	dek := make([]byte, 32)
	if _, err := rand.Read(dek); err != nil {
		return SealedIHADRNote{}, fmt.Errorf("generate note dek: %w", err)
	}
	defer clear(dek)

	wrapped, keyVersion, err := wrapper.Wrap(ctx, dek)
	if err != nil {
		return SealedIHADRNote{}, fmt.Errorf("wrap note dek: %w", err)
	}
	if strings.TrimSpace(keyVersion) == "" || strings.TrimSpace(wrapped) == "" {
		return SealedIHADRNote{}, errors.New("key wrapper returned empty key_version or wrapped_dek")
	}

	aad := BuildIHADRAAD(complaintID, noteID, createdBySub, keyVersion)
	aadHash := AADSHA256Hex(aad)

	block, err := aes.NewCipher(dek)
	if err != nil {
		return SealedIHADRNote{}, fmt.Errorf("aes cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return SealedIHADRNote{}, fmt.Errorf("aes-gcm: %w", err)
	}
	nonce := make([]byte, gcm.NonceSize()) // 12 bytes = 96 bits
	if _, err := rand.Read(nonce); err != nil {
		return SealedIHADRNote{}, fmt.Errorf("generate nonce: %w", err)
	}
	ct := gcm.Seal(nil, nonce, plaintext, aad)
	return SealedIHADRNote{
		WrappedDEK: wrapped,
		KeyVersion: keyVersion,
		Nonce:      nonce,
		Ciphertext: ct,
		AADSHA256:  aadHash,
	}, nil
}

// OpenIHADRNote unwraps the note DEK, rebuilds the length-prefixed AAD from row columns
// (never trusting the stored aad_sha256 column), and decrypts the AES-256-GCM ciphertext.
func OpenIHADRNote(ctx context.Context, wrapper IHADRKeyWrapper, complaintID, noteID, createdBySub, keyVersion, wrappedDEK string, nonce, ciphertext []byte) ([]byte, error) {
	if wrapper == nil {
		return nil, ErrNoIHADRKeyWrapper
	}
	dek, err := wrapper.Unwrap(ctx, wrappedDEK, keyVersion)
	if err != nil {
		return nil, fmt.Errorf("%w: unwrap failed", ErrNoteDecryptFailed)
	}
	defer clear(dek)
	if len(dek) != 32 {
		return nil, fmt.Errorf("%w: unexpected dek length", ErrNoteDecryptFailed)
	}
	block, err := aes.NewCipher(dek)
	if err != nil {
		return nil, fmt.Errorf("%w: aes init", ErrNoteDecryptFailed)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("%w: gcm init", ErrNoteDecryptFailed)
	}
	if len(nonce) != gcm.NonceSize() {
		return nil, fmt.Errorf("%w: invalid nonce size", ErrNoteDecryptFailed)
	}
	aad := BuildIHADRAAD(complaintID, noteID, createdBySub, keyVersion)
	pt, err := gcm.Open(nil, nonce, ciphertext, aad)
	if err != nil {
		return nil, ErrNoteDecryptFailed
	}
	return pt, nil
}

// OpenBaoTransitWrapper wraps/unwraps DEKs using OpenBao Transit (`transit/encrypt/ihadr-notes`).
type OpenBaoTransitWrapper struct {
	Addr    string
	Token   string
	KeyName string
	Client  *http.Client
}

func NewOpenBaoTransitWrapper(addr, token, keyName string) *OpenBaoTransitWrapper {
	return &OpenBaoTransitWrapper{
		Addr:    strings.TrimRight(strings.TrimSpace(addr), "/"),
		Token:   strings.TrimSpace(token),
		KeyName: strings.TrimSpace(keyName),
		Client:  &http.Client{Timeout: 5 * time.Second},
	}
}

func (w *OpenBaoTransitWrapper) Wrap(ctx context.Context, dek []byte) (string, string, error) {
	reqBody, err := json.Marshal(map[string]string{
		"plaintext": base64.StdEncoding.EncodeToString(dek),
	})
	if err != nil {
		return "", "", err
	}
	url := fmt.Sprintf("%s/v1/transit/encrypt/%s", w.Addr, w.KeyName)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(reqBody))
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Vault-Token", w.Token)

	resp, err := w.Client.Do(req)
	if err != nil {
		return "", "", err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if err != nil {
		return "", "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("openbao transit encrypt status %d", resp.StatusCode)
	}
	var parsed struct {
		Data struct {
			Ciphertext string `json:"ciphertext"`
			KeyVersion int    `json:"key_version"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", "", err
	}
	if parsed.Data.Ciphertext == "" {
		return "", "", errors.New("openbao transit returned empty ciphertext")
	}
	ver := fmt.Sprintf("%s%d", openBaoKeyVersionPrefix, max(1, parsed.Data.KeyVersion))
	return parsed.Data.Ciphertext, ver, nil
}

func (w *OpenBaoTransitWrapper) Unwrap(ctx context.Context, wrapped, keyVersion string) ([]byte, error) {
	if !strings.HasPrefix(keyVersion, openBaoKeyVersionPrefix) {
		return nil, fmt.Errorf("unexpected key_version %q for OpenBao Transit", keyVersion)
	}
	reqBody, err := json.Marshal(map[string]string{
		"ciphertext": wrapped,
	})
	if err != nil {
		return nil, err
	}
	url := fmt.Sprintf("%s/v1/transit/decrypt/%s", w.Addr, w.KeyName)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(reqBody))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Vault-Token", w.Token)

	resp, err := w.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("openbao transit decrypt status %d", resp.StatusCode)
	}
	var parsed struct {
		Data struct {
			Plaintext string `json:"plaintext"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, err
	}
	return base64.StdEncoding.DecodeString(parsed.Data.Plaintext)
}

// LocalFallbackWrapper wraps DEKs using IHADR_WRAP_KEY outside production only.
type LocalFallbackWrapper struct {
	kek [32]byte
}

func NewLocalFallbackWrapper(secret string) (*LocalFallbackWrapper, error) {
	if len(strings.TrimSpace(secret)) < 16 {
		return nil, errors.New("IHADR_WRAP_KEY must be at least 16 characters")
	}
	return &LocalFallbackWrapper{kek: sha256.Sum256([]byte(secret))}, nil
}

func (w *LocalFallbackWrapper) Wrap(_ context.Context, dek []byte) (string, string, error) {
	block, err := aes.NewCipher(w.kek[:])
	if err != nil {
		return "", "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", "", err
	}
	sealed := gcm.Seal(nonce, nonce, dek, []byte(LocalFallbackKeyVersion))
	return "local:" + base64.StdEncoding.EncodeToString(sealed), LocalFallbackKeyVersion, nil
}

func (w *LocalFallbackWrapper) Unwrap(_ context.Context, wrapped, keyVersion string) ([]byte, error) {
	if keyVersion != LocalFallbackKeyVersion || !strings.HasPrefix(wrapped, "local:") {
		return nil, fmt.Errorf("unexpected key_version %q for local fallback wrapper", keyVersion)
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(wrapped, "local:"))
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(w.kek[:])
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(raw) <= gcm.NonceSize() {
		return nil, errors.New("malformed wrapped dek")
	}
	nonce, ct := raw[:gcm.NonceSize()], raw[gcm.NonceSize():]
	return gcm.Open(nil, nonce, ct, []byte(LocalFallbackKeyVersion))
}

// NewIHADRWrapperFromEnv configures the DEK wrapper. Production requires OpenBao Transit.
// Non-production may use OpenBao Transit or fall back to IHADR_WRAP_KEY.
func NewIHADRWrapperFromEnv(env string) (IHADRKeyWrapper, error) {
	isProd := strings.EqualFold(strings.TrimSpace(env), "production")
	addr := strings.TrimSpace(os.Getenv("OPENBAO_ADDR"))
	token := strings.TrimSpace(os.Getenv("OPENBAO_TOKEN"))
	if addr != "" && token != "" {
		return NewOpenBaoTransitWrapper(addr, token, "ihadr-notes"), nil
	}
	if isProd {
		return nil, ErrTransitRequiredInProd
	}
	if fallback := strings.TrimSpace(os.Getenv("IHADR_WRAP_KEY")); fallback != "" {
		return NewLocalFallbackWrapper(fallback)
	}
	return nil, ErrNoIHADRKeyWrapper
}
