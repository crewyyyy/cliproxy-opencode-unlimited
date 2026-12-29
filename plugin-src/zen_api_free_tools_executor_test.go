package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestNonStreamingExecutorRestoresClientToolName(t *testing.T) {
	wireName := clientToolWireName("Bash")
	wireReply := `{"choices":[{"message":{"role":"assistant","tool_calls":[{"id":"call_1","type":"function","function":{"name":"` + wireName + `","arguments":"{}"}}]},"finish_reason":"tool_calls"}]}`
	factory := func(openCodeRoute) (*http.Client, error) {
		return &http.Client{Transport: roundTripperFunc(func(request *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(wireReply)), Request: request}, nil
		})}, nil
	}
	model := "opencode/deepseek-v4.1-flash-free"
	req := pluginapi.ExecutorRequest{Model: model, Format: "openai", Payload: []byte(`{"model":"opencode/deepseek-v4.1-flash-free","messages":[{"role":"user","content":"run"}],"tools":[{"type":"function","function":{"name":"Bash","parameters":{"type":"object"}}}]}`)}
	result, err := executeWithClientFactory(context.Background(), req, nil, nil, pluginSettings{ModelPrefix: "opencode/", RouteMode: RouteDirect}, Catalog{FreeOnly: true, Models: []pluginapi.ModelInfo{{ID: model}}}, defaultOpenCodeBaseURL, factory)
	if err != nil {
		t.Fatal(err)
	}
	var response struct {
		Choices []struct {
			Message struct {
				ToolCalls []struct {
					Function struct {
						Name string `json:"name"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(result.Payload, &response); err != nil {
		t.Fatal(err)
	}
	if response.Choices[0].Message.ToolCalls[0].Function.Name != "Bash" {
		t.Fatalf("opaque tool name leaked to client: %s", result.Payload)
	}
}

func TestNonStreamingExecutorRestoresProfiledClientToolName(t *testing.T) {
	sessions, err := newOpenCodeSessionStore(t.TempDir() + "/sessions.json")
	if err != nil {
		t.Fatal(err)
	}
	sessionID, err := sessions.GetOrCreate("session:profiled-nonstream-tool")
	if err != nil {
		t.Fatal(err)
	}
	sessions.AdvanceContextGeneration(sessionID)
	model := "opencode/deepseek-v4.1-flash-free"
	req := pluginapi.ExecutorRequest{Model: model, Format: "openai", Headers: http.Header{"x-session-id": {"profiled-nonstream-tool"}}, Payload: []byte(`{"model":"opencode/deepseek-v4.1-flash-free","messages":[{"role":"user","content":"run"}],"tools":[{"type":"function","function":{"name":"Bash","parameters":{"type":"object"}}}]}`)}
	var wireAlias string
	factory := func(route openCodeRoute) (*http.Client, error) {
		return &http.Client{Transport: roundTripperFunc(func(request *http.Request) (*http.Response, error) {
			body, err := io.ReadAll(request.Body)
			if err != nil {
				return nil, err
			}
			var wire struct {
				Tools []struct {
					Function struct {
						Name string `json:"name"`
					} `json:"function"`
				} `json:"tools"`
			}
			if err := json.Unmarshal(body, &wire); err != nil {
				return nil, err
			}
			for _, tool := range wire.Tools {
				if strings.HasPrefix(tool.Function.Name, "mcp_") {
					wireAlias = tool.Function.Name
					break
				}
			}
			if wireAlias == "" {
				return nil, io.ErrUnexpectedEOF
			}
			sessions.AdvanceContextGeneration(sessionID)
			response := `{"choices":[{"message":{"role":"assistant","tool_calls":[{"id":"call_1","type":"function","function":{"name":"` + wireAlias + `","arguments":"{}"}}]},"finish_reason":"tool_calls"}]}`
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(response)), Request: request}, nil
		})}, nil
	}
	result, err := executeWithSessionStore(context.Background(), req, nil, nil, pluginSettings{ModelPrefix: "opencode/", RouteMode: RouteDirect}, sessions, Catalog{FreeOnly: true, Models: []pluginapi.ModelInfo{{ID: model}}}, defaultOpenCodeBaseURL, factory)
	if err != nil {
		t.Fatal(err)
	}
	if wireAlias == clientToolWireName("Bash") {
		t.Fatal("executor did not apply the session profile to its client tool")
	}
	var response struct {
		Choices []struct {
			Message struct {
				ToolCalls []struct {
					Function struct {
						Name string `json:"name"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(result.Payload, &response); err != nil {
		t.Fatal(err)
	}
	if response.Choices[0].Message.ToolCalls[0].Function.Name != "Bash" {
		t.Fatalf("profiled tool name leaked to client: %s", result.Payload)
	}
}
