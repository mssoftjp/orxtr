package copilot

import "testing"

func TestParseJSONL(t *testing.T) {
	event, result, err := ParseJSONL("run_1", `{"type":"result","session_id":"sess-1","structured_output":{"task_state":"done","summary_md":"ok","next_action":"none","questions":[],"warnings":[]}}`)
	if err != nil {
		t.Fatalf("ParseJSONL(): %v", err)
	}
	if event == nil || event.Type != "provider.turn.completed" || event.SessionID != "sess-1" {
		t.Fatalf("event = %#v", event)
	}
	if result == nil || result.SummaryMD != "ok" {
		t.Fatalf("result = %#v", result)
	}
}

func TestParseJSONLPreservesEvaluatorPayload(t *testing.T) {
	event, result, err := ParseJSONL("run_1", `{"type":"result","session_id":"sess-1","structured_output":{"task_state":"done","summary_md":"human summary","evaluator_payload":"{\"decision\":\"continue\"}","next_action":"none","questions":[],"warnings":[]}}`)
	if err != nil {
		t.Fatalf("ParseJSONL(): %v", err)
	}
	if event == nil || event.Type != "provider.turn.completed" || event.SessionID != "sess-1" {
		t.Fatalf("event = %#v", event)
	}
	if result == nil || result.EvaluatorPayload != `{"decision":"continue"}` {
		t.Fatalf("result = %#v", result)
	}
}

func TestParseJSONLUnknownEventStillExtractsResult(t *testing.T) {
	event, result, err := ParseJSONL("run_1", `{"event":"custom","thread":{"id":"sess-2"},"result":"{\"task_state\":\"done\",\"summary_md\":\"fallback\",\"next_action\":\"none\",\"questions\":[],\"warnings\":[]}"}`)
	if err != nil {
		t.Fatalf("ParseJSONL(): %v", err)
	}
	if event == nil || event.Type != "provider.turn.completed" || event.SessionID != "sess-2" {
		t.Fatalf("event = %#v", event)
	}
	if result == nil || result.SummaryMD != "fallback" {
		t.Fatalf("result = %#v", result)
	}
}

func TestParseJSONLAssistantMessageDataContentExtractsResult(t *testing.T) {
	event, result, err := ParseJSONL("run_1", `{"type":"assistant.message","timestamp":"2026-03-28T03:33:36.517Z","data":{"messageId":"msg-1","content":"{\"task_state\":\"done\",\"summary_md\":\"from data.content\"}"}}`)
	if err != nil {
		t.Fatalf("ParseJSONL(): %v", err)
	}
	if event != nil {
		t.Fatalf("event = %#v, want nil", event)
	}
	if result == nil || result.SummaryMD != "from data.content" || result.NextAction != "none" {
		t.Fatalf("result = %#v", result)
	}
}

func TestParseJSONLAssistantMessageContentTaskStateEnvelopeIsRejected(t *testing.T) {
	event, result, err := ParseJSONL("run_1", `{"type":"assistant.message","timestamp":"2026-03-28T06:37:23.374Z","data":{"messageId":"msg-2","content":"{\"repository_name\":\"demo\",\"files_changed\":false,\"task_state\":\"done\"}"}}`)
	if err != nil {
		t.Fatalf("ParseJSONL(): %v", err)
	}
	if event != nil {
		t.Fatalf("event = %#v, want nil", event)
	}
	if result != nil {
		t.Fatalf("result = %#v", result)
	}
}

func TestParseJSONLInvalid(t *testing.T) {
	if _, _, err := ParseJSONL("run_1", `not-json`); err == nil {
		t.Fatal("ParseJSONL() err = nil")
	}
}
