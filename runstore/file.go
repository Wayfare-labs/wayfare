package runstore

import (
	"bufio"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Wayfare-labs/wayfare/snapshot"
)

// FileStore keeps one NDJSON file per corridor, opened for append.
//
// No database, deliberately. The access pattern is "append one record every
// few hours, read the last one or two" — a file per corridor serves that
// exactly, is inspectable with the tools anyone already has, and makes the
// hash chain something a reader can verify with sha256sum and a text editor
// rather than a client library.
//
// One file per corridor rather than one shared file because the chains are
// independent: a corridor's history should not be interleaved with another's,
// and Verify walks one chain at a time.
//
// Reads are served from memory. Records are immutable once written, and Open
// already decodes and verifies every chain, so the store keeps what Open
// decoded instead of going back to disk on every history request (#919):
// /api/corridor/trend and /api/market-structure read whole chains per request,
// and decoding MaxWindow records with full ladders each time, under the mutex
// Append also needs, made every reader stall the scheduler. Verify and
// VerifySnapshots still read the file, because their job is to vouch for the
// bytes on disk rather than for this process's copy of them.
type FileStore struct {
	dir string

	// mu is a read-write lock so concurrent history reads do not serialise
	// behind one another; Append and Rotate take it exclusively.
	mu sync.RWMutex
	// chains holds each corridor's decoded, verified records, oldest first.
	// Built once at Open, extended on Append and rebuilt on Rotate. Only
	// corridors with at least one record have an entry. Every record leaves
	// the store as a clone (see Record.clone), so no caller can alter what
	// the next reader is served.
	chains map[string][]*Record
}

// FileExt is the extension of a corridor chain file.
const FileExt = ".ndjson"

// Open loads a store rooted at dir, creating it if absent.
//
// Every existing chain is verified during Open. A store that silently loaded a
// broken chain and then appended to it would bury the break under valid
// records, so the failure surfaces at startup instead.
func Open(dir string) (*FileStore, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("runstore: creating %s: %w", dir, err)
	}
	s := &FileStore{dir: dir, chains: map[string][]*Record{}}

	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("runstore: reading %s: %w", dir, err)
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), FileExt) {
			continue
		}
		// A file name is the one place a key arrives without a caller to
		// blame, so a name that is not a corridor is refused rather than
		// loaded: it would otherwise be served under a key no method would
		// accept, and re-validated only after it had already been trusted.
		// Keep the raw stem: path() uppercases the key again, so a lowercase
		// file name would otherwise be skipped silently (no history, no error).
		raw := strings.TrimSuffix(e.Name(), FileExt)
		corridor, err := normalizeCorridor("Open", raw)
		if err != nil {
			return nil, err
		}
		if raw != corridor {
			return nil, &ErrInvalidCorridor{Key: raw, Operation: "Open"}
		}
		records, err := s.readAll(corridor)
		if err != nil {
			return nil, err
		}
		if err := verifyChain(corridor, records); err != nil {
			return nil, err
		}
		if len(records) > 0 {
			s.chains[corridor] = records
		}
	}
	return s, nil
}

// tip returns the newest cached record of a corridor, or nil. The caller holds mu.
func (s *FileStore) tip(corridor string) *Record {
	chain := s.chains[corridor]
	if len(chain) == 0 {
		return nil
	}
	return chain[len(chain)-1]
}

func (s *FileStore) path(corridor string) string {
	return filepath.Join(s.dir, strings.ToUpper(corridor)+FileExt)
}

// readAll parses a corridor's whole chain in order.
func (s *FileStore) readAll(corridor string) ([]*Record, error) {
	f, err := os.Open(s.path(corridor))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("runstore: opening %s: %w", corridor, err)
	}
	defer f.Close()

	var out []*Record
	sc := bufio.NewScanner(f)
	// Records carry a full ladder; the default 64KB token limit is not
	// enough for a wide one.
	sc.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)

	line := 0
	for sc.Scan() {
		line++
		raw := strings.TrimSpace(sc.Text())
		if raw == "" {
			continue
		}
		r, err := decodeLine(corridor, line, []byte(raw))
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("runstore: reading %s: %w", corridor, err)
	}
	return out, nil
}

// decodeLine parses one NDJSON line into a Record.
//
// Factored out of readAll so the fuzz target can drive it directly: the decoder
// is what stands between a committed chain and a served measurement, so it is
// fuzzed rather than reached only through a file on disk (FuzzDecodeRecord).
//
// Versions 1 through 6 are loadable: each migration added its fields with
// omitempty after every earlier field, so older records encode byte-for-byte as
// they did when they were written and verify unchanged (see Record and
// docs/run-store.md). Any other version is a schema this build does not
// understand and must be refused, never guessed at.
func decodeLine(corridor string, line int, raw []byte) (*Record, error) {
	var r Record
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, fmt.Errorf("runstore: %s line %d: %w", corridor, line, err)
	}
	if r.Version < 1 || r.Version > Version {
		return nil, fmt.Errorf(
			"runstore: %s line %d has record version %d, this build understands %d; "+
				"refusing to guess at a schema it does not know",
			corridor, line, r.Version, Version)
	}
	if r.Version < 4 && r.Snapshot != "" {
		return nil, fmt.Errorf("runstore: %s line %d has a snapshot hash in legacy record version %d",
			corridor, line, r.Version)
	}
	if r.Version < 5 && r.Correction != nil {
		return nil, fmt.Errorf("runstore: %s line %d has correction metadata in legacy record version %d",
			corridor, line, r.Version)
	}
	if r.Version < 6 && r.hasLedgers() {
		return nil, fmt.Errorf("runstore: %s line %d has ledger metadata in legacy record version %d",
			corridor, line, r.Version)
	}
	return &r, nil
}

// verifyChain checks every hash and every link in order.
func verifyChain(corridor string, records []*Record) error {
	prev := GenesisPrevHash
	for i, r := range records {
		if err := r.VerifySelf(); err != nil {
			return fmt.Errorf("runstore: %s: %w", corridor, err)
		}
		if r.PrevHash != prev {
			return fmt.Errorf(
				"runstore: %s: record seq %d expects prev_hash %s but the previous record hashes to %s; "+
					"the chain is broken at position %d",
				corridor, r.Seq, short(r.PrevHash), short(prev), i)
		}
		if r.Correction != nil {
			if r.Correction.TargetSeq <= 0 || r.Correction.TargetSeq >= r.Seq {
				return fmt.Errorf("runstore: %s: record seq %d has invalid correction target_seq %d",
					corridor, r.Seq, r.Correction.TargetSeq)
			}
			if strings.TrimSpace(r.Correction.Reason) == "" {
				return fmt.Errorf("runstore: %s: record seq %d has empty correction reason",
					corridor, r.Seq)
			}
		}
		prev = r.Hash
	}
	return nil
}

// Append seals r against the current tip and writes it.
//
// It refuses a record timestamped more than ClockSkewTolerance before the tip
// with an *ErrOutOfOrder, and writes nothing when it does: the chain is append-
// only, so the choice is between one missing measurement and a history whose
// timestamps no longer mean anything.
func (s *FileStore) Append(ctx context.Context, r *Record) error {
	if r == nil {
		return fmt.Errorf("runstore: refusing to append a nil record")
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	corridor, err := normalizeCorridor("Append", r.Corridor)
	if err != nil {
		return err
	}

	r.Version = Version
	if r.RecordedAt.IsZero() {
		r.RecordedAt = time.Now().UTC()
	}
	r.RecordedAt = r.RecordedAt.UTC().Truncate(time.Second)

	// Nil slices and empty slices encode differently ([] vs null) and would
	// therefore hash differently. Normalising here means a record's hash
	// does not depend on how its caller happened to build it.
	if r.DependsOn == nil {
		r.DependsOn = []string{}
	}
	if r.Rungs == nil {
		r.Rungs = []Rung{}
	}

	tip := s.tip(corridor)

	// Time ordering, checked against the tip before anything is sealed. The
	// hash chain cannot catch this on its own: a record written by a host with
	// a wrong clock hashes and links perfectly, and the trend then draws a
	// measurement that claims to have happened before the one already stored.
	// See ClockSkewTolerance for why the rule is not simply "must be later".
	if tip != nil && r.RecordedAt.Add(ClockSkewTolerance).Before(tip.RecordedAt) {
		return &ErrOutOfOrder{
			Corridor:      corridor,
			TipSeq:        tip.Seq,
			TipRecordedAt: tip.RecordedAt,
			RecordedAt:    r.RecordedAt,
			By:            tip.RecordedAt.Sub(r.RecordedAt),
			Tolerance:     ClockSkewTolerance,
		}
	}

	if tip == nil {
		r.PrevHash = GenesisPrevHash
		r.Seq = 1
	} else {
		r.PrevHash = tip.Hash
		r.Seq = tip.Seq + 1
	}
	if err := r.Seal(); err != nil {
		return err
	}

	line, err := json.Marshal(r)
	if err != nil {
		return fmt.Errorf("runstore: encoding record: %w", err)
	}

	f, err := os.OpenFile(s.path(corridor), os.O_RDWR|os.O_APPEND|os.O_CREATE, 0o644)
	if err != nil {
		return fmt.Errorf("runstore: opening %s for append: %w", corridor, err)
	}
	defer f.Close()

	// The chain file's last line must be newline-terminated before we
	// append. A kill between the record bytes and their newline — or a
	// tool that omits final newlines — leaves a complete, verifiable
	// record whose line simply lacks its terminator; appending straight
	// onto it would fuse the new record into the previous line and
	// corrupt the chain. The separator newline sits outside every
	// record's preimage, so writing it changes no hash and the chain
	// stays verifiable.
	fi, err := f.Stat()
	if err != nil {
		return fmt.Errorf("runstore: stat %s: %w", corridor, err)
	}
	if fi.Size() > 0 {
		var last [1]byte
		if _, err := f.ReadAt(last[:], fi.Size()-1); err != nil {
			return fmt.Errorf("runstore: reading the tail of %s: %w", corridor, err)
		}
		if last[0] != '\n' {
			if _, err := f.Write([]byte{'\n'}); err != nil {
				return fmt.Errorf("runstore: terminating the final line of %s: %w", corridor, err)
			}
		}
	}

	if _, err := f.Write(append(line, '\n')); err != nil {
		return fmt.Errorf("runstore: appending to %s: %w", corridor, err)
	}
	// Durability matters more than throughput at one write per few hours:
	// a record acknowledged but lost in the page cache would leave the
	// in-memory tip ahead of the file, and the next Open would report a
	// broken chain for a record that was never really there.
	if err := f.Sync(); err != nil {
		return fmt.Errorf("runstore: syncing %s: %w", corridor, err)
	}

	// The cache keeps its own copy: r stays the caller's, and a caller that
	// reuses or edits it after Append must not reach into the store.
	s.chains[corridor] = append(s.chains[corridor], r.clone())
	return nil
}

// Latest returns the newest record for a corridor, or nil if there is none.
// The record is a copy; changing it does not change the store.
func (s *FileStore) Latest(ctx context.Context, corridor string) (*Record, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	key, err := normalizeCorridor("Latest", corridor)
	if err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.tip(key).clone(), nil
}

// RecentBefore returns up to n records strictly before sequence number
// 'before' (i.e. Seq < before), newest first. When before <= 0, it returns
// up to n most recent records. The records are copies; changing them does not
// change the store.
func (s *FileStore) RecentBefore(ctx context.Context, corridor string, n int, before int64) ([]*Record, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	key, err := normalizeCorridor("RecentBefore", corridor)
	if err != nil {
		return nil, err
	}
	if n <= 0 {
		return nil, nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	// Walking back from the tip and stopping at n is the same selection as
	// "filter by seq, keep the last n, reverse", without touching the rest
	// of the chain.
	chain := s.chains[key]
	out := make([]*Record, 0, min(n, len(chain)))
	for i := len(chain) - 1; i >= 0 && len(out) < n; i-- {
		if before > 0 && chain[i].Seq >= before {
			continue
		}
		out = append(out, chain[i].clone())
	}
	return out, nil
}

// Recent returns up to n records, newest first.
func (s *FileStore) Recent(ctx context.Context, corridor string, n int) ([]*Record, error) {
	return s.RecentBefore(ctx, corridor, n, 0)
}

// All returns the complete corridor history in chronological order
// (oldest first), or nil when the corridor has none. The records are copies;
// changing them does not change the store.
func (s *FileStore) All(ctx context.Context, corridor string) ([]*Record, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	key, err := normalizeCorridor("All", corridor)
	if err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	chain := s.chains[key]
	if len(chain) == 0 {
		return nil, nil
	}
	return cloneRecords(chain), nil
}

// Verify walks a corridor's whole chain as it stands on disk.
//
// It deliberately rereads the file rather than the in-memory copy: a check
// that the chain is intact has to look at the bytes a reader would download,
// including any change made to them after this store opened.
func (s *FileStore) Verify(ctx context.Context, corridor string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	key, err := normalizeCorridor("Verify", corridor)
	if err != nil {
		return err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	records, err := s.readAll(key)
	if err != nil {
		return err
	}
	return verifyChain(key, records)
}

// VerifySnapshots checks the artifacts referenced by a corridor's records.
// Missing artifacts are allowed; present artifacts must be valid and match
// their recorded content hashes.
func (s *FileStore) VerifySnapshots(ctx context.Context, corridor, snapshotsDir string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	key, err := normalizeCorridor("VerifySnapshots", corridor)
	if err != nil {
		return err
	}
	s.mu.RLock()
	records, err := s.readAll(key)
	s.mu.RUnlock()
	if err != nil {
		return err
	}
	for _, r := range records {
		if r.Snapshot == "" {
			continue
		}
		const prefix = "sha256:"
		digest := strings.TrimPrefix(r.Snapshot, prefix)
		if !strings.HasPrefix(r.Snapshot, prefix) || len(digest) != 64 {
			return fmt.Errorf("runstore: %s: record seq %d has invalid snapshot hash %q",
				corridor, r.Seq, r.Snapshot)
		}
		if _, err := hex.DecodeString(digest); err != nil {
			return fmt.Errorf("runstore: %s: record seq %d has invalid snapshot hash %q",
				corridor, r.Seq, r.Snapshot)
		}
		artifactDir := filepath.Join(snapshotsDir, digest)
		if _, err := snapshot.VerifyContentHash(artifactDir, r.Snapshot); err != nil {
			return fmt.Errorf("runstore: %s: record seq %d snapshot verification: %w",
				corridor, r.Seq, err)
		}
	}
	return nil
}

// Corridors lists the corridors with stored history, sorted.
func (s *FileStore) Corridors(ctx context.Context) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make([]string, 0, len(s.chains))
	for c := range s.chains {
		out = append(out, c)
	}
	sort.Strings(out)
	return out, nil
}

// VerifyAll walks every corridor's chain, reporting each failure.
func (s *FileStore) VerifyAll(ctx context.Context) error {
	corridors, err := s.Corridors(ctx)
	if err != nil {
		return err
	}
	var problems []string
	for _, c := range corridors {
		if err := s.Verify(ctx, c); err != nil {
			problems = append(problems, err.Error())
		}
	}
	if len(problems) > 0 {
		return fmt.Errorf("runstore: %d corridor chain(s) failed verification:\n%s",
			len(problems), strings.Join(problems, "\n"))
	}
	return nil
}

// MaxWindow is the ceiling on one corridor's committed chain, in records.
//
// The measure workflow appends every six hours, so a chain grows by four
// records a day forever unless something bounds it — and the deployment embeds
// `data/` at build time, so the whole chain would ride along in the image, in
// every clone, and in every startup verification. 366 records is one calendar
// quarter at that cadence, which is also the horizon the project's own history
// spikes use (~1,080 records across three corridors in 90 days — backlog #135).
// It is a ceiling enforced at rotation, never a target the store aims at:
// chains below it are untouched and stop nowhere near it.
//
// This is the size side of the decision recorded in ADR 007 and the
// `-rotate-store` flag on `wayfared`; the mechanism side is Rotate.
const MaxWindow = 366

// Rotation describes one corridor chain that Rotate trimmed.
//
// Only the hash fields of the surviving records change — prev_hash at the new
// window head becomes GenesisPrevHash and every later record is re-sealed
// against it. Nothing measured (a loss, a timestamp, a verdict) is altered,
// and Seq numbering is kept, so the window always shows where it starts in
// relation to the whole history even though the records before it are no
// longer in the file.
type Rotation struct {
	// Corridor is the chain that was rotated.
	Corridor string
	// RecordsBefore and RecordsAfter are the chain lengths on either side.
	RecordsBefore int
	RecordsAfter  int
	// DroppedSeqStart and DroppedSeqEnd bound the oldest records that were
	// removed from this copy of the chain. They remain in the repository's
	// earlier commits.
	DroppedSeqStart int64
	DroppedSeqEnd   int64
	// NewHeadSeq is the seq of the oldest surviving record, which is now
	// re-sealed against GenesisPrevHash.
	NewHeadSeq int64
}

// Rotate trims every corridor chain that exceeds n records to its newest n,
// re-sealing the surviving window so it still verifies.
//
// This is the store-half of ADR 007's decision that the committed `data/` is a
// bounded window rather than the whole chain. Dropping the OLDEST records above
// the ceiling is the one truncation that does not leave a gap a reader could
// confuse with a missed measurement: what is removed predates the window, and
// what would otherwise look like a hole is a documented cut at the head, not an
// absent record in the middle. The dropped records are never destroyed — every
// earlier commit of the repository still holds the chain as it stood.
//
// Rotate is deliberately not Append. It is the only writer that rewrites a
// chain, and it holds the store's mutex for the whole operation, so it can
// never race an append. It verifies the re-sealed window in memory before a
// single byte is written; if that verification cannot be satisfied the file is
// left exactly as it was and an error is returned, because a store that
// silently produced a broken chain would be worse than one that refuses.
// Chains at or below the ceiling are left byte-for-byte untouched.
func (s *FileStore) Rotate(ctx context.Context, n int) ([]Rotation, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if n <= 0 {
		return nil, fmt.Errorf("runstore: rotation ceiling must be positive, got %d", n)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	corridors := make([]string, 0, len(s.chains))
	for c := range s.chains {
		corridors = append(corridors, c)
	}
	sort.Strings(corridors)

	var out []Rotation
	for _, c := range corridors {
		records, err := s.readAll(c)
		if err != nil {
			return nil, err
		}

		// Verify the chain we are about to stand on BEFORE dropping anything.
		//
		// This is the part that keeps compaction from destroying the
		// property the package exists for. Re-sealing recomputes every hash
		// from the surviving records' contents, so rotating a chain that is
		// already broken would launder the tampering: the re-sealed window
		// would verify even though a record was altered, and the evidence
		// that it ever was would be gone. A store that refuses to rotate a
		// broken chain is strictly better than one that silently blesses it
		// — the whole point of compaction is to preserve verifiability, not
		// to trade it for a smaller file.
		if err := verifyChain(c, records); err != nil {
			return nil, fmt.Errorf(
				"runstore: %s: refusing to rotate a chain that does not verify: %w", c, err)
		}
		if len(records) <= n {
			continue
		}

		dropped := len(records) - n
		kept := records[dropped:]

		// Re-seal from the new head: its prev_hash becomes genesis, and
		// every later record is re-hashed against the record before it so
		// the window is a valid chain again. The measured fields are never
		// touched — only the two hash fields move, which is the preimage
		// doing its job: the window no longer pretends the dropped records
		// exist, but every surviving measurement encodes exactly as it did.
		kept[0].PrevHash = GenesisPrevHash
		if err := kept[0].Seal(); err != nil {
			return nil, fmt.Errorf("runstore: %s: re-sealing the window head: %w", c, err)
		}
		for i := 1; i < len(kept); i++ {
			kept[i].PrevHash = kept[i-1].Hash
			if err := kept[i].Seal(); err != nil {
				return nil, fmt.Errorf("runstore: %s: re-sealing record seq %d: %w", c, kept[i].Seq, err)
			}
		}
		if err := verifyChain(c, kept); err != nil {
			return nil, fmt.Errorf("runstore: %s: refusing to write a window that does not verify: %w", c, err)
		}

		if err := s.writeAll(c, kept); err != nil {
			return nil, err
		}

		// The window just written is the chain now. kept was decoded from
		// the file above and re-sealed in place, so it shares nothing with
		// the old cache or with any record a caller holds. It is copied into
		// its own slice so the dropped records are not kept alive behind it.
		s.chains[c] = append([]*Record(nil), kept...)
		out = append(out, Rotation{
			Corridor:        c,
			RecordsBefore:   len(records),
			RecordsAfter:    len(kept),
			DroppedSeqStart: records[0].Seq,
			DroppedSeqEnd:   records[dropped-1].Seq,
			NewHeadSeq:      kept[0].Seq,
		})
	}
	return out, nil
}

// writeAll replaces a corridor's chain file with the given records, one JSON
// line each, and syncs before returning.
//
// It is the rotate-only counterpart of Append's write path: identical record
// encoding, identical fsync discipline, but a truncating write of the full
// re-sealed window instead of an append onto an existing chain.
func (s *FileStore) writeAll(corridor string, records []*Record) error {
	var b strings.Builder
	for _, r := range records {
		line, err := json.Marshal(r)
		if err != nil {
			return fmt.Errorf("runstore: encoding %s record seq %d: %w", corridor, r.Seq, err)
		}
		b.Write(line)
		b.WriteByte('\n')
	}

	f, err := os.OpenFile(s.path(corridor), os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return fmt.Errorf("runstore: opening %s for rotation: %w", corridor, err)
	}
	defer f.Close()

	if _, err := f.WriteString(b.String()); err != nil {
		return fmt.Errorf("runstore: writing %s: %w", corridor, err)
	}
	if err := f.Sync(); err != nil {
		return fmt.Errorf("runstore: syncing %s: %w", corridor, err)
	}
	return nil
}
