package main

import (
	"encoding/json"
	"testing"
)

func TestDispatchPluginRegisterReturnsProviderCapabilities(t *testing.T) {
	raw, err := dispatchPluginMethod("plugin.register", nil)
	if err != nil {
		t.Fatalf("dispatch plugin.register: %v", err)
	}
	var got struct {
		OK     bool            `json:"ok"`
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	if !got.OK {
		t.Fatal("plugin.register returned a failed envelope")
	}
	var reg pluginRegistrationResponse
	if err := json.Unmarshal(got.Result, &reg); err != nil {
		t.Fatalf("decode registration: %v", err)
	}
	if reg.Metadata.Name != "cliproxy-opencode-unlimited" || !reg.Capabilities.Executor || !reg.Capabilities.ModelRouter {
		t.Fatalf("unexpected registration: %+v", reg)
	}
}

func TestDispatchUnknownMethodReturnsStableError(t *testing.T) {
	raw, err := dispatchPluginMethod("not.a.real.method", nil)
	if err != nil {
		t.Fatalf("dispatch unknown method: %v", err)
	}
	var got struct {
		OK    bool `json:"ok"`
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	if got.OK || got.Error.Code != "unknown_method" {
		t.Fatalf("unexpected unknown-method envelope: %+v", got)
	}
}
