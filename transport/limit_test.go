package transport

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestReadBodyAcceptsAtLimit(t *testing.T) {
	body, err := ReadBody(strings.NewReader(strings.Repeat("a", 8)), 8)
	if err != nil {
		t.Fatalf("ReadBody at limit: %v", err)
	}
	if len(body) != 8 {
		t.Fatalf("ReadBody length = %d, want 8", len(body))
	}
}

func TestReadBodyRejectsOverLimit(t *testing.T) {
	_, err := ReadBody(strings.NewReader(strings.Repeat("a", 9)), 8)
	if err == nil {
		t.Fatal("expected an error for a body over the limit")
	}
	if !errors.Is(err, ErrBodyTooLarge) {
		t.Fatalf("error %v does not unwrap to ErrBodyTooLarge", err)
	}
	var tooLarge *BodyTooLargeError
	if !errors.As(err, &tooLarge) {
		t.Fatalf("error %v is not *BodyTooLargeError", err)
	}
	if tooLarge.Limit != 8 {
		t.Errorf("Limit = %d, want 8", tooLarge.Limit)
	}
}

func TestReadBodyPreservesReaderError(t *testing.T) {
	want := errors.New("boom")
	_, err := ReadBody(&failingReader{err: want}, 8)
	if !errors.Is(err, want) {
		t.Fatalf("error = %v, want %v", err, want)
	}
}

type failingReader struct {
	err error
}

func (r *failingReader) Read([]byte) (int, error) {
	return 0, r.err
}

func TestReadBodyEmpty(t *testing.T) {
	body, err := ReadBody(bytes.NewReader(nil), 8)
	if err != nil {
		t.Fatalf("ReadBody empty: %v", err)
	}
	if len(body) != 0 {
		t.Fatalf("ReadBody length = %d, want 0", len(body))
	}
}
