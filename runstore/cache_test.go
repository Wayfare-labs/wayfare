package runstore

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/Wayfare-labs/wayfare/checks"
	"github.com/Wayfare-labs/wayfare/route"
)

// fullRecord populates every pointer and slice Record can carry, at every
// depth, so the aliasing walk below has something to compare in each of them.
// TestCloneSharesNoMemory refuses a fixture with an empty one, so a field added
// to Record later has to be added here, and then to Record.clone.
func fullRecord() *Record {
	r := fixedRecord()
	r.DependsOn = []string{"USDC"}
	r.Recommended = &Rung{SendAmount: "1", Priced: true, Integrity: "DIRECT", LossPct: "1.2"}
	r.RecommendedSize = "1"
	r.Metrics = append(r.Metrics, checks.MetricJSON{
		ID: "m", Determined: true, Value: "1", Unit: "pct",
		Evidence: []checks.EvidenceJSON{{Source: "s", Observed: "o", ObservedAt: "t"}},
	})
	r.DependencyChain = &route.DependencyChainJSON{
		Depth: 2,
		DependsOn: []route.DependencyNodeJSON{{
			Code: "USDC", Integrity: "DIRECT", Measured: true,
			Dependencies: []route.DependencyNodeJSON{{Code: "USD", Integrity: "DIRECT", Measured: true}},
		}},
	}
	r.Correction = &Correction{TargetSeq: 1, Reason: "r"}
	r.LedgerRange = &LedgerRange{First: 1, Last: 2}
	return r
}

// TestCloneSharesNoMemory proves Record.clone is deep: walking the original
// and the clone side by side, no non-empty slice and no non-nil pointer in the
// clone points at the original's memory. A clone that missed a field would let
// a caller of All or RecentBefore edit the store's cached chain (#919).
func TestCloneSharesNoMemory(t *testing.T) {
	orig := fullRecord()
	assertFullyPopulated(t, reflect.ValueOf(orig).Elem(), "Record")

	c := orig.clone()
	if !reflect.DeepEqual(orig, c) {
		t.Fatal("clone is not equal to the original")
	}
	assertDisjoint(t, reflect.ValueOf(orig).Elem(), reflect.ValueOf(c).Elem(), "Record")

	// Equal contents must mean an equal hash: the clone is the same record.
	if err := orig.Seal(); err != nil {
		t.Fatal(err)
	}
	c = orig.clone()
	if err := c.VerifySelf(); err != nil {
		t.Errorf("a clone of a sealed record does not verify: %v", err)
	}
}

// TestCloneKeepsNilAndEmptyDistinct guards the hash: nil and empty slices
// encode as null and [] and so hash differently.
func TestCloneKeepsNilAndEmptyDistinct(t *testing.T) {
	r := fixedRecord()
	r.DependsOn = []string{}
	r.Checks = nil
	c := r.clone()
	if c.DependsOn == nil {
		t.Error("an empty DependsOn came back nil")
	}
	if c.Checks != nil {
		t.Error("a nil Checks came back non-nil")
	}
	if (*Record)(nil).clone() != nil {
		t.Error("clone of a nil record is not nil")
	}
}

// assertFullyPopulated fails on any nil pointer or empty slice reachable from
// v. A recursive type (the dependency tree) is required to be populated once,
// at its outermost occurrence: its leaves are empty by definition.
func assertFullyPopulated(t *testing.T, v reflect.Value, path string) {
	t.Helper()
	walkPopulated(t, v, path, map[reflect.Type]bool{})
}

func walkPopulated(t *testing.T, v reflect.Value, path string, seen map[reflect.Type]bool) {
	t.Helper()
	switch v.Kind() {
	case reflect.Pointer:
		if v.IsNil() {
			t.Errorf("fixture leaves %s nil; populate it so the aliasing walk covers it", path)
			return
		}
		walkPopulated(t, v.Elem(), path, seen)
	case reflect.Slice:
		if seen[v.Type().Elem()] {
			return
		}
		if v.Len() == 0 {
			t.Errorf("fixture leaves %s empty; populate it so the aliasing walk covers it", path)
			return
		}
		for i := 0; i < v.Len(); i++ {
			walkPopulated(t, v.Index(i), path+"[]", seen)
		}
	case reflect.Struct:
		inner := map[reflect.Type]bool{v.Type(): true}
		for k := range seen {
			inner[k] = true
		}
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).IsExported() {
				walkPopulated(t, v.Field(i), path+"."+v.Type().Field(i).Name, inner)
			}
		}
	}
}

// assertDisjoint fails when a and b share the memory behind any slice or
// pointer, at any depth.
func assertDisjoint(t *testing.T, a, b reflect.Value, path string) {
	t.Helper()
	switch a.Kind() {
	case reflect.Pointer:
		if a.IsNil() || b.IsNil() {
			return
		}
		if a.Pointer() == b.Pointer() {
			t.Errorf("%s: clone shares the pointer with the original", path)
		}
		assertDisjoint(t, a.Elem(), b.Elem(), path)
	case reflect.Slice:
		if a.Len() == 0 || b.Len() == 0 {
			return
		}
		if a.Pointer() == b.Pointer() {
			t.Errorf("%s: clone shares the slice's backing array with the original", path)
		}
		for i := 0; i < a.Len(); i++ {
			assertDisjoint(t, a.Index(i), b.Index(i), path+"[]")
		}
	case reflect.Struct:
		for i := 0; i < a.NumField(); i++ {
			if a.Type().Field(i).IsExported() {
				assertDisjoint(t, a.Field(i), b.Field(i), path+"."+a.Type().Field(i).Name)
			}
		}
	}
}

// TestMutatingReturnedRecordsDoesNotAlterStore is #919's isolation criterion:
// every read path hands out copies, so a caller scribbling on what it was given
// changes nothing the next caller sees, and the chain still verifies.
func TestMutatingReturnedRecordsDoesNotAlterStore(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	appended := fullRecord()
	appended.Correction = nil // a correction needs an earlier target
	if err := s.Append(ctx(), appended); err != nil {
		t.Fatal(err)
	}
	second := fullRecord()
	second.Correction = &Correction{TargetSeq: 1, Reason: "r"}
	if err := s.Append(ctx(), second); err != nil {
		t.Fatal(err)
	}
	const key = "USDC-NGNC"

	before, err := s.All(ctx(), key)
	if err != nil {
		t.Fatal(err)
	}

	scribble := func(r *Record) {
		r.FloorLossPct = "0"
		r.Hash = "sha256:tampered"
		r.Rungs[0].LossPct = "0"
		r.DependsOn[0] = "EVIL"
		r.Checks[0].Evidence[0].Observed = "forged"
		r.Metrics[len(r.Metrics)-1].Evidence[0].Observed = "forged"
		r.Recommended.LossPct = "0"
		r.DependencyChain.DependsOn[0].Dependencies[0].Code = "EVIL"
		r.LedgerRange.Last = 0
	}

	// The record handed to Append is the caller's, not the store's.
	scribble(appended)

	latest, err := s.Latest(ctx(), key)
	if err != nil {
		t.Fatal(err)
	}
	scribble(latest)
	all, err := s.All(ctx(), key)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range all {
		scribble(r)
	}
	recent, err := s.RecentBefore(ctx(), key, 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range recent {
		scribble(r)
	}

	after, err := s.All(ctx(), key)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatal("mutating records returned by the store changed what it serves")
	}
	if err := verifyChain(key, after); err != nil {
		t.Fatalf("the served chain no longer verifies after callers mutated their copies: %v", err)
	}
	if got, _ := s.Latest(ctx(), key); !reflect.DeepEqual(got, after[len(after)-1]) {
		t.Error("Latest no longer matches the chain's tip")
	}
}

// TestCachedReadsMatchDisk pins the cache to the file: after appends, a read
// from the store returns exactly what decoding the file afresh would.
func TestCachedReadsMatchDisk(t *testing.T) {
	dir := t.TempDir()
	s := seedChain(t, dir, 7)
	const key = "USDC-NGNC"

	fromDisk, err := s.readAll(key)
	if err != nil {
		t.Fatal(err)
	}
	cached, err := s.All(ctx(), key)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(fromDisk, cached) {
		t.Fatal("All differs from the chain on disk")
	}

	// RecentBefore keeps its contract: strictly before the cursor, newest
	// first, at most n.
	got, err := s.RecentBefore(ctx(), key, 3, 6)
	if err != nil {
		t.Fatal(err)
	}
	var seqs []int64
	for _, r := range got {
		seqs = append(seqs, r.Seq)
	}
	if !reflect.DeepEqual(seqs, []int64{5, 4, 3}) {
		t.Errorf("RecentBefore(3, before 6) seqs = %v, want [5 4 3]", seqs)
	}
	if got, _ := s.RecentBefore(ctx(), key, 3, 1); len(got) != 0 {
		t.Errorf("RecentBefore(before 1) = %d records, want none", len(got))
	}
	if got, _ := s.All(ctx(), "NOPE-NOPE"); got != nil {
		t.Errorf("All on an absent corridor = %v, want nil", got)
	}
}

// TestRotateRebuildsCache proves reads after Rotate serve the re-sealed window,
// not the pre-rotation chain still held in memory.
func TestRotateRebuildsCache(t *testing.T) {
	dir := t.TempDir()
	s := seedChain(t, dir, 10)
	const key = "USDC-NGNC"

	if _, err := s.Rotate(ctx(), 4); err != nil {
		t.Fatal(err)
	}
	cached, err := s.All(ctx(), key)
	if err != nil {
		t.Fatal(err)
	}
	fromDisk, err := s.readAll(key)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(fromDisk, cached) {
		t.Fatal("after Rotate the cache differs from the rotated file")
	}
	if cached[0].PrevHash != GenesisPrevHash {
		t.Errorf("window head prev_hash = %s, want genesis", cached[0].PrevHash)
	}

	// Appending after a rotation links to the re-sealed tip, which only works
	// if the cache's tip is the rotated one.
	if err := s.Append(ctx(), fixedRecord()); err != nil {
		t.Fatal(err)
	}
	if err := s.Verify(ctx(), key); err != nil {
		t.Fatalf("chain after rotate+append does not verify: %v", err)
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatalf("reopen after rotate+append: %v", err)
	}
	a, _ := s.All(ctx(), key)
	b, _ := reopened.All(ctx(), key)
	if !reflect.DeepEqual(a, b) {
		t.Error("a reopened store serves a different chain from the one that wrote it")
	}
}

// TestVerifyStillReadsDisk is the negative side of caching: a chain tampered
// with on disk after Open must still fail Verify, even though the in-memory
// copy is intact. Verify vouches for the file a reader downloads.
func TestVerifyStillReadsDisk(t *testing.T) {
	dir := t.TempDir()
	s := seedChain(t, dir, 3)
	path := filepath.Join(dir, "USDC-NGNC"+FileExt)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	tampered := strings.Replace(string(raw), `"floor_loss_pct":"25.01"`, `"floor_loss_pct":"0.01"`, 1)
	if tampered == string(raw) {
		t.Fatal("fixture did not contain the value to tamper with")
	}
	if err := os.WriteFile(path, []byte(tampered), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := s.Verify(ctx(), "USDC-NGNC"); err == nil {
		t.Fatal("Verify passed a chain that was altered on disk after Open")
	}
}

// TestConcurrentReadersAndAppender is #919's race criterion: run with -race.
// Readers on every read path run against an appender; every read must see a
// verifiable prefix of the chain, and nothing may race.
func TestConcurrentReadersAndAppender(t *testing.T) {
	dir := t.TempDir()
	s := seedChain(t, dir, 5)
	const key = "USDC-NGNC"
	const appends = 40

	var wg sync.WaitGroup
	done := make(chan struct{})
	errs := make(chan error, 64)

	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for {
				select {
				case <-done:
					return
				default:
				}
				var recs []*Record
				var err error
				switch i % 4 {
				case 0:
					recs, err = s.All(ctx(), key)
				case 1:
					// A page is newest first and not a chain from genesis, so
					// check each record and the links between them instead.
					var page []*Record
					page, err = s.RecentBefore(ctx(), key, 10, 0)
					for j := 0; err == nil && j < len(page); j++ {
						err = page[j].VerifySelf()
						if err == nil && j > 0 && page[j-1].PrevHash != page[j].Hash {
							err = fmt.Errorf("page breaks between seq %d and %d", page[j].Seq, page[j-1].Seq)
						}
					}
					for _, r := range page {
						r.FloorLossPct = "0"
					}
				case 2:
					var r *Record
					r, err = s.Latest(ctx(), key)
					if err == nil && r != nil {
						err = r.VerifySelf()
						// Readers mutate what they are given; the store must not care.
						r.FloorLossPct = "0"
					}
				case 3:
					_, err = s.Corridors(ctx())
				}
				if err == nil && recs != nil {
					err = verifyChain(key, recs)
					for _, r := range recs {
						r.FloorLossPct = "0"
					}
				}
				if err != nil {
					errs <- err
					return
				}
			}
		}(i)
	}

	for i := 0; i < appends; i++ {
		if err := s.Append(ctx(), fixedRecord()); err != nil {
			t.Fatalf("Append %d: %v", i, err)
		}
	}
	close(done)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}

	all, err := s.All(ctx(), key)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 5+appends {
		t.Errorf("chain has %d records, want %d", len(all), 5+appends)
	}
	if err := s.Verify(ctx(), key); err != nil {
		t.Fatalf("chain after concurrent reads does not verify: %v", err)
	}
}
