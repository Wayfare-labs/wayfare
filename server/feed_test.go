package server

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Wayfare-labs/wayfare/runstore"
)

// atomFeedDoc is the part of the Atom document the feed tests assert on.
type atomFeedDoc struct {
	XMLName xml.Name `xml:"feed"`
	Links   []struct {
		Href string `xml:"href,attr"`
		Rel  string `xml:"rel,attr"`
	} `xml:"link"`
	Entries []struct {
		Title   string `xml:"title"`
		Updated string `xml:"updated"`
		Link    struct {
			Href string `xml:"href,attr"`
		} `xml:"link"`
	} `xml:"entry"`
}

func newFeedStore(t *testing.T) runstore.Store {
	t.Helper()
	st, err := runstore.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func feedRecord(seq int, corridor, integrity string, deps []string, at time.Time) *runstore.Record {
	return &runstore.Record{
		Version:    runstore.Version,
		Seq:        int64(seq),
		RecordedAt: at,
		Corridor:   corridor,
		Integrity:  integrity,
		DependsOn:  deps,
		Reference:  runstore.Reference{Mid: "1500", Source: "exchangerate-api"},
	}
}

func appendFeedRecord(t *testing.T, st runstore.Store, rec *runstore.Record) {
	t.Helper()
	if err := st.Append(context.Background(), rec); err != nil {
		t.Fatal(err)
	}
}

func getFeed(t *testing.T, s *Server, target string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, target, nil))
	return rec
}

func parseFeed(t *testing.T, body []byte) atomFeedDoc {
	t.Helper()
	var doc atomFeedDoc
	if err := xml.Unmarshal(body, &doc); err != nil {
		t.Fatalf("feed is not well-formed XML: %v", err)
	}
	return doc
}

func TestFeedEmptyStore(t *testing.T) {
	s := &Server{Store: newFeedStore(t)}
	rec := getFeed(t, s, "/feed.atom")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("Content-Type"); got != "application/atom+xml; charset=utf-8" {
		t.Errorf("Content-Type = %q", got)
	}
	if got := rec.Header().Get("Cache-Control"); got != "public, max-age=300" {
		t.Errorf("Cache-Control = %q", got)
	}
	doc := parseFeed(t, rec.Body.Bytes())
	if len(doc.Entries) != 0 {
		t.Errorf("entries = %d, want 0", len(doc.Entries))
	}
}

func TestFeedOneTransition(t *testing.T) {
	st := newFeedStore(t)
	base := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	appendFeedRecord(t, st, feedRecord(1, "USDC-NGNC", "DIRECT", []string{}, base))
	appendFeedRecord(t, st, feedRecord(2, "USDC-NGNC", "DERIVATIVE", []string{"NGNC"}, base.Add(time.Hour)))

	s := &Server{Store: st}
	rec := getFeed(t, s, "/feed.atom")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	doc := parseFeed(t, rec.Body.Bytes())
	if len(doc.Entries) != 1 {
		t.Fatalf("entries = %d, want 1", len(doc.Entries))
	}
	if !strings.Contains(doc.Entries[0].Title, "USDC-NGNC: DIRECT") || !strings.Contains(doc.Entries[0].Title, "DERIVATIVE") {
		t.Errorf("title = %q", doc.Entries[0].Title)
	}
}

func TestFeedDependsOnChangeTitle(t *testing.T) {
	st := newFeedStore(t)
	base := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	appendFeedRecord(t, st, feedRecord(1, "USDC-GHSC", "DERIVATIVE", []string{"NGNC"}, base))
	appendFeedRecord(t, st, feedRecord(2, "USDC-GHSC", "DERIVATIVE", []string{"NGNC", "KESC"}, base.Add(time.Hour)))

	s := &Server{Store: st}
	rec := getFeed(t, s, "/feed.atom")
	doc := parseFeed(t, rec.Body.Bytes())
	if len(doc.Entries) != 1 {
		t.Fatalf("entries = %d, want 1", len(doc.Entries))
	}
	if !strings.Contains(doc.Entries[0].Title, "depends_on changed") {
		t.Errorf("title = %q, want depends_on changed", doc.Entries[0].Title)
	}
	if !strings.Contains(doc.Entries[0].Title, "NGNC") || !strings.Contains(doc.Entries[0].Title, "KESC") {
		t.Errorf("title = %q, want both current dependencies", doc.Entries[0].Title)
	}
}

func TestFeedCapsAt100NewestFirst(t *testing.T) {
	st := newFeedStore(t)
	base := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	for i := 0; i < 102; i++ {
		integrity := "DIRECT"
		if i%2 == 1 {
			integrity = "DERIVATIVE"
		}
		appendFeedRecord(t, st, feedRecord(i+1, "USDC-NGNC", integrity, nil, base.Add(time.Duration(i)*time.Minute)))
	}

	s := &Server{Store: st}
	rec := getFeed(t, s, "/feed.atom")
	doc := parseFeed(t, rec.Body.Bytes())
	if len(doc.Entries) != 100 {
		t.Fatalf("entries = %d, want 100 (101 transitions capped)", len(doc.Entries))
	}
	wantFirst := base.Add(101 * time.Minute).UTC().Format(time.RFC3339)
	if doc.Entries[0].Updated != wantFirst {
		t.Errorf("first Updated = %q, want newest %q", doc.Entries[0].Updated, wantFirst)
	}
	if doc.Entries[0].Updated < doc.Entries[len(doc.Entries)-1].Updated {
		t.Error("entries are not newest first")
	}
}

func TestFeedHead(t *testing.T) {
	s := &Server{Store: newFeedStore(t)}
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodHead, "/feed.atom", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("HEAD status = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("Content-Type"); got != "application/atom+xml; charset=utf-8" {
		t.Errorf("Content-Type = %q", got)
	}
}

func TestFeedPostMethodNotAllowed(t *testing.T) {
	s := &Server{Store: newFeedStore(t)}
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/feed.atom", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", rec.Code)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["code"] != codeMethodNotAllowed {
		t.Errorf("code = %q, want %q", body["code"], codeMethodNotAllowed)
	}
}

func TestFeedUnknownQueryParameterIs400(t *testing.T) {
	s := &Server{Store: newFeedStore(t)}
	rec := getFeed(t, s, "/feed.atom?bogus=1")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["code"] != codeInvalidQuery {
		t.Errorf("code = %q, want %q", body["code"], codeInvalidQuery)
	}
}

func TestFeedNoStoreIs404(t *testing.T) {
	s := &Server{}
	rec := getFeed(t, s, "/feed.atom")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

func TestFeedUsesPublicURL(t *testing.T) {
	st := newFeedStore(t)
	base := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	appendFeedRecord(t, st, feedRecord(1, "USDC-NGNC", "DIRECT", nil, base))
	appendFeedRecord(t, st, feedRecord(2, "USDC-NGNC", "DERIVATIVE", []string{"NGNC"}, base.Add(time.Hour)))

	s := &Server{Store: st, PublicURL: "https://wayfare.example.org"}
	rec := getFeed(t, s, "/feed.atom")
	body := rec.Body.String()
	for _, want := range []string{
		"https://wayfare.example.org/feed.atom\" rel=\"self\"",
		"https://wayfare.example.org/\"",
		"https://wayfare.example.org/api/v1/corridor?from=USDC&amp;to=NGNC",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("feed missing %q", want)
		}
	}
	if strings.Contains(body, "wayfare.example.com") {
		t.Error("feed still points at the placeholder host")
	}
}

func TestFeedOriginFallsBackToRequest(t *testing.T) {
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/feed.atom", nil)
	req.Host = "wayfare.test"
	if got := publicOrigin("", req); got != "http://wayfare.test" {
		t.Errorf("origin = %q, want http://wayfare.test", got)
	}
	req.Header.Set("X-Forwarded-Proto", "https")
	if got := publicOrigin("", req); got != "https://wayfare.test" {
		t.Errorf("origin = %q, want https://wayfare.test", got)
	}
}

func TestSocialMetadataUsesPublicURL(t *testing.T) {
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/?from=USDC&to=NGNC", nil)
	req.Host = "forged.test"
	meta := socialMetadata(req, nil, "https://wayfare.example.org")
	if !strings.Contains(meta, "https://wayfare.example.org/og/corridor.svg?from=USDC&amp;to=NGNC") &&
		!strings.Contains(meta, "https://wayfare.example.org/og/corridor.svg?from=USDC&to=NGNC") {
		t.Errorf("og:image does not use the public URL: %s", meta)
	}
	if strings.Contains(meta, "forged.test") {
		t.Errorf("metadata still contains the forged request host: %s", meta)
	}
}

func TestSocialMetadataOmitsImageWithoutPublicURL(t *testing.T) {
	for _, publicURL := range []string{"", "not a url", "ftp://wayfare.example.org"} {
		req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/?from=USDC&to=NGNC", nil)
		req.Host = "forged.test"
		meta := socialMetadata(req, nil, publicURL)
		if strings.Contains(meta, `property="og:image"`) || strings.Contains(meta, "og:image:type") {
			t.Errorf("publicURL %q emitted og:image; want none so its origin cannot come from Host: %s", publicURL, meta)
		}
	}
}

// No non-test Go file may keep a placeholder host in a user-visible link.
func TestNoExampleComInNonTestCode(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "example.com") {
			t.Errorf("%s still contains example.com", f)
		}
	}
}
