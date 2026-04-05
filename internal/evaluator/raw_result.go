package evaluator

import (
	"bufio"
	"encoding/json"
	"os"
	"strings"
)

func RawEvaluatorResultTexts(rawPath string) []string {
	rawPath = strings.TrimSpace(rawPath)
	if rawPath == "" {
		return nil
	}

	file, err := os.Open(rawPath)
	if err != nil {
		return nil
	}
	defer func() { _ = file.Close() }()

	seen := map[string]struct{}{}
	out := make([]string, 0, 4)
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		text := rawEvaluatorResultText(scanner.Text())
		if text == "" {
			continue
		}
		if _, ok := seen[text]; ok {
			continue
		}
		seen[text] = struct{}{}
		out = append(out, text)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func rawEvaluatorResultText(line string) string {
	var payload map[string]any
	if err := json.Unmarshal([]byte(line), &payload); err != nil {
		return ""
	}
	if text, ok := payload["result"].(string); ok {
		return strings.TrimSpace(text)
	}
	item, ok := payload["item"].(map[string]any)
	if !ok {
		return ""
	}
	if text, ok := item["text"].(string); ok {
		return strings.TrimSpace(text)
	}
	return ""
}
