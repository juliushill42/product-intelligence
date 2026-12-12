package api

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"product-intelligence/internal/store"
)

func TestBearerTokenRequiresPrefix(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	handler := (&Server{Store: db, Token: "supersecret"}).Handler()

	cases := []struct {
		name       string
		authHeader string
		wantStatus int
	}{
		{"missing header", "", http.StatusUnauthorized},
		{"raw token without Bearer prefix", "supersecret", http.StatusUnauthorized},
		{"wrong Bearer token", "Bearer wrong", http.StatusUnauthorized},
		{"valid Bearer token passes auth", "Bearer supersecret", http.StatusBadRequest},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/import/csv", nil)
			if tc.authHeader != "" {
				req.Header.Set("Authorization", tc.authHeader)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status=%d want=%d body=%s", rec.Code, tc.wantStatus, rec.Body.String())
			}
		})
	}
}
