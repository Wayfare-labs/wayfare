package main

import "testing"

func TestNormalizePublicURLValid(t *testing.T) {
	for raw, want := range map[string]string{
		"https://public.test":          "https://public.test",
		"https://public.test/":         "https://public.test",
		"http://public.test:8080":      "http://public.test:8080",
		"https://[2001:db8::1]":        "https://[2001:db8::1]",
		"https://[2001:db8::1]:8443":   "https://[2001:db8::1]:8443",
		"http://[fe80::1%25eth0]:8080": "http://[fe80::1%25eth0]:8080",
		"https://public.test?":         "https://public.test",
		"https://public.test#":         "https://public.test",
		"https://public.test/#":        "https://public.test",
	} {
		got, err := normalizePublicURL(raw)
		if err != nil || got != want {
			t.Errorf("normalizePublicURL(%q) = %q, %v; want %q, nil", raw, got, err, want)
		}
	}
}

func TestNormalizePublicURLInvalid(t *testing.T) {
	for _, raw := range []string{
		"https://:443",
		"https:///path",
		"ftp://public.test",
		"https://public.test/path",
		"https://user:pass@public.test",
		"https://public.test?x=1",
		"https://public.test#frag",
		"not a url",
	} {
		if got, err := normalizePublicURL(raw); err == nil {
			t.Errorf("normalizePublicURL(%q) = %q, nil; want error", raw, got)
		}
	}
}
