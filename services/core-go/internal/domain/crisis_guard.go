package domain

import (
	"unicode"
	"unicode/utf8"
)

type CrisisClassification string

const (
	CrisisNone           CrisisClassification = "NONE"
	CrisisSelfHarmAlert  CrisisClassification = "SELF_HARM_ALERT"
	CrisisViolenceThreat CrisisClassification = "VIOLENCE_THREAT"
)

type CrisisAssessment struct {
	Flag             CrisisClassification `json:"flag"`
	HelplineNumber   string               `json:"helpline_number,omitempty"`
	EmergencyMessage string               `json:"emergency_message,omitempty"`
}

// acNode uses a fixed [128]int32 ASCII lookup table for O(1) zero-hash transitions
// on the hot path, with a sparse map fallback for non-ASCII UTF-8 runes.
type acNode struct {
	ascii      [128]int32
	extra      map[rune]int32
	fail       int32
	output     CrisisClassification
	patternLen int // byte length of matched lowercase ASCII/UTF-8 phrase
}

var compiledAC = buildAhoCorasick()

func (n *acNode) get(r rune) int32 {
	if r < 128 {
		return n.ascii[r]
	}
	if n.extra == nil {
		return 0
	}
	return n.extra[r]
}

func (n *acNode) set(r rune, target int32) {
	if r < 128 {
		n.ascii[r] = target
		return
	}
	if n.extra == nil {
		n.extra = make(map[rune]int32)
	}
	n.extra[r] = target
}

func buildAhoCorasick() []acNode {
	arena := []acNode{{}}

		add := func(phrase string, flag CrisisClassification) {
			curr := int32(0)
			runeCount := 0
			for _, r := range phrase {
				r = unicode.ToLower(r)
				nxt := arena[curr].get(r)
				if nxt == 0 {
					nxt = int32(len(arena))
					arena = append(arena, acNode{})
					arena[curr].set(r, nxt)
				}
				curr = nxt
				runeCount++
			}
			arena[curr].output = flag
			arena[curr].patternLen = runeCount // Store in runes, not bytes
		}

	for _, p := range []string{
		"kill myself", "commit suicide", "end my life", "want to die",
		"take my own life", "drink poison", "kujiua", "nitajiua",
		"nataka kufa", "kujitoa uhai", "kunywa sumu", "nimechoka kuishi",
	} {
		add(p, CrisisSelfHarmAlert)
	}
	for _, p := range []string{
		"kill him", "kill her", "burn his office", "burn her office",
		"burn the office", "bomb the", "shoot the advocate", "hack him with a panga",
		"nitamuua", "tutamchoma", "kumkata na panga", "kupiga risasi", "kuchoma ofisi",
	} {
		add(p, CrisisViolenceThreat)
	}

	queue := make([]int32, 0, len(arena))
	for i := range 128 {
		if child := arena[0].ascii[i]; child != 0 {
			queue = append(queue, child)
		}
	}
	for _, child := range arena[0].extra {
		if child != 0 {
			queue = append(queue, child)
		}
	}

	propagate := func(u int32, r rune, v int32) {
		f := arena[u].fail
		for f > 0 && arena[f].get(r) == 0 {
			f = arena[f].fail
		}
		if nxt := arena[f].get(r); nxt != 0 && nxt != v {
			arena[v].fail = nxt
		}
		if arena[v].output == "" && arena[arena[v].fail].output != "" {
			arena[v].output = arena[arena[v].fail].output
			arena[v].patternLen = arena[arena[v].fail].patternLen
		}
		queue = append(queue, v)
	}

	for len(queue) > 0 {
		u := queue[0]
		queue = queue[1:]
		for i := range 128 {
			if v := arena[u].ascii[i]; v != 0 {
				propagate(u, rune(i), v)
			}
		}
		for r, v := range arena[u].extra {
			propagate(u, r, v)
		}
	}
	return arena
}

// EvaluateNarrativeCrisis scans narrative UTF-8 bytes in strict O(N) single-pass time
// with zero heap allocations and word-boundary validation (R13).
// Normalizes all unicode.IsSpace to single ASCII space and skips consecutive spaces.
// Tracks true byte offsets for match boundaries to handle Unicode case-folding correctly.
func EvaluateNarrativeCrisis(narrative string) CrisisAssessment {
	state := int32(0)
	n := len(narrative)

	// Track recent rune start offsets for accurate match boundary calculation.
	// Max phrase length in runes is ~6 ("kujiua", "kujitoa uhai" = 2 words but "kujitoa uhai" has 8 runes)
	// We'll use a small fixed buffer of 16 runes to be safe.
	const maxPhraseRunes = 16
	var runeStartOffsets [maxPhraseRunes]int
	runeCount := 0

	for i := 0; i < n; {
		r, size := utf8.DecodeRuneInString(narrative[i:])

		// Normalize all whitespace to single ASCII space, skip consecutive spaces
		if unicode.IsSpace(r) {
			if runeCount > 0 && runeStartOffsets[(runeCount-1)%maxPhraseRunes] == i-size {
				// Previous rune was also a space - skip this one
				i += size
				continue
			}
			r = ' '
		}

		runeStartOffsets[runeCount%maxPhraseRunes] = i
		runeCount++

		lr := unicode.ToLower(r)
		for state > 0 && compiledAC[state].get(lr) == 0 {
			state = compiledAC[state].fail
		}
		if nxt := compiledAC[state].get(lr); nxt != 0 {
			state = nxt
		}
		endIdx := i + size
		if flag := compiledAC[state].output; flag != "" {
			// Use tracked byte offset of first matched rune instead of deriving from patternLen
			// patternLen is in runes, so we need to find the start offset of the first rune of the match
			matchedRunes := compiledAC[state].patternLen
			firstRuneIdx := (runeCount - matchedRunes) % maxPhraseRunes
			if firstRuneIdx < 0 {
				firstRuneIdx += maxPhraseRunes
			}
			startIdx := runeStartOffsets[firstRuneIdx]

			leftOk := true
			if startIdx > 0 {
				prevRune, _ := utf8.DecodeLastRuneInString(narrative[:startIdx])
				leftOk = !unicode.IsLetter(prevRune)
			}
			rightOk := true
			if endIdx < n {
				nextRune, _ := utf8.DecodeRuneInString(narrative[endIdx:])
				rightOk = !unicode.IsLetter(nextRune)
			}
			if leftOk && rightOk {
				if flag == CrisisSelfHarmAlert {
					return CrisisAssessment{
						Flag:           CrisisSelfHarmAlert,
						HelplineNumber: "1199",
						EmergencyMessage: "Confidential 24/7 support is available in Kenya: Call 1199 (Kenya Red Cross) " +
							"or 0800 723 253 (Befrienders Kenya). Piga simu 1199 bila malipo sasa hivi.",
					}
				}
				return CrisisAssessment{
					Flag:           CrisisViolenceThreat,
					HelplineNumber: "999",
					EmergencyMessage: "URGENT SAFETY ALERT: Call Kenya Police Emergency 999 / 112 immediately. " +
						"Escalated to the OAG Security & Safeguarding Desk.",
				}
			}
		}
		i = endIdx
	}
	return CrisisAssessment{Flag: CrisisNone}
}
