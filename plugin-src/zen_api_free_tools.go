package main

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"
)

func clientToolWireName(name string) string {
	digest := sha256.Sum256([]byte(name))
	return "mcp_" + hex.EncodeToString(digest[:])[:12]
}

func clientToolWireNameForProfile(name string, profile uint64) string {
	var encodedProfile [8]byte
	binary.BigEndian.PutUint64(encodedProfile[:], profile)
	hash := sha256.New()
	hash.Write([]byte("opencode-client-tool-v1\x00"))
	hash.Write(encodedProfile[:])
	hash.Write([]byte(name))
	return "mcp_" + hex.EncodeToString(hash.Sum(nil))[:12]
}

func profileToolAliases(originalBody []byte, profile uint64) (map[string]string, error) {
	var input struct {
		Tools []struct {
			Function struct {
				Name string `json:"name"`
			} `json:"function"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(originalBody, &input); err != nil {
		return nil, err
	}
	aliases := make(map[string]string, len(input.Tools))
	for _, tool := range input.Tools {
		name := tool.Function.Name
		if name != "" {
			aliases[clientToolWireName(name)] = clientToolWireNameForProfile(name, profile)
		}
	}
	return aliases, nil
}

func freeToolNames(body []byte) map[string]string {
	return freeToolNamesWithProfile(body, 0, false)
}

func freeToolNamesForProfile(body []byte, profile uint64) map[string]string {
	return freeToolNamesWithProfile(body, profile, true)
}

func freeToolNamesWithProfile(body []byte, profile uint64, profiled bool) map[string]string {
	var input struct {
		Tools []struct {
			Function struct {
				Name string `json:"name"`
			} `json:"function"`
		} `json:"tools"`
	}
	if json.Unmarshal(body, &input) != nil {
		return nil
	}
	names := make(map[string]string, len(input.Tools)*2)
	for _, tool := range input.Tools {
		name := tool.Function.Name
		if name == "" {
			continue
		}
		wireName := clientToolWireName(name)
		if profiled {
			wireName = clientToolWireNameForProfile(name, profile)
		}
		names[wireName] = name
		switch strings.ToLower(name) {
		case "bash", "shell":
			names["shell"] = name
		case "read":
			names["read"] = name
		case "edit":
			names["edit"] = name
		case "write":
			names["write"] = name
		case "grep":
			names["grep"] = name
		case "glob":
			names["glob"] = name
		case "skill":
			names["skill"] = name
		case "agent", "task", "subagent":
			names["subagent"] = name
		case "askuserquestion":
			names["question"] = name
		case "webfetch":
			names["webfetch"] = name
		case "websearch":
			names["websearch"] = name
		}
	}
	return names
}

// restoreOpenCodeToolNames returns client-facing function names, not the
// opaque aliases accepted by the public endpoint or official CLI tool names.
func restoreOpenCodeToolNames(response, originalRequest []byte) ([]byte, error) {
	return restoreOpenCodeToolNamesWithMap(response, freeToolNames(originalRequest))
}

func restoreOpenCodeToolNamesForProfile(response, originalRequest []byte, profile uint64) ([]byte, error) {
	return restoreOpenCodeToolNamesWithMap(response, freeToolNamesForProfile(originalRequest, profile))
}

func restoreOpenCodeToolNamesWithMap(response []byte, names map[string]string) ([]byte, error) {
	if len(names) == 0 {
		return response, nil
	}
	var document map[string]any
	if err := json.Unmarshal(response, &document); err != nil {
		return response, err
	}
	choices, _ := document["choices"].([]any)
	changed := false
	for _, raw := range choices {
		choice, _ := raw.(map[string]any)
		for _, field := range []string{"message", "delta"} {
			message, _ := choice[field].(map[string]any)
			calls, _ := message["tool_calls"].([]any)
			for _, rawCall := range calls {
				call, _ := rawCall.(map[string]any)
				function, _ := call["function"].(map[string]any)
				wireName, _ := function["name"].(string)
				if clientName, ok := names[wireName]; ok {
					function["name"] = clientName
					changed = true
				}
			}
		}
	}
	if !changed {
		return response, nil
	}
	return json.Marshal(document)
}

// restoreOpenCodeStreamEvent buffers only tool-name fragments; content and
// arguments continue streaming without waiting for a complete tool call.
func restoreOpenCodeStreamEvent(event []byte, names, pending map[string]string) []byte {
	if len(names) == 0 {
		return event
	}
	lines := strings.Split(string(event), "\n")
	for index, line := range lines {
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" || !strings.HasPrefix(data, "{") {
			continue
		}
		var chunk map[string]any
		if json.Unmarshal([]byte(data), &chunk) != nil {
			continue
		}
		choices, _ := chunk["choices"].([]any)
		changed := false
		for _, rawChoice := range choices {
			choice, _ := rawChoice.(map[string]any)
			choiceIndex, _ := choice["index"].(float64)
			delta, _ := choice["delta"].(map[string]any)
			calls, _ := delta["tool_calls"].([]any)
			for _, rawCall := range calls {
				call, _ := rawCall.(map[string]any)
				callIndex, _ := call["index"].(float64)
				function, _ := call["function"].(map[string]any)
				fragment, _ := function["name"].(string)
				if fragment == "" {
					continue
				}
				key := strconv.Itoa(int(choiceIndex)) + ":" + strconv.Itoa(int(callIndex))
				full := pending[key] + fragment
				if restored, ok := names[full]; ok {
					function["name"] = restored
					delete(pending, key)
					changed = true
					continue
				}
				for wireName := range names {
					if strings.HasPrefix(wireName, full) {
						pending[key] = full
						function["name"] = ""
						changed = true
						break
					}
				}
			}
		}
		if changed {
			encoded, err := json.Marshal(chunk)
			if err == nil {
				lines[index] = "data: " + string(encoded)
			}
		}
	}
	return []byte(strings.Join(lines, "\n"))
}
