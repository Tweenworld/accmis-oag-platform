package domain

import (
	"bytes"
	"context"
	"testing"
)

func TestBuildIHADRAADLengthPrefixedPreventsPipeCollision(t *testing.T) {
	a := BuildIHADRAAD("c1|n1", "n2", "sub", "v1")
	b := BuildIHADRAAD("c1", "n1|n2", "sub", "v1")
	if bytes.Equal(a, b) {
		t.Fatal("length-prefixed AAD must not collide across field boundaries")
	}
}

func TestIHADRNoteEnvelopeRoundTripAndTamperDetection(t *testing.T) {
	ctx := context.Background()
	wrapper, err := NewLocalFallbackWrapper("test-ihadr-wrap-key-non-production-only")
	if err != nil {
		t.Fatalf("NewLocalFallbackWrapper: %v", err)
	}

	plaintext := []byte("Without prejudice mediation offer: KES 120,000.00 in 3 installments.")
	sealed, err := SealIHADRNote(ctx, wrapper, "comp-1", "note-1", "sub-mediator-1", plaintext)
	if err != nil {
		t.Fatalf("SealIHADRNote: %v", err)
	}
	if sealed.KeyVersion != LocalFallbackKeyVersion {
		t.Fatalf("expected distinct fallback key_version %q, got %q", LocalFallbackKeyVersion, sealed.KeyVersion)
	}
	if bytes.Contains(sealed.Ciphertext, []byte("KES 120,000.00")) {
		t.Fatal("ciphertext must not contain plaintext")
	}

	opened, err := OpenIHADRNote(ctx, wrapper, "comp-1", "note-1", "sub-mediator-1", sealed.KeyVersion, sealed.WrappedDEK, sealed.Nonce, sealed.Ciphertext)
	if err != nil {
		t.Fatalf("OpenIHADRNote round trip failed: %v", err)
	}
	if !bytes.Equal(opened, plaintext) {
		t.Fatalf("plaintext mismatch: got %q, want %q", opened, plaintext)
	}

	// Tampered associated data (different complaint_id, note_id, actor_sub, or key_version) must fail.
	if _, err := OpenIHADRNote(ctx, wrapper, "comp-2", "note-1", "sub-mediator-1", sealed.KeyVersion, sealed.WrappedDEK, sealed.Nonce, sealed.Ciphertext); err == nil {
		t.Fatal("expected decryption failure when complaint_id AAD is tampered")
	}
	if _, err := OpenIHADRNote(ctx, wrapper, "comp-1", "note-2", "sub-mediator-1", sealed.KeyVersion, sealed.WrappedDEK, sealed.Nonce, sealed.Ciphertext); err == nil {
		t.Fatal("expected decryption failure when note_id AAD is tampered")
	}
	if _, err := OpenIHADRNote(ctx, wrapper, "comp-1", "note-1", "sub-other", sealed.KeyVersion, sealed.WrappedDEK, sealed.Nonce, sealed.Ciphertext); err == nil {
		t.Fatal("expected decryption failure when created_by_sub AAD is tampered")
	}

	// Swapping ciphertext from another note (row swap) must fail because AAD binds note_id and wrapped_dek.
	sealed2, err := SealIHADRNote(ctx, wrapper, "comp-1", "note-2", "sub-mediator-1", []byte("Second note text"))
	if err != nil {
		t.Fatalf("SealIHADRNote second: %v", err)
	}
	if _, err := OpenIHADRNote(ctx, wrapper, "comp-1", "note-1", "sub-mediator-1", sealed.KeyVersion, sealed.WrappedDEK, sealed.Nonce, sealed2.Ciphertext); err == nil {
		t.Fatal("expected decryption failure when ciphertext is swapped between rows")
	}
}

func TestProductionRefusesMissingTransitEvenWithFallbackKey(t *testing.T) {
	t.Setenv("OPENBAO_ADDR", "")
	t.Setenv("OPENBAO_TOKEN", "")
	t.Setenv("IHADR_WRAP_KEY", "non-prod-fallback-secret-12345")
	if _, err := NewIHADRWrapperFromEnv("production"); err == nil {
		t.Fatal("production must refuse to start without OpenBao Transit")
	}
}
