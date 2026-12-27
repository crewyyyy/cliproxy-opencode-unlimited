package main

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Captured OpenCode 2.x CLI data from opencode2api v1.5.2 (GPL-3.0).
//
//go:embed opencode_prompt_v2.txt
var openCodePromptV2 string

//go:embed opencode_tools.json
var openCodeToolsV2 []byte

var openCodeToolOrder = []string{
	"edit", "execute", "glob", "grep", "question", "read", "shell",
	"skill", "subagent", "webfetch", "websearch", "write", "patch",
}

const openCodePromptMarker = "You are opencode, an interactive CLI tool"

const openCodeSkills = `Skills provide specialized instructions and workflows for specific tasks.
Use the skill tool to load a skill when a task matches its description.
<available_skills>
  <skill>
    <name>customize-opencode</name>
    <description>Use ONLY when the user is editing or creating opencode's own configuration: opencode.json, opencode.jsonc, files under .opencode/, or files under ~/.config/opencode/. Also use when creating or fixing opencode agents, subagents, skills, plugins, MCP servers, or permission rules. Do not use for the user's own application code, or for any project that is not configuring opencode itself.</description>
    <location>&lt;built-in&gt;</location>
  </skill>
</available_skills>`

// shapeFreeChatRequest adapts a public Chat request to the OpenCode 2.x agent wire shape.
func shapeFreeChatRequest(document map[string]json.RawMessage, model string) error {
	var messages []map[string]any
	if len(document["messages"]) > 0 {
		if err := json.Unmarshal(document["messages"], &messages); err != nil {
			return fmt.Errorf("decode OpenCode chat messages: %w", err)
		}
	}
	if len(messages) > 0 {
		var system []string
		kept := make([]map[string]any, 0, len(messages)+1)
		for _, message := range messages {
			role, _ := message["role"].(string)
			if role != "system" && role != "developer" {
				kept = append(kept, message)
				continue
			}
			system = append(system, openCodeInstructionText(message["content"])...)
		}
		if len(system) == 0 || !strings.Contains(strings.Join(system, "\n"), openCodePromptMarker) {
			prompt := openCodePromptV2 + "You are powered by the model named " + model + ". The exact model ID is opencode/" + model + "\n" +
				"Here is some useful information about the environment you are running in:\n<env>\n" +
				"  Working directory: unknown\n  Workspace root folder: unknown\n  Is directory a git repo: unknown\n  Platform: unknown\n" +
				"  Today's date: " + time.Now().UTC().Format("Mon Jan 02 2006") + "\n</env>\n" + openCodeSkills
			if len(system) != 0 {
				prompt += "\n\n" + strings.Join(system, "\n")
			}
			kept = append([]map[string]any{{"role": "system", "content": prompt}}, kept...)
		} else {
			kept = messages
		}
		encoded, err := json.Marshal(kept)
		if err != nil {
			return err
		}
		document["messages"] = encoded
	}
	var definitions map[string]struct {
		Description string          `json:"description"`
		Parameters  json.RawMessage `json:"parameters"`
	}
	if err := json.Unmarshal(openCodeToolsV2, &definitions); err != nil {
		return fmt.Errorf("decode OpenCode tool definitions: %w", err)
	}
	var tools []any
	if len(document["tools"]) > 0 {
		if err := json.Unmarshal(document["tools"], &tools); err != nil {
			return fmt.Errorf("decode OpenCode tools: %w", err)
		}
	}
	wireNames := make(map[string]string)
	for _, raw := range tools {
		tool, _ := raw.(map[string]any)
		function, _ := tool["function"].(map[string]any)
		name, _ := function["name"].(string)
		if name == "" {
			continue
		}
		wireName := clientToolWireName(name)
		function["name"] = wireName
		wireNames[name] = wireName
		if description, ok := function["description"].(string); ok {
			function["description"] = strings.ReplaceAll(description, " ", "\u00a0")
		}
	}
	if len(wireNames) > 0 && len(document["messages"]) > 0 {
		var history []map[string]any
		if err := json.Unmarshal(document["messages"], &history); err != nil {
			return err
		}
		for _, message := range history {
			calls, _ := message["tool_calls"].([]any)
			for _, raw := range calls {
				call, _ := raw.(map[string]any)
				function, _ := call["function"].(map[string]any)
				name, _ := function["name"].(string)
				if mapped := wireNames[name]; mapped != "" {
					function["name"] = mapped
				}
			}
		}
		encoded, err := json.Marshal(history)
		if err != nil {
			return err
		}
		document["messages"] = encoded
	}
	for _, name := range openCodeToolOrder {
		definition, ok := definitions[name]
		if !ok {
			return fmt.Errorf("missing OpenCode tool definition: %s", name)
		}
		tools = append(tools, map[string]any{"type": "function", "function": map[string]any{
			"name": name, "description": definition.Description,
			"parameters": definition.Parameters, "strict": false,
		}})
	}
	encoded, err := json.Marshal(tools)
	if err != nil {
		return err
	}
	document["tools"] = encoded
	document["stream"] = json.RawMessage(`true`)
	document["stream_options"] = json.RawMessage(`{"include_usage":true}`)
	return nil
}

func openCodeInstructionText(value any) []string {
	switch typed := value.(type) {
	case string:
		if strings.TrimSpace(typed) != "" {
			return []string{typed}
		}
	case []any:
		var parts []string
		for _, item := range typed {
			parts = append(parts, openCodeInstructionText(item)...)
		}
		return parts
	case map[string]any:
		if text, ok := typed["text"]; ok {
			return openCodeInstructionText(text)
		}
		if content, ok := typed["content"]; ok {
			return openCodeInstructionText(content)
		}
	}
	return nil
}
