// Package route's corridor image renders a measured corridor as a static
// SVG. The image is generated entirely from the measured document — there is
// no live lookup, no template rendering on the browser, and no dependency on a
// graphic binary. It is the single renderer behind both /og/corridor.svg (the
// page's og:image) and /api/v1/corridor/image (#894), so a shared link shows
// the corridor's name, integrity state, floor/worst figures and the recorded
// time the numbers were taken — in the same colours the UI uses.
package route

import (
	"fmt"
	"strings"
	"time"
)

// ImageToken is one UI design token the corridor image paints with: its CSS
// custom property name and its resolved value in the light :root block of
// server/app.css. The image is a static file a crawler fetches, so it cannot
// read the stylesheet; this table mirrors it instead, and a server test
// (TestCorridorImagePaletteMatchesUITokens) fails when the two disagree.
type ImageToken struct {
	Name  string
	Light string
}

var (
	imgBg     = ImageToken{"--bg", "#F8FAFC"}
	imgPanel  = ImageToken{"--panel", "#FFFFFF"}
	imgInk    = ImageToken{"--ink", "#0F172A"}
	imgMuted  = ImageToken{"--muted", "#475569"}
	imgBorder = ImageToken{"--border", "#CBD5E1"}
	imgBadge  = ImageToken{"--neutral-soft", "#E2E8F0"}
	imgAccent = ImageToken{"--accent", "#10B981"}

	// Integrity states are structural, not severities (docs/state-vocabulary.md),
	// so they take the structural roles the UI's integrity badges use — never
	// --ok/--warn/--bad. NO-MARKET in particular must not read as healthy or
	// as failure. Anything else (UNKNOWN, empty) is the undetermined role.
	imgDirect       = ImageToken{"--structural-direct", "#0F172A"}
	imgDerivative   = ImageToken{"--structural-derivative", "#334155"}
	imgNoMarket     = ImageToken{"--structural-nomarket", "#475569"}
	imgUndetermined = ImageToken{"--availability-undetermined", "#334155"}
)

// ImageTokens returns every token the corridor image paints with.
func ImageTokens() []ImageToken {
	return []ImageToken{
		imgBg, imgPanel, imgInk, imgMuted, imgBorder, imgBadge, imgAccent,
		imgDirect, imgDerivative, imgNoMarket, imgUndetermined,
	}
}

// IntegrityImageToken returns the token an integrity state is painted with.
func IntegrityImageToken(integrity string) ImageToken {
	switch integrity {
	case "DIRECT":
		return imgDirect
	case "DERIVATIVE":
		return imgDerivative
	case "NO-MARKET":
		return imgNoMarket
	default:
		return imgUndetermined
	}
}

// integrityGlyph matches the UI badge glyphs (.b-direct::before and its
// siblings), so the state is carried by a word and a shape, not colour alone.
func integrityGlyph(integrity string) string {
	switch integrity {
	case "DIRECT":
		return "◆"
	case "DERIVATIVE":
		return "↪"
	case "NO-MARKET":
		return "∅"
	default:
		return "?"
	}
}

// CorridorImage carries the fields the renderer needs from a measured document.
type CorridorImage struct {
	// Title is the corridor label shown at the top of the image.
	Title string

	// Integrity is the structural state badge text.
	Integrity string

	// DependsOn is rendered as a small dependency line when non-empty.
	DependsOn []string

	// Floor is the floor loss percentage, rendered as a fixed-point string.
	Floor string

	// FloorSize is the size the floor was measured at.
	FloorSize string

	// WorstLoss is the worst-case loss percentage.
	WorstLoss string

	// WorstSize is the size the worst loss was measured at.
	WorstSize string

	// ReferenceMid is the benchmark mid used for the measurement.
	ReferenceMid string

	// ReferenceSource is the benchmark source name.
	ReferenceSource string

	// RecordedAt is the UTC timestamp the reading was taken / recorded.
	RecordedAt string
}

// SVG renders the corridor snapshot as an inline SVG document sized for a
// social preview. It is plain UTF-8 SVG with no external references.
func (c CorridorImage) SVG() string {
	floor, floorSize := c.Floor+"%", "at "+c.FloorSize+" send"
	floorDesc := "floor loss " + c.Floor + " percent at " + c.FloorSize + " send"
	if c.Floor == "" {
		floor, floorSize = "not scored", ""
		floorDesc = "no floor loss was derived"
	}
	worst, worstSize := c.WorstLoss+"%", "at "+c.WorstSize+" send"
	if c.WorstLoss == "" {
		worst, worstSize = "not scored", ""
	}
	integrity := c.Integrity
	if integrity == "" {
		integrity = "UNKNOWN"
	}
	state := IntegrityImageToken(integrity).Light
	title := c.Title
	if title == "" {
		title = "Corridor"
	}
	recorded := c.RecordedAt
	if recorded == "" {
		recorded = "an unrecorded time"
	}

	parts := []string{
		`<?xml version="1.0" encoding="UTF-8"?>`,
		`<svg xmlns="http://www.w3.org/2000/svg" width="1200" height="630" viewBox="0 0 1200 630" role="img" aria-labelledby="title description">`,
		`<title id="title">` + esc(title) + ` corridor integrity snapshot</title>`,
		`<desc id="description">Recorded ` + esc(integrity) + ` integrity, ` + esc(floorDesc) + `, on ` + esc(recorded) + `.</desc>`,
		`<rect width="1200" height="630" fill="` + imgBg.Light + `"/>`,
		`<rect width="1200" height="12" fill="` + imgAccent.Light + `"/>`,

		label(60, 84, "WAYFARE — CORRIDOR SNAPSHOT", imgMuted.Light, 24, "700", 2),
		label(60, 150, esc(c.Title), imgInk.Light, 52, "700", 0),

		label(60, 214, "INTEGRITY", imgMuted.Light, 20, "700", 1.5),
		badge(60, 232, 420, 64, esc(integrityGlyph(integrity)+" "+integrity), state, 34),

		label(60, 360, "FLOOR LOSS", imgMuted.Light, 20, "700", 1.5),
		big(60, 404, esc(floor), imgInk.Light, 40),
		label(380, 404, esc(floorSize), imgMuted.Light, 22, "", 0),

		label(640, 360, "WORST LOSS", imgMuted.Light, 20, "700", 1.5),
		big(640, 404, esc(worst), imgInk.Light, 40),
		label(960, 404, esc(worstSize), imgMuted.Light, 22, "", 0),

		`<path d="M60 446h1080" stroke="` + imgBorder.Light + `" stroke-width="2"/>`,

		label(60, 492, "REFERENCE", imgMuted.Light, 20, "700", 1.5),
		big(60, 532, esc(c.ReferenceMid), imgInk.Light, 30),
		label(380, 532, esc(c.ReferenceSource), imgMuted.Light, 22, "", 0),
	}
	if len(c.DependsOn) > 0 {
		parts = append(parts, label(60, 574, "depends on "+esc(strings.Join(c.DependsOn, ", ")), imgMuted.Light, 20, "", 1))
	}
	parts = append(parts, footer(60, 606, recordedOrUnavailable(c.RecordedAt), imgMuted.Light, 20))
	return strings.Join(parts, "\n") + "\n</svg>"
}

func label(x, y int, text, color string, size float64, weight string, ls float64) string {
	return fmt.Sprintf(
		`<text x="%d" y="%d" font-family="ui-monospace, Menlo, Consolas, monospace" font-size="%g" font-weight="%s" letter-spacing="%g" fill="%s">%s</text>`,
		x, y, size, weight, ls, color, text)
}

func big(x, y int, text, color string, size float64) string {
	return label(x, y, text, color, size, "700", 1)
}

func badge(x, y, w, h int, text, color string, size float64) string {
	cy := y + h/2 + int((size*0.35)+2)
	return strings.Join([]string{
		fmt.Sprintf(`<rect x="%d" y="%d" width="%d" height="%d" rx="10" fill="%s"/>`, x, y, w, h, imgBadge.Light),
		label(x+24, cy, text, color, size, "700", 1),
	}, "\n")
}

func footer(x, y int, text, color string, size float64) string {
	return label(x, y, text, color, size, "", 1)
}

func recordedOrUnavailable(s string) string {
	if s == "" {
		return "recorded time unavailable"
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		month := t.Month().String()[:3]
		return fmt.Sprintf("recorded %s %02d %02d:%02d UTC", month, t.Day(), t.Hour(), t.Minute())
	}
	return s
}

func esc(s string) string {
	return strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
		`"`, "&quot;",
		"'", "&#39;",
	).Replace(s)
}

// NewCorridorImage builds an image descriptor from a measured corridor
// document and the UTC time the snapshot was generated for the image.
func NewCorridorImage(d CorridorJSON, _ time.Time) CorridorImage {
	depends := make([]string, 0, len(d.DependsOn))
	for _, a := range d.DependsOn {
		if a.Code != "" {
			depends = append(depends, a.Code)
		}
	}

	title := ""
	if d.SendAsset.Code != "" && d.ReceiveAsset.Code != "" {
		title = d.SendAsset.Code + " → " + d.ReceiveAsset.Code
		if peg := d.ReceiveAsset.Peg; peg != "" {
			title += " (" + peg + ")"
		}
	}

	return CorridorImage{
		Title:           title,
		Integrity:       d.Integrity,
		DependsOn:       depends,
		Floor:           d.Floor,
		FloorSize:       d.FloorSize,
		WorstLoss:       d.WorstLoss,
		WorstSize:       d.WorstSize,
		ReferenceMid:    d.ReferenceMid,
		ReferenceSource: d.ReferenceSource,
		RecordedAt:      recordedTime(d),
	}
}

// recordedTime chooses the recorded timestamp to show in the image. Exact
// provenance is the point of the image, so a stale envelope is preferred, and a
// wall-clock generated_at is used only as an honest fallback when the document
// carries no recording time at all.
func recordedTime(d CorridorJSON) string {
	if d.Stale != nil && d.Stale.RecordedAt != "" {
		return d.Stale.RecordedAt
	}
	if d.MeasuredAt != "" {
		return d.MeasuredAt
	}
	return ""
}
