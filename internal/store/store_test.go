package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
)

func TestUpsertAndPriceHistoryIdempotent(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	p := Product{
		Source:     "retailer-a",
		ExternalID: "sku-1",
		Brand:      "Acme",
		Title:      "Widget",
		Model:      "W1",
		Currency:   "USD",
		PriceCents: 1299,
	}

	if _, err := db.Upsert(p); err != nil {
		t.Fatal(err)
	}

	// Same price and currency must not create a duplicate history point.
	if _, err := db.Upsert(p); err != nil {
		t.Fatal(err)
	}

	p.PriceCents = 999
	if _, err := db.Upsert(p); err != nil {
		t.Fatal(err)
	}

	// Re-upserting the new price must also stay idempotent.
	if _, err := db.Upsert(p); err != nil {
		t.Fatal(err)
	}

	count, err := db.Count()
	if err != nil || count != 1 {
		t.Fatalf("count=%d err=%v", count, err)
	}

	var history int
	err = db.DB.QueryRow(`SELECT COUNT(*) FROM price_history`).Scan(&history)
	if err != nil || history != 2 {
		t.Fatalf("history=%d err=%v", history, err)
	}
}

func TestHistoryOrderAndMissing(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	p := Product{Source: "s", ExternalID: "1", Title: "Widget", PriceCents: 100}
	id, err := db.Upsert(p)
	if err != nil {
		t.Fatal(err)
	}
	p.PriceCents = 90
	if _, err := db.Upsert(p); err != nil {
		t.Fatal(err)
	}

	points, err := db.History(id)
	if err != nil || len(points) != 2 {
		t.Fatalf("points=%v err=%v", points, err)
	}
	if points[0].PriceCents != 100 || points[1].PriceCents != 90 {
		t.Fatalf("history must be oldest first: %v", points)
	}

	if _, err := db.History(9999); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("missing product must give sql.ErrNoRows, got %v", err)
	}
}

func TestGTINStoredNormalized(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	_, err = db.Upsert(Product{Source: "s", ExternalID: "1", Title: "W", GTIN: "00-0123 45", PriceCents: 1})
	if err != nil {
		t.Fatal(err)
	}
	found, err := db.Search("0000012345", 10)
	if err != nil || len(found) != 1 || found[0].GTIN != "12345" {
		t.Fatalf("found=%v err=%v", found, err)
	}
}

func TestFTSSearchHandlesOperatorsSafely(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	_, err = db.Upsert(Product{
		Source:     "s",
		ExternalID: "1",
		Brand:      "Acme",
		Title:      "Wireless Headphones",
		Model:      "H-100",
		PriceCents: 7999,
	})
	if err != nil {
		t.Fatal(err)
	}

	for _, q := range []string{"Headphones", "H-100", "acme wireless"} {
		found, err := db.Search(q, 10)
		if err != nil || len(found) != 1 {
			t.Fatalf("query=%q found=%v err=%v", q, found, err)
		}
	}

	empty, err := db.Search(`--- "NOT" OR ***`, 10)
	if err != nil || len(empty) != 0 {
		t.Fatalf("punctuation/operator query must not error: found=%v err=%v", empty, err)
	}
}

func TestRejectInvalidPrice(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	_, err = db.Upsert(Product{
		Source:     "source",
		ExternalID: "sku",
		Title:      "Product",
		PriceCents: -1,
	})
	if err == nil {
		t.Fatal("negative price was accepted")
	}
}
