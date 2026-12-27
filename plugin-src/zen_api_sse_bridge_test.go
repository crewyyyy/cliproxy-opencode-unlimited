package main

import (
	"context"
	"errors"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

type fakeStreamBridgeHost struct {
	emitted  [][]byte
	closed   *hostStreamCloseRequest
	failEmit bool
}

func (h *fakeStreamBridgeHost) Call(method string, payload any, out any) error {
	switch method {
	case pluginabi.MethodHostStreamEmit:
		req, ok := payload.(hostStreamEmitRequest)
		if !ok || req.StreamID != "stream-1" {
			return errors.New("invalid stream emit request")
		}
		if h.failEmit {
			return errors.New("emit failed")
		}
		h.emitted = append(h.emitted, append([]byte(nil), req.Payload...))
		return nil
	case pluginabi.MethodHostStreamClose:
		req, ok := payload.(hostStreamCloseRequest)
		if !ok || req.StreamID != "stream-1" {
			return errors.New("invalid stream close request")
		}
		h.closed = &req
		return nil
	default:
		return errors.New("unexpected stream host callback")
	}
}

func TestPumpPluginStreamEmitsChunksAndClosesHostStream(t *testing.T) {
	host := &fakeStreamBridgeHost{}
	chunks := make(chan pluginapi.ExecutorStreamChunk, 2)
	chunks <- pluginapi.ExecutorStreamChunk{Payload: []byte("data: first\n\n")}
	chunks <- pluginapi.ExecutorStreamChunk{Payload: []byte("data: second\n\n")}
	close(chunks)
	if err := pumpPluginStream(host, "stream-1", chunks, nil); err != nil {
		t.Fatalf("pump stream: %v", err)
	}
	if len(host.emitted) != 2 || string(host.emitted[0]) != "data: first\n\n" || string(host.emitted[1]) != "data: second\n\n" {
		t.Fatalf("emitted chunks = %#v", host.emitted)
	}
	if host.closed == nil || host.closed.Error != "" {
		t.Fatalf("host stream did not close cleanly: %#v", host.closed)
	}
}

func TestPumpPluginStreamClosesWithErrorWithoutLeakingPayload(t *testing.T) {
	host := &fakeStreamBridgeHost{}
	chunks := make(chan pluginapi.ExecutorStreamChunk, 1)
	chunks <- pluginapi.ExecutorStreamChunk{Err: errors.New("OpenCode stream failed")}
	close(chunks)
	if err := pumpPluginStream(host, "stream-1", chunks, nil); err != nil {
		t.Fatalf("pump stream: %v", err)
	}
	if len(host.emitted) != 0 {
		t.Fatalf("error was emitted as a payload: %#v", host.emitted)
	}
	if host.closed == nil || host.closed.Error == "" {
		t.Fatalf("host stream did not close with an error: %#v", host.closed)
	}
}

func TestPumpPluginStreamCancelsProducerWhenHostEmitFails(t *testing.T) {
	host := &fakeStreamBridgeHost{failEmit: true}
	chunks := make(chan pluginapi.ExecutorStreamChunk, 1)
	chunks <- pluginapi.ExecutorStreamChunk{Payload: []byte("data: one\n\n")}
	close(chunks)
	ctx, cancel := context.WithCancel(context.Background())

	if err := pumpPluginStream(host, "stream-1", chunks, cancel); err != nil {
		t.Fatalf("pump stream: %v", err)
	}
	if ctx.Err() == nil {
		t.Fatal("producer context was not canceled after host emit failed")
	}
	if host.closed == nil || host.closed.Error == "" {
		t.Fatalf("host stream did not close with an error: %#v", host.closed)
	}
}

func TestBridgeReturnsSanitizedUpstreamErrorAfterPartialOutput(t *testing.T) {
	host := &fakeStreamBridgeHost{}
	chunks := make(chan pluginapi.ExecutorStreamChunk, 2)
	chunks <- pluginapi.ExecutorStreamChunk{Payload: []byte("data: partial\n\n")}
	chunks <- pluginapi.ExecutorStreamChunk{Err: &openCodeExecutionError{statusCode: 429, message: "OpenCode: FreeUsageLimitError"}}
	close(chunks)
	if err := pumpPluginStream(host, "stream-1", chunks, nil); err != nil {
		t.Fatal(err)
	}
	if len(host.emitted) != 1 || host.closed == nil || host.closed.Error != "OpenCode: FreeUsageLimitError" {
		t.Fatalf("lost error: %#v", host.closed)
	}
}
