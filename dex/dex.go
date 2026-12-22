// Package dex prices the on-chain leg of a corridor using the Stellar DEX.
//
// # Why pathfinding rather than an order book walk
//
// The obvious implementation is to fetch the order book and walk the bids,
// accumulating fills until the send amount is consumed. That implementation
// is wrong on Stellar, and measurably so.
//
// Querying the live USDC/NGNC market on 2026-08-04, the order book showed a
// best bid of 333.33 NGNC per USDC with 2184.54 units of depth. Horizon's own
// strict-send pathfinder, asked to price 100 USDC over the same market at the
// same moment, returned 21,785.78 NGNC — a figure that cannot be reconstructed
// from those order book levels under either reading of the amount field.
//
// The discrepancy is automated market makers. Stellar settles path payments
// against order book offers and AMM liquidity pools together, and the order
// book endpoint reports only the former. A router walking bids would therefore
// both misprice the route and fail to see liquidity that genuinely exists.
//
// So pricing here delegates to /paths/strict-send, which is the same engine
// that will execute the payment. The order book is still fetched, but only as
// a market health diagnostic, where its limitations do not affect the verdict.
package dex

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/shopspring/decimal"

	"github.com/Wayfare-labs/wayfare/asset"
	"github.com/Wayfare-labs/wayfare/transport"
)

// DefaultHorizonURL is SDF's public mainnet Horizon instance.
const DefaultHorizonURL = "https://horizon.stellar.org"

const maxResponseBytes = 64 << 10

// RootInfo holds ledger ingestion metadata from Horizon's root endpoint.
type RootInfo struct {
	HistoryLatestLedger         int64     `json:"history_latest_ledger"`
	HistoryLatestLedgerClosedAt string    `json:"history_latest_ledger_closed_at"`
	CoreLedgerSeq               int64     `json:"core_ledger_seq"`
	ClosedAtTime                time.Time `json:"-"`
}

// LadderMeasurement holds ledger sequence, close time, lag, and staleness notes for a ladder.
type LadderMeasurement struct {
	LedgerSequence int64         `json:"ledger_sequence"`
	ClosedAt       time.Time     `json:"closed_at"`
	Lag            time.Duration `json:"lag"`
	Stale          bool          `json:"stale"`
	StalenessNote  string        `json:"staleness_note,omitempty"`
}

// Root queries Horizon's root endpoint to inspect ingestion state.
func (c *Client) Root(ctx context.Context) (*RootInfo, error) {
	var raw struct {
		HistoryLatestLedger         int64  `json:"history_latest_ledger"`
		HistoryLatestLedgerClosedAt string `json:"history_latest_ledger_closed_at"`
		CoreLedgerSeq               int64  `json:"core_ledger_seq"`
	}
	if err := c.get(ctx, "", nil, &raw); err != nil {
		return nil, err
	}
	closedAt, _ := time.Parse(time.RFC3339, raw.HistoryLatestLedgerClosedAt)
	return &RootInfo{
		HistoryLatestLedger:         raw.HistoryLatestLedger,
		HistoryLatestLedgerClosedAt: raw.HistoryLatestLedgerClosedAt,
		CoreLedgerSeq:               raw.CoreLedgerSeq,
		ClosedAtTime:                closedAt,
	}, nil
}

// MeasureLadder queries Horizon root and checks lag against maxLag.
func (c *Client) MeasureLadder(ctx context.Context, maxLag time.Duration) (*LadderMeasurement, error) {
	root, err := c.Root(ctx)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	var lag time.Duration
	if !root.ClosedAtTime.IsZero() {
		lag = now.Sub(root.ClosedAtTime)
	}
	stale := false
	var note string
	if maxLag > 0 && lag > maxLag {
		stale = true
		note = fmt.Sprintf("horizon ingestion lagged by %v (exceeds max %v)", lag, maxLag)
	}
	return &LadderMeasurement{
		LedgerSequence: root.HistoryLatestLedger,
		ClosedAt:       root.ClosedAtTime,
		Lag:            lag,
		Stale:          stale,
		StalenessNote:  note,
	}, nil
}

// Client queries Horizon for DEX pricing.
type Client struct {
	HorizonURL string
	HTTPClient *http.Client

	// Budget is the shared outbound quota every Horizon request passes
	// through. Nil means unlimited, which is what tests and one-shot CLIs
	// want: a single request cannot exceed a per-IP limit on its own.
	//
	// It lives on the client rather than on each call because Horizon's limit
	// is per IP, so the sweep and the live ladder are rationed together, not
	// separately (issue #700).
	Budget *transport.Budget

	// Logger is the structured logger for upstream call logging.
	// Nil means slog.Default().
	Logger *slog.Logger
}

func (c *Client) horizonURL() string {
	if c.HorizonURL != "" {
		return strings.TrimRight(c.HorizonURL, "/")
	}
	return DefaultHorizonURL
}

func (c *Client) httpClient() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	return &http.Client{Timeout: 20 * time.Second}
}

// ErrRateLimited reports that Horizon refused a request with HTTP 429.
//
// It is distinct from a generic failure because the remedy differs, and a
// caller that cannot tell them apart treats a throttled corridor as a broken
// one: under a monitoring schedule a 429 is routine and transient — ask again
// after the interval — while a 500 means the upstream is unhealthy and no
// interval fixes it. Collapsing the two would make every quota blip read as
// an outage.
type ErrRateLimited struct {
	Endpoint string

	// RetryAfter is what Horizon's Retry-After header asked for. Zero when
	// the header was absent or unparseable — reported rather than guessed.
	RetryAfter time.Duration
}

func (e *ErrRateLimited) Error() string {
	msg := fmt.Sprintf("dex: horizon rate-limited %s", e.Endpoint)
	if e.RetryAfter > 0 {
		msg += fmt.Sprintf("; retry after %s", e.RetryAfter)
	} else {
		msg += "; horizon sent no usable Retry-After"
	}
	return msg
}

type ErrPathRecord struct {
	Field  string
	Reason string
}

func (e *ErrPathRecord) Error() string {
	return fmt.Sprintf("dex: path record %s: %s", e.Field, e.Reason)
}

func pathRecordRefusal(field, format string, args ...any) error {
	return &ErrPathRecord{Field: field, Reason: fmt.Sprintf(format, args...)}
}

// Path is one route Horizon found through the DEX.
type Path struct {
	SourceAsset  asset.Asset
	SourceAmount decimal.Decimal
	DestAsset    asset.Asset
	DestAmount   decimal.Decimal

	// Hops are the intermediate assets between source and destination. An
	// empty slice means a direct market. On this corridor the XLM-bridged
	// path routinely beats the direct one by a wide margin, which is why
	// enumerating hops matters rather than assuming direct is best.
	Hops []asset.Asset
}

// Rate is destination units per source unit for this path.
func (p Path) Rate() decimal.Decimal {
	if p.SourceAmount.IsZero() {
		return decimal.Zero
	}
	return p.DestAmount.Div(p.SourceAmount)
}

// Describe renders the hop chain for display, e.g. "USDC -> XLM -> NGNC".
func (p Path) Describe() string {
	parts := make([]string, 0, len(p.Hops)+2)
	parts = append(parts, p.SourceAsset.Code)
	for _, h := range p.Hops {
		parts = append(parts, h.Code)
	}
	parts = append(parts, p.DestAsset.Code)
	return strings.Join(parts, " -> ")
}

// horizonAsset is Horizon's asset encoding for the destination_assets query
// parameter: "native", or "CODE:ISSUER".
func horizonAsset(a asset.Asset) string {
	if a.IsNative() {
		return "native"
	}
	return a.Code + ":" + a.Issuer
}

type wirePathRecord struct {
	SourceAssetType     string `json:"source_asset_type"`
	SourceAssetCode     string `json:"source_asset_code"`
	SourceAssetIssuer   string `json:"source_asset_issuer"`
	SourceAmount        string `json:"source_amount"`
	DestinationAssetTyp string `json:"destination_asset_type"`
	DestAssetCode       string `json:"destination_asset_code"`
	DestAssetIssuer     string `json:"destination_asset_issuer"`
	DestinationAmount   string `json:"destination_amount"`
	Path                []struct {
		AssetType   string `json:"asset_type"`
		AssetCode   string `json:"asset_code"`
		AssetIssuer string `json:"asset_issuer"`
	} `json:"path"`
}

type wirePathsResponse struct {
	Embedded struct {
		// Records are kept as raw messages rather than decoded structs so a
		// null element — a record that is present-and-nothing at once — can
		// be told apart from a well-formed one before it decodes into a
		// zero-valued path and parses as a plausible "0".
		Records []json.RawMessage `json:"records"`
	} `json:"_embedded"`
}

func pathRecordAssetError(prefix, typ, code, issuer string, want asset.Asset) error {
	if want.IsNative() {
		if typ != "native" {
			return pathRecordRefusal(prefix+"_type", "record has type %q, request expects native", typ)
		}
		if code != "" {
			return pathRecordRefusal(prefix+"_code", "native record carries code %q", code)
		}
		if issuer != "" {
			return pathRecordRefusal(prefix+"_issuer", "native record carries issuer %q", issuer)
		}
		return nil
	}
	if typ != want.HorizonType() {
		return pathRecordRefusal(prefix+"_type", "record has type %q, request expects %q", typ, want.HorizonType())
	}
	if code != want.Code {
		return pathRecordRefusal(prefix+"_code", "record has code %q, request expects %q", code, want.Code)
	}
	if issuer != want.Issuer {
		return pathRecordRefusal(prefix+"_issuer", "record has issuer %q, request expects %q", issuer, want.Issuer)
	}
	return nil
}

func pathRecordHop(index int, typ, code, issuer string) (asset.Asset, error) {
	field := fmt.Sprintf("path[%d]", index)
	switch typ {
	case "native":
		return asset.Native(), nil
	case "credit_alphanum4", "credit_alphanum12":
		if issuer == "" {
			return asset.Asset{}, pathRecordRefusal(field+".asset_issuer", "credit hop has an empty issuer")
		}
		if !asset.ValidCode(code) {
			return asset.Asset{}, pathRecordRefusal(field+".asset_code", "invalid asset code %q", code)
		}
		if !asset.ValidAccountID(issuer) {
			return asset.Asset{}, pathRecordRefusal(field+".asset_issuer", "invalid issuer account ID %q", issuer)
		}
		maxLen := 4
		if typ == "credit_alphanum12" {
			maxLen = 12
		}
		if len(code) > maxLen {
			return asset.Asset{}, pathRecordRefusal(field+".asset_code", "code %q has %d characters; %s allows at most %d", code, len(code), typ, maxLen)
		}
		return asset.Stellar(code, issuer), nil
	default:
		return asset.Asset{}, pathRecordRefusal(field+".asset_type", "unrecognised asset_type %q", typ)
	}
}

// stellarMaxScale is the largest number of decimal places a Stellar move can
// carry. Every asset — native XLM and credit assets alike — prices to at most
// 7 decimals, and Horizon is expected to round to that. An amount with more
// digits has been invented or mangled upstream, and silently trimming it would
// manufacture a price none of the recorded liquidity supports.
const stellarMaxScale = -7

// StrictSendPaths asks Horizon what a fixed send amount can buy.
//
// Strict-send matches the remittance question exactly: the sender has a fixed
// amount of USDC and wants to know what arrives at the other end. The
// alternative, strict-receive, answers "what must I send to deliver exactly
// X" — see StrictReceivePaths, which exists to cross-check this one, not to
// replace it: pricing goes through strict-send.
//
// Results are returned in Horizon's order, best first.
func (c *Client) StrictSendPaths(ctx context.Context, source asset.Asset, amount decimal.Decimal, dest asset.Asset) ([]Path, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	q := url.Values{}
	for k, v := range source.HorizonParams("source") {
		q.Set(k, v)
	}
	q.Set("source_amount", amount.String())
	q.Set("destination_assets", horizonAsset(dest))

	var body wirePathsResponse
	if err := c.get(ctx, "/paths/strict-send", q, &body); err != nil {
		return nil, err
	}
	return parsePathRecords("strict-send", body.Embedded.Records, source, dest, amount)
}

// StrictReceivePaths asks Horizon what it costs to deliver a fixed amount.
//
// Strict-receive fixes the delivered amount and reports the source amount
// required to deliver it — the question a sender who has promised an exact
// payout actually faces. It is the mirror of StrictSendPaths: the same wire
// records, validated by the same rules, on the sibling endpoint.
//
// It exists as the asymmetry cross-check of #595, not as a pricing input.
// The two directions are compared only by the research tooling, and the
// write-up lands before any wire change is proposed.
//
// Results are returned in Horizon's order, cheapest first.
func (c *Client) StrictReceivePaths(ctx context.Context, source asset.Asset, amount decimal.Decimal, dest asset.Asset) ([]Path, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	q := url.Values{}
	for k, v := range dest.HorizonParams("destination") {
		q.Set(k, v)
	}
	q.Set("destination_amount", amount.String())
	q.Set("source_assets", horizonAsset(source))

	var body wirePathsResponse
	if err := c.get(ctx, "/paths/strict-receive", q, &body); err != nil {
		return nil, err
	}
	return parsePathRecords("strict-receive", body.Embedded.Records, source, dest, amount)
}

// parsePathRecords decodes the shared /paths wire shape for either direction.
//
// Both endpoints return the same record shape; what differs is which side
// the request fixed. In strict-send the destination_amount is Horizon's
// computation, and it is the field validated for positivity and for Stellar's
// 7-decimal ceiling; in strict-receive the source_amount is. The fixed side
// is parsed — a record whose fixed amount does not parse is still a
// corrupted response — but it carries no computed value to validate.
//
// direction names the endpoint ("strict-send" or "strict-receive") so every
// error says which direction produced it.
func parsePathRecords(direction string, records []json.RawMessage, source, dest asset.Asset, requested decimal.Decimal) ([]Path, error) {
	// The computed side is the one the request did not fix: Horizon's answer.
	var computedField, computedText string
	var computed decimal.Decimal

	// A null record is the payload's way of saying "a path was expected
	// here and there is nothing", which is a corruption, not a zero price.
	// It must surface as a corrupted response rather than decode into a
	// zero-valued path that parses as a plausible "0".
	for _, raw := range records {
		if strings.TrimSpace(string(raw)) == "null" {
			return nil, fmt.Errorf("dex: %s response lists a null path record", direction)
		}
	}

	paths := make([]Path, 0, len(records))
	for _, raw := range records {
		var r wirePathRecord
		if err := json.Unmarshal(raw, &r); err != nil {
			return nil, fmt.Errorf("dex: decoding path record: %w", err)
		}

		srcAmt, err := decimal.NewFromString(r.SourceAmount)
		if err != nil {
			return nil, fmt.Errorf("dex: parsing source_amount %q: %w", r.SourceAmount, err)
		}
		dstAmt, err := decimal.NewFromString(r.DestinationAmount)
		if err != nil {
			return nil, fmt.Errorf("dex: parsing destination_amount %q: %w", r.DestinationAmount, err)
		}

		// A wire amount whose exponent is beyond what any Stellar asset can
		// carry is corrupted bytes, not a price. shopspring/decimal parses
		// exponents lazily, and materialising one such value for arithmetic
		// can expand it to billions of digits — the same guard the order
		// book decoder applies to its levels (#589).
		if absExponent(srcAmt) > maxDecimalExponent {
			return nil, fmt.Errorf(
				"dex: source_amount %q has an exponent beyond ±%d; a Stellar asset "+
					"cannot carry it, so this is a corrupted response",
				r.SourceAmount, maxDecimalExponent)
		}
		if absExponent(dstAmt) > maxDecimalExponent {
			return nil, fmt.Errorf(
				"dex: destination_amount %q has an exponent beyond ±%d; a Stellar asset "+
					"cannot carry it, so this is a corrupted response",
				r.DestinationAmount, maxDecimalExponent)
		}

		computedField, computedText, computed = "source_amount", r.SourceAmount, srcAmt
		if direction == "strict-send" {
			computedField, computedText, computed = "destination_amount", r.DestinationAmount, dstAmt
		}
		// A non-positive computed amount is a broken answer, not a bad
		// price. Horizon never returns "you get zero or less"; when it does,
		// pricing it against mid would render a plausible-looking 100% loss
		// from a response that meant "no path" or "corrupted".
		if !computed.IsPositive() {
			return nil, fmt.Errorf(
				"dex: %s %q must be positive; a non-positive amount is a "+
					"corrupted response, not a price", computedField, computedText)
		}
		// More decimal places than a Stellar asset can carry means the amount
		// was invented or mangled upstream. Trimming it would manufacture a
		// price no recorded liquidity supports.
		if computed.Exponent() < stellarMaxScale {
			return nil, fmt.Errorf(
				"dex: %s %q has %d decimal places, more than the 7 a "+
					"Stellar asset supports", computedField, computedText, -computed.Exponent())
		}

		if direction == "strict-receive" {
			if !dstAmt.Equal(requested) {
				return nil, pathRecordRefusal("destination_amount", "record has %q, request asked for %s", r.DestinationAmount, requested)
			}
		} else if !srcAmt.Equal(requested) {
			return nil, pathRecordRefusal("source_amount", "record has %q, request asked for %s", r.SourceAmount, requested)
		}

		if len(r.Path) > 5 {
			return nil, pathRecordRefusal("path", "record has %d hops; the Stellar protocol allows at most 5", len(r.Path))
		}
		hops := make([]asset.Asset, 0, len(r.Path))
		for i, h := range r.Path {
			hop, err := pathRecordHop(i, h.AssetType, h.AssetCode, h.AssetIssuer)
			if err != nil {
				return nil, err
			}
			hops = append(hops, hop)
		}
		if err := pathRecordAssetError("source_asset", r.SourceAssetType, r.SourceAssetCode, r.SourceAssetIssuer, source); err != nil {
			return nil, err
		}
		if err := pathRecordAssetError("destination_asset", r.DestinationAssetTyp, r.DestAssetCode, r.DestAssetIssuer, dest); err != nil {
			return nil, err
		}

		p := Path{
			SourceAsset:  source,
			SourceAmount: srcAmt,
			DestAsset:    dest,
			DestAmount:   dstAmt,
			Hops:         hops,
		}
		paths = append(paths, p)
	}
	return paths, nil
}

// BestPath returns the path delivering the most destination asset.
//
// Horizon generally returns its best path first, but that is not a documented
// guarantee, so the maximum is selected explicitly rather than trusting order.
func (c *Client) BestPath(ctx context.Context, source asset.Asset, amount decimal.Decimal, dest asset.Asset) (*Path, error) {
	paths, err := c.StrictSendPaths(ctx, source, amount, dest)
	if err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		return nil, fmt.Errorf("dex: no path found from %s to %s for %s",
			source.Code, dest.Code, amount)
	}
	best := paths[0]
	for _, p := range paths[1:] {
		if p.DestAmount.GreaterThan(best.DestAmount) {
			best = p
		}
	}
	return &best, nil
}

// FeeStats is Horizon's current fee schedule, observed from /fee_stats.
type FeeStats struct {
	LastLedgerBaseFee decimal.Decimal
	FeeChargedP50     decimal.Decimal
}

// EffectiveStroops returns the per-operation fee to use for a path payment:
// the larger of the current base fee and the median charged fee in the latest
// ledger. Stellar raises the inclusion fee above the base fee under surge
// pricing, so taking the larger value keeps the estimate conservative.
func (s FeeStats) EffectiveStroops() decimal.Decimal {
	if s.FeeChargedP50.GreaterThan(s.LastLedgerBaseFee) {
		return s.FeeChargedP50
	}
	return s.LastLedgerBaseFee
}

// FeeStats reads Horizon's /fee_stats endpoint. last_ledger_base_fee is
// required and must be positive; fee_charged.p50 is optional in older or
// partial responses and is treated as zero when absent. The values are in
// stroops, the smallest unit of XLM (1 XLM = 10,000,000 stroops).
func (c *Client) FeeStats(ctx context.Context) (FeeStats, error) {
	if err := ctx.Err(); err != nil {
		return FeeStats{}, err
	}
	var raw struct {
		LastLedgerBaseFee string `json:"last_ledger_base_fee"`
		FeeCharged        struct {
			P50 string `json:"p50"`
		} `json:"fee_charged"`
	}
	if err := c.get(ctx, "/fee_stats", nil, &raw); err != nil {
		return FeeStats{}, err
	}
	base, err := parseStroopsField("last_ledger_base_fee", raw.LastLedgerBaseFee)
	if err != nil {
		return FeeStats{}, err
	}
	if !base.IsPositive() {
		return FeeStats{}, fmt.Errorf("dex: /fee_stats last_ledger_base_fee must be positive, got %q", raw.LastLedgerBaseFee)
	}
	var p50 decimal.Decimal
	if strings.TrimSpace(raw.FeeCharged.P50) != "" {
		p50, err = parseStroopsField("fee_charged.p50", raw.FeeCharged.P50)
		if err != nil {
			return FeeStats{}, err
		}
	}
	return FeeStats{LastLedgerBaseFee: base, FeeChargedP50: p50}, nil
}

func parseStroopsField(name, raw string) (decimal.Decimal, error) {
	if strings.TrimSpace(raw) == "" {
		return decimal.Zero, fmt.Errorf("dex: /fee_stats missing %s", name)
	}
	v, err := decimal.NewFromString(raw)
	if err != nil {
		return decimal.Zero, fmt.Errorf("dex: /fee_stats %s %q is not a decimal: %w", name, raw, err)
	}
	if v.IsNegative() {
		return decimal.Zero, fmt.Errorf("dex: /fee_stats %s must not be negative, got %q", name, raw)
	}
	return v, nil
}

const stroopsPerXLM = 10_000_000

// feeConversionXLM is the fixed native amount used to value the fee in an
// issued send asset. One XLM is large enough to quote a readable conversion
// rate without being mistaken for a corridor-sized trade.
var feeConversionXLM = decimal.NewFromInt(1)

// NetworkFee is the Stellar network fee for one PathPaymentStrictSend
// operation, valued in the corridor's send asset.
type NetworkFee struct {
	// Stroops is the effective per-operation fee from /fee_stats.
	Stroops decimal.Decimal
	// BaseFeeStroops and FeeChargedP50Stroops are the observed inputs.
	BaseFeeStroops       decimal.Decimal
	FeeChargedP50Stroops decimal.Decimal
	// SendAmount is the fee expressed in send-asset units.
	SendAmount decimal.Decimal
	// ConversionSize and ConversionRate record the /paths/strict-send quote
	// used to convert the XLM fee into an issued send asset. For a native send
	// asset ConversionSize is zero and ConversionRate is one.
	ConversionSize decimal.Decimal
	ConversionRate decimal.Decimal
}

// NetworkFee measures the network fee for one path payment. A
// PathPaymentStrictSend is one operation whatever its hop count, so the
// operation count is one and the fee is the effective per-operation fee from
// /fee_stats. For a non-native send asset the XLM fee is converted with one
// /paths/strict-send from native XLM at a fixed size; the conversion amount
// and rate are retained in the result as evidence. Any failure is returned so
// the caller can leave network_fees undetermined with the specific reason.
func (c *Client) NetworkFee(ctx context.Context, sendAsset asset.Asset) (NetworkFee, error) {
	if err := ctx.Err(); err != nil {
		return NetworkFee{}, err
	}
	if sendAsset.Kind != asset.KindStellar || sendAsset.Code == "" {
		return NetworkFee{}, fmt.Errorf("dex: network fee requires a Stellar send asset, got %q", sendAsset.SEP38())
	}
	stats, err := c.FeeStats(ctx)
	if err != nil {
		return NetworkFee{}, fmt.Errorf("dex: network fee: %w", err)
	}
	stroops := stats.EffectiveStroops()
	feeXLM := stroops.Div(decimal.NewFromInt(stroopsPerXLM))
	nf := NetworkFee{
		Stroops:              stroops,
		BaseFeeStroops:       stats.LastLedgerBaseFee,
		FeeChargedP50Stroops: stats.FeeChargedP50,
	}
	if sendAsset.IsNative() {
		nf.SendAmount = feeXLM
		nf.ConversionRate = decimal.NewFromInt(1)
		return nf, nil
	}
	path, err := c.BestPath(ctx, asset.Native(), feeConversionXLM, sendAsset)
	if err != nil {
		return NetworkFee{}, fmt.Errorf("dex: network fee: converting XLM fee to %s: %w", sendAsset.Code, err)
	}
	if path == nil || !path.Rate().IsPositive() {
		return NetworkFee{}, fmt.Errorf("dex: network fee: converting XLM fee to %s returned no positive rate", sendAsset.Code)
	}
	nf.ConversionSize = feeConversionXLM
	nf.ConversionRate = path.Rate()
	nf.SendAmount = feeXLM.Mul(nf.ConversionRate)
	if !nf.SendAmount.IsPositive() {
		return NetworkFee{}, fmt.Errorf("dex: network fee: converting XLM fee to %s produced a non-positive amount", sendAsset.Code)
	}
	return nf, nil
}

// Slippage measures how much the effective rate degrades with size.
//
// A route can look excellent at 10 USDC and be unusable at 1000. Comparing
// the rate for the requested amount against the rate for a small probe
// exposes that, and on thin corridors the difference is the single most
// important number in the quote.
type Slippage struct {
	ProbeAmount decimal.Decimal
	ProbeRate   decimal.Decimal
	FullAmount  decimal.Decimal
	FullRate    decimal.Decimal

	// PctWorse is how much worse the full-size rate is than the probe rate,
	// as a percentage. Positive means the larger trade gets less per unit.
	PctWorse decimal.Decimal
}

// MeasureSlippage prices the requested amount and a small probe, and reports
// the degradation between them.
func (c *Client) MeasureSlippage(ctx context.Context, source asset.Asset, amount decimal.Decimal, dest asset.Asset, probe decimal.Decimal) (*Slippage, error) {
	full, err := c.BestPath(ctx, source, amount, dest)
	if err != nil {
		return nil, err
	}
	small, err := c.BestPath(ctx, source, probe, dest)
	if err != nil {
		return nil, err
	}

	s := &Slippage{
		ProbeAmount: probe,
		ProbeRate:   small.Rate(),
		FullAmount:  amount,
		FullRate:    full.Rate(),
	}
	if !s.ProbeRate.IsZero() {
		s.PctWorse = s.ProbeRate.Sub(s.FullRate).
			Div(s.ProbeRate).
			Mul(decimal.NewFromInt(100))
	}
	return s, nil
}

// pkgLogger is the package-level logger for upstream call logging.
// Set via SetLogger; nil means slog.Default().
var pkgLogger *slog.Logger

// SetLogger configures the package-level logger for upstream call logging.
func SetLogger(l *slog.Logger) { pkgLogger = l }

func log() *slog.Logger {
	if pkgLogger != nil {
		return pkgLogger
	}
	return slog.Default()
}

func (c *Client) get(ctx context.Context, path string, q url.Values, out any) error {
	started := time.Now()

	// Ration before the request is built, so a refused caller costs no socket
	// and the refusal is distinguishable from a 429: this process decided not
	// to spend the request, Horizon never saw it.
	if err := c.Budget.Wait(ctx, transport.PriorityOf(ctx)); err != nil {
		return fmt.Errorf("dex: %s: %w", path, err)
	}

	u := c.horizonURL() + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return fmt.Errorf("dex: building request: %w", err)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient().Do(req)
	if err != nil {
		log().Error("horizon request failed",
			"service", "horizon",
			"endpoint", path,
			"duration", time.Since(started).Round(time.Millisecond).String(),
			"error", transport.SanitizeTransportError(err))
		return fmt.Errorf("dex: querying horizon: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		log().Error("horizon returned error",
			"service", "horizon",
			"endpoint", path,
			"status", resp.StatusCode,
			"duration", time.Since(started).Round(time.Millisecond).String())
		if resp.StatusCode == http.StatusTooManyRequests {
			return &ErrRateLimited{Endpoint: path, RetryAfter: transport.RetryAfter(resp)}
		}
		return fmt.Errorf("dex: horizon returned HTTP %d for %s", resp.StatusCode, path)
	}
	body, err := transport.ReadBody(resp.Body, maxResponseBytes)
	if err != nil {
		log().Error("horizon response read failed",
			"service", "horizon",
			"endpoint", path,
			"duration", time.Since(started).Round(time.Millisecond).String(),
			"error", err)
		return fmt.Errorf("dex: reading horizon response: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	if err := dec.Decode(out); err != nil {
		log().Error("horizon response decode failed",
			"service", "horizon",
			"endpoint", path,
			"duration", time.Since(started).Round(time.Millisecond).String(),
			"error", err)
		return fmt.Errorf("dex: decoding horizon response: %w", err)
	}
	// A second decode must find the stream exhausted. Decode reads one JSON
	// value and stops, so a body of "{}00" — a valid document followed by
	// garbage — would otherwise be accepted as an empty answer. Fuzzing the
	// order-book path found exactly that (#589); trailing bytes are
	// malformed upstream, not a smaller answer.
	if err := dec.Decode(new(json.RawMessage)); err != io.EOF {
		return fmt.Errorf(
			"dex: horizon response for %s carries data after the JSON document", path)
	}

	log().Debug("horizon request succeeded",
		"service", "horizon",
		"endpoint", path,
		"status", resp.StatusCode,
		"duration", time.Since(started).Round(time.Millisecond).String())
	return nil
}

// LiquidityPool represents a classic constant-product liquidity pool from Horizon.
type LiquidityPool struct {
	ID              string        `json:"id"`
	FeeBP           int           `json:"fee_bp"`
	Type            string        `json:"type"`
	TotalShares     string        `json:"total_shares"`
	TotalTrustlines string        `json:"total_trustlines"`
	Reserves        []PoolReserve `json:"reserves"`
}

// PoolReserve is one asset reserve in a liquidity pool.
type PoolReserve struct {
	Asset  string `json:"asset"`
	Amount string `json:"amount"`
}

// LiquidityPool fetches pool details from Horizon's /liquidity_pools/{id} endpoint.
func (c *Client) LiquidityPool(ctx context.Context, id string) (LiquidityPool, error) {
	if err := ctx.Err(); err != nil {
		return LiquidityPool{}, err
	}
	// FeeBP shadows the embedded field so an absent fee is distinguishable
	// from an explicit zero.
	var raw struct {
		LiquidityPool
		FeeBP *int `json:"fee_bp"`
	}
	endpoint := "/liquidity_pools/" + url.PathEscape(id)
	if err := c.get(ctx, endpoint, nil, &raw); err != nil {
		return LiquidityPool{}, err
	}
	if raw.FeeBP == nil {
		return LiquidityPool{}, fmt.Errorf("dex: liquidity pool %s reports no fee_bp", id)
	}
	raw.LiquidityPool.FeeBP = *raw.FeeBP
	return raw.LiquidityPool, nil
}
