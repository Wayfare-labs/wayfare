package main

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/Wayfare-labs/wayfare/snapshot"
)

func TestNewRecordingClientRefusesPrivateAddressesWithoutRecording(t *testing.T) {
	recorder := &snapshot.Recorder{}
	client := newRecordingClient(recorder)

	for _, target := range []string{
		"https://127.0.0.1:1/attestation",
		"http://169.254.169.254/latest/meta-data/",
	} {
		req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, target, nil)
		if err != nil {
			t.Fatalf("building request for %s: %v", target, err)
		}
		resp, err := client.Do(req)
		if resp != nil {
			resp.Body.Close()
		}
		if err == nil {
			t.Fatalf("recording client allowed connection to %s", target)
		}
		if !strings.Contains(err.Error(), "refusing to") {
			t.Errorf("target %s: expected guarded refusal error, got %v", target, err)
		}
	}

	if got := recorder.Count(); got != 0 {
		t.Errorf("recorder captured %d exchanges for refused private targets, want 0", got)
	}
}
