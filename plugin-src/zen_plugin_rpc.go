package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

type rpcEnvelope struct {
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code       string `json:"code"`
	Message    string `json:"message"`
	Retryable  bool   `json:"retryable,omitempty"`
	HTTPStatus int    `json:"http_status,omitempty"`
}

type rpcModelRouteRequest struct {
	pluginapi.ModelRouteRequest
	HostCallbackID string `json:"host_callback_id,omitempty"`
}

type rpcExecutorRequest struct {
	pluginapi.ExecutorRequest
	StreamID       string `json:"stream_id,omitempty"`
	HostCallbackID string `json:"host_callback_id,omitempty"`
}

func dispatchPluginMethod(method string, raw []byte) ([]byte, error) {
	switch method {
	case pluginabi.MethodPluginRegister, pluginabi.MethodPluginReconfigure:
		if err := configurePlugin(raw); err != nil {
			return nil, err
		}
		return okEnvelope(pluginRegistration())
	case pluginabi.MethodPluginQuiesce:
		return okEnvelope(struct{}{})
	case pluginabi.MethodPluginShutdown:
		shutdownPlugin()
		return okEnvelope(struct{}{})
	case pluginabi.MethodModelStatic:
		runtime, err := getCurrentRuntime()
		if err != nil {
			return nil, err
		}
		var req pluginapi.StaticModelRequest
		if len(raw) > 0 && json.Unmarshal(raw, &req) != nil {
			return nil, fmt.Errorf("invalid model.static request")
		}
		response, err := staticModels(req, runtime.currentCatalog())
		if err != nil {
			return nil, err
		}
		return okEnvelope(response)
	case pluginabi.MethodModelForAuth:
		var req pluginapi.AuthModelRequest
		if len(raw) > 0 && json.Unmarshal(raw, &req) != nil {
			return nil, fmt.Errorf("invalid model.for_auth request")
		}
		response, err := modelsForAuth(req)
		if err != nil {
			return nil, err
		}
		return okEnvelope(response)
	case pluginabi.MethodModelRoute:
		runtime, err := getCurrentRuntime()
		if err != nil {
			return nil, err
		}
		var req rpcModelRouteRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, fmt.Errorf("invalid model.route request")
		}
		return okEnvelope(routeModel(req.ModelRouteRequest, runtime.currentCatalog(), runtime.settings.ModelPrefix))
	case pluginabi.MethodResponseInterceptAfter:
		runtime, err := getCurrentRuntime()
		if err != nil {
			return nil, err
		}
		var req pluginapi.ResponseInterceptRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, fmt.Errorf("invalid response.intercept_after request")
		}
		return okEnvelope(interceptResponse(req, runtime.currentCatalog()))
	case pluginabi.MethodExecutorIdentifier:
		return okEnvelope(map[string]string{"identifier": pluginID})
	case pluginabi.MethodExecutorExecute:
		runtime, err := getCurrentRuntime()
		if err != nil {
			return nil, err
		}
		var req rpcExecutorRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, fmt.Errorf("invalid executor.execute request")
		}
		response, err := executeWithSessionStore(context.Background(), req.ExecutorRequest, runtime.pools, runtime.rotation, runtime.settings, runtime.sessionIDs, runtime.currentCatalog(), runtime.openCodeBaseURL, runtime.clientFactory)
		if err != nil {
			return errorEnvelopeFromError("executor_error", err), nil
		}
		return okEnvelope(response)
	case pluginabi.MethodExecutorExecuteStream:
		runtime, err := getCurrentRuntime()
		if err != nil {
			return nil, err
		}
		var req rpcExecutorRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, fmt.Errorf("invalid executor.execute_stream request")
		}
		if req.StreamID == "" {
			return errorEnvelope("executor_error", "stream_id is required"), nil
		}
		stream, err := executeStreamWithSessionStore(context.Background(), req.ExecutorRequest, runtime.pools, runtime.rotation, runtime.settings, runtime.sessionIDs, runtime.currentCatalog(), runtime.openCodeBaseURL, runtime.clientFactory)
		if err != nil {
			_ = runtime.host.Call(pluginabi.MethodHostStreamClose, hostStreamCloseRequest{StreamID: req.StreamID, Error: err.Error()}, nil)
			return errorEnvelopeFromError("executor_error", err), nil
		}
		go func() { _ = pumpPluginStream(runtime.host, req.StreamID, stream.Chunks, stream.Cancel) }()
		return okEnvelope(map[string]any{"headers": stream.Headers})
	case pluginabi.MethodExecutorCountTokens:
		return okEnvelope(pluginapi.ExecutorResponse{Payload: []byte(`{"input_tokens":0}`)})
	case pluginabi.MethodExecutorHTTPRequest:
		return errorEnvelope("unsupported_method", "executor.http_request is not supported"), nil
	case pluginabi.MethodManagementRegister:
		return okEnvelope(buildManagementRegistration())
	case pluginabi.MethodManagementHandle:
		runtime, err := getCurrentRuntime()
		if err != nil {
			return nil, err
		}
		response, err := handleManagementRequest(raw, runtime)
		if err != nil {
			return errorEnvelope("management_error", "management request failed"), nil
		}
		return okEnvelope(response)
	default:
		return errorEnvelope("unknown_method", fmt.Sprintf("unsupported method: %s", method)), nil
	}
}

func okEnvelope(value any) ([]byte, error) {
	result, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	return json.Marshal(rpcEnvelope{OK: true, Result: result})
}

func errorEnvelope(code, message string) []byte {
	return errorEnvelopeWithStatus(code, message, 0)
}

func errorEnvelopeFromError(code string, err error) []byte {
	if err == nil {
		return errorEnvelope(code, "plugin operation failed")
	}
	status := 0
	var statusError interface{ StatusCode() int }
	if errors.As(err, &statusError) {
		status = statusError.StatusCode()
	}
	return errorEnvelopeWithStatus(code, err.Error(), status)
}

func errorEnvelopeWithStatus(code, message string, status int) []byte {
	payload, err := json.Marshal(rpcEnvelope{
		OK:    false,
		Error: &rpcError{Code: code, Message: message, HTTPStatus: status},
	})
	if err != nil {
		return []byte(`{"ok":false,"error":{"code":"encoding_failed","message":"failed to encode plugin error"}}`)
	}
	return payload
}
