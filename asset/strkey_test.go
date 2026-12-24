package asset

import (
	"strings"
	"testing"
)

func TestValidAccountID(t *testing.T) {
	if len(Registry()) == 0 {
		t.Fatal("registry is empty")
	}
	for _, e := range Registry() {
		if !ValidAccountID(e.Issuer) {
			t.Errorf("registered issuer %s for %s is not a valid account ID", e.Issuer, e.Code)
		}
		if ValidAccountID(mutateLastBase32(e.Issuer)) {
			t.Errorf("one-character mutation of %s for %s was accepted; checksum not enforced", e.Issuer, e.Code)
		}
		if ValidAccountID("A" + e.Issuer[1:]) {
			t.Errorf("issuer %s with wrong prefix was accepted", e.Issuer)
		}
		if ValidAccountID(e.Issuer[:55]) {
			t.Errorf("issuer %s with wrong length was accepted", e.Issuer)
		}
	}
	valid := USDCIssuer
	for _, tc := range []struct {
		name string
		in   string
	}{
		{"empty", ""},
		{"wrong prefix", "A" + valid[1:]},
		{"wrong length short", valid[:55]},
		{"wrong length long", valid + "A"},
		{"lowercase", strings.ToLower(valid)},
		{"bad checksum", mutateLastBase32(valid)},
		{"bad character", valid[:55] + "1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if ValidAccountID(tc.in) {
				t.Errorf("ValidAccountID(%q) = true, want false", tc.in)
			}
		})
	}
}

func mutateLastBase32(s string) string {
	b := []byte(s)
	last := b[len(b)-1]
	if last == 'A' {
		b[len(b)-1] = 'B'
	} else {
		b[len(b)-1] = 'A'
	}
	return string(b)
}

func TestValidCode(t *testing.T) {
	for _, code := range []string{"A", "USDC", "NGNC", "ABCDEFGHIJKL", "a1B2"} {
		if !ValidCode(code) {
			t.Errorf("ValidCode(%q) = false, want true", code)
		}
	}
	for _, code := range []string{"", "THIRTEENCHARS1", "US DC", "USDC-", "é"} {
		if ValidCode(code) {
			t.Errorf("ValidCode(%q) = true, want false", code)
		}
	}
}
