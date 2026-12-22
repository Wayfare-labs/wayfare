package refrate

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestProvidersShareIdentityAndPositivityContract(t *testing.T) {
	type providerCase struct {
		name           string
		reqBase        string
		reqQuote       string
		body           string
		wantErr        bool
		wantPathSuffix string
		wantMid        string
	}

	runCases := func(t *testing.T, makeProvider func(baseURL string) Provider, cases []providerCase) {
		t.Helper()
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				var gotPath string
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					gotPath = r.URL.Path
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(tc.body))
				}))
				defer srv.Close()

				p := makeProvider(srv.URL + "/")
				rate, err := p.Rate(context.Background(), tc.reqBase, tc.reqQuote)
				if tc.wantErr {
					if err == nil {
						t.Fatalf("expected error, got rate %+v", rate)
					}
					return
				}
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if tc.wantPathSuffix != "" && !strings.HasSuffix(gotPath, tc.wantPathSuffix) {
					t.Errorf("request path = %q, want suffix %q", gotPath, tc.wantPathSuffix)
				}
				if rate.Base != "USD" || rate.Quote != "NGN" {
					t.Errorf("normalised pair = %s/%s, want USD/NGN", rate.Base, rate.Quote)
				}
				if rate.Mid.String() != tc.wantMid {
					t.Errorf("Mid = %s, want %s", rate.Mid, tc.wantMid)
				}
			})
		}
	}

	t.Run("exchangerate-api", func(t *testing.T) {
		runCases(t, func(url string) Provider { return &ExchangeRateAPI{BaseURL: url} }, []providerCase{
			{
				name:           "normalises lowercase inputs",
				reqBase:        "usd",
				reqQuote:       "ngn",
				body:           `{"result":"success","base_code":"USD","time_last_update_unix":1755763200,"rates":{"NGN":1348.0585}}`,
				wantPathSuffix: "/USD",
				wantMid:        "1348.0585",
			},
			{
				name:           "normalises whitespace and lowercase response base",
				reqBase:        " usd ",
				reqQuote:       " ngn ",
				body:           `{"result":"success","base_code":"usd","time_last_update_unix":1755763200,"rates":{"NGN":1348.0585}}`,
				wantPathSuffix: "/USD",
				wantMid:        "1348.0585",
			},
			{
				name:     "rejects mismatched base_code",
				reqBase:  "USD",
				reqQuote: "NGN",
				body:     `{"result":"success","base_code":"EUR","time_last_update_unix":1755763200,"rates":{"NGN":1500}}`,
				wantErr:  true,
			},
			{
				name:     "rejects empty base_code",
				reqBase:  "USD",
				reqQuote: "NGN",
				body:     `{"result":"success","time_last_update_unix":1755763200,"rates":{"NGN":1500}}`,
				wantErr:  true,
			},
			{
				name:     "rejects zero rate",
				reqBase:  "USD",
				reqQuote: "NGN",
				body:     `{"result":"success","base_code":"USD","time_last_update_unix":1755763200,"rates":{"NGN":0}}`,
				wantErr:  true,
			},
			{
				name:     "rejects negative rate",
				reqBase:  "USD",
				reqQuote: "NGN",
				body:     `{"result":"success","base_code":"USD","time_last_update_unix":1755763200,"rates":{"NGN":-1348.05}}`,
				wantErr:  true,
			},
		})
	})

	t.Run("currency-api", func(t *testing.T) {
		runCases(t, func(url string) Provider { return &CurrencyAPI{BaseURL: url} }, []providerCase{
			{
				name:           "normalises lowercase and padded inputs",
				reqBase:        " usd ",
				reqQuote:       " ngn ",
				body:           `{"date":"2026-08-21","usd":{"ngn":1350.2568}}`,
				wantPathSuffix: "/usd.json",
				wantMid:        "1350.2568",
			},
			{
				name:     "rejects mismatched base in envelope",
				reqBase:  "USD",
				reqQuote: "NGN",
				body:     `{"date":"2026-08-21","eur":{"ngn":1500}}`,
				wantErr:  true,
			},
			{
				name:     "rejects zero rate",
				reqBase:  "USD",
				reqQuote: "NGN",
				body:     `{"date":"2026-08-21","usd":{"ngn":0}}`,
				wantErr:  true,
			},
			{
				name:     "rejects negative rate",
				reqBase:  "USD",
				reqQuote: "NGN",
				body:     `{"date":"2026-08-21","usd":{"ngn":-1.5}}`,
				wantErr:  true,
			},
		})
	})

	t.Run("floatrates", func(t *testing.T) {
		runCases(t, func(url string) Provider { return &FloatRates{BaseURL: url} }, []providerCase{
			{
				name:           "normalises lowercase and padded inputs",
				reqBase:        " usd ",
				reqQuote:       " ngn ",
				body:           `{"ngn":{"rate":"1331.60997067","date":"Mon, 19 Oct 2026 07:55:04 GMT"}}`,
				wantPathSuffix: "/usd.json",
				wantMid:        "1331.60997067",
			},
			{
				name:     "rejects zero rate",
				reqBase:  "USD",
				reqQuote: "NGN",
				body:     `{"ngn":{"rate":"0","date":"Mon, 19 Oct 2026 07:55:04 GMT"}}`,
				wantErr:  true,
			},
			{
				name:     "rejects negative rate",
				reqBase:  "USD",
				reqQuote: "NGN",
				body:     `{"ngn":{"rate":"-1331.60997067","date":"Mon, 19 Oct 2026 07:55:04 GMT"}}`,
				wantErr:  true,
			},
		})
	})
}
