# product-intelligence

Self-contained Go service for partner product-feed ingestion, deduplication, cross-source product matching, price-change tracking, and import-run monitoring. Runs locally on pure-Go SQLite (`modernc.org/sqlite`, WAL mode, FTS5) using the same staging, upsert, and run-audit architecture designed for Postgres/Supabase.

## Guarantees

- **Database-enforced deduplication:** `UNIQUE(source, external_id)` prevents duplicate partner records. Cross-partner grouping normalizes GTINs (digits only, leading zeros stripped so UPC-A, EAN-13, and GTIN-14 align) and enforces a hard GTIN conflict veto so mismatched barcodes never merge on text similarity.
- **Idempotent re-runs:** Every uploaded CSV is hashed with SHA-256; identical re-deliveries for the same `source` are logged as `status: "skipped"` (`duplicate_file: true`) and no-op cleanly. Validated rows load into a transactional temp staging table (`_staging_products`) before a single set-based `INSERT ... ON CONFLICT DO UPDATE`.
- **Change-only price history:** `price_history` appends a row only on first observation or when `price_cents` or `currency` actually changes, keeping re-runs idempotent and preventing duplicate points.
- **Stale SKU deactivation with drop-rate guard:** Clean runs (zero row errors) soft-deactivate SKUs missing from the latest feed (`active = 0`) unless missing SKUs exceed **30%** of previously active items for that source—in which case `drop_guard_hit` trips and preserves the active catalog against truncated feeds.
- **Run & row-level monitoring:** `import_runs` tracks full run lifecycle (`running`, `succeeded`, `failed`, `skipped`) with counts for `imported`, `price_changes`, `failed`, `deactivated`, and `drop_guard_hit`. `import_run_errors` records per-row `row_number`, `external_id`, and `reason`.
- **Currency isolation:** Cross-source groups compute `lowest_by_currency` per currency and never compare prices across currencies.
- **Indexed search & strict auth:** Active product search uses an external-content FTS5 index (`products_fts` synced via triggers) plus exact normalized GTIN lookup. When `PRODUCT_INTELLIGENCE_TOKEN` is set, `/api/import/csv` enforces strict `Authorization: Bearer <token>` with constant-time comparison.

## Layout

    cmd/server/         HTTP server (127.0.0.1, explicit timeouts, graceful shutdown)
    internal/api/       HTTP handlers, security headers, Bearer auth, local UI
    internal/catalog/   CSV ingestion, SHA-256 skip, staging orchestration, cross-source grouping
    internal/matcher/   GTIN/text normalization, grouping keys, similarity & conflict veto
    internal/store/     SQLite schema, FTS5 triggers, transactional batch upsert, run/error queries
    scripts/verify.sh   Unit tests (with optional -race) and go vet
    tests/              Sample partner CSV feeds

## Endpoints

| Method | Path | Description |
| :--- | :--- | :--- |
| `GET` | `/` | Local HTML control panel |
| `GET` | `/health` | Database ping and active product count |
| `GET` | `/api/products?q=&limit=` | FTS5 + normalized GTIN search over active products |
| `GET` | `/api/products/{id}/history` | Recorded price history, oldest first (`404` if missing) |
| `GET` | `/api/groups?min_sources=&limit=` | Same product matched across sources with `lowest_by_currency` |
| `POST` | `/api/import/csv` | Multipart upload (`source`, `file`, max 16 MB) |
| `GET` | `/api/import/runs?limit=` | Recent import runs and statuses |
| `GET` | `/api/import/runs/{id}/errors` | Row-level validation errors for a run |
| `POST` | `/api/match` | Compare two `Identity` payloads (`exact`, `similarity`, `classification`) |

### CSV Columns

- **Required:** `external_id`, `title`, `price_cents` (non-negative integer)
- **Optional:** `brand`, `model`, `variant`, `gtin`, `mpn`, `currency` (3-letter ISO, default `USD`), `product_url`

## Run & Verify

    ./scripts/verify.sh
    go build -trimpath -ldflags="-s -w" -o builds/product-intelligence-server ./cmd/server
    PRODUCT_INTELLIGENCE_DB=data/catalog.db PRODUCT_INTELLIGENCE_PORT=8787 ./builds/product-intelligence-server

### Quick Smoke Check

    curl -fsS -X POST "http://127.0.0.1:8787/api/import/csv" -F "source=partner-a" -F "file=@tests/sample-products.csv"
    curl -fsS "http://127.0.0.1:8787/api/import/runs"
    curl -fsS "http://127.0.0.1:8787/api/products?q=Headphones"
