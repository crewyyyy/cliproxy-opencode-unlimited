package main

import (
	"encoding/json"
	"fmt"
)

type HostCaller interface {
	Call(method string, payload any, out any) error
}

type cHostCaller struct{}

type HostCallbackError struct {
	Code       string
	Message    string
	HTTPStatus int
	Retryable  bool
}

func (e *HostCallbackError) Error() string {
	if e == nil {
		return "host callback failed"
	}
	if e.HTTPStatus > 0 {
		return fmt.Sprintf("host callback returned HTTP %d", e.HTTPStatus)
	}
	if e.Code != "" {
		return fmt.Sprintf("host callback failed: %s", e.Code)
	}
	return "host callback failed"
}

func decodeHostCallbackEnvelope(method string, raw []byte) (json.RawMessage, error) {
	var envelope rpcEnvelope
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return nil, fmt.Errorf("decode host callback %s envelope", method)
	}
	if !envelope.OK {
		hostErr := &HostCallbackError{Code: "host_error"}
		if envelope.Error != nil {
			hostErr.Code = envelope.Error.Code
			hostErr.Message = envelope.Error.Message
			hostErr.HTTPStatus = envelope.Error.HTTPStatus
			hostErr.Retryable = envelope.Error.Retryable
		}
		return nil, hostErr
	}
	return append(json.RawMessage(nil), envelope.Result...), nil
}

func (cHostCaller) Call(method string, payload any, out any) error {
	result, err := callHostAPI(method, payload)
	if err != nil {
		return err
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(result, out); err != nil {
		return fmt.Errorf("decode host callback result")
	}
	return nil
}
