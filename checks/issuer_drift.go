package checks

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Wayfare-labs/wayfare/transport"
)

// IssuerDriftBaselineLookback bounds how many stored records the monitor and
// server walk back through when looking for the newest valid drift
// observation. Up to 30 records is roughly a week at the 6h cadence.
const IssuerDriftBaselineLookback = 30

// IssuerDriftBaseline is the issuer state captured by a preceding sweep.
type IssuerDriftBaseline struct {
	AuthRequired        bool
	AuthRevocable       bool
	AuthClawbackEnabled bool
	AuthImmutable       bool
	TOMLHash            string

	// Currency fields for the subject's own [[CURRENCIES]] entry (#911).
	// HasCurrency is false on observations written before these fields
	// existed, so an old baseline still compares its flags and TOML hash.
	HasCurrency             bool
	CurrencyCode            string
	CurrencyStatus          string
	CurrencyAnchorAsset     string
	CurrencyIsAssetAnchored bool
	CurrencyIssuer          string

	// Provenance of where the baseline came from (#909). Not part of the
	// observed state and not compared by issuerDriftChanges.
	BaselineSeq        int64
	BaselineRecordedAt string
}

// IssuerDrift checks whether an issuer's stellar.toml or authorization flags
// have drifted or changed over time/schedule compared to expected initial state
// or recorded history.
type IssuerDrift struct {
	HorizonURL string
	HTTPClient *http.Client
	Baseline   *IssuerDriftBaseline
}

// Describe implements Check.
func (IssuerDrift) Describe() Descriptor {
	return Descriptor{
		ID:       "issuer.drift",
		Scope:    ScopeAsset,
		Cost:     CostOneRequest,
		Severity: SeverityWarning,
		Title:    "Issuer configuration and stellar.toml have not drifted",
		CanDetermine: "Whether the issuer's stellar.toml or on-chain authorization flags " +
			"have changed since the baseline observation.",
		CannotDetermine: "Whether a change in stellar.toml or flags was malicious or benign; " +
			"this check only detects and reports the drift event.",
	}
}

func (c IssuerDrift) horizonURL() string {
	if c.HorizonURL != "" {
		return strings.TrimRight(c.HorizonURL, "/")
	}
	return "https://horizon.stellar.org"
}

func (c IssuerDrift) client() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	return &http.Client{Timeout: 15 * time.Second}
}

// Run implements Check.
func (c IssuerDrift) Run(ctx context.Context, s Subject) CheckResult {
	d := c.Describe()

	if s.Asset.Issuer == "" {
		return Undetermined(d, s, "the subject names no issuing account — no issuer drift to monitor")
	}
	if s.Profile == nil || s.Profile.TOMLHash == "" {
		return Undetermined(d, s, "the issuer stellar.toml could not be fingerprinted")
	}

	url := c.horizonURL() + "/accounts/" + s.Asset.Issuer
	at := time.Now().UTC()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return Undetermined(d, s, "could not build the request: "+err.Error())
	}
	req.Header.Set("Accept", "application/json")

	resp, err := c.client().Do(req)
	if err != nil {
		return Undetermined(d, s, "Horizon was unreachable: "+err.Error(),
			Evidence{Source: url, Observed: "request failed", ObservedAt: at})
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return Fail(d, s,
			"the issuing account does not exist on this network",
			Evidence{Source: url, Observed: "HTTP 404", ObservedAt: at})
	}
	if resp.StatusCode != http.StatusOK {
		return Undetermined(d, s,
			fmt.Sprintf("Horizon returned HTTP %d, so drift status could not be read", resp.StatusCode),
			Evidence{Source: url, Observed: fmt.Sprintf("HTTP %d", resp.StatusCode), ObservedAt: at})
	}

	body, err := transport.ReadBody(resp.Body, maxAccountResponseBytes)
	if err != nil {
		return Undetermined(d, s, "Horizon's response exceeded the size limit: "+err.Error(),
			Evidence{Source: url, Observed: "response body too large", ObservedAt: at})
	}
	var acct accountFlags
	if err := json.Unmarshal(body, &acct); err != nil {
		return Undetermined(d, s, "Horizon's response could not be parsed: "+err.Error(),
			Evidence{Source: url, Observed: "unparseable body", ObservedAt: at})
	}

	f := acct.Flags
	current := IssuerDriftBaseline{
		AuthRequired:        f.AuthRequired,
		AuthRevocable:       f.AuthRevocable,
		AuthClawbackEnabled: f.AuthClawbackEnabled,
		AuthImmutable:       f.AuthImmutable,
		TOMLHash:            s.Profile.TOMLHash,
	}
	if currency, ok := findCurrency(s.Profile, s.Asset.Code, s.Asset.Issuer); ok {
		current.HasCurrency = true
		current.CurrencyCode = currency.Code
		current.CurrencyStatus = currency.Status
		current.CurrencyAnchorAsset = currency.AnchorAsset
		current.CurrencyIsAssetAnchored = currency.IsAssetAnchored != nil && *currency.IsAssetAnchored
		current.CurrencyIssuer = currency.Issuer
	}
	ev := Evidence{
		Source:     url + " → drift-check",
		Observed:   issuerDriftObservation(current),
		ObservedAt: at,
	}

	if c.Baseline == nil {
		return Undetermined(d, s,
			fmt.Sprintf("no stored issuer baseline exists within the %d-record lookback", IssuerDriftBaselineLookback), ev)
	}
	evidence := []Evidence{ev}
	baselineNote := ""
	if c.Baseline.BaselineSeq != 0 || c.Baseline.BaselineRecordedAt != "" {
		baselineNote = fmt.Sprintf(" since baseline seq %d (recorded %s)",
			c.Baseline.BaselineSeq, c.Baseline.BaselineRecordedAt)
		evidence = append(evidence, Evidence{
			Source: "stored baseline for " + s.Asset.Code + ":" + s.Asset.Issuer,
			Observed: fmt.Sprintf("seq=%d recorded_at=%s age=%s",
				c.Baseline.BaselineSeq, c.Baseline.BaselineRecordedAt, baselineAge(c.Baseline.BaselineRecordedAt, at)),
			ObservedAt: at,
		})
	}

	changes, documentOnly := issuerDriftChanges(*c.Baseline, current)
	if len(changes) > 0 {
		return Fail(d, s,
			"issuer drift"+baselineNote+": "+strings.Join(changes, ", "), evidence...)
	}
	if documentOnly {
		return Pass(d, s,
			"issuer flags and currency fields match the stored baseline; stellar.toml document changed (toml_sha256 differs)"+baselineNote,
			evidence...)
	}
	return Pass(d, s, "issuer flags, currency fields and stellar.toml match the stored baseline"+baselineNote, evidence...)
}

func baselineAge(recordedAt string, now time.Time) string {
	t, err := time.Parse(time.RFC3339, recordedAt)
	if err != nil {
		return "unknown"
	}
	age := now.Sub(t)
	if age < 0 {
		age = 0
	}
	return age.Round(time.Minute).String()
}

// issuerDriftChanges reports the changed flags and currency fields by name
// with before and after values. documentOnly is true when only the whole-file
// TOML hash moved and every structured field matched.
func issuerDriftChanges(baseline, current IssuerDriftBaseline) (changes []string, documentOnly bool) {
	boolField := func(name string, before, after bool) {
		if before != after {
			changes = append(changes, fmt.Sprintf("%s: %t -> %t", name, before, after))
		}
	}
	sameBool := func(name string, before, after bool) {
		boolField(name, before, after)
	}
	sameBool("auth_required", baseline.AuthRequired, current.AuthRequired)
	sameBool("auth_revocable", baseline.AuthRevocable, current.AuthRevocable)
	sameBool("auth_clawback_enabled", baseline.AuthClawbackEnabled, current.AuthClawbackEnabled)
	sameBool("auth_immutable", baseline.AuthImmutable, current.AuthImmutable)

	if baseline.HasCurrency && current.HasCurrency {
		stringField := func(name, before, after string) {
			if before != after {
				changes = append(changes, fmt.Sprintf("%s: %q -> %q", name, before, after))
			}
		}
		stringField("currency.code", baseline.CurrencyCode, current.CurrencyCode)
		stringField("currency.status", baseline.CurrencyStatus, current.CurrencyStatus)
		stringField("currency.anchor_asset", baseline.CurrencyAnchorAsset, current.CurrencyAnchorAsset)
		stringField("currency.issuer", baseline.CurrencyIssuer, current.CurrencyIssuer)
		boolField("currency.is_asset_anchored", baseline.CurrencyIsAssetAnchored, current.CurrencyIsAssetAnchored)
	}

	if baseline.TOMLHash != current.TOMLHash {
		if len(changes) == 0 && baseline.HasCurrency && current.HasCurrency {
			return nil, true
		}
		if len(changes) > 0 || !baseline.HasCurrency || !current.HasCurrency {
			changes = append(changes, fmt.Sprintf("toml_sha256: %s -> %s", baseline.TOMLHash, current.TOMLHash))
			return changes, false
		}
	}
	return changes, false
}

func issuerDriftObservation(state IssuerDriftBaseline) string {
	base := fmt.Sprintf("auth_required=%t auth_revocable=%t auth_clawback_enabled=%t auth_immutable=%t toml_sha256=%s",
		state.AuthRequired, state.AuthRevocable, state.AuthClawbackEnabled, state.AuthImmutable, state.TOMLHash)
	if !state.HasCurrency {
		return base
	}
	return base + fmt.Sprintf(" currency_code=%s currency_status=%s currency_anchor_asset=%s currency_is_asset_anchored=%t currency_issuer=%s",
		sanitizeObservationValue(state.CurrencyCode),
		sanitizeObservationValue(state.CurrencyStatus),
		sanitizeObservationValue(state.CurrencyAnchorAsset),
		state.CurrencyIsAssetAnchored,
		sanitizeObservationValue(state.CurrencyIssuer))
}

func sanitizeObservationValue(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return "(empty)"
	}
	return strings.ReplaceAll(v, " ", "_")
}

// IssuerDriftBaselineFromChecks restores the last valid drift observation
// from findings persisted in a run-store record.
func IssuerDriftBaselineFromChecks(findings []CheckJSON) *IssuerDriftBaseline {
	return IssuerDriftBaselineFromChecksAt(findings, 0, time.Time{})
}

// IssuerDriftBaselineFromChecksAt restores a baseline and records the seq and
// recorded_at of the run-store record it came from (#909).
func IssuerDriftBaselineFromChecksAt(findings []CheckJSON, seq int64, recordedAt time.Time) *IssuerDriftBaseline {
	for _, finding := range findings {
		if finding.ID != "issuer.drift" {
			continue
		}
		for _, evidence := range finding.Evidence {
			if !strings.HasSuffix(evidence.Source, " → drift-check") {
				continue
			}
			state, ok := parseIssuerDriftObservation(evidence.Observed)
			if ok {
				state.BaselineSeq = seq
				if !recordedAt.IsZero() {
					state.BaselineRecordedAt = recordedAt.UTC().Format(time.RFC3339)
				}
				return &state
			}
		}
	}
	return nil
}

func parseIssuerDriftObservation(observed string) (IssuerDriftBaseline, bool) {
	values := make(map[string]string, 10)
	for _, field := range strings.Fields(observed) {
		key, value, ok := strings.Cut(field, "=")
		if !ok {
			return IssuerDriftBaseline{}, false
		}
		values[key] = value
	}
	var state IssuerDriftBaseline
	var err error
	if state.AuthRequired, err = strconv.ParseBool(values["auth_required"]); err != nil {
		return IssuerDriftBaseline{}, false
	}
	if state.AuthRevocable, err = strconv.ParseBool(values["auth_revocable"]); err != nil {
		return IssuerDriftBaseline{}, false
	}
	if state.AuthClawbackEnabled, err = strconv.ParseBool(values["auth_clawback_enabled"]); err != nil {
		return IssuerDriftBaseline{}, false
	}
	if state.AuthImmutable, err = strconv.ParseBool(values["auth_immutable"]); err != nil {
		return IssuerDriftBaseline{}, false
	}
	state.TOMLHash = values["toml_sha256"]
	hash, err := hex.DecodeString(state.TOMLHash)
	if err != nil || len(hash) != sha256.Size {
		return IssuerDriftBaseline{}, false
	}
	// Currency fields are optional so observations written before #911
	// still parse, with HasCurrency left false.
	if code, ok := values["currency_code"]; ok && code != "(empty)" {
		state.HasCurrency = true
		state.CurrencyCode = code
		state.CurrencyStatus = emptyIfSentinel(values["currency_status"])
		state.CurrencyAnchorAsset = emptyIfSentinel(values["currency_anchor_asset"])
		state.CurrencyIssuer = emptyIfSentinel(values["currency_issuer"])
		if anchored, ok := values["currency_is_asset_anchored"]; ok {
			if state.CurrencyIsAssetAnchored, err = strconv.ParseBool(anchored); err != nil {
				return IssuerDriftBaseline{}, false
			}
		}
	}
	return state, true
}

func emptyIfSentinel(v string) string {
	if v == "(empty)" {
		return ""
	}
	return v
}
