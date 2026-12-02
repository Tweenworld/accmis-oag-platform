package domain

import (
	"fmt"
	"math"
)

const (
	MaxDailyIntakePerCitizen = 3
	SyndicateCosineThreshold = 0.82
)

type DuplicateCandidate struct {
	ComplaintID        string
	AccRefNumber       string
	ComplainantIDHash  string
	SemanticSimilarity float64
	MasterDocketID     *string
}

type DeduplicationVerdict struct {
	Action               string  `json:"action"` // ALLOW_NEW, BLOCK_EXACT_DUPLICATE, LINK_SYNDICATE_CLUSTER
	ExistingAccRef       string  `json:"existing_acc_ref,omitempty"`
	MasterDocketID       *string `json:"master_docket_id,omitempty"`
	HighestSimilarity    float64 `json:"highest_similarity"`
	IsVexatiousRateLimit bool    `json:"is_vexatious_rate_limit"`
}

// EvaluateIntakeDeduplication separates bad-faith duplicate spam from genuine
// multi-victim syndicate fraud clusters without suppressing valid victims (R01, R27, R44).
func EvaluateIntakeDeduplication(
	recentSubmissions24h int64,
	incomingComplainantHash string,
	candidates []DuplicateCandidate,
) DeduplicationVerdict {
	if recentSubmissions24h >= MaxDailyIntakePerCitizen {
		return DeduplicationVerdict{
			Action:               "BLOCK_RATE_LIMIT",
			IsVexatiousRateLimit: true,
		}
	}

	var topCandidate *DuplicateCandidate
	maxSim := 0.0

	for i := range candidates {
		c := &candidates[i]
		// Same citizen re-filing against the exact same advocate/firm within 30 days
		if c.ComplainantIDHash == incomingComplainantHash && c.SemanticSimilarity >= 0.75 {
			return DeduplicationVerdict{
				Action:            "BLOCK_EXACT_DUPLICATE",
				ExistingAccRef:    c.AccRefNumber,
				HighestSimilarity: math.Round(c.SemanticSimilarity*1000) / 1000,
			}
		}
		if c.SemanticSimilarity > SyndicateCosineThreshold && c.SemanticSimilarity > maxSim {
			maxSim = c.SemanticSimilarity
			topCandidate = c
		}
	}

	if topCandidate != nil {
		return DeduplicationVerdict{
			Action:            "LINK_SYNDICATE_CLUSTER",
			ExistingAccRef:    topCandidate.AccRefNumber,
			MasterDocketID:    topCandidate.MasterDocketID,
			HighestSimilarity: math.Round(maxSim*1000) / 1000,
		}
	}

	return DeduplicationVerdict{Action: "ALLOW_NEW"}
}

// FormatCanonicalAccRef generates deterministic `ACC/YYYY/NNNNN` references.
func FormatCanonicalAccRef(year int, seq int64) string {
	return fmt.Sprintf("ACC/%04d/%05d", year, seq)
}
