package main

import "testing"

func TestParseProxyPasswordContainingSchemeDelimiterRemainsCredential(t *testing.T) {
	entries, err := parseProxyEntries("proxy.example:1080:user:pass://token", FamilyIPv6, SchemeAuto)
	if err != nil {
		t.Fatalf("parse proxy with reserved password characters: %v", err)
	}
	if len(entries) != 1 || entries[0].Password != "pass://token" {
		t.Fatalf("parsed proxy password was not preserved: %#v", entries)
	}
}

func TestParseProxyRejectsFragmentCharactersInBareHost(t *testing.T) {
	if _, err := parseProxyEntries("proxy.example#fragment:1080:user:pass", FamilyIPv4, SchemeHTTP); err == nil {
		t.Fatal("bare proxy host containing a URL fragment delimiter was accepted")
	}
}
