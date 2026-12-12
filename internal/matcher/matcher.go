package matcher

import (
	"regexp"
	"strings"
)

var separators = regexp.MustCompile(`[^a-z0-9]+`)

type Identity struct {
	GTIN    string `json:"gtin"`
	MPN     string `json:"mpn"`
	Brand   string `json:"brand"`
	Model   string `json:"model"`
	Variant string `json:"variant"`
}

func Normalize(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	return strings.Trim(separators.ReplaceAllString(value, " "), " ")
}

// NormalizeGTIN keeps digits only and drops leading zeros, so the UPC-A (12),
// EAN-13 and GTIN-14 forms of the same code compare equal.
func NormalizeGTIN(value string) string {
	var b strings.Builder
	for _, r := range value {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return strings.TrimLeft(b.String(), "0")
}

// Key returns a stable grouping key for an identity, or "" when there is too
// little to group on. Order: GTIN, then brand+model+variant, then
// brand+MPN+variant. Records without a GTIN never merge with records that
// have one, even when their text matches.
func Key(id Identity) string {
	if g := NormalizeGTIN(id.GTIN); g != "" {
		return "gtin:" + g
	}
	brand := Normalize(id.Brand)
	if brand == "" {
		return ""
	}
	variant := Normalize(id.Variant)
	if model := Normalize(id.Model); model != "" {
		return "model:" + brand + "|" + model + "|" + variant
	}
	if mpn := Normalize(id.MPN); mpn != "" {
		return "mpn:" + brand + "|" + mpn + "|" + variant
	}
	return ""
}

// gtinConflict reports whether both sides carry a GTIN and the two differ.
func gtinConflict(a, b Identity) bool {
	ag, bg := NormalizeGTIN(a.GTIN), NormalizeGTIN(b.GTIN)
	return ag != "" && bg != "" && ag != bg
}

func Exact(a, b Identity) bool {
	if ag, bg := NormalizeGTIN(a.GTIN), NormalizeGTIN(b.GTIN); ag != "" && bg != "" {
		return ag == bg
	}

	if a.MPN != "" && b.MPN != "" {
		return Normalize(a.Brand) != "" &&
			Normalize(a.Brand) == Normalize(b.Brand) &&
			Normalize(a.MPN) == Normalize(b.MPN) &&
			Normalize(a.Variant) == Normalize(b.Variant)
	}

	return Normalize(a.Brand) != "" &&
		Normalize(a.Brand) == Normalize(b.Brand) &&
		Normalize(a.Model) != "" &&
		Normalize(a.Model) == Normalize(b.Model) &&
		Normalize(a.Variant) == Normalize(b.Variant)
}

func Similarity(a, b Identity) float64 {
	// Two different GTINs are two different products, whatever the text says.
	if gtinConflict(a, b) {
		return 0
	}
	if Exact(a, b) {
		return 1
	}

	av := []string{
		Normalize(a.Brand),
		Normalize(a.Model),
		Normalize(a.Variant),
	}
	bv := []string{
		Normalize(b.Brand),
		Normalize(b.Model),
		Normalize(b.Variant),
	}
	weights := []float64{0.2, 0.6, 0.2}

	var score float64
	for i := range av {
		if av[i] != "" && av[i] == bv[i] {
			score += weights[i]
		}
	}
	return score
}
