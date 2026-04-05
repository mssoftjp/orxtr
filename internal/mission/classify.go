package mission

import (
	"strings"
	"unicode"

	"github.com/mssoftjp/orxtr/internal/schema"
)

// ClassifyResult indicates whether a supervisor can auto-respond or must escalate.
type ClassifyResult string

const (
	ClassifyAutoRespond ClassifyResult = "auto_respond"
	ClassifyEscalate    ClassifyResult = "escalate"
)

// ClassifyQuestions examines the agent's questions and summary against the
// mission's escalation triggers. If any trigger matches, it returns Escalate
// with the matching trigger. Otherwise it returns AutoRespond.
func ClassifyQuestions(m *schema.Mission, questions []string, summary string) (ClassifyResult, string) {
	if m == nil || len(m.EscalationTriggers) == 0 {
		return ClassifyAutoRespond, ""
	}
	candidates := make([]string, 0, len(questions)+1)
	if strings.TrimSpace(summary) != "" {
		candidates = append(candidates, summary)
	}
	candidates = append(candidates, questions...)
	for _, trigger := range m.EscalationTriggers {
		triggerTokens := tokenizeForMatch(trigger)
		if len(triggerTokens) == 0 {
			continue
		}
		for _, candidate := range candidates {
			if containsTokenSequence(tokenizeForMatch(candidate), triggerTokens) {
				return ClassifyEscalate, trigger
			}
		}
	}
	return ClassifyAutoRespond, ""
}

func tokenizeForMatch(text string) []string {
	lower := strings.ToLower(text)
	var tokens []string
	var current strings.Builder
	for _, r := range lower {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			current.WriteRune(r)
			continue
		}
		if current.Len() == 0 {
			continue
		}
		tokens = append(tokens, current.String())
		current.Reset()
	}
	if current.Len() > 0 {
		tokens = append(tokens, current.String())
	}
	return tokens
}

func containsTokenSequence(candidate []string, trigger []string) bool {
	if len(trigger) == 0 || len(candidate) < len(trigger) {
		return false
	}
	for i := 0; i <= len(candidate)-len(trigger); i++ {
		matched := true
		for j := range trigger {
			if candidate[i+j] != trigger[j] {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
	}
	return false
}
