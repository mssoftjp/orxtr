package evaluator

import (
	"encoding/json"
	"fmt"
	"strings"
)

const (
	postRunSummaryLimit = 3 * 1024
)

func BuildPostRunPrompt(input PostRunInput) string {
	var b strings.Builder
	b.WriteString("You are an orchestration evaluator for an AI coding agent.\n")
	b.WriteString("Your job is to assess the completed run and advise the orchestrator on what to do next.\n\n")

	b.WriteString("## Mission\n")
	b.WriteString("Goal: ")
	b.WriteString(strings.TrimSpace(input.MissionGoal))
	b.WriteString("\n")
	appendList(&b, "Tasks", input.MissionTasks)
	appendList(&b, "Done criteria", input.DoneCriteria)
	appendList(&b, "Forbidden actions", input.ForbiddenActions)

	if strings.TrimSpace(input.PhaseName) != "" {
		b.WriteString("\n## Current Phase\n")
		fmt.Fprintf(&b, "Phase %d/%d: %q\n", input.PhaseIndex+1, input.PhaseCount, strings.TrimSpace(input.PhaseName))
		if len(input.PhaseOutputs) > 0 {
			b.WriteString("Expected outputs: ")
			b.WriteString(strings.Join(trimmedValues(input.PhaseOutputs), ", "))
			b.WriteString("\n")
		}
	}

	b.WriteString("\n## Completed Run\n")
	fmt.Fprintf(&b, "- Runtime state: %s\n", strings.TrimSpace(input.RuntimeState))
	fmt.Fprintf(&b, "- Task state: %s\n", strings.TrimSpace(input.TaskState))
	fmt.Fprintf(&b, "- Turn count: %d\n", input.TurnCount)
	fmt.Fprintf(&b, "- Auto-continue attempt: %d/%d\n", input.AutoContinueAttempt, input.AutoContinueLimit)

	b.WriteString("\n### Agent Summary\n")
	b.WriteString(truncatePromptText(input.SummaryMD, postRunSummaryLimit))
	b.WriteString("\n")

	if strings.TrimSpace(input.NextAction) != "" {
		b.WriteString("\n### Agent's Stated Next Action\n")
		b.WriteString(strings.TrimSpace(input.NextAction))
		b.WriteString("\n")
	}
	appendNumberedList(&b, "Agent's Questions", input.Questions)
	if len(input.ResolvedQuestions) > 0 {
		b.WriteString("\n### Previously Auto-Resolved Questions\n")
		for i, resolved := range input.ResolvedQuestions {
			fmt.Fprintf(&b, "%d. Question: %s\n", i+1, strings.TrimSpace(resolved.Question))
			if answer := strings.TrimSpace(resolved.Answer); answer != "" {
				b.WriteString("   Answer: ")
				b.WriteString(answer)
				b.WriteByte('\n')
			}
			if reason := strings.TrimSpace(resolved.Reason); reason != "" {
				b.WriteString("   Reason: ")
				b.WriteString(reason)
				b.WriteByte('\n')
			}
			if policyRef := strings.TrimSpace(resolved.PolicyRef); policyRef != "" {
				b.WriteString("   Policy source: ")
				b.WriteString(policyRef)
				b.WriteByte('\n')
			}
		}
	}
	appendList(&b, "Agent Warnings", input.Warnings)
	appendList(&b, "Files Changed", input.ChangedPaths)

	escalationJSON, _ := json.Marshal(trimmedValues(input.EscalationTriggers))
	autoResponseJSON, _ := json.Marshal(trimmedValues(input.AutoResponsePolicy))

	b.WriteString("\n## Instructions\n\n")
	b.WriteString("Evaluate this run and return a JSON object.\n")
	appendEvidenceBoundary(&b, "Judge only from the supplied mission context, run result, questions, warnings, resolved-question context, and changed paths. Do not assume repository state beyond that evidence.")
	b.WriteString("Consider:\n\n")
	b.WriteString("1. Escalation: Do any questions or statements match the intent of these escalation triggers?\n")
	b.WriteString("   Triggers: ")
	b.Write(escalationJSON)
	b.WriteString("\n")
	b.WriteString("   A statement that merely mentions a topic without requiring human judgment does not count.\n\n")
	b.WriteString("2. Question answerability: For each question, determine whether the orchestrator can auto-respond from mission context and policy.\n")
	b.WriteString("   Auto-response policy: ")
	b.Write(autoResponseJSON)
	b.WriteString("\n\n")
	b.WriteString("3. Constraint violations: Check whether the changed files or described actions appear to violate forbidden actions.\n\n")
	b.WriteString("4. Missing outputs: If phase outputs are specified, check whether they appear in the changed files list.\n\n")
	b.WriteString("## Response Requirements\n")
	b.WriteString("Return an orxtr structured result with:\n")
	b.WriteString(`- task_state = "done"` + "\n")
	b.WriteString(`- next_action = "none"` + "\n")
	b.WriteString("- questions = []\n")
	b.WriteString("- warnings = []\n")
	b.WriteString("- summary_md = a short human-readable summary of the evaluation in 1-3 sentences\n")
	b.WriteString("Set evaluator_payload to a serialized JSON object with exactly these fields:\n")
	b.WriteString(`- should_continue: boolean` + "\n")
	b.WriteString(`- continue_reason: string` + "\n")
	b.WriteString(`- escalation: {"needed": boolean, "trigger": string, "reason": string}` + "\n")
	b.WriteString(`- questions: [{"question": string, "auto_answerable": boolean, "suggested_answer": string, "reason": string}]` + "\n")
	b.WriteString(`- constraints: {"forbidden_violations": [{"constraint": string, "evidence": string, "severity": "possible"|"definite"}], "missing_outputs": string[]}` + "\n")
	b.WriteString(`- confidence: number between 0 and 1` + "\n")
	b.WriteString("Do not put JSON in summary_md.\n")
	b.WriteString("Do not wrap the JSON in markdown fences inside evaluator_payload.\n")
	b.WriteString("Do not add prose before or after the JSON inside evaluator_payload.\n")
	b.WriteString("Do not create files or modify the workspace just to report this evaluation.\n")

	return b.String()
}

func appendEvidenceBoundary(b *strings.Builder, detail string) {
	detail = strings.TrimSpace(detail)
	if b == nil || detail == "" {
		return
	}
	b.WriteString("Evidence boundary: ")
	b.WriteString(detail)
	b.WriteString("\n\n")
}

func appendList(b *strings.Builder, heading string, values []string) {
	values = trimmedValues(values)
	if len(values) == 0 {
		return
	}
	b.WriteString("\n")
	b.WriteString(heading)
	b.WriteString(":\n")
	for _, value := range values {
		b.WriteString("- ")
		b.WriteString(value)
		b.WriteString("\n")
	}
}

func appendNumberedList(b *strings.Builder, heading string, values []string) {
	values = trimmedValues(values)
	if len(values) == 0 {
		return
	}
	b.WriteString("\n### ")
	b.WriteString(heading)
	b.WriteString("\n")
	for i, value := range values {
		fmt.Fprintf(b, "%d. %s\n", i+1, value)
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

func truncatePromptText(text string, limit int) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return "(empty)"
	}
	if limit <= 0 || len(text) <= limit {
		return text
	}
	return strings.TrimSpace(text[:limit]) + "\n... [truncated]"
}
