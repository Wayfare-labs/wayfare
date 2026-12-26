package server

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

// apiRoutesFromHandler returns every /api/ pattern that Handler() registers,
// read from the mux.Handle and mux.HandleFunc calls in its body. Reading the
// source means a route added later is covered without anyone editing the test.
func apiRoutesFromHandler(t *testing.T) []string {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), "api.go", nil, 0)
	if err != nil {
		t.Fatalf("parsing api.go: %v", err)
	}
	var routes []string
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv == nil || fn.Name.Name != "Handler" {
			continue
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) == 0 {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || (sel.Sel.Name != "HandleFunc" && sel.Sel.Name != "Handle") {
				return true
			}
			lit, ok := call.Args[0].(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			pattern, err := strconv.Unquote(lit.Value)
			if err == nil && strings.HasPrefix(pattern, "/api/") {
				routes = append(routes, pattern)
			}
			return true
		})
	}
	if len(routes) == 0 {
		t.Fatal("found no /api/ routes in Handler(); the check would pass without testing anything")
	}
	return routes
}

// TestJSONRoutesMethodHandling enumerates the JSON routes registered in
// Handler() and checks the method policy on each: POST, PUT and DELETE get 405
// with Allow: GET, HEAD; OPTIONS is answered by the CORS preflight; and HEAD
// matches GET's status with an empty body.
func TestJSONRoutesMethodHandling(t *testing.T) {
	srv := testServer(t, liveNGNCPaths, "1500")
	for _, path := range apiRoutesFromHandler(t) {
		t.Run(path, func(t *testing.T) {
			for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
				req, err := http.NewRequestWithContext(context.Background(), method, srv.URL+path, nil)
				if err != nil {
					t.Fatalf("building %s %s: %v", method, path, err)
				}
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					t.Fatalf("%s %s: %v", method, path, err)
				}
				resp.Body.Close()
				if resp.StatusCode != http.StatusMethodNotAllowed {
					t.Errorf("%s %s status = %d, want 405", method, path, resp.StatusCode)
				}
				if allow := resp.Header.Get("Allow"); allow != "GET, HEAD" {
					t.Errorf("%s %s Allow = %q, want %q", method, path, allow, "GET, HEAD")
				}
			}

			optReq, err := http.NewRequestWithContext(context.Background(), http.MethodOptions, srv.URL+path, nil)
			if err != nil {
				t.Fatalf("building OPTIONS %s: %v", path, err)
			}
			optResp, err := http.DefaultClient.Do(optReq)
			if err != nil {
				t.Fatalf("OPTIONS %s: %v", path, err)
			}
			optResp.Body.Close()
			if optResp.StatusCode != http.StatusNoContent {
				t.Errorf("OPTIONS %s status = %d, want 204 preflight", path, optResp.StatusCode)
			}
			if methods := optResp.Header.Get("Access-Control-Allow-Methods"); methods != "GET, HEAD, OPTIONS" {
				t.Errorf("OPTIONS %s Access-Control-Allow-Methods = %q, want %q", path, methods, "GET, HEAD, OPTIONS")
			}

			getResp, err := httpGet(srv.URL + path)
			if err != nil {
				t.Fatalf("GET %s: %v", path, err)
			}
			getResp.Body.Close()

			headReq, err := http.NewRequestWithContext(context.Background(), http.MethodHead, srv.URL+path, nil)
			if err != nil {
				t.Fatalf("building HEAD %s: %v", path, err)
			}
			headResp, err := http.DefaultClient.Do(headReq)
			if err != nil {
				t.Fatalf("HEAD %s: %v", path, err)
			}
			headBody, err := io.ReadAll(headResp.Body)
			headResp.Body.Close()
			if err != nil {
				t.Fatalf("reading HEAD %s: %v", path, err)
			}
			if headResp.StatusCode != getResp.StatusCode {
				t.Errorf("HEAD %s status = %d, want GET status %d", path, headResp.StatusCode, getResp.StatusCode)
			}
			if len(headBody) != 0 {
				t.Errorf("HEAD %s returned a %d-byte body; HEAD must carry no body", path, len(headBody))
			}
		})
	}
}
