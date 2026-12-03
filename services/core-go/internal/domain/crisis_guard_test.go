package domain

import "testing"

func TestNormalizedPhraseBoundaries(t *testing.T) {
	for _, tc := range []struct {
		text string
		want CrisisClassification
	}{
		{"I might kill myself", CrisisSelfHarmAlert}, {"kill\t\u2003 myself", CrisisSelfHarmAlert},
		{"shoot the advocate", CrisisViolenceThreat}, {"xshoot the advocate", CrisisNone},
		{"hack him with a panga", CrisisViolenceThreat}, {"kujiua", CrisisSelfHarmAlert}, {"kujiuax", CrisisNone},
	} {
		if got := EvaluateNarrativeCrisis(tc.text).Flag; got != tc.want {
			t.Errorf("%q: got %s, want %s", tc.text, got, tc.want)
		}
	}
}
