package decisions

import (
	"encoding/json"
	"errors"
	"regexp"
	"strings"
)

// Template is the prompt format supplied by the Arch-Router model author.
type Template struct {
	task   string
	format string
}

// ParseTemplate extracts the same two strings used in the model's README
// example. Preserve their contents exactly as in the direct router benchmark.
func ParseTemplate(readme string) (Template, error) {
	extract := func(name string) string {
		re := regexp.MustCompile(`(?s)\b` + name + `\s*=\s*"""(.*?)"""`)
		match := re.FindStringSubmatch(readme)
		if len(match) != 2 {
			return ""
		}
		return match[1]
	}
	t := Template{task: extract("TASK_INSTRUCTION"), format: extract("FORMAT_PROMPT")}
	if t.format == "" || !strings.Contains(t.task, "{routes}") || !strings.Contains(t.task, "{conversation}") {
		return Template{}, errors.New("Arch-Router prompt template is missing or malformed")
	}
	return t, nil
}

type routeDescription struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

type message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// Prompt treats the rendered Open WebUI input as data, not as gateway
// configuration. The supplied conditions become the Arch-Router routes.
func (t Template) Prompt(input string, questions []Question) (string, error) {
	routes := make([]routeDescription, 0, len(questions))
	for _, q := range questions {
		routes = append(routes, routeDescription{Name: q.Name, Description: q.Instructions})
	}
	routeJSON, err := json.Marshal(routes)
	if err != nil {
		return "", err
	}
	conversationJSON, err := json.Marshal([]message{{Role: "user", Content: input}})
	if err != nil {
		return "", err
	}
	task := strings.NewReplacer(
		"{routes}", string(routeJSON),
		"{conversation}", string(conversationJSON),
	).Replace(t.task)
	return task + t.format, nil
}
