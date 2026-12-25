package wayfare

// Every corridor the monitor sweeps must have a committed chain under data/,
// or a documented exemption with a reason (issue #1064).
//
// The sweep set and the committed data are two lists maintained in different
// places. A corridor registered and swept but never recorded is invisible in
// /api/chain-heads and the feed, and nothing else notices: the chain simply
// does not exist. This test compares monitor.DefaultCorridors() with data/
// in both directions so a missing chain fails CI instead of quietly producing
// an empty history.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Wayfare-labs/wayfare/monitor"
)

// corridorChainExemptions names corridors that are swept but intentionally
// have no committed chain. Every entry must carry a non-empty reason; an
// exemption without a reason fails the test.
var corridorChainExemptions = map[string]string{
	"USDC-EURC": "registered in #1075 from the EURC research (docs/eurc-corridor-research.md); its first chain needs a live Horizon measurement run by the monitor, which a registration change cannot fabricate",
}

func TestEverySweptCorridorHasCommittedChain(t *testing.T) {
	for key, reason := range corridorChainExemptions {
		if strings.TrimSpace(reason) == "" {
			t.Errorf("exemption for %s has no reason; document why its chain is not committed", key)
		}
	}

	expected := make(map[string]bool)
	for _, c := range monitor.DefaultCorridors() {
		key := c.Key()
		expected[key] = true
		if _, exempt := corridorChainExemptions[key]; exempt {
			continue
		}
		path := filepath.Join("data", key+".ndjson")
		info, err := os.Stat(path)
		if err != nil {
			t.Errorf("corridor %s is swept but has no committed chain at %s; measure it or add a reasoned exemption: %v",
				key, path, err)
			continue
		}
		if info.Size() == 0 {
			t.Errorf("corridor %s has an empty chain at %s", key, path)
		}
	}

	for key := range corridorChainExemptions {
		if !expected[key] {
			t.Errorf("exemption for %s names a corridor the monitor does not sweep; remove the stale exemption", key)
		}
	}

	// A data file for a corridor the monitor does not sweep is just as wrong:
	// it is history nothing will ever query or extend.
	matches, err := filepath.Glob(filepath.Join("data", "*.ndjson"))
	if err != nil {
		t.Fatalf("glob data/*.ndjson: %v", err)
	}
	for _, path := range matches {
		key := strings.TrimSuffix(filepath.Base(path), ".ndjson")
		if expected[key] {
			continue
		}
		if reason, exempt := corridorChainExemptions[key]; exempt {
			if strings.TrimSpace(reason) == "" {
				t.Errorf("exemption for %s has no reason", key)
			}
			continue
		}
		t.Errorf("%s holds a chain for %s, but monitor.DefaultCorridors() does not sweep that corridor", path, key)
	}
}
