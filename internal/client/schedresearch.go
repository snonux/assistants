package client

import "strings"

// The command is the stored setting, including for tasks made before
// the editors offered a switch. Leave depth arguments in the question.
func SplitResearch(prompt string) (string, bool) {
	const command = "/deepresearch"
	if words := strings.Fields(prompt); len(words) > 0 && words[0] == command {
		return strings.TrimSpace(strings.TrimSpace(prompt)[len(command):]), true
	}
	return prompt, false
}

func ResearchPrompt(prompt string, enabled bool) string {
	question, active := SplitResearch(prompt)
	if active == enabled {
		return prompt
	}
	if enabled {
		return "/deepresearch " + strings.TrimSpace(question)
	}
	return question
}
