package main

import (
	"fmt"
	"net"
	"net/url"
	"strconv"
)

func proxyURL(entry ProxyEntry, override ProxyScheme) (string, error) {
	scheme := override
	if scheme == SchemeAuto {
		scheme = entry.Scheme
	}
	if scheme == SchemeAuto {
		scheme = SchemeSOCKS5
	}
	if scheme != SchemeHTTP && scheme != SchemeSOCKS5 {
		return "", fmt.Errorf("unsupported proxy scheme")
	}
	if entry.Host == "" || entry.Port == 0 {
		return "", fmt.Errorf("proxy endpoint is incomplete")
	}
	endpoint := &url.URL{
		Scheme: string(scheme),
		Host:   net.JoinHostPort(entry.Host, strconv.Itoa(int(entry.Port))),
	}
	if entry.Username != "" || entry.Password != "" {
		endpoint.User = url.UserPassword(entry.Username, entry.Password)
	}
	return endpoint.String(), nil
}

func proxyURLCandidates(entry ProxyEntry) ([]string, error) {
	if entry.Scheme != SchemeAuto {
		value, err := proxyURL(entry, entry.Scheme)
		if err != nil {
			return nil, err
		}
		return []string{value}, nil
	}
	first, err := proxyURL(entry, SchemeSOCKS5)
	if err != nil {
		return nil, err
	}
	second, err := proxyURL(entry, SchemeHTTP)
	if err != nil {
		return nil, err
	}
	return []string{first, second}, nil
}
