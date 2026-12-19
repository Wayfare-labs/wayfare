package dex

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/shopspring/decimal"

	"github.com/Wayfare-labs/wayfare/asset"
)

const (
	strictSendFixture     = "testdata/paths-strict-send-usdc-ghsc.json"
	strictSendNGNCFixture = "testdata/paths-strict-send-usdc-ngnc.json"
	strictReceiveFixture  = "testdata/paths-strict-receive-usdc-ngnc.json"
)

func loadPathRecordFixture(t *testing.T, path string) []map[string]any {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading fixture %s: %v", path, err)
	}
	var body struct {
		Embedded struct {
			Records []map[string]any `json:"records"`
		} `json:"_embedded"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("parsing fixture %s: %v", path, err)
	}
	if len(body.Embedded.Records) == 0 {
		t.Fatalf("fixture %s has no records", path)
	}
	return body.Embedded.Records
}

func parseRecordFixture(t *testing.T, path, direction string, source, dest asset.Asset, requested string, mutate func(map[string]any)) ([]Path, error) {
	t.Helper()
	records := loadPathRecordFixture(t, path)
	if mutate != nil {
		mutate(records[0])
	}
	raw := make([]json.RawMessage, len(records))
	for i, record := range records {
		b, err := json.Marshal(record)
		if err != nil {
			t.Fatalf("marshalling record %d: %v", i, err)
		}
		raw[i] = b
	}
	return parsePathRecords(direction, raw, source, dest, decimal.RequireFromString(requested))
}

func setNative(record map[string]any, side string) {
	record[side+"_asset_type"] = "native"
	delete(record, side+"_asset_code")
	delete(record, side+"_asset_issuer")
}

func TestParsePathRecordsRefusesMismatchedRecord(t *testing.T) {
	hop := func(record map[string]any) map[string]any {
		return record["path"].([]any)[0].(map[string]any)
	}
	nativeHop := func() map[string]any {
		return map[string]any{"asset_type": "native"}
	}
	sixHops := make([]any, 6)
	for i := range sixHops {
		sixHops[i] = nativeHop()
	}

	cases := []struct {
		name      string
		fixture   string
		direction string
		source    asset.Asset
		dest      asset.Asset
		requested string
		mutate    func(map[string]any)
		wantField string
	}{
		{
			name: "strict_send_source_asset_type", fixture: strictSendFixture, direction: "strict-send",
			source: asset.USDC(), dest: asset.GHSC(), requested: "0.1",
			mutate:    func(r map[string]any) { r["source_asset_type"] = "credit_alphanum12" },
			wantField: "source_asset_type",
		},
		{
			name: "strict_send_source_asset_code", fixture: strictSendFixture, direction: "strict-send",
			source: asset.USDC(), dest: asset.GHSC(), requested: "0.1",
			mutate:    func(r map[string]any) { r["source_asset_code"] = "USDT" },
			wantField: "source_asset_code",
		},
		{
			name: "strict_send_source_asset_issuer", fixture: strictSendFixture, direction: "strict-send",
			source: asset.USDC(), dest: asset.GHSC(), requested: "0.1",
			mutate:    func(r map[string]any) { r["source_asset_issuer"] = asset.LinkIOIssuer },
			wantField: "source_asset_issuer",
		},
		{
			name: "strict_send_destination_asset_type", fixture: strictSendFixture, direction: "strict-send",
			source: asset.USDC(), dest: asset.GHSC(), requested: "0.1",
			mutate:    func(r map[string]any) { r["destination_asset_type"] = "credit_alphanum12" },
			wantField: "destination_asset_type",
		},
		{
			name: "strict_send_destination_asset_code", fixture: strictSendFixture, direction: "strict-send",
			source: asset.USDC(), dest: asset.GHSC(), requested: "0.1",
			mutate:    func(r map[string]any) { r["destination_asset_code"] = "NGNC" },
			wantField: "destination_asset_code",
		},
		{
			name: "strict_send_destination_asset_issuer", fixture: strictSendFixture, direction: "strict-send",
			source: asset.USDC(), dest: asset.GHSC(), requested: "0.1",
			mutate:    func(r map[string]any) { r["destination_asset_issuer"] = asset.USDCIssuer },
			wantField: "destination_asset_issuer",
		},
		{
			name: "strict_receive_source_asset_type", fixture: strictReceiveFixture, direction: "strict-receive",
			source: asset.USDC(), dest: asset.NGNC(), requested: "54336.32238870",
			mutate:    func(r map[string]any) { r["source_asset_type"] = "credit_alphanum12" },
			wantField: "source_asset_type",
		},
		{
			name: "strict_receive_source_asset_code", fixture: strictReceiveFixture, direction: "strict-receive",
			source: asset.USDC(), dest: asset.NGNC(), requested: "54336.32238870",
			mutate:    func(r map[string]any) { r["source_asset_code"] = "USDT" },
			wantField: "source_asset_code",
		},
		{
			name: "strict_receive_source_asset_issuer", fixture: strictReceiveFixture, direction: "strict-receive",
			source: asset.USDC(), dest: asset.NGNC(), requested: "54336.32238870",
			mutate:    func(r map[string]any) { r["source_asset_issuer"] = asset.LinkIOIssuer },
			wantField: "source_asset_issuer",
		},
		{
			name: "strict_receive_destination_asset_type", fixture: strictReceiveFixture, direction: "strict-receive",
			source: asset.USDC(), dest: asset.NGNC(), requested: "54336.32238870",
			mutate:    func(r map[string]any) { r["destination_asset_type"] = "credit_alphanum12" },
			wantField: "destination_asset_type",
		},
		{
			name: "strict_receive_destination_asset_code", fixture: strictReceiveFixture, direction: "strict-receive",
			source: asset.USDC(), dest: asset.NGNC(), requested: "54336.32238870",
			mutate:    func(r map[string]any) { r["destination_asset_code"] = "GHSC" },
			wantField: "destination_asset_code",
		},
		{
			name: "strict_receive_destination_asset_issuer", fixture: strictReceiveFixture, direction: "strict-receive",
			source: asset.USDC(), dest: asset.NGNC(), requested: "54336.32238870",
			mutate:    func(r map[string]any) { r["destination_asset_issuer"] = asset.USDCIssuer },
			wantField: "destination_asset_issuer",
		},
		{
			name: "strict_send_source_amount", fixture: strictSendFixture, direction: "strict-send",
			source: asset.USDC(), dest: asset.GHSC(), requested: "0.1",
			mutate:    func(r map[string]any) { r["source_amount"] = "0.1000001" },
			wantField: "source_amount",
		},
		{
			name: "strict_receive_destination_amount", fixture: strictReceiveFixture, direction: "strict-receive",
			source: asset.USDC(), dest: asset.NGNC(), requested: "54336.32238870",
			mutate:    func(r map[string]any) { r["destination_amount"] = "54336.3223888" },
			wantField: "destination_amount",
		},
		{
			name: "more_than_five_hops", fixture: strictSendFixture, direction: "strict-send",
			source: asset.USDC(), dest: asset.GHSC(), requested: "0.1",
			mutate:    func(r map[string]any) { r["path"] = sixHops },
			wantField: "path",
		},
		{
			name: "credit_hop_empty_issuer", fixture: strictSendFixture, direction: "strict-send",
			source: asset.USDC(), dest: asset.GHSC(), requested: "0.1",
			mutate:    func(r map[string]any) { hop(r)["asset_issuer"] = "" },
			wantField: "path[0].asset_issuer",
		},
		{
			name: "credit_hop_code_too_long_for_alphanum4", fixture: strictSendFixture, direction: "strict-send",
			source: asset.USDC(), dest: asset.GHSC(), requested: "0.1",
			mutate:    func(r map[string]any) { hop(r)["asset_code"] = "NGNCX" },
			wantField: "path[0].asset_code",
		},
		{
			name: "credit_hop_code_too_long_for_alphanum12", fixture: strictSendNGNCFixture, direction: "strict-send",
			source: asset.USDC(), dest: asset.NGNC(), requested: "100",
			mutate:    func(r map[string]any) { hop(r)["asset_code"] = "ABCDEFGHIJKLM" },
			wantField: "path[0].asset_code",
		},
		{
			name: "unknown_hop_asset_type", fixture: strictSendFixture, direction: "strict-send",
			source: asset.USDC(), dest: asset.GHSC(), requested: "0.1",
			mutate:    func(r map[string]any) { hop(r)["asset_type"] = "mystery_token" },
			wantField: "path[0].asset_type",
		},
		{
			name: "native_source_record_has_credit_type", fixture: strictSendFixture, direction: "strict-send",
			source: asset.Native(), dest: asset.GHSC(), requested: "0.1",
			mutate: func(r map[string]any) {
				setNative(r, "source")
				r["source_asset_type"] = "credit_alphanum4"
			},
			wantField: "source_asset_type",
		},
		{
			name: "native_source_record_has_code", fixture: strictSendFixture, direction: "strict-send",
			source: asset.Native(), dest: asset.GHSC(), requested: "0.1",
			mutate: func(r map[string]any) {
				setNative(r, "source")
				r["source_asset_code"] = "XLM"
			},
			wantField: "source_asset_code",
		},
		{
			name: "native_source_record_has_issuer", fixture: strictSendFixture, direction: "strict-send",
			source: asset.Native(), dest: asset.GHSC(), requested: "0.1",
			mutate: func(r map[string]any) {
				setNative(r, "source")
				r["source_asset_issuer"] = asset.LinkIOIssuer
			},
			wantField: "source_asset_issuer",
		},
		{
			name: "native_destination_record_has_credit_type", fixture: strictSendFixture, direction: "strict-send",
			source: asset.USDC(), dest: asset.Native(), requested: "0.1",
			mutate: func(r map[string]any) {
				setNative(r, "destination")
				r["destination_asset_type"] = "credit_alphanum4"
			},
			wantField: "destination_asset_type",
		},
		{
			name: "native_destination_record_has_code", fixture: strictSendFixture, direction: "strict-send",
			source: asset.USDC(), dest: asset.Native(), requested: "0.1",
			mutate: func(r map[string]any) {
				setNative(r, "destination")
				r["destination_asset_code"] = "XLM"
			},
			wantField: "destination_asset_code",
		},
		{
			name: "native_destination_record_has_issuer", fixture: strictSendFixture, direction: "strict-send",
			source: asset.USDC(), dest: asset.Native(), requested: "0.1",
			mutate: func(r map[string]any) {
				setNative(r, "destination")
				r["destination_asset_issuer"] = asset.LinkIOIssuer
			},
			wantField: "destination_asset_issuer",
		},
		{
			name: "native_source_request_receives_credit_record", fixture: strictSendFixture, direction: "strict-send",
			source: asset.Native(), dest: asset.GHSC(), requested: "0.1",
			wantField: "source_asset_type",
		},
		{
			name: "native_destination_request_receives_credit_record", fixture: strictSendFixture, direction: "strict-send",
			source: asset.USDC(), dest: asset.Native(), requested: "0.1",
			wantField: "destination_asset_type",
		},
		{
			name: "credit_source_request_receives_native_record", fixture: strictSendFixture, direction: "strict-send",
			source: asset.USDC(), dest: asset.GHSC(), requested: "0.1",
			mutate:    func(r map[string]any) { setNative(r, "source") },
			wantField: "source_asset_type",
		},
		{
			name: "credit_destination_request_receives_native_record", fixture: strictSendFixture, direction: "strict-send",
			source: asset.USDC(), dest: asset.GHSC(), requested: "0.1",
			mutate:    func(r map[string]any) { setNative(r, "destination") },
			wantField: "destination_asset_type",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parseRecordFixture(t, tc.fixture, tc.direction, tc.source, tc.dest, tc.requested, tc.mutate)
			if err == nil {
				t.Fatalf("accepted record differing in %s", tc.wantField)
			}
			var refused *ErrPathRecord
			if !errors.As(err, &refused) {
				t.Fatalf("error %v is not an *ErrPathRecord", err)
			}
			if refused.Field != tc.wantField {
				t.Errorf("Field = %q, want %q (error: %v)", refused.Field, tc.wantField, err)
			}
			if !strings.Contains(err.Error(), tc.wantField) {
				t.Errorf("error %q does not name field %q", err, tc.wantField)
			}
		})
	}
}

func TestParsePathRecordsAcceptsMatchingRecord(t *testing.T) {
	fiveHops := make([]any, 5)
	for i := range fiveHops {
		fiveHops[i] = map[string]any{"asset_type": "native"}
	}
	cases := []struct {
		name      string
		fixture   string
		direction string
		source    asset.Asset
		dest      asset.Asset
		requested string
		mutate    func(map[string]any)
		wantPaths int
	}{
		{
			name: "strict_send_record", fixture: strictSendFixture, direction: "strict-send",
			source: asset.USDC(), dest: asset.GHSC(), requested: "0.1",
		},
		{
			name: "strict_send_decimal_equal_request", fixture: strictSendFixture, direction: "strict-send",
			source: asset.USDC(), dest: asset.GHSC(), requested: "0.1000000",
		},
		{
			name: "strict_receive_record", fixture: strictReceiveFixture, direction: "strict-receive",
			source: asset.USDC(), dest: asset.NGNC(), requested: "54336.32238870",
		},
		{
			name: "strict_receive_decimal_equal_request", fixture: strictReceiveFixture, direction: "strict-receive",
			source: asset.USDC(), dest: asset.NGNC(), requested: "54336.3223887",
		},
		{
			name: "five_hops_accepted", fixture: strictSendFixture, direction: "strict-send",
			source: asset.USDC(), dest: asset.GHSC(), requested: "0.1",
			mutate: func(r map[string]any) { r["path"] = fiveHops },
		},
		{
			name: "credit_hop_alphanum12_code_at_limit", fixture: strictSendNGNCFixture, direction: "strict-send",
			source: asset.USDC(), dest: asset.NGNC(), requested: "100",
			mutate: func(r map[string]any) {
				r["path"].([]any)[0].(map[string]any)["asset_code"] = "ABCDEFGHIJKL"
			},
			wantPaths: 3,
		},
		{
			name: "native_source_endpoint", fixture: strictSendFixture, direction: "strict-send",
			source: asset.Native(), dest: asset.GHSC(), requested: "0.1",
			mutate: func(r map[string]any) { setNative(r, "source") },
		},
		{
			name: "native_destination_endpoint", fixture: strictSendFixture, direction: "strict-send",
			source: asset.USDC(), dest: asset.Native(), requested: "0.1",
			mutate: func(r map[string]any) { setNative(r, "destination") },
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			paths, err := parseRecordFixture(t, tc.fixture, tc.direction, tc.source, tc.dest, tc.requested, tc.mutate)
			if err != nil {
				t.Fatalf("parsePathRecords: %v", err)
			}
			wantPaths := tc.wantPaths
			if wantPaths == 0 {
				wantPaths = 1
			}
			if len(paths) != wantPaths {
				t.Fatalf("got %d paths, want %d", len(paths), wantPaths)
			}
		})
	}
}
