package server

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestSocialPreviewUsesLatestRecordedCorridorData(t *testing.T) {
	at := time.Date(2026, 8, 22, 12, 34, 56, 123000000, time.UTC)
	store := seedTrendStore(t, []trendSeed{{
		at: at, integrity: "DIRECT", mid: "1350", source: "currency-api", loss: "24.75", verdict: "UNUSABLE",
	}})
	srv := trendServer(t, store)

	resp, err := httpGet(srv.URL + "/og/corridor.svg?to=NGNC")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if got := resp.Header.Get("Content-Type"); !strings.HasPrefix(got, "image/svg+xml") {
		t.Errorf("Content-Type = %q, want image/svg+xml", got)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("reading SVG: %v", err)
	}
	content := string(body)
	var image struct {
		XMLName xml.Name `xml:"svg"`
		Width   string   `xml:"width,attr"`
		Height  string   `xml:"height,attr"`
	}
	if err := xml.Unmarshal(body, &image); err != nil {
		t.Fatalf("SVG is not well-formed XML: %v", err)
	}
	if image.Width != "1200" || image.Height != "630" {
		t.Errorf("SVG dimensions = %sx%s, want 1200x630", image.Width, image.Height)
	}
	for _, want := range []string{
		"<svg ", "USDC → NGNC", "DIRECT", "24.75%", "at 0.1 send",
		"2026-08-22T12:34:56Z",
	} {
		if !strings.Contains(content, want) {
			t.Errorf("SVG does not contain %q", want)
		}
	}
}

func TestSocialPreviewDoesNotPublishUnscoredLoss(t *testing.T) {
	at := time.Date(2026, 8, 22, 12, 34, 56, 123000000, time.UTC)
	store := seedTrendStore(t, []trendSeed{{
		at: at, integrity: "DIRECT", mid: "1350", source: "currency-api",
		loss: "0.00", verdict: "UNKNOWN", unscored: true,
	}})
	srv := trendServer(t, store)

	resp, err := getWithContext(srv.URL + "/og/corridor.svg?to=NGNC")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	content := string(body)
	if err := xml.Unmarshal(body, new(struct {
		XMLName xml.Name `xml:"svg"`
	})); err != nil {
		t.Fatalf("SVG is not well-formed XML: %v", err)
	}
	for _, forbidden := range []string{"0.00%", "0.00 percent", "at 0.1 send"} {
		if strings.Contains(content, forbidden) {
			t.Errorf("unscored social preview contains %q: %s", forbidden, content)
		}
	}
	if !strings.Contains(content, "not scored") || !strings.Contains(content, "no floor loss was derived") {
		t.Errorf("unscored social preview does not explain the missing score: %s", content)
	}

	page, err := getWithContext(srv.URL + "/?to=NGNC")
	if err != nil {
		t.Fatal(err)
	}
	defer page.Body.Close()
	pageBody, err := io.ReadAll(page.Body)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(pageBody), "floor loss 0.00%") ||
		!strings.Contains(string(pageBody), "no scored floor loss is available") {
		t.Errorf("unscored social metadata contains a fabricated floor: %s", pageBody)
	}
}

func TestSocialMetadataUsesRequestedCorridorAndStoredSnapshot(t *testing.T) {
	at := time.Date(2026, 8, 22, 12, 34, 56, 0, time.UTC)
	store := seedTrendStore(t, []trendSeed{{
		at: at, integrity: "DIRECT", mid: "1350", source: "currency-api", loss: "24.75", verdict: "UNUSABLE",
	}})
	srv := trendServer(t, store)

	resp, err := httpGet(srv.URL + "/?to=NGNC")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	page, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`property="og:title" content="USDC-NGNC | Wayfare corridor integrity"`,
		"Recorded DIRECT integrity; floor loss 24.75% at 0.1 USDC.",
		"2026-08-22T12:34:56Z",
	} {
		if !strings.Contains(string(page), want) {
			t.Errorf("page metadata does not contain %q", want)
		}
	}
	// trendServer configures no public URL, so the served head must omit
	// og:image rather than deriving its origin from the request (#1097).
	if strings.Contains(string(page), `property="og:image"`) {
		t.Error("page metadata emits og:image without a configured public URL")
	}
}

func TestSocialPreviewWithoutStoredHistoryIsNotFound(t *testing.T) {
	srv := trendServer(t, seedTrendStore(t, nil))
	resp, err := httpGet(srv.URL + "/og/corridor.svg?to=NGNC")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("status = %d, want 404 without a recorded run", resp.StatusCode)
	}
	// The same JSON error /api/v1/corridor/image returns (#894), not a
	// plain-text http.NotFound.
	var body map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("404 body is not the JSON error shape: %v", err)
	}
	if got, _ := body["code"].(string); got != "no_corridor_data" {
		t.Errorf("code = %q, want no_corridor_data", got)
	}
}

// getWithContext is http.Get with a context, which the noctx linter requires.
func getWithContext(url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	return http.DefaultClient.Do(req)
}
