package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

// A refusal describes one request, not the remaining quota of an IP or account.
type gatewayErrorDetail struct {
	Type    string `json:"type"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// A successful HTTP response is an error only with an explicit error envelope.
// A normal completion may itself contain quota-related text.
func gatewayDetail(body []byte) (gatewayErrorDetail, bool) {
	var envelope struct {
		gatewayErrorDetail
		Error json.RawMessage `json:"error"`
	}
	if json.Unmarshal(body, &envelope) != nil {
		return gatewayErrorDetail{}, false
	}
	if len(envelope.Error) == 0 || string(envelope.Error) == "null" {
		return envelope.gatewayErrorDetail, envelope.Type == "error"
	}
	var detail gatewayErrorDetail
	if envelope.Error[0] == '"' {
		_ = json.Unmarshal(envelope.Error, &detail.Message)
	} else {
		_ = json.Unmarshal(envelope.Error, &detail)
	}
	return detail, true
}

func isOpenCodeFreeLimit(status int, detail gatewayErrorDetail) bool {
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return false
	}
	for _, code := range []string{detail.Type, detail.Code, detail.Message} {
		switch strings.ToLower(strings.TrimSpace(code)) {
		case "freeusagelimiterror", "free_usage_limit", "quota_exceeded", "free usage limit reached":
			return true
		}
	}
	return false
}

func gatewayRejection(status int, headers http.Header, body []byte) *openCodeExecutionError {
	detail, _ := gatewayDetail(body)
	return safeRejection(fmt.Sprintf("HTTP %d", status), status, headers, detail)
}

// HTTP succeeded. The status below is the plugin's mapping for the host, not
// an HTTP status observed on the wire.
func inBandRejection(source string, headers http.Header, body []byte, namedError bool) *openCodeExecutionError {
	detail, explicit := gatewayDetail(body)
	if !explicit && !namedError {
		return nil
	}
	status := http.StatusBadGateway
	if isOpenCodeFreeLimit(http.StatusOK, detail) || detail.Code == "rate_limit_exceeded" || detail.Type == "rate_limit_exceeded" {
		status = http.StatusTooManyRequests
	}
	return safeRejection(source+" error", status, headers, detail)
}

// Never copy an untrusted message, URL, or arbitrary header into the RPC error.
func safeRejection(source string, status int, headers http.Header, detail gatewayErrorDetail) *openCodeExecutionError {
	message := "OpenCode upstream " + source
	if status != http.StatusUnauthorized && status != http.StatusForbidden {
		switch {
		case detail.Type == "FreeUsageLimitError" || detail.Code == "FreeUsageLimitError" || detail.Message == "FreeUsageLimitError":
			message += " (FreeUsageLimitError"
			if strings.Contains(detail.Message, "Free models work in OpenCode") {
				message += ": Free models work in OpenCode"
			}
			message += ")"
		case detail.Code == "quota_exceeded" || detail.Type == "quota_exceeded":
			message += " (quota_exceeded)"
		case detail.Code == "rate_limit_exceeded" || detail.Type == "rate_limit_exceeded":
			message += " (rate_limit_exceeded)"
		}
	}
	if status == http.StatusTooManyRequests {
		if seconds, err := strconv.ParseUint(headers.Get("Retry-After"), 10, 32); err == nil {
			message += fmt.Sprintf("; Retry-After: %ds", seconds)
		}
	}
	return &openCodeExecutionError{statusCode: status, message: message}
}
