package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	socksproxy "golang.org/x/net/proxy"
)

func newProxyHTTPClient(raw string) (*http.Client, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Hostname() == "" {
		return nil, fmt.Errorf("invalid proxy URL")
	}
	port, err := strconv.Atoi(parsed.Port())
	if err != nil || port < 1 || port > 65535 {
		return nil, fmt.Errorf("invalid proxy port")
	}
	dialer := &net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}
	transport := &http.Transport{
		DialContext:           dialer.DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 45 * time.Second,
		IdleConnTimeout:       90 * time.Second,
		MaxIdleConnsPerHost:   2,
	}

	switch strings.ToLower(parsed.Scheme) {
	case "http":
		transport.Proxy = http.ProxyURL(parsed)
	case "socks5", "socks5h":
		var auth *socksproxy.Auth
		if parsed.User != nil {
			password, _ := parsed.User.Password()
			auth = &socksproxy.Auth{User: parsed.User.Username(), Password: password}
		}
		socks, err := socksproxy.SOCKS5("tcp", net.JoinHostPort(parsed.Hostname(), strconv.Itoa(port)), auth, dialer)
		if err != nil {
			return nil, fmt.Errorf("create SOCKS5 proxy dialer")
		}
		if contextDialer, ok := socks.(socksproxy.ContextDialer); ok {
			transport.DialContext = contextDialer.DialContext
		} else {
			transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				return socks.Dial(network, address)
			}
		}
	default:
		return nil, fmt.Errorf("unsupported proxy scheme")
	}
	return &http.Client{Transport: transport}, nil
}
