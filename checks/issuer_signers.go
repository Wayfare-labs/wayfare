package checks

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// IssuerSigners inspects the issuing account's signers, weights, and
// thresholds on Horizon (/accounts/{id}) to report how minting is controlled
// on-chain.
//
// # Why this matters
//
// Authorization flags (issuer.auth-flags and issuer.auth-immutable) say what
// the issuer can do to balances you already hold. Signers and thresholds say
// who can mint more of the asset — or change those flags and signers in the
// first place. Master key weight zero with no other active signers locks the
// issuer; a multisig set requires multiple on-chain keys to cooperate; a
// single active key lets one key mint unilaterally.
//
// # Pass criterion
//
// This check passes when no single on-chain signer can unilaterally satisfy
// med_threshold (required for Payment / minting operations) or high_threshold
// (required for SetOptions to alter signers or thresholds): that holds when
// the issuing account is locked (zero active signers, or combined signer
// weight cannot reach med_threshold and high_threshold) or when every active
// signer has weight strictly below both med_threshold and high_threshold.
//
// # What it cannot determine
//
// On-chain keys are not proof of independent off-chain custody: one operator
// can hold every private key in a multisig set, and conversely a single
// on-chain key may sit behind an off-chain HSM or approval workflow. Locking
// the issuer also does not prove circulating supply is effectively capped if
// large balances were pre-minted into a distribution account, nor does it
// prove reserve backing. Where high_threshold remains reachable, signers and
// thresholds can be changed after observation.
type IssuerSigners struct {
	// HorizonURL defaults to Horizon mainnet.
	HorizonURL string

	// HTTPClient is the seam. Leaving it nil uses a client with a short
	// timeout; a snapshot replayer here makes the check offline-testable.
	HTTPClient *http.Client
}

// Describe implements Check.
func (IssuerSigners) Describe() Descriptor {
	return Descriptor{
		ID:       "issuer.signers",
		Scope:    ScopeAsset,
		Cost:     CostOneRequest,
		Severity: SeverityInfo,
		Title:    "Issuer requires multisig or is locked for minting",
		CanDetermine: "The issuing account's signer count, active signers, master key " +
			"weight, and low/medium/high thresholds from Horizon /accounts/{id}, and " +
			"whether no single on-chain signer can unilaterally meet med_threshold " +
			"(minting) or high_threshold (changing signers or thresholds).",
		CannotDetermine: "Who controls the signing keys off-chain: multiple distinct " +
			"on-chain signers may all be held by a single operator, while a single " +
			"on-chain key may be guarded by an off-chain HSM or quorum. Locking the " +
			"issuer also does not prove circulating supply is capped in practice if " +
			"balances were pre-minted into a distribution account, nor does it prove " +
			"reserve backing. Where high_threshold remains reachable, signers and " +
			"thresholds can change after observation.",
	}
}

func (c IssuerSigners) horizonURL() string {
	if c.HorizonURL != "" {
		return strings.TrimRight(c.HorizonURL, "/")
	}
	return "https://horizon.stellar.org"
}

func (c IssuerSigners) client() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	return &http.Client{Timeout: 15 * time.Second}
}

type accountThresholds struct {
	Low  *int `json:"low_threshold"`
	Med  *int `json:"med_threshold"`
	High *int `json:"high_threshold"`
}

type accountSigner struct {
	Weight *int   `json:"weight"`
	Key    string `json:"key"`
	Type   string `json:"type"`
}

type accountSignersDoc struct {
	ID         string             `json:"id"`
	Thresholds *accountThresholds `json:"thresholds"`
	Signers    []accountSigner    `json:"signers"`
}

// singleSignerMeets reports whether one signer with weight w can satisfy
// Stellar threshold t alone. A threshold of 0 still requires a valid signer
// with weight > 0; a positive threshold requires w >= t.
func singleSignerMeets(w, t int) bool {
	if w <= 0 {
		return false
	}
	return t == 0 || w >= t
}

// Run implements Check.
func (c IssuerSigners) Run(ctx context.Context, s Subject) CheckResult {
	d := c.Describe()

	if s.Asset.Issuer == "" {
		return Undetermined(d, s,
			"the subject names no issuing account — a native or fiat asset has no issuer signers to read")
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
			fmt.Sprintf("Horizon returned HTTP %d, so issuer signers and thresholds could not be read", resp.StatusCode),
			Evidence{Source: url, Observed: fmt.Sprintf("HTTP %d", resp.StatusCode), ObservedAt: at})
	}

	var acct accountSignersDoc
	if err := json.NewDecoder(resp.Body).Decode(&acct); err != nil {
		return Undetermined(d, s, "Horizon's response could not be parsed: "+err.Error(),
			Evidence{Source: url, Observed: "unparseable body", ObservedAt: at})
	}
	if acct.Thresholds == nil || len(acct.Signers) == 0 {
		return Undetermined(d, s,
			"Horizon's account response was missing signers or thresholds, so issuance control could not be determined",
			Evidence{Source: url, Observed: "incomplete account document", ObservedAt: at})
	}
	if acct.Thresholds.Low == nil || acct.Thresholds.Med == nil || acct.Thresholds.High == nil {
		return Undetermined(d, s,
			"Horizon's account response was missing one or more threshold values, so issuance control could not be determined",
			Evidence{Source: url + " → thresholds", Observed: "missing threshold field(s)", ObservedAt: at})
	}
	low, med, high := *acct.Thresholds.Low, *acct.Thresholds.Med, *acct.Thresholds.High
	if low < 0 || med < 0 || high < 0 {
		return Undetermined(d, s,
			"Horizon's account response contained negative thresholds",
			Evidence{Source: url + " → thresholds", Observed: fmt.Sprintf("low:%d/med:%d/high:%d", low, med, high), ObservedAt: at})
	}

	accountID := acct.ID
	if accountID == "" {
		accountID = s.Asset.Issuer
	}

	var masterWeight, activeSigners, maxWeight, totalWeight int
	for _, sig := range acct.Signers {
		if sig.Weight == nil {
			return Undetermined(d, s,
				"Horizon's account response contained a signer with a missing weight, so issuance control could not be determined",
				Evidence{Source: url + " → signers", Observed: "signer weight missing", ObservedAt: at})
		}
		w := *sig.Weight
		if w < 0 {
			return Undetermined(d, s,
				"Horizon's account response contained a negative signer weight",
				Evidence{Source: url + " → signers", Observed: fmt.Sprintf("weight=%d", w), ObservedAt: at})
		}
		if sig.Key == accountID {
			masterWeight = w
		}
		if w > 0 {
			activeSigners++
			totalWeight += w
			if w > maxWeight {
				maxWeight = w
			}
		}
	}

	ev := Evidence{
		Source: url + " → signers, thresholds",
		Observed: fmt.Sprintf(
			"signers=%d active_signers=%d master_weight=%d max_signer_weight=%d total_weight=%d thresholds=low:%d/med:%d/high:%d",
			len(acct.Signers), activeSigners, masterWeight, maxWeight, totalWeight,
			low, med, high),
		ObservedAt: at,
	}

	if activeSigners == 0 {
		return Pass(d, s,
			"the issuing account is locked (master_weight=0 and no active signers remain), so no key can mint",
			ev)
	}

	medReachable := med == 0 || totalWeight >= med
	highReachable := high == 0 || totalWeight >= high

	if !medReachable && !highReachable {
		return Pass(d, s,
			fmt.Sprintf("the issuing account is locked (total signer weight %d is below med_threshold %d and high_threshold %d), so no key can mint or reconfigure it",
				totalWeight, med, high),
			ev)
	}

	if singleSignerMeets(maxWeight, med) {
		if singleSignerMeets(masterWeight, med) {
			return Fail(d, s,
				fmt.Sprintf("the master key (weight %d) can unilaterally mint this asset (med_threshold %d)",
					masterWeight, med),
				ev)
		}
		return Fail(d, s,
			fmt.Sprintf("a single signer (max weight %d) can unilaterally mint this asset (med_threshold %d)",
				maxWeight, med),
			ev)
	}

	if singleSignerMeets(maxWeight, high) {
		return Fail(d, s,
			fmt.Sprintf("a single signer (max weight %d) meets high_threshold %d and can unilaterally alter issuer signers or thresholds",
				maxWeight, high),
			ev)
	}

	if !medReachable {
		return Pass(d, s,
			fmt.Sprintf("combined signer weight (%d) cannot meet med_threshold (%d), and changing thresholds requires multisig (high_threshold %d)",
				totalWeight, med, high),
			ev)
	}

	return Pass(d, s,
		fmt.Sprintf("multisig required for issuance: %d active signers (max weight %d) against med_threshold %d and high_threshold %d",
			activeSigners, maxWeight, med, high),
		ev)
}
