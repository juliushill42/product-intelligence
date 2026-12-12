package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"product-intelligence/internal/matcher"
)

type Store struct {
	DB *sql.DB
}

type Product struct {
	ID         int64  `json:"id"`
	ExternalID string `json:"external_id"`
	Source     string `json:"source"`
	Brand      string `json:"brand"`
	Title      string `json:"title"`
	Model      string `json:"model"`
	Variant    string `json:"variant"`
	GTIN       string `json:"gtin"`
	MPN        string `json:"mpn"`
	Currency   string `json:"currency"`
	PriceCents int64  `json:"price_cents"`
	ProductURL string `json:"product_url"`
	Active     bool   `json:"active"`
	UpdatedAt  string `json:"updated_at"`
}

type ImportError struct {
	RowNumber  int    `json:"row_number"`
	ExternalID string `json:"external_id,omitempty"`
	Reason     string `json:"reason"`
}

type ImportRun struct {
	ID            int64  `json:"id"`
	Source        string `json:"source"`
	FileSHA256    string `json:"file_sha256"`
	Status        string `json:"status"`
	Imported      int    `json:"imported"`
	PriceChanges  int    `json:"price_changes"`
	Failed        int    `json:"failed"`
	Deactivated   int    `json:"deactivated"`
	DuplicateFile bool   `json:"duplicate_file"`
	DropGuardHit  bool   `json:"drop_guard_hit"`
	ErrorMessage  string `json:"error_message,omitempty"`
	StartedAt     string `json:"started_at"`
	CompletedAt   string `json:"completed_at,omitempty"`
}

func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	s := &Store{DB: db}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) migrate() error {
	_, err := s.DB.Exec(`
PRAGMA journal_mode=WAL;
PRAGMA foreign_keys=ON;
PRAGMA busy_timeout=5000;

CREATE TABLE IF NOT EXISTS import_runs (
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 source TEXT NOT NULL,
 file_sha256 TEXT NOT NULL DEFAULT '',
 status TEXT NOT NULL DEFAULT 'running'
   CHECK(status IN ('running', 'succeeded', 'failed', 'skipped')),
 imported INTEGER NOT NULL DEFAULT 0,
 price_changes INTEGER NOT NULL DEFAULT 0,
 failed INTEGER NOT NULL DEFAULT 0,
 deactivated INTEGER NOT NULL DEFAULT 0,
 drop_guard_hit INTEGER NOT NULL DEFAULT 0 CHECK(drop_guard_hit IN (0, 1)),
 error_message TEXT NOT NULL DEFAULT '',
 started_at TEXT NOT NULL,
 completed_at TEXT NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS idx_import_runs_source_sha
 ON import_runs(source, file_sha256, status);

CREATE TABLE IF NOT EXISTS import_run_errors (
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 run_id INTEGER NOT NULL REFERENCES import_runs(id) ON DELETE CASCADE,
 row_number INTEGER NOT NULL,
 external_id TEXT NOT NULL DEFAULT '',
 reason TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_import_run_errors_run
 ON import_run_errors(run_id, row_number);

CREATE TABLE IF NOT EXISTS products (
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 source TEXT NOT NULL,
 external_id TEXT NOT NULL,
 brand TEXT NOT NULL DEFAULT '',
 title TEXT NOT NULL,
 model TEXT NOT NULL DEFAULT '',
 variant TEXT NOT NULL DEFAULT '',
 gtin TEXT NOT NULL DEFAULT '',
 mpn TEXT NOT NULL DEFAULT '',
 currency TEXT NOT NULL DEFAULT 'USD',
 price_cents INTEGER NOT NULL CHECK(price_cents >= 0),
 product_url TEXT NOT NULL DEFAULT '',
 active INTEGER NOT NULL DEFAULT 1 CHECK(active IN (0, 1)),
 last_seen_run_id INTEGER REFERENCES import_runs(id),
 updated_at TEXT NOT NULL,
 UNIQUE(source, external_id)
);

CREATE INDEX IF NOT EXISTS idx_products_source_active ON products(source, active);
CREATE INDEX IF NOT EXISTS idx_products_gtin ON products(gtin);

CREATE VIRTUAL TABLE IF NOT EXISTS products_fts USING fts5(
 title, brand, model, mpn,
 content='products',
 content_rowid='id'
);

CREATE TRIGGER IF NOT EXISTS products_ai AFTER INSERT ON products BEGIN
 INSERT INTO products_fts(rowid, title, brand, model, mpn)
 VALUES (new.id, new.title, new.brand, new.model, new.mpn);
END;

CREATE TRIGGER IF NOT EXISTS products_ad AFTER DELETE ON products BEGIN
 INSERT INTO products_fts(products_fts, rowid, title, brand, model, mpn)
 VALUES ('delete', old.id, old.title, old.brand, old.model, old.mpn);
END;

CREATE TRIGGER IF NOT EXISTS products_au AFTER UPDATE ON products BEGIN
 INSERT INTO products_fts(products_fts, rowid, title, brand, model, mpn)
 VALUES ('delete', old.id, old.title, old.brand, old.model, old.mpn);
 INSERT INTO products_fts(rowid, title, brand, model, mpn)
 VALUES (new.id, new.title, new.brand, new.model, new.mpn);
END;

CREATE TABLE IF NOT EXISTS price_history (
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 product_id INTEGER NOT NULL REFERENCES products(id) ON DELETE CASCADE,
 price_cents INTEGER NOT NULL CHECK(price_cents >= 0),
 currency TEXT NOT NULL,
 observed_at TEXT NOT NULL,
 import_run_id INTEGER REFERENCES import_runs(id)
);

CREATE INDEX IF NOT EXISTS idx_price_history_product_id
 ON price_history(product_id, id);
`)
	return err
}

func NormalizeAndValidateProduct(p Product) (Product, error) {
	p.Source = strings.TrimSpace(p.Source)
	p.ExternalID = strings.TrimSpace(p.ExternalID)
	p.Brand = strings.TrimSpace(p.Brand)
	p.Title = strings.TrimSpace(p.Title)
	p.Model = strings.TrimSpace(p.Model)
	p.Variant = strings.TrimSpace(p.Variant)
	p.Currency = strings.ToUpper(strings.TrimSpace(p.Currency))
	p.GTIN = matcher.NormalizeGTIN(p.GTIN)
	p.MPN = strings.TrimSpace(p.MPN)
	p.ProductURL = strings.TrimSpace(p.ProductURL)

	if p.Source == "" || p.ExternalID == "" || p.Title == "" {
		return Product{}, errors.New("source, external_id and title are required")
	}
	if p.PriceCents < 0 {
		return Product{}, errors.New("price cannot be negative")
	}
	if p.Currency == "" {
		p.Currency = "USD"
	}
	if len(p.Currency) != 3 {
		return Product{}, errors.New("currency must be a three-letter code")
	}
	return p, nil
}

func (s *Store) Upsert(p Product) (int64, error) {
	p, err := NormalizeAndValidateProduct(p)
	if err != nil {
		return 0, err
	}

	now := time.Now().UTC().Format(time.RFC3339Nano)
	tx, err := s.DB.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	_, err = tx.Exec(`
INSERT INTO products
(source, external_id, brand, title, model, variant, gtin, mpn, currency, price_cents, product_url, active, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?)
ON CONFLICT(source, external_id) DO UPDATE SET
brand=excluded.brand,
title=excluded.title,
model=excluded.model,
variant=excluded.variant,
gtin=excluded.gtin,
mpn=excluded.mpn,
currency=excluded.currency,
price_cents=excluded.price_cents,
product_url=excluded.product_url,
active=1,
updated_at=excluded.updated_at`,
		p.Source, p.ExternalID, p.Brand, p.Title, p.Model,
		p.Variant, p.GTIN, p.MPN, p.Currency, p.PriceCents, p.ProductURL, now)
	if err != nil {
		return 0, err
	}

	var id int64
	err = tx.QueryRow(
		`SELECT id FROM products WHERE source=? AND external_id=?`,
		p.Source, p.ExternalID,
	).Scan(&id)
	if err != nil {
		return 0, err
	}

	var lastPrice int64
	var lastCurrency string
	err = tx.QueryRow(`
SELECT price_cents, currency
FROM price_history
WHERE product_id = ?
ORDER BY id DESC
LIMIT 1`, id).Scan(&lastPrice, &lastCurrency)

	if errors.Is(err, sql.ErrNoRows) || (err == nil && (lastPrice != p.PriceCents || lastCurrency != p.Currency)) {
		_, err = tx.Exec(`
INSERT INTO price_history(product_id, price_cents, currency, observed_at)
VALUES (?, ?, ?, ?)`,
			id, p.PriceCents, p.Currency, now)
		if err != nil {
			return 0, err
		}
	} else if err != nil {
		return 0, err
	}

	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return id, nil
}

// HasSucceededImport reports whether the most recent successful import for
// this source was this exact file. Only the latest one counts: re-uploading an
// older file after a newer one must be applied, not skipped.
func (s *Store) HasSucceededImport(source, fileSHA256 string) (bool, error) {
	var sameFile int
	err := s.DB.QueryRow(`
SELECT file_sha256 = ? FROM import_runs
WHERE source = ? AND status = 'succeeded'
ORDER BY id DESC
LIMIT 1`, fileSHA256, source).Scan(&sameFile)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return sameFile == 1, nil
}

func (s *Store) RecordSkippedImport(source, fileSHA256 string) (ImportRun, error) {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	msg := "duplicate file checksum already imported"
	res, err := s.DB.Exec(`
INSERT INTO import_runs (source, file_sha256, status, error_message, started_at, completed_at)
VALUES (?, ?, 'skipped', ?, ?, ?)`,
		source, fileSHA256, msg, now, now)
	if err != nil {
		return ImportRun{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return ImportRun{}, err
	}
	return ImportRun{
		ID:            id,
		Source:        source,
		FileSHA256:    fileSHA256,
		Status:        "skipped",
		DuplicateFile: true,
		ErrorMessage:  msg,
		StartedAt:     now,
		CompletedAt:   now,
	}, nil
}

func (s *Store) StartImportRun(source, fileSHA256 string) (int64, error) {
	res, err := s.DB.Exec(`
INSERT INTO import_runs (source, file_sha256, status, started_at)
VALUES (?, ?, 'running', ?)`,
		source, fileSHA256, time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) FailImportRun(runID int64, errMsg string) error {
	_, err := s.DB.Exec(`
UPDATE import_runs
SET status = 'failed',
    error_message = ?,
    completed_at = ?
WHERE id = ?`,
		errMsg, time.Now().UTC().Format(time.RFC3339Nano), runID)
	return err
}

// ApplyImportBatch loads validated rows into a temp staging table inside one
// transaction, performs a set-based upsert, appends change-only price history,
// deactivates stale SKUs unless the drop-rate guard triggers, and records any
// row-level errors.
func (s *Store) ApplyImportBatch(
	runID int64,
	source, fileSHA256 string,
	products []Product,
	rowErrors []ImportError,
	maxDropRatio float64,
) (ImportRun, error) {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	tx, err := s.DB.Begin()
	if err != nil {
		return ImportRun{}, err
	}
	defer tx.Rollback()

	var prevActive int
	if err := tx.QueryRow(
		`SELECT COUNT(*) FROM products WHERE source = ? AND active = 1`,
		source,
	).Scan(&prevActive); err != nil {
		return ImportRun{}, err
	}

	if _, err := tx.Exec(`
CREATE TEMP TABLE IF NOT EXISTS _staging_products (
 source TEXT NOT NULL,
 external_id TEXT NOT NULL,
 brand TEXT NOT NULL,
 title TEXT NOT NULL,
 model TEXT NOT NULL,
 variant TEXT NOT NULL,
 gtin TEXT NOT NULL,
 mpn TEXT NOT NULL,
 currency TEXT NOT NULL,
 price_cents INTEGER NOT NULL,
 product_url TEXT NOT NULL,
 PRIMARY KEY (source, external_id)
);
DELETE FROM _staging_products;`); err != nil {
		return ImportRun{}, err
	}

	stmt, err := tx.Prepare(`
INSERT INTO _staging_products (
 source, external_id, brand, title, model, variant,
 gtin, mpn, currency, price_cents, product_url
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(source, external_id) DO UPDATE SET
 brand = excluded.brand,
 title = excluded.title,
 model = excluded.model,
 variant = excluded.variant,
 gtin = excluded.gtin,
 mpn = excluded.mpn,
 currency = excluded.currency,
 price_cents = excluded.price_cents,
 product_url = excluded.product_url`)
	if err != nil {
		return ImportRun{}, err
	}
	for _, p := range products {
		if _, err := stmt.Exec(
			p.Source, p.ExternalID, p.Brand, p.Title, p.Model,
			p.Variant, p.GTIN, p.MPN, p.Currency, p.PriceCents, p.ProductURL,
		); err != nil {
			_ = stmt.Close()
			return ImportRun{}, err
		}
	}
	if err := stmt.Close(); err != nil {
		return ImportRun{}, err
	}

	var imported int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM _staging_products`).Scan(&imported); err != nil {
		return ImportRun{}, err
	}

	if _, err := tx.Exec(`
INSERT INTO products (
 source, external_id, brand, title, model, variant,
 gtin, mpn, currency, price_cents, product_url,
 active, last_seen_run_id, updated_at
)
SELECT
 source, external_id, brand, title, model, variant,
 gtin, mpn, currency, price_cents, product_url,
 1, ?, ?
FROM _staging_products
WHERE true
ON CONFLICT(source, external_id) DO UPDATE SET
 brand = excluded.brand,
 title = excluded.title,
 model = excluded.model,
 variant = excluded.variant,
 gtin = excluded.gtin,
 mpn = excluded.mpn,
 currency = excluded.currency,
 price_cents = excluded.price_cents,
 product_url = excluded.product_url,
 active = 1,
 last_seen_run_id = excluded.last_seen_run_id,
 updated_at = excluded.updated_at`, runID, now); err != nil {
		return ImportRun{}, err
	}

	phRes, err := tx.Exec(`
WITH batch_products AS (
 SELECT p.id, p.price_cents, p.currency
 FROM products p
 JOIN _staging_products s
   ON s.source = p.source AND s.external_id = p.external_id
),
latest_ids AS (
 SELECT ph.product_id, MAX(ph.id) AS max_id
 FROM price_history ph
 JOIN batch_products bp ON bp.id = ph.product_id
 GROUP BY ph.product_id
),
latest_prices AS (
 SELECT ph.product_id, ph.price_cents, ph.currency
 FROM price_history ph
 JOIN latest_ids l ON l.max_id = ph.id
)
INSERT INTO price_history (product_id, price_cents, currency, observed_at, import_run_id)
SELECT bp.id, bp.price_cents, bp.currency, ?, ?
FROM batch_products bp
LEFT JOIN latest_prices lp ON lp.product_id = bp.id
WHERE lp.product_id IS NULL
   OR lp.price_cents <> bp.price_cents
   OR lp.currency <> bp.currency`, now, runID)
	if err != nil {
		return ImportRun{}, err
	}
	priceChanges64, _ := phRes.RowsAffected()
	priceChanges := int(priceChanges64)

	deactivated := 0
	dropGuardHit := false
	errMsg := ""
	if prevActive > 0 && imported > 0 && len(rowErrors) == 0 {
		var missing int
		if err := tx.QueryRow(`
SELECT COUNT(*) FROM products
WHERE source = ? AND active = 1 AND COALESCE(last_seen_run_id, 0) <> ?`,
			source, runID).Scan(&missing); err != nil {
			return ImportRun{}, err
		}
		if missing > 0 {
			ratio := float64(missing) / float64(prevActive)
			if maxDropRatio > 0 && ratio > maxDropRatio {
				dropGuardHit = true
				errMsg = fmt.Sprintf(
					"drop guard triggered: %d of %d active products (%.1f%%) missing; skipped deactivation",
					missing, prevActive, ratio*100,
				)
			} else {
				res, err := tx.Exec(`
UPDATE products
SET active = 0, updated_at = ?
WHERE source = ? AND active = 1 AND COALESCE(last_seen_run_id, 0) <> ?`,
					now, source, runID)
				if err != nil {
					return ImportRun{}, err
				}
				affected, _ := res.RowsAffected()
				deactivated = int(affected)
			}
		}
	}

	if len(rowErrors) > 0 {
		errStmt, err := tx.Prepare(`
INSERT INTO import_run_errors (run_id, row_number, external_id, reason)
VALUES (?, ?, ?, ?)`)
		if err != nil {
			return ImportRun{}, err
		}
		limit := len(rowErrors)
		if limit > 1000 {
			limit = 1000
		}
		for _, re := range rowErrors[:limit] {
			if _, err := errStmt.Exec(runID, re.RowNumber, re.ExternalID, re.Reason); err != nil {
				_ = errStmt.Close()
				return ImportRun{}, err
			}
		}
		if err := errStmt.Close(); err != nil {
			return ImportRun{}, err
		}
	}

	dropGuardInt := 0
	if dropGuardHit {
		dropGuardInt = 1
	}
	if _, err := tx.Exec(`
UPDATE import_runs
SET status = 'succeeded',
    imported = ?,
    price_changes = ?,
    failed = ?,
    deactivated = ?,
    drop_guard_hit = ?,
    error_message = ?,
    completed_at = ?
WHERE id = ?`,
		imported, priceChanges, len(rowErrors), deactivated, dropGuardInt, errMsg, now, runID); err != nil {
		return ImportRun{}, err
	}

	var startedAt string
	if err := tx.QueryRow(`SELECT started_at FROM import_runs WHERE id = ?`, runID).Scan(&startedAt); err != nil {
		return ImportRun{}, err
	}

	if err := tx.Commit(); err != nil {
		return ImportRun{}, err
	}

	return ImportRun{
		ID:           runID,
		Source:       source,
		FileSHA256:   fileSHA256,
		Status:       "succeeded",
		Imported:     imported,
		PriceChanges: priceChanges,
		Failed:       len(rowErrors),
		Deactivated:  deactivated,
		DropGuardHit: dropGuardHit,
		ErrorMessage: errMsg,
		StartedAt:    startedAt,
		CompletedAt:  now,
	}, nil
}

func (s *Store) ListImportRuns(limit int) ([]ImportRun, error) {
	if limit < 1 || limit > 100 {
		limit = 25
	}
	rows, err := s.DB.Query(`
SELECT id, source, file_sha256, status, imported, price_changes, failed,
       deactivated, drop_guard_hit, error_message, started_at, completed_at
FROM import_runs
ORDER BY id DESC
LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	runs := make([]ImportRun, 0)
	for rows.Next() {
		var r ImportRun
		var dropGuardInt int
		if err := rows.Scan(
			&r.ID, &r.Source, &r.FileSHA256, &r.Status,
			&r.Imported, &r.PriceChanges, &r.Failed, &r.Deactivated,
			&dropGuardInt, &r.ErrorMessage, &r.StartedAt, &r.CompletedAt,
		); err != nil {
			return nil, err
		}
		r.DropGuardHit = dropGuardInt != 0
		r.DuplicateFile = r.Status == "skipped"
		runs = append(runs, r)
	}
	return runs, rows.Err()
}

func (s *Store) ImportRunErrors(runID int64) ([]ImportError, error) {
	var exists int
	if err := s.DB.QueryRow(`SELECT 1 FROM import_runs WHERE id = ?`, runID).Scan(&exists); err != nil {
		return nil, err
	}

	rows, err := s.DB.Query(`
SELECT row_number, external_id, reason
FROM import_run_errors
WHERE run_id = ?
ORDER BY row_number ASC, id ASC`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	errs := make([]ImportError, 0)
	for rows.Next() {
		var e ImportError
		if err := rows.Scan(&e.RowNumber, &e.ExternalID, &e.Reason); err != nil {
			return nil, err
		}
		errs = append(errs, e)
	}
	return errs, rows.Err()
}

const productColumns = `id, external_id, source, brand, title, model, variant,
       gtin, mpn, currency, price_cents, product_url, active, updated_at`

func scanProducts(rows *sql.Rows) ([]Product, error) {
	result := make([]Product, 0)
	for rows.Next() {
		var p Product
		var activeInt int
		if err := rows.Scan(
			&p.ID, &p.ExternalID, &p.Source, &p.Brand, &p.Title,
			&p.Model, &p.Variant, &p.GTIN, &p.MPN, &p.Currency,
			&p.PriceCents, &p.ProductURL, &activeInt, &p.UpdatedAt,
		); err != nil {
			return nil, err
		}
		p.Active = activeInt != 0
		result = append(result, p)
	}
	return result, rows.Err()
}

func buildFTSQuery(q string) string {
	tokens := strings.Fields(matcher.Normalize(q))
	if len(tokens) == 0 {
		return ""
	}
	parts := make([]string, len(tokens))
	for i, tok := range tokens {
		parts[i] = `"` + tok + `"*`
	}
	return strings.Join(parts, " ")
}

func (s *Store) Search(q string, limit int) ([]Product, error) {
	if limit < 1 || limit > 100 {
		limit = 25
	}
	q = strings.TrimSpace(q)
	if q == "" {
		rows, err := s.DB.Query(`
SELECT `+productColumns+`
FROM products
WHERE active = 1
ORDER BY currency, price_cents ASC
LIMIT ?`, limit)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		return scanProducts(rows)
	}

	normGTIN := matcher.NormalizeGTIN(q)
	ftsQuery := buildFTSQuery(q)
	if normGTIN == "" && ftsQuery == "" {
		return make([]Product, 0), nil
	}

	if ftsQuery == "" {
		rows, err := s.DB.Query(`
SELECT `+productColumns+`
FROM products
WHERE active = 1 AND gtin <> '' AND gtin = ?
ORDER BY currency, price_cents ASC
LIMIT ?`, normGTIN, limit)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		return scanProducts(rows)
	}

	rows, err := s.DB.Query(`
SELECT `+productColumns+`
FROM products
WHERE active = 1
  AND (
    (gtin <> '' AND gtin = ?)
    OR id IN (SELECT rowid FROM products_fts WHERE products_fts MATCH ?)
  )
ORDER BY currency, price_cents ASC
LIMIT ?`, normGTIN, ftsQuery, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanProducts(rows)
}

// All returns up to limit active products in id order (default and cap: 100000).
func (s *Store) All(limit int) ([]Product, error) {
	if limit < 1 || limit > 100000 {
		limit = 100000
	}
	rows, err := s.DB.Query(`
SELECT `+productColumns+`
FROM products
WHERE active = 1
ORDER BY id
LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanProducts(rows)
}

type PricePoint struct {
	PriceCents int64  `json:"price_cents"`
	Currency   string `json:"currency"`
	ObservedAt string `json:"observed_at"`
}

// History returns every recorded price for a product, oldest first.
// It returns sql.ErrNoRows when the product does not exist.
func (s *Store) History(productID int64) ([]PricePoint, error) {
	var exists int
	if err := s.DB.QueryRow(
		`SELECT 1 FROM products WHERE id=?`, productID,
	).Scan(&exists); err != nil {
		return nil, err
	}

	// Ordered by id, not observed_at: RFC3339Nano strings do not sort
	// correctly as text when the fractional part has different lengths.
	rows, err := s.DB.Query(`
SELECT price_cents, currency, observed_at
FROM price_history WHERE product_id=? ORDER BY id`, productID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	points := make([]PricePoint, 0)
	for rows.Next() {
		var p PricePoint
		if err := rows.Scan(&p.PriceCents, &p.Currency, &p.ObservedAt); err != nil {
			return nil, err
		}
		points = append(points, p)
	}
	return points, rows.Err()
}

func (s *Store) Count() (int64, error) {
	var count int64
	err := s.DB.QueryRow(`SELECT COUNT(*) FROM products WHERE active = 1`).Scan(&count)
	return count, err
}

func (s *Store) Health() error {
	if s.DB == nil {
		return fmt.Errorf("database unavailable")
	}
	return s.DB.Ping()
}

func (s *Store) Close() error {
	return s.DB.Close()
}
