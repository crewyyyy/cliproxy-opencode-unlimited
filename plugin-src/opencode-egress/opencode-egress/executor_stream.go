package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const maxOpenCodeSSEEventBytes = 1 << 20

type openCodeStream struct {
	Headers http.Header
	Chunks  <-chan pluginapi.ExecutorStreamChunk
	Cancel  context.CancelFunc
}

func executeStream(ctx context.Context, req pluginapi.ExecutorRequest, pools *poolStore, rotation *RotationManager, settings pluginSettings) (*openCodeStream, error) {
	return executeStreamWithClientFactory(ctx, req, pools, rotation, settings, defaultOpenCodeBaseURL, newProxyHTTPClient)
}

func executeStreamWithClientFactory(ctx context.Context, req pluginapi.ExecutorRequest, pools *poolStore, rotation *RotationManager, settings pluginSettings, baseURL string, clientFactory openCodeClientFactory) (*openCodeStream, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if pools == nil || rotation == nil || clientFactory == nil {
		return nil, fmt.Errorf("OpenCode executor is unavailable")
	}
	if !req.Stream {
		return nil, fmt.Errorf("non-streaming request sent to stream executor")
	}
	if !supportsOpenCodeExecutorFormat(req.Format) {
		return nil, fmt.Errorf("unsupported OpenCode executor format")
	}
	apiKey := pools.OpenCodeAPIKey()
	if apiKey == "" {
		return nil, fmt.Errorf("OpenCode API key is not configured")
	}
	model, err := stripModelPrefix(req.Model, settings.ModelPrefix)
	if err != nil {
		return nil, err
	}
	body := req.Payload
	if len(body) == 0 {
		body = req.OriginalRequest
	}
	body, err = rewriteModelField(body, model)
	if err != nil {
		return nil, err
	}
	family := pools.Snapshot().ActiveFamily

	for attempt := 0; attempt <= maxFailedCustomHops; attempt++ {
		entry, err := activeProxy(pools.Snapshot(), family)
		if err != nil {
			return nil, err
		}
		requestCtx, cancelRequest := context.WithCancel(ctx)
		response, err := doOpenCodeRequest(requestCtx, req, body, baseURL, apiKey, entry, clientFactory)
		if err != nil {
			cancelRequest()
			return nil, err
		}
		if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
			responseBody, readErr := readOpenCodeResponse(response.Body)
			cancelRequest()
			if readErr != nil {
				return nil, fmt.Errorf("OpenCode response could not be read")
			}
			if !isOpenCodeFreeLimit(response.StatusCode, response.Header, responseBody) {
				return nil, fmt.Errorf("OpenCode upstream returned HTTP %d", response.StatusCode)
			}
			retry, err := rotateFailedProxy(ctx, rotation, family, entry.ID)
			if err != nil {
				return nil, err
			}
			if !retry {
				return nil, fmt.Errorf("OpenCode free-tier limit remains")
			}
			continue
		}

		reader := bufio.NewReader(response.Body)
		first, quotaBeforePayload, err := readOpenCodeStreamPrelude(reader)
		if err != nil {
			_ = response.Body.Close()
			cancelRequest()
			return nil, fmt.Errorf("OpenCode stream could not be read")
		}
		if quotaBeforePayload {
			_ = response.Body.Close()
			cancelRequest()
			retry, err := rotateFailedProxy(ctx, rotation, family, entry.ID)
			if err != nil {
				return nil, err
			}
			if !retry {
				return nil, fmt.Errorf("OpenCode free-tier limit remains")
			}
			continue
		}

		chunks := make(chan pluginapi.ExecutorStreamChunk, 1)
		stream := &openCodeStream{Headers: safeResponseHeaders(response.Header), Chunks: chunks, Cancel: cancelRequest}
		go pumpOpenCodeStream(requestCtx, reader, response.Body, chunks, pools, rotation, family, entry.ID, first, cancelRequest)
		return stream, nil
	}
	return nil, fmt.Errorf("OpenCode free-tier limit remains after proxy rotation")
}

func readOpenCodeStreamPrelude(reader *bufio.Reader) ([]byte, bool, error) {
	var prelude []byte
	for {
		event, err := readOpenCodeSSEEvent(reader)
		if len(event) > 0 {
			prelude = append(prelude, event...)
			if isOpenCodeErrorEvent(event) {
				return prelude, isOpenCodeFreeLimit(http.StatusBadRequest, nil, event), nil
			}
			if hasSSEData(event) {
				return prelude, false, nil
			}
		}
		if err == io.EOF {
			return prelude, false, nil
		}
		if err != nil {
			return nil, false, err
		}
	}
}

func readOpenCodeSSEEvent(reader *bufio.Reader) ([]byte, error) {
	var event []byte
	for {
		line, err := reader.ReadBytes('\n')
		if len(event)+len(line) > maxOpenCodeSSEEventBytes {
			return nil, fmt.Errorf("OpenCode stream event is too large")
		}
		event = append(event, line...)
		if err != nil && err != io.EOF {
			return event, err
		}
		if strings.TrimSpace(string(line)) == "" {
			return event, err
		}
		if err == io.EOF {
			return event, io.EOF
		}
	}
}

func isOpenCodeErrorEvent(payload []byte) bool {
	for _, line := range strings.Split(string(payload), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		var event struct {
			Error json.RawMessage `json:"error"`
		}
		if err := json.Unmarshal([]byte(data), &event); err == nil && len(event.Error) > 0 {
			return isOpenCodeFreeLimit(http.StatusBadRequest, nil, event.Error)
		}
	}
	return false
}

func hasSSEData(event []byte) bool {
	for _, line := range strings.Split(string(event), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "data:") {
			return true
		}
	}
	return false
}

func pumpOpenCodeStream(ctx context.Context, reader *bufio.Reader, body io.ReadCloser, chunks chan<- pluginapi.ExecutorStreamChunk, pools *poolStore, rotation *RotationManager, family EgressFamily, proxyID string, first []byte, cancel context.CancelFunc) {
	defer close(chunks)
	defer cancel()
	defer body.Close()
	if len(first) > 0 && !sendOpenCodeChunk(ctx, chunks, pluginapi.ExecutorStreamChunk{Payload: first}) {
		return
	}
	for {
		event, err := readOpenCodeSSEEvent(reader)
		if len(event) > 0 {
			if isOpenCodeErrorEvent(event) && isOpenCodeFreeLimit(http.StatusBadRequest, nil, event) {
				rotateAfterLateQuota(rotation, family, proxyID)
				_ = sendOpenCodeChunk(ctx, chunks, pluginapi.ExecutorStreamChunk{Payload: event})
				_ = sendOpenCodeChunk(ctx, chunks, pluginapi.ExecutorStreamChunk{Err: errors.New("OpenCode stream failed")})
				return
			}
			if !sendOpenCodeChunk(ctx, chunks, pluginapi.ExecutorStreamChunk{Payload: event}) {
				return
			}
		}
		if err == io.EOF {
			_ = rotation.markSuccess(family, proxyID)
			return
		}
		if err != nil {
			_ = sendOpenCodeChunk(ctx, chunks, pluginapi.ExecutorStreamChunk{Err: errors.New("OpenCode stream read failed")})
			return
		}
	}
}

func sendOpenCodeChunk(ctx context.Context, chunks chan<- pluginapi.ExecutorStreamChunk, chunk pluginapi.ExecutorStreamChunk) bool {
	select {
	case <-ctx.Done():
		return false
	case chunks <- chunk:
		return true
	}
}

func rotateAfterLateQuota(rotation *RotationManager, family EgressFamily, proxyID string) {
	if rotation == nil {
		return
	}
	decision, err := rotation.rotateAfterQuota(family, proxyID)
	if err != nil || decision.Stale || !decision.PausedUntil.IsZero() || decision.Rotate || decision.Wait <= 0 {
		return
	}
	time.AfterFunc(decision.Wait, func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		_, _ = rotateFailedProxy(ctx, rotation, family, proxyID)
	})
}
