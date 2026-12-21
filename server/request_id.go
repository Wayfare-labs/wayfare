package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/http"
	"regexp"
)

const requestIDHeader = "X-Request-Id"

var requestIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{8,64}$`)

type requestIDContextKey struct{}

// withRequestID accepts a well-formed caller-provided request ID, otherwise
// generates one, and puts it on both the response and the request context.
func withRequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get(requestIDHeader)
		if !requestIDPattern.MatchString(id) {
			var err error
			id, err = generateRequestID()
			if err != nil {
				log().Error("generating request ID failed", "error", err)
				w.Header().Set(requestIDHeader, "request-id-generation-failed")
				http.Error(w, "request ID generation failed", http.StatusInternalServerError)
				return
			}
		}

		w.Header().Set(requestIDHeader, id)
		ctx := context.WithValue(r.Context(), requestIDContextKey{}, id)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func generateRequestID() (string, error) {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw), nil
}

func requestID(ctx context.Context) string {
	id, _ := ctx.Value(requestIDContextKey{}).(string)
	return id
}

func requestLog(ctx context.Context) *slog.Logger {
	return log().With("request_id", requestID(ctx))
}
