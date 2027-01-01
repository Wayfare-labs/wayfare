package server

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/Wayfare-labs/wayfare/asset"
	"github.com/Wayfare-labs/wayfare/runstore"
)

// TestStaleAgeUsesPinnedClock checks that a stale response's age_seconds is the
// exact difference between the pinned clock and the stored recorded_at. Before
// the handlers used Server.clock(), this age came from the real wall clock and
// could not be asserted exactly.
func TestStaleAgeUsesPinnedClock(t *testing.T) {
	pinned := time.Date(2026, 12, 18, 18, 0, 0, 0, time.UTC)
	recorded := pinned.Add(-6 * time.Hour)
	st := storedRun(t, t.TempDir(), recorded)

	dead := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	deadURL := dead.URL
	dead.Close()

	s := &Server{
		Engine: newEngine(deadURL, "1350"),
		Store:  st,
		now:    func() time.Time { return pinned },
	}
	api := httptest.NewServer(s.Handler())
	t.Cleanup(api.Close)

	status, body := getJSON(t, api.URL+"/api/corridor?to=NGNC&sizes=100")
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200: %v", status, body)
	}
	stale, ok := body["stale"].(map[string]any)
	if !ok {
		t.Fatal("a non-live response must carry a stale envelope")
	}
	if got, _ := stale["age_seconds"].(float64); got != 6*3600 {
		t.Errorf("stale.age_seconds = %v, want exactly 21600 under the pinned clock", got)
	}
	if got, _ := stale["age_human"].(string); got != "6h ago" {
		t.Errorf("stale.age_human = %q, want \"6h ago\"", got)
	}
}

// TestCorridorImageDocumentUsesPinnedClock checks the document the image is
// rendered from: its stale age is the exact difference from the pinned clock.
func TestCorridorImageDocumentUsesPinnedClock(t *testing.T) {
	pinned := time.Date(2026, 12, 18, 18, 0, 0, 0, time.UTC)
	recorded := pinned.Add(-90 * time.Minute)
	st, err := runstore.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Append(context.Background(), &runstore.Record{
		Version:    runstore.Version,
		Seq:        1,
		RecordedAt: recorded,
		Corridor:   "USDC-NGNC",
		Integrity:  "DIRECT",
		Reference: runstore.Reference{
			Mid:           "1349.67",
			Source:        "exchangerate-api",
			AsOf:          recorded.Format(time.RFC3339),
			ScoredAgainst: "exchangerate-api",
		},
		FloorLossPct: "27.15",
		FloorSize:    "0.1",
		WorstLossPct: "97.52",
		WorstSize:    "5000",
		Finding:      "Stored corridor for image tests.",
		Rungs:        []runstore.Rung{},
	}); err != nil {
		t.Fatal(err)
	}

	s := &Server{Store: st, now: func() time.Time { return pinned }}
	send, ok := asset.Lookup("USDC")
	if !ok {
		t.Fatal("USDC is not a verified asset")
	}
	recv, ok := asset.Lookup("NGNC")
	if !ok {
		t.Fatal("NGNC is not a verified asset")
	}
	doc, ok, err := s.corridorDocumentForImage(context.Background(), send, recv)
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatal("expected a document for the stored corridor")
	}
	if doc.Stale == nil {
		t.Fatal("image document must carry a stale envelope")
	}
	if doc.Stale.AgeSeconds != 90*60 {
		t.Errorf("image document age_seconds = %d, want exactly 5400 under the pinned clock", doc.Stale.AgeSeconds)
	}
}

// permittedTimeNow lists the only non-test server functions allowed to call
// time.Now(), keyed by "file.go:Func" or "file.go:(*Type).Method", with the
// number of calls each may make. Entries are function-based so they survive
// line moves.
var permittedTimeNow = map[string]int{
	"api.go:(*Server).clock":                   1, // clock fallback when no test pins now
	"api.go:(*Server).handleCorridor":          1, // elapsed-time measurement
	"stream.go:(*Server).handleCorridorStream": 1, // elapsed-time measurement
	"ratelimit.go:(*RateLimiter).clock":        1, // limiter clock fallback
}

// TestTimeNowAllowlist scans the non-test Go files in this package and checks
// that time.Now() is called only where permittedTimeNow says it may be. It
// rejects new calls and stale allowlist entries.
func TestTimeNowAllowlist(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	found := map[string]int{}
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(fset, path, src, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			name := fn.Name.Name
			if fn.Recv != nil && len(fn.Recv.List) == 1 {
				name = "(" + recvTypeString(fn.Recv.List[0].Type) + ")." + name
			}
			ast.Inspect(fn, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok || sel.Sel.Name != "Now" {
					return true
				}
				if id, ok := sel.X.(*ast.Ident); ok && id.Name == "time" {
					found[path+":"+name]++
				}
				return true
			})
		}
	}

	var unexpected []string
	for key, n := range found {
		want, ok := permittedTimeNow[key]
		if !ok {
			unexpected = append(unexpected, key)
			continue
		}
		if n != want {
			t.Errorf("%s calls time.Now() %d times, allowlist permits %d", key, n, want)
		}
	}
	for key := range permittedTimeNow {
		if found[key] == 0 {
			t.Errorf("allowlist entry %s matches no time.Now() call; remove it", key)
		}
	}
	sort.Strings(unexpected)
	for _, key := range unexpected {
		t.Errorf("%s calls time.Now(), which is not on the allowlist", key)
	}
}

func recvTypeString(expr ast.Expr) string {
	switch e := expr.(type) {
	case *ast.StarExpr:
		return "*" + recvTypeString(e.X)
	case *ast.Ident:
		return e.Name
	case *ast.IndexExpr:
		return recvTypeString(e.X)
	}
	return ""
}
