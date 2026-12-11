package identity

import "testing"

func TestHashIsStableAndNormalised(t *testing.T) {
	h, err := NewComplainantHasher("a-test-pepper-value-1234", 3)
	if err != nil {
		t.Fatal(err)
	}
	first, version := h.Hash(" 12-345 678 ")
	second, _ := h.Hash("12345678")
	if first != second {
		t.Fatalf("normalised identifiers must hash equally: %q vs %q", first, second)
	}
	if len(first) != 64 {
		t.Fatalf("digest must be 64 hex characters, got %d", len(first))
	}
	if version != 3 {
		t.Fatalf("version must travel with the digest, got %d", version)
	}
}

func TestHashDiffersByPepper(t *testing.T) {
	a, _ := NewComplainantHasher("pepper-one-long-enough", 1)
	b, _ := NewComplainantHasher("pepper-two-long-enough", 1)
	if da, _ := a.Hash("12345678"); da == func() string { d, _ := b.Hash("12345678"); return d }() {
		t.Fatal("different peppers must produce different digests")
	}
}

func TestAnonymousHashIsUnlinkable(t *testing.T) {
	h, _ := NewComplainantHasher("a-test-pepper-value-1234", 1)
	first, _ := h.Hash("")
	second, _ := h.Hash("")
	if first == second {
		t.Fatal("two anonymous submissions must not share a digest")
	}
}

func TestWeakPepperRejected(t *testing.T) {
	if _, err := NewComplainantHasher("short", 1); err == nil {
		t.Fatal("short pepper must be rejected")
	}
	if _, err := NewComplainantHasher("a-test-pepper-value-1234", 0); err == nil {
		t.Fatal("non-positive key version must be rejected")
	}
}
