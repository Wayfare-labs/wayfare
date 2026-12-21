package server

import (
	"strings"
	"testing"
)

// appSource returns the embedded application script on its own, so positions
// in it mean positions in the script rather than in the concatenated UI.
func appSource(t *testing.T) string {
	t.Helper()
	raw, err := uiFS.ReadFile("app.js")
	if err != nil {
		t.Fatalf("reading embedded app.js: %v", err)
	}
	return string(raw)
}

// TestUIBootFailureListenersRegisterFirst guards #878: a throw before or
// during boot() must not leave the loading panel on screen, which reads as a
// slow cold start. The error and unhandledrejection listeners have to be
// registered before any of the script that could throw has run, or the
// failure they exist to catch happens before they exist.
func TestUIBootFailureListenersRegisterFirst(t *testing.T) {
	src := appSource(t)

	onError := strings.Index(src, "window.addEventListener('error'")
	onRejection := strings.Index(src, "window.addEventListener('unhandledrejection'")
	if onError < 0 || onRejection < 0 {
		t.Fatalf("app.js registers error listener at %d and unhandledrejection listener at %d; want both", onError, onRejection)
	}

	// The first code after the two one-line helpers ($ and esc) is setOut;
	// everything the page does comes after it. Both listeners must precede it.
	firstCode := strings.Index(src, "function setOut(")
	if firstCode < 0 {
		t.Fatal(`app.js is missing anchor "function setOut("`)
	}
	if onError > firstCode || onRejection > firstCode {
		t.Errorf("failure listeners (at %d and %d) are registered after the script starts doing work (at %d); an early throw would leave the loading panel up",
			onError, onRejection, firstCode)
	}

	// Errors raised by other scripts (extensions, theme.js) are not this
	// page failing to start.
	if !strings.Contains(src, `app\.js`) {
		t.Error("the error listener does not filter on the failing script; a browser extension's error would replace a working page")
	}
}

// TestUIBootFailureRendersAFailureState pins what the failure looks like: the
// existing empty-state component (with a fallback for when the failure struck
// before it was initialised), announced to assistive technology, logged, and
// carrying a reload link. It also pins boot()'s catch.
func TestUIBootFailureRendersAFailureState(t *testing.T) {
	src := appSource(t)

	start := strings.Index(src, "function failScript(")
	end := strings.Index(src, "window.addEventListener('error'")
	if start < 0 || end < start {
		t.Fatal("app.js has no failScript() ahead of the listeners")
	}
	body := src[start:end]
	for _, want := range []string{
		"emptyState(",            // the existing error-state component
		`role="alert"`,           // announced, as showErrorBanner's banner is
		"announce(",              // mirrored into the live region
		"console.error(",         // the error is logged
		"Reload the page",        // and the reader is told how to recover
		"No figure is shown",     // and that no figure is on screen
		"if (scriptFailed || ",   // only the first failure renders
		"Unavailable: the page ", // the selectors stop saying "Loading corridors…"
	} {
		if !strings.Contains(body, want) {
			t.Errorf("failScript() missing %q", want)
		}
	}

	if !strings.Contains(src, "})().then(() => { bootSettled = true; }, failScript);") {
		t.Error("boot() has no catch routed to failScript; a rejection inside it leaves the loading panel up")
	}
}

// TestUIBootFailureBlocksLaterRendering is the negative case: once the
// failure state is up, no later fetch may paint a partial result beneath it.
// Every write to the results region outside failScript must check
// scriptFailed first.
func TestUIBootFailureBlocksLaterRendering(t *testing.T) {
	src := appSource(t)

	for _, fn := range []string{"function setOut(html) {", "function showErrorBanner(message, code = '') {"} {
		i := strings.Index(src, fn)
		if i < 0 {
			t.Fatalf("app.js is missing anchor %q", fn)
		}
		if !strings.HasPrefix(strings.TrimSpace(src[i+len(fn):]), "if (scriptFailed) return;") {
			t.Errorf("%s does not stop when the script has failed", fn)
		}
	}
	if !strings.Contains(src, "if (scriptFailed && !afterFailure) return;") {
		t.Error("announce() still speaks after the script has failed")
	}

	lines := strings.Split(src, "\n")
	for i, line := range lines {
		if !strings.Contains(line, "$('out').innerHTML =") {
			continue
		}
		prev := ""
		for j := i - 1; j >= 0; j-- {
			if s := strings.TrimSpace(lines[j]); s != "" {
				prev = s
				break
			}
		}
		if prev != "if (scriptFailed) return;" {
			t.Errorf("app.js:%d writes #out without checking scriptFailed; a late fetch could render beneath the failure state", i+1)
		}
	}
}
