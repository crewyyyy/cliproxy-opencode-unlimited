package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const maxOpenCodeSSEEventBytes = 1 << 20

type openCodeStream struct {
	Headers http.Header
	Chunks  <-chan pluginapi.ExecutorStreamChunk
	Cancel  context.CancelFunc
}

func executeStream(ctx context.Context, req pluginapi.ExecutorRequest, pools *poolStore, rotation *RotationManager, settings pluginSettings, catalog Catalog) (*openCodeStream, error) {
	return executeStreamWithClientFactory(ctx, req, pools, rotation, settings, catalog, defaultOpenCodeBaseURL, newOpenCodeHTTPClient)
}

func executeStreamWithClientFactory(ctx context.Context, req pluginapi.ExecutorRequest, pools *poolStore, rotation *RotationManager, settings pluginSettings, catalog Catalog, baseURL string, clientFactory openCodeClientFactory) (*openCodeStream, error) {
	return executeStreamWithSessionStore(ctx, req, pools, rotation, settings, nil, catalog, baseURL, clientFactory)
}

func executeStreamWithSessionStore(ctx context.Context, req pluginapi.ExecutorRequest, pools *poolStore, rotation *RotationManager, settings pluginSettings, sessionStore *openCodeSessionStore, catalog Catalog, baseURL string, clientFactory openCodeClientFactory) (*openCodeStream, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if clientFactory == nil || settings.RouteMode == RouteProxyPool && (pools == nil || rotation == nil) {
		return nil, fmt.Errorf("OpenCode executor is unavailable")
	}
	if !req.Stream {
		return nil, fmt.Errorf("non-streaming request sent to stream executor")
	}
	if !supportsOpenCodeExecutorFormat(req.Format) {
		return nil, fmt.Errorf("unsupported OpenCode executor format")
	}
	model, err := stripModelPrefix(req.Model, settings.ModelPrefix)
	if err != nil {
		return nil, err
	}
	if !catalog.FreeOnly || !catalogContainsModel(catalog, req.Model) {
		return nil, &openCodeExecutionError{statusCode: http.StatusNotFound, message: "OpenCode free model is not available"}
	}
	body := req.Payload
	if len(body) == 0 {
		body = req.OriginalRequest
	}
	clientBody := body
	body, err = prepareOpenCodeRequestBody(body, model, openCodeOutputTokenLimit(catalog, req.Model), true)
	if err != nil {
		return nil, err
	}
	_ = captureOpenCodeRequestDuplicate(body)
	identity, err := makeOpenCodeRequestIdentityWithStore(req, settings.ProjectID, sessionStore)
	if err != nil {
		return nil, err
	}
	route, err := resolveSessionOpenCodeRoute(settings, pools, identity.sessionID, identity.stableSession, sessionStore)
	if err != nil {
		return nil, err
	}
	requestCtx, cancelRequest := context.WithTimeout(ctx, openCodeRequestTimeout(model, true))
	response, route, profile, err := requestWithFreeLimitSwap(requestCtx, req, body, clientBody, baseURL, route, identity, clientFactory, pools, rotation, sessionStore, settings)
	if err != nil {
		rotation.observeFailure(requestCtx, route, err)
		cancelRequest()
		return nil, err
	}
	var reader *bufio.Reader
	var first []byte
	for attempt := 0; ; attempt++ {
		if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
			// Even a truncated error body leaves a valid HTTP status and headers.
			responseBody, _ := readOpenCodeResponse(response.Body)
			cancelRequest()
			return nil, gatewayRejection(response.StatusCode, response.Header, responseBody)
		}
		reader = bufio.NewReader(response.Body)
		first, err = readOpenCodeStreamPrelude(reader, response.Header)
		if err == nil {
			break
		}
		var limit *openCodeExecutionError
		if attempt == 0 && errors.As(err, &limit) && limit.StatusCode() == http.StatusTooManyRequests && strings.Contains(limit.Error(), "FreeUsageLimitError") {
			if next, ok := alternateFreeRoute(route, identity, pools, rotation, sessionStore, settings); ok {
				_ = response.Body.Close()
				route = next
				profiledBody, nextProfile, profileErr := applyOpenCodeContextProfile(body, clientBody, identity, route, sessionStore)
				if profileErr != nil {
					cancelRequest()
					return nil, profileErr
				}
				profile = nextProfile
				response, err = doOpenCodeRequestWithIdentity(requestCtx, req, profiledBody, baseURL, route, identity, clientFactory)
				if err != nil {
					rotation.observeFailure(requestCtx, route, err)
					cancelRequest()
					return nil, err
				}
				continue
			}
		}
		_ = response.Body.Close()
		rotation.observeFailure(requestCtx, route, err)
		cancelRequest()
		return nil, err
	}
	chunks := make(chan pluginapi.ExecutorStreamChunk, 1)
	stream := &openCodeStream{Headers: safeResponseHeaders(response.Header), Chunks: chunks, Cancel: cancelRequest}
	toolNames := freeToolNames(clientBody)
	if profile.active {
		toolNames = freeToolNamesForProfile(clientBody, profile.key)
	}
	go pumpOpenCodeStream(requestCtx, reader, response.Body, chunks, rotation, route, first, toolNames, cancelRequest)
	return stream, nil
}

func readOpenCodeStreamPrelude(reader *bufio.Reader, headers http.Header) ([]byte, error) {
	var prelude []byte
	for {
		event, err := readOpenCodeSSEEvent(reader)
		if err != nil && err != io.EOF {
			if transportFailure(err) {
				return nil, errStreamTransport
			}
			return nil, errors.New("OpenCode stream could not be read")
		}
		hasData, rejection := inspectStreamEvent(event, headers)
		if rejection != nil {
			return nil, rejection
		}
		prelude = append(prelude, event...)
		if hasData || err == io.EOF {
			return prelude, nil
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

func inspectStreamEvent(event []byte, headers http.Header) (bool, *openCodeExecutionError) {
	// Some gateways answer a streaming request with a single JSON error.
	if raw := bytes.TrimSpace(event); len(raw) > 0 && raw[0] == '{' {
		return true, inBandRejection("JSON", headers, raw, false)
	}
	var data []string
	var namedError bool
	for line := range strings.SplitSeq(string(event), "\n") {
		field, value, ok := strings.Cut(strings.TrimSpace(line), ":")
		if !ok {
			continue
		}
		switch field {
		case "event":
			namedError = strings.TrimSpace(value) == "error"
		case "data":
			data = append(data, strings.TrimPrefix(value, " "))
		}
	}
	if len(data) == 0 && !namedError {
		return false, nil
	}
	return true, inBandRejection("SSE", headers, []byte(strings.Join(data, "\n")), namedError)
}

func pumpOpenCodeStream(ctx context.Context, reader *bufio.Reader, body io.ReadCloser, chunks chan<- pluginapi.ExecutorStreamChunk, rotation *RotationManager, route openCodeRoute, first []byte, names map[string]string, cancel context.CancelFunc) {
	defer close(chunks)
	defer cancel()
	defer body.Close()
	pendingNames := make(map[string]string)
	if len(first) > 0 && !sendOpenCodeChunk(ctx, chunks, pluginapi.ExecutorStreamChunk{Payload: restoreOpenCodeStreamEvent(first, names, pendingNames)}) {
		return
	}
	for {
		event, err := readOpenCodeSSEEvent(reader)
		if len(event) > 0 {
			if _, rejection := inspectStreamEvent(event, nil); rejection != nil {
				_ = sendOpenCodeChunk(ctx, chunks, pluginapi.ExecutorStreamChunk{Err: rejection})
				return
			}
			if !sendOpenCodeChunk(ctx, chunks, pluginapi.ExecutorStreamChunk{Payload: restoreOpenCodeStreamEvent(event, names, pendingNames)}) {
				return
			}
		}
		if err == io.EOF {
			if route.Mode == RouteProxyPool && ctx.Err() == nil {
				rotation.completed(route)
			}
			return
		}
		if err != nil {
			rotation.observeFailure(ctx, route, err)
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
