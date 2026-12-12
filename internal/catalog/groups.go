package catalog

import (
	"sort"

	"product-intelligence/internal/matcher"
	"product-intelligence/internal/store"
)

type Offer struct {
	ProductID  int64  `json:"product_id"`
	Source     string `json:"source"`
	ExternalID string `json:"external_id"`
	Currency   string `json:"currency"`
	PriceCents int64  `json:"price_cents"`
	ProductURL string `json:"product_url"`
}

type Group struct {
	Key     string           `json:"key"`
	Brand   string           `json:"brand"`
	Title   string           `json:"title"`
	Model   string           `json:"model"`
	Variant string           `json:"variant"`
	Sources int              `json:"sources"`
	Lowest  map[string]int64 `json:"lowest_by_currency"`
	Offers  []Offer          `json:"offers"`
}

// Groups collects products that are the same item (see matcher.Key) and
// keeps groups offered by at least minSources distinct sources. Prices are
// never compared across currencies: Lowest holds one minimum per currency.
func Groups(products []store.Product, minSources int) []Group {
	if minSources < 1 {
		minSources = 1
	}

	byKey := make(map[string]*Group)
	sources := make(map[string]map[string]bool)
	var order []string

	for _, p := range products {
		key := matcher.Key(matcher.Identity{
			GTIN: p.GTIN, MPN: p.MPN, Brand: p.Brand,
			Model: p.Model, Variant: p.Variant,
		})
		if key == "" {
			continue
		}
		g, ok := byKey[key]
		if !ok {
			g = &Group{
				Key: key, Brand: p.Brand, Title: p.Title,
				Model: p.Model, Variant: p.Variant,
				Lowest: make(map[string]int64),
			}
			byKey[key] = g
			sources[key] = make(map[string]bool)
			order = append(order, key)
		}
		sources[key][p.Source] = true
		g.Offers = append(g.Offers, Offer{
			ProductID: p.ID, Source: p.Source, ExternalID: p.ExternalID,
			Currency: p.Currency, PriceCents: p.PriceCents,
			ProductURL: p.ProductURL,
		})
		if low, seen := g.Lowest[p.Currency]; !seen || p.PriceCents < low {
			g.Lowest[p.Currency] = p.PriceCents
		}
	}

	out := make([]Group, 0)
	for _, key := range order {
		g := byKey[key]
		g.Sources = len(sources[key])
		if g.Sources < minSources {
			continue
		}
		offers := g.Offers
		sort.Slice(offers, func(i, j int) bool {
			if offers[i].Currency != offers[j].Currency {
				return offers[i].Currency < offers[j].Currency
			}
			return offers[i].PriceCents < offers[j].PriceCents
		})
		out = append(out, *g)
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].Sources > out[j].Sources
	})
	return out
}
