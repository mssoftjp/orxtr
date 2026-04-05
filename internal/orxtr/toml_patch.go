package orxtr

import (
	"strings"
)

func setSimpleTOMLKey(text string, section []string, key, value string) string {
	lines := splitKeepTrailingEmpty(text)
	targetSection := normalizeTOMLSection(section)
	currentSection := []string(nil)
	found := false
	insertAt := -1
	firstTableAt := -1
	targetSectionSeen := false

	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if isTOMLSectionHeader(trimmed) {
			if firstTableAt == -1 {
				firstTableAt = i
			}
			if matchesTOMLSection(currentSection, targetSection) && insertAt == -1 {
				insertAt = i
			}
			currentSection = parseTOMLSectionHeader(trimmed)
			if matchesTOMLSection(currentSection, targetSection) {
				targetSectionSeen = true
			}
			continue
		}
		if !matchesTOMLSection(currentSection, targetSection) {
			continue
		}
		if lineDefinesTOMLKey(trimmed, key) {
			lines[i] = key + " = " + value
			found = true
			break
		}
	}
	if found {
		return strings.Join(lines, "\n")
	}

	if len(targetSection) == 0 {
		if firstTableAt == -1 {
			lines = appendNonEmptyLine(lines, key+" = "+value)
		} else {
			lines = insertLine(lines, firstTableAt, key+" = "+value)
		}
		return strings.Join(lines, "\n")
	}

	if insertAt == -1 {
		if targetSectionSeen {
			insertAt = len(lines)
			if len(lines) > 0 && lines[len(lines)-1] == "" {
				insertAt = len(lines) - 1
			}
			lines = insertLine(lines, insertAt, key+" = "+value)
			return strings.Join(lines, "\n")
		}
		lines = appendSectionWithKey(lines, targetSection, key, value)
		return strings.Join(lines, "\n")
	}
	lines = insertLine(lines, insertAt, key+" = "+value)
	return strings.Join(lines, "\n")
}

func unsetSimpleTOMLKey(text string, section []string, key string) string {
	lines := splitKeepTrailingEmpty(text)
	targetSection := normalizeTOMLSection(section)
	currentSection := []string(nil)
	filtered := make([]string, 0, len(lines))
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if isTOMLSectionHeader(trimmed) {
			currentSection = parseTOMLSectionHeader(trimmed)
			filtered = append(filtered, line)
			continue
		}
		if matchesTOMLSection(currentSection, targetSection) && lineDefinesTOMLKey(trimmed, key) {
			continue
		}
		filtered = append(filtered, line)
	}
	return strings.Join(filtered, "\n")
}

func removeSimpleTOMLKey(text string, key string) string {
	return unsetSimpleTOMLKey(text, nil, key)
}

func splitKeepTrailingEmpty(text string) []string {
	lines := strings.Split(text, "\n")
	if len(lines) == 0 {
		return []string{""}
	}
	return lines
}

func appendNonEmptyLine(lines []string, line string) []string {
	if len(lines) == 0 {
		return []string{line}
	}
	if len(lines) == 1 && lines[0] == "" {
		return []string{line, ""}
	}
	insertAt := len(lines)
	if lines[len(lines)-1] == "" {
		insertAt = len(lines) - 1
	}
	return insertLine(lines, insertAt, line)
}

func appendSectionWithKey(lines []string, section []string, key, value string) []string {
	if len(lines) == 0 {
		return []string{"[" + strings.Join(section, ".") + "]", key + " = " + value, ""}
	}
	insertAt := len(lines)
	if lines[len(lines)-1] == "" {
		insertAt = len(lines) - 1
	}
	block := []string{}
	if insertAt > 0 && strings.TrimSpace(lines[insertAt-1]) != "" {
		block = append(block, "")
	}
	block = append(block, "["+strings.Join(section, ".")+"]", key+" = "+value)
	lines = spliceLines(lines, insertAt, block)
	return lines
}

func insertLine(lines []string, index int, line string) []string {
	return spliceLines(lines, index, []string{line})
}

func spliceLines(lines []string, index int, inserted []string) []string {
	if index < 0 {
		index = 0
	}
	if index > len(lines) {
		index = len(lines)
	}
	result := make([]string, 0, len(lines)+len(inserted))
	result = append(result, lines[:index]...)
	result = append(result, inserted...)
	result = append(result, lines[index:]...)
	return result
}

func normalizeTOMLSection(section []string) []string {
	if len(section) == 0 {
		return nil
	}
	out := make([]string, 0, len(section))
	for _, part := range section {
		part = strings.TrimSpace(part)
		if part != "" {
			out = append(out, part)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func isTOMLSectionHeader(trimmed string) bool {
	return strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") && !strings.HasPrefix(trimmed, "[[")
}

func parseTOMLSectionHeader(trimmed string) []string {
	inner := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(trimmed, "["), "]"))
	if inner == "" {
		return nil
	}
	parts := strings.Split(inner, ".")
	for i := range parts {
		parts[i] = strings.TrimSpace(strings.Trim(parts[i], `"`))
	}
	return normalizeTOMLSection(parts)
}

func matchesTOMLSection(current, target []string) bool {
	current = normalizeTOMLSection(current)
	target = normalizeTOMLSection(target)
	if len(current) != len(target) {
		return false
	}
	for i := range current {
		if current[i] != target[i] {
			return false
		}
	}
	return true
}

func lineDefinesTOMLKey(trimmed, key string) bool {
	if trimmed == "" || strings.HasPrefix(trimmed, "#") {
		return false
	}
	if !strings.HasPrefix(trimmed, key) {
		return false
	}
	rest := strings.TrimSpace(strings.TrimPrefix(trimmed, key))
	return strings.HasPrefix(rest, "=")
}

func ensureTrailingNewline(text string) string {
	if strings.HasSuffix(text, "\n") {
		return text
	}
	return text + "\n"
}
