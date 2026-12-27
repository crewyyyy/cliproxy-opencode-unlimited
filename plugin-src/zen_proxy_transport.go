package main

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	utls "github.com/refraction-networking/utls"
	socksproxy "golang.org/x/net/proxy"
)

type openCodeProxySetupError struct{ err error }

func (e *openCodeProxySetupError) Error() string { return "OpenCode proxy setup failed" }

func (e *openCodeProxySetupError) Unwrap() error { return e.err }

func newOpenCodeHTTPClient(route openCodeRoute) (*http.Client, error) {
	switch route.Mode {
	case RouteDirect:
		return newDirectOpenCodeHTTPClient()
	case RouteProxyPool:
		raw, err := proxyURL(route.Proxy, route.Proxy.Scheme)
		if err != nil {
			return nil, fmt.Errorf("invalid proxy URL")
		}
		return newProxyHTTPClient(raw)
	default:
		return nil, fmt.Errorf("invalid OpenCode route mode")
	}
}

func newProxyHTTPClient(raw string) (*http.Client, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Hostname() == "" {
		return nil, fmt.Errorf("invalid proxy URL")
	}
	port, err := strconv.Atoi(parsed.Port())
	if err != nil || port < 1 || port > 65535 {
		return nil, fmt.Errorf("invalid proxy port")
	}
	return newOpenCodeHTTPClientWithProxy(parsed, port)
}

func newDirectOpenCodeHTTPClient() (*http.Client, error) {
	return newOpenCodeHTTPClientWithProxy(nil, 0)
}

func newOpenCodeHTTPClientWithProxy(parsed *url.URL, port int) (*http.Client, error) {
	dialer := &net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}
	transport := &http.Transport{
		Proxy: func(request *http.Request) (*url.URL, error) {
			if parsed != nil && request.URL.Scheme == "http" {
				return parsed, nil
			}
			return nil, nil
		},
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			conn, err := dialer.DialContext(ctx, network, address)
			if err != nil && parsed != nil {
				return nil, &openCodeProxySetupError{err: err}
			}
			return conn, err
		},
		DialTLSContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			dialCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			var conn net.Conn
			var err error
			if parsed != nil {
				conn, err = dialProxyTunnel(dialCtx, network, address, parsed, dialer, port)
			} else {
				conn, err = dialer.DialContext(dialCtx, network, address)
			}
			if err != nil {
				if parsed != nil {
					return nil, &openCodeProxySetupError{err: err}
				}
				return nil, err
			}
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				conn.Close()
				return nil, fmt.Errorf("invalid OpenCode TLS target")
			}
			if host == "opencode.ai" {
				client := utls.UClient(conn, &utls.Config{ServerName: host, MinVersion: utls.VersionTLS12, MaxVersion: utls.VersionTLS13}, utls.HelloCustom)
				if err := client.ApplyPreset(openCodeTLSClientHelloSpec(host)); err != nil {
					conn.Close()
					return nil, fmt.Errorf("configure OpenCode TLS profile")
				}
				if err := client.HandshakeContext(dialCtx); err != nil {
					conn.Close()
					if parsed != nil {
						return nil, &openCodeProxySetupError{err: err}
					}
					return nil, fmt.Errorf("OpenCode TLS handshake failed")
				}
				return client, nil
			}
			client := tls.Client(conn, &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12})
			if err := client.HandshakeContext(dialCtx); err != nil {
				conn.Close()
				return nil, fmt.Errorf("proxy TLS handshake failed")
			}
			return client, nil
		},
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: openCodeDeepSeekHeaderTimeout,
		IdleConnTimeout:       90 * time.Second,
		MaxIdleConnsPerHost:   2,
	}
	return &http.Client{Transport: transport}, nil
}

type bufferedProxyConn struct {
	net.Conn
	reader *bufio.Reader
}

func (c *bufferedProxyConn) Read(buffer []byte) (int, error) { return c.reader.Read(buffer) }

func dialProxyTunnel(ctx context.Context, network, address string, proxyURL *url.URL, dialer *net.Dialer, port int) (net.Conn, error) {
	switch strings.ToLower(proxyURL.Scheme) {
	case "http":
		conn, err := dialer.DialContext(ctx, network, proxyURL.Host)
		if err != nil {
			return nil, fmt.Errorf("connect to HTTP proxy")
		}
		deadline, ok := ctx.Deadline()
		if !ok {
			deadline = time.Now().Add(10 * time.Second)
		}
		if err := conn.SetDeadline(deadline); err != nil {
			conn.Close()
			return nil, fmt.Errorf("set HTTP proxy handshake deadline")
		}
		connect := &http.Request{Method: http.MethodConnect, URL: &url.URL{Opaque: address}, Host: address, Header: make(http.Header)}
		connect.Header.Set("Proxy-Connection", "Keep-Alive")
		if proxyURL.User != nil {
			password, _ := proxyURL.User.Password()
			credential := proxyURL.User.Username() + ":" + password
			connect.Header.Set("Proxy-Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(credential)))
		}
		if err := connect.Write(conn); err != nil {
			conn.Close()
			return nil, fmt.Errorf("HTTP proxy CONNECT failed")
		}
		reader := bufio.NewReader(conn)
		response, err := http.ReadResponse(reader, connect)
		if err != nil {
			conn.Close()
			return nil, fmt.Errorf("HTTP proxy CONNECT failed")
		}
		if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
			_ = response.Body.Close()
			conn.Close()
			return nil, fmt.Errorf("HTTP proxy CONNECT rejected")
		}
		if err := conn.SetDeadline(time.Time{}); err != nil {
			conn.Close()
			return nil, fmt.Errorf("clear HTTP proxy handshake deadline")
		}
		return &bufferedProxyConn{Conn: conn, reader: reader}, nil
	case "socks5", "socks5h":
		var auth *socksproxy.Auth
		if proxyURL.User != nil {
			password, _ := proxyURL.User.Password()
			auth = &socksproxy.Auth{User: proxyURL.User.Username(), Password: password}
		}
		socks, err := socksproxy.SOCKS5("tcp", net.JoinHostPort(proxyURL.Hostname(), strconv.Itoa(port)), auth, dialer)
		if err != nil {
			return nil, fmt.Errorf("create SOCKS5 proxy dialer")
		}
		if contextDialer, ok := socks.(socksproxy.ContextDialer); ok {
			return contextDialer.DialContext(ctx, network, address)
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		conn, err := socks.Dial(network, address)
		if err != nil {
			return nil, fmt.Errorf("connect through SOCKS5 proxy")
		}
		return conn, nil
	default:
		return nil, fmt.Errorf("unsupported proxy scheme")
	}
}
