package server

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/Wayfare-labs/wayfare/asset"
	"github.com/Wayfare-labs/wayfare/route"
	"github.com/Wayfare-labs/wayfare/runstore"
)

// handleCorridorImage serves a corridor-specific social preview SVG generated
// from the most recent stored measurement for the requested corridor. When no
// stored run exists the endpoint returns a 404 rather than a generic logo: the
// request names a specific corridor and the response should represent one.
//
// It is the only image handler (#894): /og/corridor.svg, which the page names
// as its og:image, and /api/v1/corridor/image (with its deprecated alias) all
// route here, so every path renders the same SVG through route.CorridorImage
// and returns the same JSON error for a missing corridor.
func (s *Server) handleCorridorImage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, r, http.StatusMethodNotAllowed, codeMethodNotAllowed, "only GET is supported")
		return
	}
	if err := checkParams(r, "from", "to", "pretty"); err != nil {
		writeError(w, r, http.StatusBadRequest, codeInvalidQuery, err.Error())
		return
	}

	from := param(r, "from", "USDC")
	to := param(r, "to", "NGNC")

	sendAsset, ok := asset.Lookup(from)
	if !ok {
		writeError(w, r, http.StatusBadRequest, codeUnknownSendAsset, fmt.Sprintf(
			"unknown send asset %q; verified assets are %s",
			from, assetCodesCommaSeparated()))
		return
	}
	recvAsset, ok := asset.Lookup(to)
	if !ok {
		writeError(w, r, http.StatusBadRequest, codeUnknownReceiveAsset, fmt.Sprintf(
			"unknown receive asset %q; verified assets are %s",
			to, assetCodesCommaSeparated()))
		return
	}

	doc, ok, err := s.corridorDocumentForImage(r.Context(), sendAsset, recvAsset)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, codeStoreRead, "reading stored history: "+err.Error())
		return
	}
	if !ok {
		writeError(w, r, http.StatusNotFound, "no_corridor_data", fmt.Sprintf(
			"no recorded measurements for %s to %s yet", from, to))
		return
	}

	img := route.NewCorridorImage(doc, time.Now().UTC())
	w.Header().Set("Content-Type", "image/svg+xml; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=60, stale-while-revalidate=300")
	_, _ = w.Write([]byte(img.SVG()))
}

// corridorDocumentForImage returns a corridor snapshot document suitable for an
// image, preferring the most recent stored reading for the requested corridor.
// It returns false when the server has no data for that corridor at all, and
// an error when the store could not be read — a failed read is not the same
// fact as "nothing recorded", so it is not reported as a 404.
func (s *Server) corridorDocumentForImage(ctx context.Context, send, recv asset.Asset) (route.CorridorJSON, bool, error) {
	if s.Store == nil {
		return route.CorridorJSON{}, false, nil
	}
	key := runstore.CorridorKey(send.Code, recv.Code)
	rec, err := s.Store.Latest(ctx, key)
	if err != nil {
		return route.CorridorJSON{}, false, err
	}
	if rec == nil {
		return route.CorridorJSON{}, false, nil
	}
	stale := staleJSON(rec, pegPair(send, recv), time.Now().UTC())
	if stale.MeasuredAt == "" {
		return route.CorridorJSON{}, false, nil
	}
	return stale, true, nil
}

// corridorReferencePair resolves the FX benchmark pair (base, quote) for a
// corridor between sendAsset and recvAsset. Forward/cross corridors score
// recvAsset against its verified fiat peg (with USD as the settlement base);
// reverse (exit) corridors send a registered fiat token back to USDC and score
// against "<sendPeg>/USD".
func corridorReferencePair(send, recv asset.Asset) (base, quote string, ok bool) {
	if send.Code == recv.Code && send.Issuer == recv.Issuer {
		return "", "", false
	}
	if q, ok := asset.FiatPeg(recv); ok {
		b, ok := asset.FiatPeg(send)
		if !ok {
			b = "USD"
		}
		return b, q, true
	}
	usdc := asset.USDC()
	if recv.Code == usdc.Code && recv.Issuer == usdc.Issuer {
		if b, ok := asset.FiatPeg(send); ok {
			return b, "USD", true
		}
	}
	return "", "", false
}

func pegPair(send, recv asset.Asset) string {
	if base, quote, ok := corridorReferencePair(send, recv); ok {
		return base + "/" + quote
	}
	base, _ := asset.FiatPeg(send)
	quote, ok := asset.FiatPeg(recv)
	if !ok {
		quote = "UNKNOWN"
	}
	return base + "/" + quote
}

// assetCodesCommaSeparated renders the verified asset codes as a comma-separated
// list for use in error messages.
func assetCodesCommaSeparated() string {
	return strings.Join(asset.KnownCodes(), ", ")
}
