package runstore

import (
	"fmt"
	"regexp"
	"strings"
)

// corridorKeyPattern is the grammar of a corridor key: two asset codes joined
// by a hyphen, each 1 to 12 uppercase alphanumerics.
//
// It is deliberately the same shape the registry uses rather than a looser
// "not empty" check, because this is the last boundary before a key becomes a
// file name. A 12-character ceiling covers every Stellar asset code (the
// protocol allows 4) and every ISO-4217 fiat code (3), so a key that needs more
// is not one this project can have registered, and refusing it is cheaper than
// discovering it later as a stray directory.
var corridorKeyPattern = regexp.MustCompile(`^[A-Z0-9]{1,12}-[A-Z0-9]{1,12}$`)

// ErrInvalidCorridor is returned when a corridor key is not of the form
// "SEND-RECEIVE" with registry-shaped codes (see corridorKeyPattern).
//
// It is a typed error because the caller has to tell a malformed key apart
// from a missing chain and from an I/O failure. A missing chain is the normal
// answer for a corridor that has never been measured and is not an error at
// all; this one means the caller asked for something that cannot be a corridor,
// which is a bug at the call site rather than a state of the store (issue
// #1051).
//
// The check exists because FileStore turns a key into a path: without it,
// "../x" is a file outside the store's directory. Every current caller passes a
// registry code, but defence in depth belongs at the one component that writes
// files, not only at today's callers.
type ErrInvalidCorridor struct {
	// Key is the corridor key as the caller supplied it, after the upper-
	// casing every store method applies. Empty stays empty.
	Key string

	// Operation names the method that refused it, so a log line does not
	// need the stack to say where the bad key entered.
	Operation string
}

func (e *ErrInvalidCorridor) Error() string {
	return fmt.Sprintf(
		"runstore: %s: %q is not a corridor key; want SEND-RECEIVE, each code 1-12 of A-Z0-9",
		e.Operation, e.Key)
}

// normalizeCorridor upper-cases a caller's corridor key and checks it against
// corridorKeyPattern, naming op in any error it returns.
//
// Every public Store method goes through it. Upper-casing first means the
// grammar only has to describe one case, and matches what the store already did
// to keys before validating them.
func normalizeCorridor(op, corridor string) (string, error) {
	key := strings.ToUpper(corridor)
	if !corridorKeyPattern.MatchString(key) {
		return "", &ErrInvalidCorridor{Key: key, Operation: op}
	}
	return key, nil
}
