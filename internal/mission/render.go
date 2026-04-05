package mission

import (
	"fmt"
	"strings"

	"github.com/mssoftjp/orxtr/internal/schema"
)

// PromptSection renders a mission as a markdown section suitable for
// inclusion in prompts sent to a provider.
func PromptSection(m *schema.Mission) string {
	return promptSection(m, true, false)
}

// AgentPromptSection renders the agent-relevant subset of the mission prompt.
// When finalPhase is true, it includes a short reminder that orxtr will run
// verification gates after the final phase.
func AgentPromptSection(m *schema.Mission, finalPhase bool) string {
	return promptSection(m, false, finalPhase)
}

func promptSection(m *schema.Mission, includeSupervisorPolicy bool, finalPhase bool) string {
	if m == nil {
		return ""
	}
	policyGuidance, policyErr := NormalizeAutoResponsePolicy(m.AutoResponsePolicy)

	var b strings.Builder
	b.WriteString("## Mission\n\n")
	b.WriteString("Goal: ")
	b.WriteString(strings.TrimSpace(m.Goal))
	b.WriteByte('\n')

	appendPromptList(&b, "Tasks", m.Tasks)
	appendPromptList(&b, "Done when", m.DoneCriteria)
	appendPromptList(&b, "Allowed assumptions", m.AllowedAssumptions)
	appendPromptList(&b, "Forbidden actions", m.ForbiddenActions)
	appendPromptList(&b, "Coding conventions", m.CodingConventions)
	if includeSupervisorPolicy && len(m.VerificationGates) > 0 {
		b.WriteString("\nVerification gates:\n")
		for _, gate := range m.VerificationGates {
			action := strings.TrimSpace(gate.FailureAction)
			if action == "" {
				action = schema.GateFailureRetry
			}
			b.WriteString("- ")
			b.WriteString(strings.TrimSpace(gate.Name))
			if cmd := strings.TrimSpace(gate.Command); cmd != "" {
				b.WriteString(": `")
				b.WriteString(cmd)
				b.WriteString("`")
			}
			b.WriteString(fmt.Sprintf(" (on failure: %s)\n", action))
		}
	}
	if includeSupervisorPolicy {
		if policyErr != nil {
			appendPromptList(&b, "Auto-response policy", m.AutoResponsePolicy)
		} else {
			appendPromptList(&b, "Auto-response policy", policyGuidance)
		}
		appendAutoResponseAnswers(&b, m.AutoResponseAnswers)
		appendPromptList(&b, "Escalate to user when", m.EscalationTriggers)
	}
	if finalPhase && len(m.VerificationGates) > 0 {
		b.WriteString("\nFinal phase reminder:\n")
		b.WriteString("- orxtr will run verification gates after this phase. Ensure the done criteria are actually satisfied before finishing.\n")
	}

	return strings.TrimRight(b.String(), "\n") + "\n"
}

// PromptWithMission combines a mission block with the user's requested work.
func PromptWithMission(userPrompt string, m *schema.Mission) string {
	section := PromptSection(m)
	if section == "" {
		return userPrompt
	}

	var b strings.Builder
	b.WriteString(section)
	if strings.TrimSpace(userPrompt) != "" {
		b.WriteString("\n## Requested Work\n\n")
		b.WriteString(strings.TrimSpace(userPrompt))
		b.WriteByte('\n')
	}
	return b.String()
}

func appendPromptList(b *strings.Builder, heading string, values []string) {
	if len(values) == 0 {
		return
	}
	b.WriteByte('\n')
	b.WriteString(heading)
	b.WriteString(":\n")
	for _, value := range values {
		trimmed := strings.TrimSpace(value)
		if trimmed == "" {
			continue
		}
		b.WriteString("- ")
		b.WriteString(trimmed)
		b.WriteByte('\n')
	}
}

func appendAutoResponseAnswers(b *strings.Builder, answers []schema.AutoResponseAnswer) {
	if len(answers) == 0 {
		return
	}
	b.WriteByte('\n')
	b.WriteString("Auto-response answers:\n")
	for _, answer := range answers {
		if strings.TrimSpace(answer.Answer) == "" {
			continue
		}
		b.WriteString("- match: ")
		match := strings.Join(trimmedValues(answer.QuestionMatch), ", ")
		if match == "" {
			match = "(any routine question)"
		}
		b.WriteString(match)
		b.WriteString(" -> ")
		b.WriteString(strings.TrimSpace(answer.Answer))
		if basis := strings.TrimSpace(answer.Basis); basis != "" {
			b.WriteString(" [basis: ")
			b.WriteString(basis)
			b.WriteString("]")
		}
		b.WriteByte('\n')
	}
}

func trimmedValues(values []string) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		out = append(out, value)
	}
	return out
}
