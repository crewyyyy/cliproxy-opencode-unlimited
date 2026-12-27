package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// collapseOpenCodeChatSSE converts an upstream Chat stream into the JSON body
// expected by a caller that made a non-streaming request.
func collapseOpenCodeChatSSE(body []byte) ([]byte, error) {
	type functionCall struct {
		ID       string `json:"id,omitempty"`
		Type     string `json:"type"`
		Function struct {
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
		} `json:"function"`
	}
	type choice struct {
		Index   int            `json:"index"`
		Message map[string]any `json:"message"`
		Finish  string         `json:"finish_reason"`
	}
	choices := make(map[int]*choice)
	calls := make(map[int]map[int]*functionCall)
	var id, model string
	var created any
	var usage json.RawMessage
	seen := false
	reader := bufio.NewReader(bytes.NewReader(body))
	for {
		event, err := readOpenCodeSSEEvent(reader)
		if err != nil && err != io.EOF {
			return nil, fmt.Errorf("read OpenCode Chat stream: %w", err)
		}
		if len(event) > 0 {
			if _, rejection := inspectStreamEvent(event, nil); rejection != nil {
				return nil, rejection
			}
			var parts []string
			for line := range strings.SplitSeq(string(event), "\n") {
				if strings.HasPrefix(line, "data:") {
					parts = append(parts, strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
				}
			}
			data := strings.TrimSpace(strings.Join(parts, "\n"))
			if data != "" && data != "[DONE]" {
				var chunk struct {
					ID      string          `json:"id"`
					Model   string          `json:"model"`
					Created json.RawMessage `json:"created"`
					Usage   json.RawMessage `json:"usage"`
					Choices []struct {
						Index int `json:"index"`
						Delta struct {
							Role      string `json:"role"`
							Content   string `json:"content"`
							Reasoning string `json:"reasoning_content"`
							ToolCalls []struct {
								Index    int    `json:"index"`
								ID       string `json:"id"`
								Type     string `json:"type"`
								Function struct {
									Name      string `json:"name"`
									Arguments string `json:"arguments"`
								} `json:"function"`
							} `json:"tool_calls"`
						} `json:"delta"`
						Finish *string `json:"finish_reason"`
					} `json:"choices"`
				}
				if err := json.Unmarshal([]byte(data), &chunk); err != nil {
					return nil, fmt.Errorf("decode OpenCode Chat event: %w", err)
				}
				seen = true
				if chunk.ID != "" {
					id = chunk.ID
				}
				if chunk.Model != "" {
					model = chunk.Model
				}
				if len(chunk.Created) > 0 {
					created = chunk.Created
				}
				if len(chunk.Usage) > 0 && string(chunk.Usage) != "null" {
					usage = chunk.Usage
				}
				for _, part := range chunk.Choices {
					current := choices[part.Index]
					if current == nil {
						current = &choice{Index: part.Index, Message: map[string]any{"role": "assistant", "content": ""}}
						choices[part.Index] = current
					}
					current.Message["content"] = current.Message["content"].(string) + part.Delta.Content
					if part.Delta.Reasoning != "" {
						text, _ := current.Message["reasoning_content"].(string)
						current.Message["reasoning_content"] = text + part.Delta.Reasoning
					}
					if part.Finish != nil {
						current.Finish = *part.Finish
					}
					if len(part.Delta.ToolCalls) != 0 {
						if calls[part.Index] == nil {
							calls[part.Index] = make(map[int]*functionCall)
						}
						for _, fragment := range part.Delta.ToolCalls {
							call := calls[part.Index][fragment.Index]
							if call == nil {
								call = &functionCall{Type: "function"}
								calls[part.Index][fragment.Index] = call
							}
							if fragment.ID != "" {
								call.ID = fragment.ID
							}
							call.Function.Name += fragment.Function.Name
							call.Function.Arguments += fragment.Function.Arguments
						}
					}
				}
			}
		}
		if err == io.EOF {
			break
		}
	}
	if !seen || len(choices) == 0 {
		return nil, fmt.Errorf("OpenCode Chat stream contained no completion")
	}
	ordered := make([]choice, 0, len(choices))
	for index := 0; index < len(choices); index++ {
		current := choices[index]
		if current == nil {
			return nil, fmt.Errorf("OpenCode Chat stream has a missing choice")
		}
		if fragments := calls[index]; len(fragments) != 0 {
			orderedCalls := make([]*functionCall, 0, len(fragments))
			for callIndex := 0; callIndex < len(fragments); callIndex++ {
				call := fragments[callIndex]
				if call == nil {
					return nil, fmt.Errorf("OpenCode Chat stream has a missing tool call")
				}
				orderedCalls = append(orderedCalls, call)
			}
			current.Message["tool_calls"] = orderedCalls
		}
		ordered = append(ordered, *current)
	}
	result := map[string]any{"id": id, "object": "chat.completion", "model": model, "choices": ordered}
	if created != nil {
		result["created"] = created
	}
	if len(usage) != 0 {
		result["usage"] = usage
	}
	return json.Marshal(result)
}
