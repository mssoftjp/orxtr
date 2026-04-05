package mission

import (
	"fmt"
	"strings"
)

const autoResponsePolicyAnswerSeparator = "=>"

func NormalizeAutoResponsePolicy(entries []string) ([]string, error) {
	guidance := make([]string, 0, len(entries))
	for i, entry := range entries {
		trimmed := strings.TrimSpace(entry)
		if trimmed == "" {
			continue
		}
		if strings.Contains(trimmed, autoResponsePolicyAnswerSeparator) {
			return nil, fmt.Errorf("auto_response_policy[%d]: deterministic question=>answer rules were removed; migrate this entry to auto_response_answers", i)
		}
		guidance = append(guidance, trimmed)
	}
	return guidance, nil
}
