package main

import "testing"

func TestParseProxyEntriesParsesOpenHopFourFieldLines(t *testing.T) {
	got, err := parseProxyEntries("192.0.2.10:1080:alice:secret\n192.0.2.11:1081:bob:pass", FamilyIPv6, SchemeAuto)
	if err != nil {
		t.Fatalf("parse entries: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("entry count = %d, want 2", len(got))
	}
	if got[0].Host != "192.0.2.10" || got[0].Port != 1080 || got[0].Username != "alice" || got[0].Password != "secret" {
		t.Fatalf("first entry parsed incorrectly: %#v", got[0])
	}
	if got[0].EgressFamily != FamilyIPv6 || got[0].Scheme != SchemeAuto {
		t.Fatalf("family/scheme = %q/%q, want ipv6/auto", got[0].EgressFamily, got[0].Scheme)
	}
}

func TestParseProxyEntriesAcceptsExplicitHTTPAndBracketedSOCKS5(t *testing.T) {
	got, err := parseProxyEntries("http://user%40ops:p%3Ass@proxy.example:8080\nsocks5://alice:pass@[2001:db8::5]:1080", FamilyIPv6, SchemeAuto)
	if err != nil {
		t.Fatalf("parse entries: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("entry count = %d, want 2", len(got))
	}
	if got[0].Scheme != SchemeHTTP || got[0].Username != "user@ops" || got[0].Password != "p:ss" {
		t.Fatalf("HTTP proxy auth/URL decoded incorrectly: %#v", got[0])
	}
	if got[1].Scheme != SchemeSOCKS5 || got[1].Host != "2001:db8::5" || got[1].Port != 1080 {
		t.Fatalf("SOCKS5 IPv6 proxy parsed incorrectly: %#v", got[1])
	}
}

func TestParseProxyEntriesDeduplicatesOnlyIdenticalCredentials(t *testing.T) {
	got, err := parseProxyEntries("proxy.example:1080:alice:one\nproxy.example:1080:alice:one\nproxy.example:1080:alice:two", FamilyIPv4, SchemeHTTP)
	if err != nil {
		t.Fatalf("parse entries: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("entry count = %d, want 2", len(got))
	}
}

func TestParseProxyEntriesRejectsMalformedInputWithoutFallback(t *testing.T) {
	for _, raw := range []string{
		"",
		"proxy.example:notaport:alice:secret",
		"proxy.example:70000:alice:secret",
		"proxy.example:1080:alice",
		"ftp://proxy.example:1080",
	} {
		if _, err := parseProxyEntries(raw, FamilyIPv4, SchemeAuto); err == nil {
			t.Errorf("parseProxyEntries(%q) returned no error", raw)
		}
	}
	if _, err := parseProxyEntries("proxy.example:1080:alice:secret", EgressFamily("ipv6-ish"), SchemeAuto); err == nil {
		t.Fatal("invalid egress family returned no error")
	}
}
