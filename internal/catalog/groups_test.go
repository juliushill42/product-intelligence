package catalog

import (
	"testing"

	"product-intelligence/internal/store"
)

func TestGroupsAcrossSources(t *testing.T) {
	products := []store.Product{
		{ID: 1, Source: "a", ExternalID: "1", Brand: "Acme", Model: "H-100", Variant: "Black", Currency: "USD", PriceCents: 7999},
		{ID: 2, Source: "b", ExternalID: "9", Brand: "ACME", Model: "h 100", Variant: "black", Currency: "USD", PriceCents: 7299},
		{ID: 3, Source: "a", ExternalID: "2", Brand: "Acme", Model: "H-100", Variant: "White", Currency: "USD", PriceCents: 7799},
	}

	groups := Groups(products, 2)
	if len(groups) != 1 {
		t.Fatalf("expected 1 cross-source group, got %d", len(groups))
	}
	g := groups[0]
	if g.Sources != 2 || len(g.Offers) != 2 {
		t.Fatalf("sources=%d offers=%d", g.Sources, len(g.Offers))
	}
	if g.Lowest["USD"] != 7299 || g.Offers[0].PriceCents != 7299 {
		t.Fatalf("lowest=%v first=%d", g.Lowest, g.Offers[0].PriceCents)
	}
	if all := Groups(products, 1); len(all) != 2 {
		t.Fatalf("expected 2 groups with min_sources=1, got %d", len(all))
	}
}

func TestGroupsByPaddedGTIN(t *testing.T) {
	products := []store.Product{
		{ID: 1, Source: "a", Brand: "Acme", Model: "X", GTIN: "012345678905", Currency: "USD", PriceCents: 100},
		{ID: 2, Source: "b", Brand: "Acme Corp", Model: "Y", GTIN: "00012345678905", Currency: "USD", PriceCents: 90},
	}
	groups := Groups(products, 2)
	if len(groups) != 1 || groups[0].Sources != 2 {
		t.Fatalf("same GTIN in different padding must group, got %+v", groups)
	}
}

func TestGroupsKeepCurrenciesApart(t *testing.T) {
	products := []store.Product{
		{ID: 1, Source: "a", Brand: "Acme", Model: "X", Currency: "USD", PriceCents: 100},
		{ID: 2, Source: "b", Brand: "Acme", Model: "X", Currency: "EUR", PriceCents: 80},
	}
	g := Groups(products, 2)[0]
	if g.Lowest["USD"] != 100 || g.Lowest["EUR"] != 80 {
		t.Fatalf("currencies were mixed: %v", g.Lowest)
	}
}
