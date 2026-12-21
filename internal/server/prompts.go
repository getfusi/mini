package server

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/getfusi/mini/internal/skills"
)

type promptArgument struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Required    bool   `json:"required"`
}

type prompt struct {
	Name        string           `json:"name"`
	Description string           `json:"description"`
	Arguments   []promptArgument `json:"arguments"`
}

var serverArgument = promptArgument{Name: "server", Description: "Server to tune, as `mini ls` names it"}

func handlePromptsList() (any, error) {
	prompts, err := listedPrompts()
	if err != nil {
		return nil, err
	}
	return map[string]any{"prompts": prompts}, nil
}

func listedPrompts() ([]prompt, error) {
	all, err := skills.All()
	if err != nil {
		return nil, err
	}
	prompts := make([]prompt, 0, len(all))
	for _, skill := range all {
		prompts = append(prompts, prompt{
			Name: skill.Name, Description: skill.Description, Arguments: []promptArgument{serverArgument},
		})
	}
	return prompts, nil
}

type promptGetParams struct {
	Name      string            `json:"name"`
	Arguments map[string]string `json:"arguments"`
}

func parsePromptGet(params json.RawMessage) (promptGetParams, error) {
	var p promptGetParams
	if err := json.Unmarshal(params, &p); err != nil {
		return p, fmt.Errorf("%w: prompts/get: %w", errInvalidParams, err)
	}
	return p, nil
}

func handlePromptsGet(params json.RawMessage) (any, error) {
	p, err := parsePromptGet(params)
	if err != nil {
		return nil, err
	}
	return ownPrompt(p)
}

func ownPrompt(p promptGetParams) (any, error) {
	skill, found, err := skills.Get(p.Name)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("%w: unknown prompt", errInvalidParams)
	}
	text, err := skills.WithServer(skill, p.Arguments["server"])
	if errors.Is(err, skills.ErrInvalidServer) {
		return nil, fmt.Errorf("%w: invalid server name", errInvalidParams)
	}
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"description": skill.Description,
		"messages":    []map[string]any{{"role": "user", "content": map[string]any{"type": "text", "text": text}}},
	}, nil
}
