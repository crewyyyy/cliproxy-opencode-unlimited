package main

import (
	"bufio"
	"context"
	"crypto/md5"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestOpenCodeTLSHelloMatchesCapturedBunProfile(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen local CONNECT proxy: %v", err)
	}
	defer listener.Close()
	captured := make(chan []byte, 1)
	proxyErrors := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			proxyErrors <- err
			return
		}
		defer conn.Close()
		reader := bufio.NewReader(conn)
		line, err := reader.ReadString('\n')
		if err != nil || !strings.HasPrefix(line, "CONNECT opencode.ai:443 ") {
			proxyErrors <- fmt.Errorf("unexpected CONNECT request")
			return
		}
		for {
			line, err = reader.ReadString('\n')
			if err != nil {
				proxyErrors <- err
				return
			}
			if line == "\r\n" {
				break
			}
		}
		if _, err := io.WriteString(conn, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
			proxyErrors <- err
			return
		}
		record := make([]byte, 5)
		if _, err := io.ReadFull(reader, record); err != nil {
			proxyErrors <- err
			return
		}
		if record[0] != 22 {
			proxyErrors <- fmt.Errorf("first tunnel record is not TLS handshake")
			return
		}
		payload := make([]byte, int(binary.BigEndian.Uint16(record[3:5])))
		if _, err := io.ReadFull(reader, payload); err != nil {
			proxyErrors <- err
			return
		}
		captured <- append(record, payload...)
	}()

	client, err := newProxyHTTPClient("http://" + listener.Addr().String())
	if err != nil {
		t.Fatalf("create proxy client: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://opencode.ai/inference/v1/models", nil)
	if err != nil {
		t.Fatalf("build TLS probe: %v", err)
	}
	if response, err := client.Do(request); err == nil {
		_ = response.Body.Close()
		t.Fatal("local proxy unexpectedly completed an upstream request")
	}
	select {
	case err := <-proxyErrors:
		t.Fatalf("capture ClientHello: %v", err)
	case record := <-captured:
		fingerprint, alpn, err := bunClientHelloJA3(record)
		if err != nil {
			t.Fatalf("parse ClientHello: %v", err)
		}
		if fingerprint != "1523504b38f0fae0d881d4b6554aac1b" || len(alpn) != 1 || alpn[0] != "http/1.1" {
			t.Fatalf("TLS profile differs from captured Bun: ja3=%s alpn=%v", fingerprint, alpn)
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for ClientHello")
	}
}

func bunClientHelloJA3(record []byte) (string, []string, error) {
	if len(record) < 9 || record[0] != 22 {
		return "", nil, fmt.Errorf("invalid TLS handshake record")
	}
	handshake := record[5:]
	if handshake[0] != 1 {
		return "", nil, fmt.Errorf("handshake is not ClientHello")
	}
	body := handshake[4:]
	pos := 34
	if pos >= len(body) {
		return "", nil, fmt.Errorf("truncated session id")
	}
	sessionLength := int(body[pos])
	pos += 1 + sessionLength
	if pos+2 > len(body) {
		return "", nil, fmt.Errorf("truncated cipher suites")
	}
	cipherLength := int(binary.BigEndian.Uint16(body[pos : pos+2]))
	pos += 2
	if pos+cipherLength > len(body) {
		return "", nil, fmt.Errorf("truncated cipher suite list")
	}
	ciphers := readTLSValues(body[pos : pos+cipherLength])
	pos += cipherLength
	if pos >= len(body) {
		return "", nil, fmt.Errorf("truncated compression methods")
	}
	compressionLength := int(body[pos])
	pos += 1 + compressionLength
	if pos+2 > len(body) {
		return "", nil, fmt.Errorf("truncated extension block")
	}
	extensionLength := int(binary.BigEndian.Uint16(body[pos : pos+2]))
	pos += 2
	end := pos + extensionLength
	if end > len(body) {
		return "", nil, fmt.Errorf("truncated extension data")
	}
	var extensions, groups, points []uint16
	var alpn []string
	for pos+4 <= end {
		id := binary.BigEndian.Uint16(body[pos : pos+2])
		size := int(binary.BigEndian.Uint16(body[pos+2 : pos+4]))
		pos += 4
		if pos+size > end {
			return "", nil, fmt.Errorf("truncated extension")
		}
		value := body[pos : pos+size]
		pos += size
		extensions = append(extensions, id)
		switch id {
		case 10:
			if len(value) >= 2 {
				n := int(binary.BigEndian.Uint16(value[:2]))
				if 2+n <= len(value) {
					groups = readTLSValues(value[2 : 2+n])
				}
			}
		case 11:
			if len(value) > 0 {
				n := int(value[0])
				if 1+n <= len(value) {
					for _, v := range value[1 : 1+n] {
						points = append(points, uint16(v))
					}
				}
			}
		case 16:
			if len(value) >= 2 {
				n := int(binary.BigEndian.Uint16(value[:2]))
				j := 2
				stop := 2 + n
				if stop > len(value) {
					stop = len(value)
				}
				for j < stop {
					size := int(value[j])
					j++
					if j+size > stop {
						break
					}
					alpn = append(alpn, string(value[j:j+size]))
					j += size
				}
			}
		}
	}
	legacyVersion := binary.BigEndian.Uint16(body[:2])
	ja3 := fmt.Sprintf("%d,%s,%s,%s,%s", legacyVersion, tlsValuesString(withoutGREASE(ciphers)), tlsValuesString(withoutGREASE(extensions)), tlsValuesString(withoutGREASE(groups)), tlsValuesString(points))
	digest := md5.Sum([]byte(ja3))
	return hex.EncodeToString(digest[:]), alpn, nil
}

func readTLSValues(raw []byte) []uint16 {
	values := make([]uint16, 0, len(raw)/2)
	for i := 0; i+1 < len(raw); i += 2 {
		values = append(values, binary.BigEndian.Uint16(raw[i:i+2]))
	}
	return values
}

func withoutGREASE(values []uint16) []uint16 {
	out := make([]uint16, 0, len(values))
	for _, value := range values {
		if value&0x0f0f != 0x0a0a {
			out = append(out, value)
		}
	}
	return out
}

func tlsValuesString(values []uint16) string {
	parts := make([]string, len(values))
	for i, value := range values {
		parts[i] = fmt.Sprint(value)
	}
	return strings.Join(parts, "-")
}
