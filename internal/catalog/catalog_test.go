package catalog

import (
	"path/filepath"
	"strings"
	"testing"

	"product-intelligence/internal/store"
)

func TestImportIdempotentReRunAndPriceChanges(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	feedV1 := `external_id,brand,title,model,variant,currency,price_cents
sku-1,Acme,Headphones,H1,Black,USD,1000
sku-2,Acme,Headphones,H2,Black,USD,2000
sku-3,Acme,Headphones,H3,Black,USD,3000
sku-4,Acme,Headphones,H4,Black,USD,4000
`

	run1, err := ImportCSV(strings.NewReader(feedV1), "partner-a", db)
	if err != nil {
		t.Fatal(err)
	}
	if run1.Status != "succeeded" || run1.Imported != 4 || run1.PriceChanges != 4 || run1.Failed != 0 {
		t.Fatalf("unexpected run1: %+v", run1)
	}

	// Re-importing the exact same file must be a checksum-skipped no-op.
	run2, err := ImportCSV(strings.NewReader(feedV1), "partner-a", db)
	if err != nil {
		t.Fatal(err)
	}
	if run2.Status != "skipped" || !run2.DuplicateFile || run2.Imported != 0 {
		t.Fatalf("expected skipped duplicate run, got: %+v", run2)
	}

	// Changing 1 price out of 4 must append exactly 1 new price_history row.
	feedV2 := strings.Replace(feedV1, "sku-2,Acme,Headphones,H2,Black,USD,2000", "sku-2,Acme,Headphones,H2,Black,USD,1850", 1)
	run3, err := ImportCSV(strings.NewReader(feedV2), "partner-a", db)
	if err != nil {
		t.Fatal(err)
	}
	if run3.Status != "succeeded" || run3.Imported != 4 || run3.PriceChanges != 1 {
		t.Fatalf("expected 1 price change, got: %+v", run3)
	}

	var totalHistory int
	if err := db.DB.QueryRow(`SELECT COUNT(*) FROM price_history`).Scan(&totalHistory); err != nil {
		t.Fatal(err)
	}
	if totalHistory != 5 {
		t.Fatalf("expected 5 total price_history points (4 initial + 1 change), got %d", totalHistory)
	}
}

func TestImportAcceptsUTF8BOM(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	feed := "\ufeffexternal_id,title,price_cents\nsku-1,Item,100\n"
	run, err := ImportCSV(strings.NewReader(feed), "excel-export", db)
	if err != nil || run.Imported != 1 {
		t.Fatalf("BOM-prefixed CSV must import: run=%+v err=%v", run, err)
	}
}

func TestReimportOfOlderFileIsNotSkipped(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	v1 := "external_id,title,price_cents\nsku-1,Item,100\nsku-2,Item2,200\n"
	v2 := strings.Replace(v1, "Item,100", "Item,90", 1)

	for i, feed := range []string{v1, v2} {
		if _, err := ImportCSV(strings.NewReader(feed), "partner", db); err != nil {
			t.Fatalf("import %d: %v", i+1, err)
		}
	}

	// v1 again: it was imported before, but it is not the latest, so it must apply.
	run3, err := ImportCSV(strings.NewReader(v1), "partner", db)
	if err != nil {
		t.Fatal(err)
	}
	if run3.Status != "succeeded" || run3.PriceChanges != 1 {
		t.Fatalf("older file must be applied, got %+v", run3)
	}
	var price int64
	if err := db.DB.QueryRow(`SELECT price_cents FROM products WHERE external_id='sku-1'`).Scan(&price); err != nil || price != 100 {
		t.Fatalf("price=%d err=%v", price, err)
	}
}

func TestImportDeactivationAndDropGuard(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	initial := `external_id,brand,title,model,currency,price_cents
sku-1,Acme,Item One,M1,USD,100
sku-2,Acme,Item Two,M2,USD,200
sku-3,Acme,Item Three,M3,USD,300
sku-4,Acme,Item Four,M4,USD,400
`
	if _, err := ImportCSV(strings.NewReader(initial), "partner-a", db); err != nil {
		t.Fatal(err)
	}

	// 1 of 4 removed (25% <= 30%): stale SKU is deactivated cleanly.
	normalDrop := `external_id,brand,title,model,currency,price_cents
sku-1,Acme,Item One,M1,USD,100
sku-2,Acme,Item Two,M2,USD,200
sku-3,Acme,Item Three,M3,USD,300
`
	run2, err := ImportCSV(strings.NewReader(normalDrop), "partner-a", db)
	if err != nil {
		t.Fatal(err)
	}
	if run2.Deactivated != 1 || run2.DropGuardHit {
		t.Fatalf("expected 1 deactivation without drop guard, got: %+v", run2)
	}
	count, err := db.Count()
	if err != nil || count != 3 {
		t.Fatalf("expected 3 active products, got %d (err=%v)", count, err)
	}

	// 2 of 3 missing (66.7% > 30%): drop guard trips and preserves active catalog.
	truncated := `external_id,brand,title,model,currency,price_cents
sku-1,Acme,Item One,M1,USD,100
`
	run3, err := ImportCSV(strings.NewReader(truncated), "partner-a", db)
	if err != nil {
		t.Fatal(err)
	}
	if !run3.DropGuardHit || run3.Deactivated != 0 {
		t.Fatalf("expected drop guard to block deactivation, got: %+v", run3)
	}
	count, err = db.Count()
	if err != nil || count != 3 {
		t.Fatalf("catalog should still have 3 active products after drop guard, got %d", count)
	}
}

func TestImportRowErrorsRecorded(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	badFeed := `external_id,brand,title,currency,price_cents
sku-ok,Acme,Valid Item,USD,500
sku-neg,Acme,Bad Price,USD,-10
sku-notitle,Acme,,USD,500
`
	run, err := ImportCSV(strings.NewReader(badFeed), "partner-b", db)
	if err != nil {
		t.Fatal(err)
	}
	if run.Imported != 1 || run.Failed != 2 {
		t.Fatalf("expected imported=1 failed=2, got: %+v", run)
	}

	errs, err := db.ImportRunErrors(run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(errs) != 2 {
		t.Fatalf("expected 2 stored row errors, got %d: %+v", len(errs), errs)
	}
	if errs[0].RowNumber != 3 || errs[0].ExternalID != "sku-neg" {
		t.Fatalf("unexpected first error: %+v", errs[0])
	}
	if errs[1].RowNumber != 4 || errs[1].ExternalID != "sku-notitle" {
		t.Fatalf("unexpected second error: %+v", errs[1])
	}
}
