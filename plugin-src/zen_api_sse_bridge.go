package main

import (
	"context"
	"fmt"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

type hostStreamEmitRequest struct {
	StreamID string `json:"stream_id"`
	Payload  []byte `json:"payload,omitempty"`
	Error    string `json:"error,omitempty"`
}

type hostStreamCloseRequest struct {
	StreamID string `json:"stream_id"`
	Error    string `json:"error,omitempty"`
}

func pumpPluginStream(host HostCaller, streamID string, chunks <-chan pluginapi.ExecutorStreamChunk, cancel context.CancelFunc) error {
	if cancel != nil {
		defer cancel()
	}
	if host == nil || streamID == "" || chunks == nil {
		return fmt.Errorf("plugin stream bridge is unavailable")
	}
	closeError := ""
	for chunk := range chunks {
		if chunk.Err != nil {
			closeError = "OpenCode stream failed"
			if rejection, ok := chunk.Err.(*openCodeExecutionError); ok {
				closeError = rejection.Error()
			}
			if cancel != nil {
				cancel()
			}
			break
		}
		if len(chunk.Payload) == 0 {
			continue
		}
		request := hostStreamEmitRequest{StreamID: streamID, Payload: append([]byte(nil), chunk.Payload...)}
		if err := host.Call(pluginabi.MethodHostStreamEmit, request, nil); err != nil {
			closeError = "OpenCode stream bridge failed"
			if cancel != nil {
				cancel()
			}
			break
		}
	}
	if err := host.Call(pluginabi.MethodHostStreamClose, hostStreamCloseRequest{StreamID: streamID, Error: closeError}, nil); err != nil {
		return fmt.Errorf("close OpenCode stream bridge")
	}
	return nil
}
