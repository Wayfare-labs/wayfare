package server

import (
	"regexp"
	"strings"
	"testing"
)

func TestUIThresholdsAndLegendLoadFromEndpoint(t *testing.T) {
	page := uiSource(t)

	if got := strings.Count(page, "await fetchJSON('/api/thresholds')"); got != 1 {
		t.Errorf("UI fetches /api/thresholds %d times, want exactly once", got)
	}

	boot := bootRegion(t)
	thresholdAt := strings.Index(boot, "loadThresholds()")
	assetsAt := strings.Index(boot, "const ready = await loadAssets()")
	if thresholdAt < 0 || assetsAt < 0 {
		t.Fatal("boot() does not start both loadThresholds() and loadAssets()")
	}
	if thresholdAt > assetsAt {
		t.Error("boot() waits for /api/assets before starting /api/thresholds; the two fetches must run alongside each other")
	}
	if !strings.Contains(boot, "await thresholdsReady;") {
		t.Error("boot() does not await the thresholds fetch before rendering")
	}

	legendFn := between(t, page, "function legend()", "\nfunction caseStudy(")
	for _, want := range []string{
		"thresholdData",
		"verdict_thresholds",
		"thresholds.good",
		"thresholds.fair",
		"thresholds.poor",
		"Verdict thresholds could not be loaded",
	} {
		if !strings.Contains(legendFn, want) {
			t.Errorf("legend() is missing %q; thresholds must come from /api/thresholds with an explicit unavailable state", want)
		}
	}

	bandFn := between(t, page, "function divergenceBand(meanPct, bands)", "\nfunction divergenceSummary(")
	for _, want := range []string{
		"bands.agree",
		"bands.malfunction",
		"AGREE",
		"DISAGREE",
		"MALFUNCTION",
		"return null",
	} {
		if !strings.Contains(bandFn, want) {
			t.Errorf("divergenceBand() is missing %q", want)
		}
	}

	for _, want := range []string{
		"thresholdData.divergence_thresholds",
		"divergenceBand(stats.mean_pct, bands)",
		"if (!band)",
		"could not be loaded",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("divergence summary is missing %q; it must pass /api/thresholds bands and handle their absence", want)
		}
	}
}

func TestUILegendAndDivergenceBandHaveNoThresholdLiterals(t *testing.T) {
	page := uiSource(t)
	legendFn := between(t, page, "function legend()", "\nfunction caseStudy(")
	bandFn := between(t, page, "function divergenceBand(meanPct, bands)", "\nfunction divergenceSummary(")

	legendLiteral := regexp.MustCompile(`(?:^|[^0-9.])(?:3|8|20)\s*%|(?:<=|≤|&le;)\s*(?:3|8|20)\b|['"](?:3|8|20)['"]`)
	if m := legendLiteral.FindString(legendFn); m != "" {
		t.Errorf("legend() contains hard-coded threshold literal %q; thresholds must come from /api/thresholds", m)
	}

	bandLiteral := regexp.MustCompile(`(?:<=|≤|&le;)\s*(?:2|10)\b|compareDecimalStrings\([^,]+,\s*(?:2|10)\b|['"](?:2|10)['"]`)
	if m := bandLiteral.FindString(bandFn); m != "" {
		t.Errorf("divergenceBand() contains hard-coded threshold literal %q; bands must be passed from /api/thresholds", m)
	}
}
