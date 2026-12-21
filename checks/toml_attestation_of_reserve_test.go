package checks

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wayfare-labs/wayfare/anchor"
	"github.com/Wayfare-labs/wayfare/asset"
)

func TestAttestationOfReserve(t *testing.T) {
	const issuer = "GASBV6W7GGED66MXEVC7YZHTWWYMSVYEY35USF2HJZBLABLYIFQGXZY6"
	ngnc := asset.Stellar("NGNC", issuer)
	fetchedAt := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)

	profileWith := func(currencies ...anchor.Currency) *anchor.Profile {
		return &anchor.Profile{
			Domain:    "ngnc.online",
			FetchedAt: fetchedAt,
			TOML:      anchor.TOML{Currencies: currencies},
		}
	}

	t.Run("undetermined when profile is nil", func(t *testing.T) {
		res := Run(ctx(), AttestationOfReserve{}, Subject{Asset: ngnc})
		if res.Determined {
			t.Fatalf("expected undetermined, got determined (passed=%v): %s", res.Passed, res.Summary)
		}
		if res.Failed() {
			t.Error("undetermined must not report Failed()")
		}
		if !strings.Contains(res.Reason, "no stellar.toml") {
			t.Errorf("reason = %q, want mention of missing stellar.toml", res.Reason)
		}
	})

	t.Run("undetermined when asset code is empty", func(t *testing.T) {
		res := Run(ctx(), AttestationOfReserve{}, Subject{
			Profile: profileWith(anchor.Currency{Code: "NGNC", Issuer: issuer}),
		})
		if res.Determined {
			t.Fatalf("expected undetermined, got %+v", res)
		}
	})

	t.Run("undetermined when currency entry is absent", func(t *testing.T) {
		res := Run(ctx(), AttestationOfReserve{}, Subject{
			Asset: ngnc,
			Profile: profileWith(anchor.Currency{
				Code:                 "GHSC",
				Issuer:               issuer,
				AttestationOfReserve: "https://ngnc.online/attestation.pdf",
			}),
		})
		if res.Determined {
			t.Fatalf("expected undetermined when no matching [[CURRENCIES]] entry, got %+v", res)
		}
		if !strings.Contains(res.Reason, "[[CURRENCIES]]") {
			t.Errorf("reason = %q, want mention of [[CURRENCIES]]", res.Reason)
		}
	})

	t.Run("fail when field is absent", func(t *testing.T) {
		res := Run(ctx(), AttestationOfReserve{}, Subject{
			Asset: ngnc,
			Profile: profileWith(anchor.Currency{
				Code:   "NGNC",
				Issuer: issuer,
			}),
		})
		if !res.Failed() {
			t.Fatalf("expected fail when attestation_of_reserve is absent, got determined=%v passed=%v (%s)",
				res.Determined, res.Passed, res.Summary)
		}
		if len(res.Evidence) == 0 {
			t.Error("determined failure must carry evidence")
		}
	})

	t.Run("fail when URL is not https", func(t *testing.T) {
		for _, bad := range []string{
			"http://ngnc.online/attestation.pdf",
			"ftp://ngnc.online/attestation.pdf",
			"https:///no-host",
			"not-a-url",
		} {
			res := Run(ctx(), AttestationOfReserve{}, Subject{
				Asset: ngnc,
				Profile: profileWith(anchor.Currency{
					Code:                 "NGNC",
					Issuer:               issuer,
					AttestationOfReserve: bad,
				}),
			})
			if !res.Failed() {
				t.Errorf("url %q: expected fail, got determined=%v passed=%v (%s)",
					bad, res.Determined, res.Passed, res.Summary)
			}
		}
	})

	t.Run("fail when URL returns non-200", func(t *testing.T) {
		url := "https://ngnc.online/reserves"
		client := &http.Client{Transport: recordedTransport{
			http.MethodGet + " " + url: recordedResponse{status: http.StatusNotFound, body: "not found"},
		}}
		res := Run(ctx(), AttestationOfReserve{HTTPClient: client}, Subject{
			Asset: ngnc,
			Profile: profileWith(anchor.Currency{
				Code:                 "NGNC",
				Issuer:               issuer,
				AttestationOfReserve: url,
			}),
		})
		if !res.Failed() {
			t.Fatalf("expected fail on HTTP 404, got determined=%v passed=%v (%s)",
				res.Determined, res.Passed, res.Summary)
		}
		if !strings.Contains(res.Summary, "404") {
			t.Errorf("summary = %q, want mention of 404", res.Summary)
		}
		if len(res.Evidence) < 2 {
			t.Errorf("expected TOML + probe evidence, got %d entries", len(res.Evidence))
		}
	})

	t.Run("fail when declared URL fails transport", func(t *testing.T) {
		url := "https://ngnc.online/reserves"
		client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return nil, errors.New("connection refused")
		})}
		res := Run(ctx(), AttestationOfReserve{HTTPClient: client}, Subject{
			Asset: ngnc,
			Profile: profileWith(anchor.Currency{
				Code:                 "NGNC",
				Issuer:               issuer,
				AttestationOfReserve: url,
			}),
		})
		if !res.Failed() {
			t.Fatalf("expected fail on transport error to declared URL, got determined=%v passed=%v (%s)",
				res.Determined, res.Passed, res.Summary)
		}
		if !strings.Contains(res.Summary, "connection refused") {
			t.Errorf("summary = %q, want transport error detail", res.Summary)
		}
	})

	t.Run("fail before sending request when https URL downgrades to http on redirect", func(t *testing.T) {
		httpRequested := false
		client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.URL.Scheme == "http" {
				httpRequested = true
				return &http.Response{
					StatusCode: http.StatusFound,
					Header:     http.Header{"Location": []string{"https://ngnc.online/final"}},
					Body:       io.NopCloser(strings.NewReader("")),
					Request:    req,
				}, nil
			}
			if req.URL.Path == "/final" {
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader("ok")),
					Request:    req,
				}, nil
			}
			return &http.Response{
				StatusCode: http.StatusFound,
				Header:     http.Header{"Location": []string{"http://ngnc.online/bounce"}},
				Body:       io.NopCloser(strings.NewReader("")),
				Request:    req,
			}, nil
		})}
		res := Run(ctx(), AttestationOfReserve{HTTPClient: client}, Subject{
			Asset: ngnc,
			Profile: profileWith(anchor.Currency{
				Code:                 "NGNC",
				Issuer:               issuer,
				AttestationOfReserve: "https://ngnc.online/reserves",
			}),
		})
		if httpRequested {
			t.Fatal("check sent an HTTP request during an HTTPS -> HTTP -> HTTPS redirect chain")
		}
		if !res.Failed() {
			t.Fatalf("expected fail on https->http redirect downgrade, got determined=%v passed=%v (%s)",
				res.Determined, res.Passed, res.Summary)
		}
		if !strings.Contains(res.Summary, "non-https") {
			t.Errorf("summary = %q, want mention of non-https redirect", res.Summary)
		}
	})

	t.Run("undetermined when caller context is cancelled mid-probe", func(t *testing.T) {
		runCtx, cancel := context.WithCancel(context.Background())
		client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			cancel()
			<-req.Context().Done()
			return nil, req.Context().Err()
		})}
		res := Run(runCtx, AttestationOfReserve{HTTPClient: client}, Subject{
			Asset: ngnc,
			Profile: profileWith(anchor.Currency{
				Code:                 "NGNC",
				Issuer:               issuer,
				AttestationOfReserve: "https://ngnc.online/reserves",
			}),
		})
		if res.Determined || res.Failed() {
			t.Fatalf("caller cancellation must be undetermined, got determined=%v passed=%v (%s)",
				res.Determined, res.Passed, res.Summary)
		}
		if !strings.Contains(res.Reason, "caller context") {
			t.Errorf("reason = %q, want mention of caller context", res.Reason)
		}
		if len(res.Evidence) == 0 {
			t.Error("expected existing TOML evidence on cancellation")
		}
	})

	t.Run("fail when stalled attestation endpoint exceeds ProbeTimeout while caller ctx is live", func(t *testing.T) {
		client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			<-req.Context().Done()
			return nil, req.Context().Err()
		})}
		res := Run(ctx(), AttestationOfReserve{
			HTTPClient:   client,
			ProbeTimeout: 30 * time.Millisecond,
		}, Subject{
			Asset: ngnc,
			Profile: profileWith(anchor.Currency{
				Code:                 "NGNC",
				Issuer:               issuer,
				AttestationOfReserve: "https://ngnc.online/slow",
			}),
		})
		if !res.Failed() {
			t.Fatalf("stalled attestation endpoint must fail when probe times out, got determined=%v passed=%v (%s)",
				res.Determined, res.Passed, res.Summary)
		}
	})

	t.Run("pass when https URL answers 200 regardless of body content", func(t *testing.T) {
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			// Arbitrary non-JSON, non-PDF content: the check must never judge content.
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, "arbitrary content")
		}))
		defer srv.Close()

		res := Run(ctx(), AttestationOfReserve{HTTPClient: srv.Client()}, Subject{
			Asset: ngnc,
			Profile: profileWith(anchor.Currency{
				Code:                 "NGNC",
				Issuer:               issuer,
				AttestationOfReserve: srv.URL + "/attestation",
			}),
		})
		if !res.Determined || !res.Passed {
			t.Fatalf("expected pass on https 200, got determined=%v passed=%v (%s)",
				res.Determined, res.Passed, res.Summary)
		}
		if len(res.Evidence) < 2 {
			t.Errorf("expected TOML + probe evidence, got %d entries", len(res.Evidence))
		}
		if !res.Evidence[0].ObservedAt.Equal(fetchedAt) {
			t.Errorf("TOML evidence ObservedAt = %v, want profile FetchedAt %v",
				res.Evidence[0].ObservedAt, fetchedAt)
		}
	})

	t.Run("default client is guarded and refuses loopback", func(t *testing.T) {
		res := Run(ctx(), AttestationOfReserve{}, Subject{
			Asset: ngnc,
			Profile: profileWith(anchor.Currency{
				Code:                 "NGNC",
				Issuer:               issuer,
				AttestationOfReserve: "https://127.0.0.1:1/attestation",
			}),
		})
		if !res.Failed() {
			t.Fatalf("expected fail when guarded default client refuses loopback, got %+v", res)
		}
		if !strings.Contains(res.Summary, "refusing to") {
			t.Errorf("summary = %q, want guarded client refusal", res.Summary)
		}
	})
}
