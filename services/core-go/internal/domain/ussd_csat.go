package domain

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var accRefRegex = regexp.MustCompile(`^ACC/\d{4}/\d{5}$`)

type USSDAction int

const (
	USSDActionPromptMenu USSDAction = iota
	USSDActionLookupCase
	USSDActionRecordCSAT
	USSDActionInvalid
)

type ParsedUSSDRequest struct {
	Action    USSDAction
	AccRef    string
	CSATScore int
	ReplyText string
}

// ParseUSSDSession decodes Safaricom/Airtel Africa's Talking USSD `*` step chains
// into deterministic `CON` (continue) or `END` (terminate) responses (R31, R37).
func ParseUSSDSession(rawText string) ParsedUSSDRequest {
	input := strings.TrimSpace(rawText)
	if input == "" {
		return ParsedUSSDRequest{
			Action: USSDActionPromptMenu,
			ReplyText: "CON Karibu ACCMIS (Office of the Attorney General):\n" +
				"1. Check Complaint Status\n" +
				"2. Rate Closed Case (1-5)",
		}
	}

	parts := strings.Split(input, "*")
	switch parts[0] {
	case "1":
		if len(parts) == 1 {
			return ParsedUSSDRequest{
				Action:    USSDActionPromptMenu,
				ReplyText: "CON Enter ACC Reference (e.g. ACC/2026/00417):",
			}
		}
		ref := strings.ToUpper(strings.TrimSpace(parts[1]))
		if !accRefRegex.MatchString(ref) {
			return ParsedUSSDRequest{
				Action:    USSDActionInvalid,
				ReplyText: "END Invalid reference format. Use ACC/YYYY/NNNNN (e.g. ACC/2026/00417).",
			}
		}
		return ParsedUSSDRequest{
			Action: USSDActionLookupCase,
			AccRef: ref,
		}

	case "2":
		if len(parts) == 1 {
			return ParsedUSSDRequest{
				Action:    USSDActionPromptMenu,
				ReplyText: "CON Enter Closed ACC Reference (e.g. ACC/2026/00001):",
			}
		}
		ref := strings.ToUpper(strings.TrimSpace(parts[1]))
		if !accRefRegex.MatchString(ref) {
			return ParsedUSSDRequest{
				Action:    USSDActionInvalid,
				ReplyText: "END Invalid reference format. Use ACC/YYYY/NNNNN.",
			}
		}
		if len(parts) == 2 {
			return ParsedUSSDRequest{
				Action:    USSDActionPromptMenu,
				ReplyText: fmt.Sprintf("CON Rate service for %s (1=Poor to 5=Excellent):", ref),
			}
		}
		score, err := strconv.Atoi(strings.TrimSpace(parts[2]))
		if err != nil || score < 1 || score > 5 {
			return ParsedUSSDRequest{
				Action:    USSDActionInvalid,
				ReplyText: "END Invalid rating. Reply with a number between 1 and 5.",
			}
		}
		return ParsedUSSDRequest{
			Action:    USSDActionRecordCSAT,
			AccRef:    ref,
			CSATScore: score,
			ReplyText: fmt.Sprintf("END Asante! Your %d/5 feedback for %s has been recorded by OAG/ACC.", score, ref),
		}

	default:
		return ParsedUSSDRequest{
			Action:    USSDActionInvalid,
			ReplyText: "END Invalid selection. Dial again and choose 1 or 2.",
		}
	}
}
