package matcher

import "testing"

func TestGTINExactMatch(t *testing.T) {
	a := Identity{GTIN: "00012345678905"}
	b := Identity{GTIN: "00012345678905"}
	if !Exact(a, b) {
		t.Fatal("identical GTINs must match")
	}
}

func TestDifferentGTINDoesNotFallback(t *testing.T) {
	a := Identity{GTIN: "111", Brand: "Acme", Model: "X1"}
	b := Identity{GTIN: "222", Brand: "Acme", Model: "X1"}
	if Exact(a, b) {
		t.Fatal("conflicting GTINs must not match")
	}
}

func TestDifferentGTINSimilarityIsZero(t *testing.T) {
	a := Identity{GTIN: "111", Brand: "Acme", Model: "X1", Variant: "Blue"}
	b := Identity{GTIN: "222", Brand: "Acme", Model: "X1", Variant: "Blue"}
	if got := Similarity(a, b); got != 0 {
		t.Fatalf("conflicting GTINs must score 0, got %v", got)
	}
}

func TestOneSidedGTINStillUsesText(t *testing.T) {
	a := Identity{GTIN: "111", Brand: "Acme", Model: "X1"}
	b := Identity{Brand: "Acme", Model: "X1"}
	if got := Similarity(a, b); got != 1 {
		t.Fatalf("GTIN on one side only must fall back to text, got %v", got)
	}
}

func TestVariantMismatch(t *testing.T) {
	a := Identity{Brand: "Acme", Model: "X1", Variant: "Blue"}
	b := Identity{Brand: "Acme", Model: "X1", Variant: "Red"}
	if Exact(a, b) {
		t.Fatal("different variants must not match exactly")
	}
}

func TestNormalizedIdentity(t *testing.T) {
	a := Identity{Brand: "ACME Inc.", Model: "X-100"}
	b := Identity{Brand: "Acme Inc", Model: "X 100"}
	if !Exact(a, b) {
		t.Fatal("normalized identities should match")
	}
}

func TestGTINPaddingIsEquivalent(t *testing.T) {
	a := Identity{GTIN: "012345678905"}
	b := Identity{GTIN: "00012345678905"}
	if !Exact(a, b) {
		t.Fatal("UPC-A and GTIN-14 forms of one code must match")
	}
}

func TestKey(t *testing.T) {
	if got := Key(Identity{GTIN: "0012345", Brand: "x"}); got != "gtin:12345" {
		t.Fatalf("got %q", got)
	}
	a := Key(Identity{Brand: "ACME", Model: "X-100", Variant: "Blue"})
	b := Key(Identity{Brand: "Acme", Model: "X 100", Variant: "blue"})
	if a == "" || a != b {
		t.Fatalf("equivalent identities need equal keys: %q vs %q", a, b)
	}
	if Key(Identity{Model: "X1"}) != "" {
		t.Fatal("no brand must give no key")
	}
}

func TestSimilarity(t *testing.T) {
	a := Identity{Brand: "Acme", Model: "X1"}
	b := Identity{Brand: "ACME", Model: "X2"}
	if Similarity(a, b) != 0.2 {
		t.Fatal("expected brand-only score")
	}
}
