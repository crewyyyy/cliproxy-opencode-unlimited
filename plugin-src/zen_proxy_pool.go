package main

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
)

type EgressFamily string

const (
	FamilyIPv4 EgressFamily = "ipv4"
	FamilyIPv6 EgressFamily = "ipv6"
)

type ProxyScheme string

const (
	SchemeAuto   ProxyScheme = "auto"
	SchemeHTTP   ProxyScheme = "http"
	SchemeSOCKS5 ProxyScheme = "socks5"
)

type ProxyEntry struct {
	ID           string       `json:"id"`
	Host         string       `json:"host"`
	Port         uint16       `json:"port"`
	Username     string       `json:"-"`
	Password     string       `json:"-"`
	Scheme       ProxyScheme  `json:"scheme"`
	EgressFamily EgressFamily `json:"egress_family"`
}

const maxProxyEntries = 5000

func parseProxyEntries(raw string, family EgressFamily, defaultScheme ProxyScheme) ([]ProxyEntry, error) {
	if family != FamilyIPv4 && family != FamilyIPv6 {
		return nil, fmt.Errorf("invalid egress family")
	}
	if !validProxyScheme(defaultScheme) {
		return nil, fmt.Errorf("invalid proxy scheme")
	}

	lines := strings.Split(raw, "\n")
	entries := make([]ProxyEntry, 0, len(lines))
	seen := make(map[string]struct{}, len(lines))
	for lineNumber, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		entry, err := parseProxyEntry(line, family, defaultScheme)
		if err != nil {
			return nil, fmt.Errorf("proxy entry on line %d is invalid", lineNumber+1)
		}
		key := proxyEntryKey(entry)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		entries = append(entries, entry)
		if len(entries) > maxProxyEntries {
			return nil, fmt.Errorf("proxy pool exceeds %d entries", maxProxyEntries)
		}
	}
	if len(entries) == 0 {
		return nil, fmt.Errorf("proxy pool must contain at least one valid entry")
	}
	return entries, nil
}

func parseProxyEntry(raw string, family EgressFamily, defaultScheme ProxyScheme) (ProxyEntry, error) {
	entry := ProxyEntry{EgressFamily: family, Scheme: defaultScheme}
	lowerRaw := strings.ToLower(strings.TrimSpace(raw))
	if strings.HasPrefix(lowerRaw, "http://") || strings.HasPrefix(lowerRaw, "socks5://") || strings.HasPrefix(lowerRaw, "socks5h://") || strings.HasPrefix(lowerRaw, "socks://") {
		parsed, err := url.Parse(raw)
		if err != nil {
			return ProxyEntry{}, err
		}
		switch strings.ToLower(parsed.Scheme) {
		case "http":
			entry.Scheme = SchemeHTTP
		case "socks5", "socks5h", "socks":
			entry.Scheme = SchemeSOCKS5
		default:
			return ProxyEntry{}, fmt.Errorf("unsupported proxy scheme")
		}
		if parsed.Hostname() == "" || parsed.Path != "" && parsed.Path != "/" || parsed.RawQuery != "" || parsed.Fragment != "" {
			return ProxyEntry{}, fmt.Errorf("invalid proxy URL")
		}
		entry.Host = parsed.Hostname()
		port, err := parsePort(parsed.Port())
		if err != nil {
			return ProxyEntry{}, err
		}
		entry.Port = port
		if parsed.User != nil {
			entry.Username = parsed.User.Username()
			entry.Password, _ = parsed.User.Password()
		}
	} else {
		host, portText, username, password, err := parseProxyFields(raw)
		if err != nil {
			return ProxyEntry{}, err
		}
		port, err := parsePort(portText)
		if err != nil {
			return ProxyEntry{}, err
		}
		entry.Host = host
		entry.Port = port
		entry.Username = username
		entry.Password = password
	}
	if !validProxyHost(entry.Host) {
		return ProxyEntry{}, fmt.Errorf("invalid proxy host")
	}
	id, err := newProxyID()
	if err != nil {
		return ProxyEntry{}, err
	}
	entry.ID = id
	return entry, nil
}

func validProxyHost(raw string) bool {
	host := strings.TrimSuffix(strings.TrimSpace(raw), ".")
	if host == "" {
		return false
	}
	if net.ParseIP(host) != nil {
		return true
	}
	if len(host) > 253 {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, char := range label {
			if (char < 'a' || char > 'z') && (char < 'A' || char > 'Z') && (char < '0' || char > '9') && char != '-' {
				return false
			}
		}
	}
	return true
}

func parseProxyFields(raw string) (host, port, username, password string, err error) {
	if strings.HasPrefix(raw, "[") {
		closeBracket := strings.IndexByte(raw, ']')
		if closeBracket < 0 || closeBracket+1 >= len(raw) || raw[closeBracket+1] != ':' {
			return "", "", "", "", fmt.Errorf("invalid bracketed proxy host")
		}
		host = raw[1:closeBracket]
		if net.ParseIP(host) == nil || !strings.Contains(host, ":") {
			return "", "", "", "", fmt.Errorf("invalid IPv6 proxy host")
		}
		parts := strings.SplitN(raw[closeBracket+2:], ":", 3)
		if len(parts) != 1 && len(parts) != 3 {
			return "", "", "", "", fmt.Errorf("invalid proxy fields")
		}
		port = parts[0]
		if len(parts) == 3 {
			username, password = parts[1], parts[2]
		}
		return host, port, username, password, nil
	}

	parts := strings.SplitN(raw, ":", 4)
	if len(parts) == 2 {
		host, port = parts[0], parts[1]
		return host, port, "", "", nil
	}
	if len(parts) == 4 {
		host, port, username, password = parts[0], parts[1], parts[2], parts[3]
		return host, port, username, password, nil
	}
	return "", "", "", "", fmt.Errorf("expected host:port or host:port:user:password")
}

func parsePort(raw string) (uint16, error) {
	value, err := strconv.ParseUint(strings.TrimSpace(raw), 10, 16)
	if err != nil || value == 0 {
		return 0, fmt.Errorf("invalid proxy port")
	}
	return uint16(value), nil
}

func validProxyScheme(scheme ProxyScheme) bool {
	return scheme == SchemeAuto || scheme == SchemeHTTP || scheme == SchemeSOCKS5
}

func proxyEntryKey(entry ProxyEntry) string {
	return strings.ToLower(entry.Host) + "\x00" + strconv.Itoa(int(entry.Port)) + "\x00" + string(entry.Scheme) + "\x00" + entry.Username + "\x00" + entry.Password
}

func newProxyID() (string, error) {
	var raw [12]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("create proxy ID")
	}
	return hex.EncodeToString(raw[:]), nil
}

func safeProxyLabel(entry ProxyEntry) string {
	if strings.Contains(entry.Host, ":") {
		return fmt.Sprintf("[%s]:%d", entry.Host, entry.Port)
	}
	return fmt.Sprintf("%s:%d", entry.Host, entry.Port)
}
