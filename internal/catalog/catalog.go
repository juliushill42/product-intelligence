package catalog

import (
	"bytes"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"errors"
	"io"
	"strconv"
	"strings"

	"product-intelligence/internal/store"
)

const (
	MaxImportBytes      = 16 << 20
	DefaultMaxDropRatio = 0.30
)

func ImportCSV(reader io.Reader, source string, db *store.Store) (store.ImportRun, error) {
	source = strings.TrimSpace(source)
	if source == "" {
		return store.ImportRun{}, errors.New("source is required")
	}

	payload, err := io.ReadAll(io.LimitReader(reader, MaxImportBytes+1))
	if err != nil {
		return store.ImportRun{}, err
	}
	if len(payload) > MaxImportBytes {
		return store.ImportRun{}, errors.New("CSV payload exceeds 16 MB limit")
	}

	sum := sha256.Sum256(payload)
	fileSHA := hex.EncodeToString(sum[:])

	seen, err := db.HasSucceededImport(source, fileSHA)
	if err != nil {
		return store.ImportRun{}, err
	}
	if seen {
		return db.RecordSkippedImport(source, fileSHA)
	}

	runID, err := db.StartImportRun(source, fileSHA)
	if err != nil {
		return store.ImportRun{}, err
	}

	csvReader := csv.NewReader(bytes.NewReader(payload))
	csvReader.TrimLeadingSpace = true
	csvReader.FieldsPerRecord = -1

	header, err := csvReader.Read()
	if err != nil {
		_ = db.FailImportRun(runID, err.Error())
		return store.ImportRun{}, err
	}
	if len(header) > 0 {
		header[0] = strings.TrimPrefix(header[0], "\ufeff")
	}

	columns := make(map[string]int)
	for i, name := range header {
		columns[strings.ToLower(strings.TrimSpace(name))] = i
	}

	for _, required := range []string{"external_id", "title", "price_cents"} {
		if _, ok := columns[required]; !ok {
			missingErr := errors.New("missing required CSV column: " + required)
			_ = db.FailImportRun(runID, missingErr.Error())
			return store.ImportRun{}, missingErr
		}
	}

	value := func(row []string, key string) string {
		index, ok := columns[key]
		if !ok || index >= len(row) {
			return ""
		}
		return strings.TrimSpace(row[index])
	}

	valid := make([]store.Product, 0)
	rowErrors := make([]store.ImportError, 0)
	rowNum := 1

	for {
		row, readErr := csvReader.Read()
		if readErr == io.EOF {
			break
		}
		rowNum++
		if readErr != nil {
			rowErrors = append(rowErrors, store.ImportError{
				RowNumber: rowNum,
				Reason:    readErr.Error(),
			})
			continue
		}

		extID := value(row, "external_id")
		price, parseErr := strconv.ParseInt(value(row, "price_cents"), 10, 64)
		if parseErr != nil || price < 0 {
			rowErrors = append(rowErrors, store.ImportError{
				RowNumber:  rowNum,
				ExternalID: extID,
				Reason:     "price_cents must be a non-negative integer",
			})
			continue
		}

		product, valErr := store.NormalizeAndValidateProduct(store.Product{
			Source:     source,
			ExternalID: extID,
			Brand:      value(row, "brand"),
			Title:      value(row, "title"),
			Model:      value(row, "model"),
			Variant:    value(row, "variant"),
			GTIN:       value(row, "gtin"),
			MPN:        value(row, "mpn"),
			Currency:   value(row, "currency"),
			PriceCents: price,
			ProductURL: value(row, "product_url"),
		})
		if valErr != nil {
			rowErrors = append(rowErrors, store.ImportError{
				RowNumber:  rowNum,
				ExternalID: extID,
				Reason:     valErr.Error(),
			})
			continue
		}

		valid = append(valid, product)
	}

	run, err := db.ApplyImportBatch(runID, source, fileSHA, valid, rowErrors, DefaultMaxDropRatio)
	if err != nil {
		_ = db.FailImportRun(runID, err.Error())
		return store.ImportRun{}, err
	}
	return run, nil
}
