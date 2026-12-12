package api

import (
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"product-intelligence/internal/catalog"
	"product-intelligence/internal/matcher"
	"product-intelligence/internal/store"
)

type Server struct {
	Store *store.Store
	// Token, when non-empty, is required as "Authorization: Bearer <token>"
	// on the import endpoint.
	Token string
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/health", s.health)
	mux.HandleFunc("/api/products", s.products)
	mux.HandleFunc("GET /api/products/{id}/history", s.history)
	mux.HandleFunc("GET /api/groups", s.groups)
	mux.HandleFunc("/api/import/csv", s.importCSV)
	mux.HandleFunc("GET /api/import/runs", s.importRuns)
	mux.HandleFunc("GET /api/import/runs/{id}/errors", s.importRunErrors)
	mux.HandleFunc("/api/match", s.match)
	mux.HandleFunc("/", s.home)

	return securityHeaders(mux)
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'unsafe-inline'; style-src 'unsafe-inline'")
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func (s *Server) authorized(r *http.Request) bool {
	if s.Token == "" {
		return true
	}
	got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(s.Token)) == 1
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if err := s.Store.Health(); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "error"})
		return
	}
	count, err := s.Store.Count()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "database query failed"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":   "ok",
		"database": "sqlite",
		"products": count,
	})
}

func (s *Server) products(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	items, err := s.Store.Search(q, limit)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "search failed"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"products": items,
		"count":    len(items),
	})
}

func (s *Server) history(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid product id"})
		return
	}
	points, err := s.Store.History(id)
	if errors.Is(err, sql.ErrNoRows) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "product not found"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "history query failed"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"product_id": id,
		"history":    points,
		"count":      len(points),
	})
}

func (s *Server) groups(w http.ResponseWriter, r *http.Request) {
	minSources, _ := strconv.Atoi(r.URL.Query().Get("min_sources"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit < 1 || limit > 200 {
		limit = 50
	}

	products, err := s.Store.All(0)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "grouping failed"})
		return
	}
	groups := catalog.Groups(products, minSources)
	if len(groups) > limit {
		groups = groups[:limit]
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"groups": groups,
		"count":  len(groups),
	})
}

func (s *Server) importCSV(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.authorized(r) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "missing or invalid token"})
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, catalog.MaxImportBytes)
	if err := r.ParseMultipartForm(2 << 20); err != nil {
		http.Error(w, "upload exceeds 16 MB or is invalid", http.StatusBadRequest)
		return
	}

	source := strings.TrimSpace(r.FormValue("source"))
	if source == "" || len(source) > 128 {
		http.Error(w, "valid source identifier required", http.StatusBadRequest)
		return
	}

	file, _, err := r.FormFile("file")
	if err != nil {
		http.Error(w, "CSV file required", http.StatusBadRequest)
		return
	}
	defer file.Close()

	run, err := catalog.ImportCSV(file, source, s.Store)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, run)
}

func (s *Server) importRuns(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	runs, err := s.Store.ListImportRuns(limit)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to list import runs"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"runs":  runs,
		"count": len(runs),
	})
}

func (s *Server) importRunErrors(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid run id"})
		return
	}
	errs, err := s.Store.ImportRunErrors(id)
	if errors.Is(err, sql.ErrNoRows) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "import run not found"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to fetch run errors"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"run_id": id,
		"errors": errs,
		"count":  len(errs),
	})
}

func (s *Server) match(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)

	var input struct {
		A matcher.Identity `json:"a"`
		B matcher.Identity `json:"b"`
	}

	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}

	score := matcher.Similarity(input.A, input.B)
	classification := "not-a-match"
	if score == 1 {
		classification = "exact"
	} else if score >= 0.8 {
		classification = "candidate"
	} else if score >= 0.5 {
		classification = "possible-match"
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"exact":          matcher.Exact(input.A, input.B),
		"similarity":     score,
		"classification": classification,
	})
}

func (s *Server) home(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>Product Intelligence</title>
<style>
*{box-sizing:border-box}
body{margin:0;background:#10131b;color:#edf1f7;font:16px system-ui;padding:24px}
main{max-width:900px;margin:auto}
h1{font-size:30px}
section{background:#171d29;border:1px solid #30394b;border-radius:14px;padding:18px;margin:16px 0}
input,button{font:inherit;padding:12px;border-radius:9px;border:1px solid #394357;background:#1b2230;color:white;max-width:100%}
button{cursor:pointer;background:#5268db}
pre{white-space:pre-wrap;overflow-wrap:anywhere;color:#b9c7e5}
.status{color:#8de0ad}
</style>
</head>
<body>
<main>
<h1>Product Intelligence</h1>
<p class="status">Local service interface</p>
<section>
<h2>Catalogue search</h2>
<input id="q" placeholder="Search products">
<button onclick="searchProducts()">Search</button>
<pre id="results">Ready.</pre>
</section>
<section>
<h2>CSV ingestion</h2>
<p>Required columns: external_id, title, price_cents.</p>
<p>Optional: brand, model, variant, gtin, mpn, currency, product_url.</p>
<input id="source" placeholder="Retailer/source identifier">
<input id="token" type="password" placeholder="Import token (if set)">
<input id="file" type="file" accept=".csv">
<button onclick="importCSV()">Import</button>
<pre id="import-result"></pre>
</section>
<section>
<h2>Import runs &amp; monitoring</h2>
<button onclick="importRuns()">List runs</button>
<pre id="runs-result"></pre>
</section>
<section>
<h2>Price history</h2>
<input id="hid" placeholder="Product id (from search)">
<button onclick="priceHistory()">Show</button>
<pre id="history-result"></pre>
</section>
<section>
<h2>Same product across sources</h2>
<input id="minsrc" type="number" min="1" value="2">
<button onclick="groups()">Find</button>
<pre id="groups-result"></pre>
</section>
<section>
<h2>Service health</h2>
<button onclick="health()">Check health</button>
<pre id="health-result"></pre>
</section>
</main>
<script>
async function request(url, options) {
 const response = await fetch(url, options);
 const text = await response.text();
 let body;
 try { body = JSON.parse(text); } catch (e) { body = {error: text}; }
 if (!response.ok) throw new Error(body.error || response.statusText);
 return body;
}
async function searchProducts() {
 const out=document.getElementById('results');
 try { out.textContent=JSON.stringify(await request('/api/products?q='+encodeURIComponent(document.getElementById('q').value)),null,2); }
 catch(e) { out.textContent=e.message; }
}
async function importCSV() {
 const out=document.getElementById('import-result');
 const file=document.getElementById('file').files[0];
 if(!file){out.textContent='Select a CSV file.';return;}
 const data=new FormData();
 data.append('source',document.getElementById('source').value);
 data.append('file',file);
 const headers={};
 const token=document.getElementById('token').value;
 if(token){headers['Authorization']='Bearer '+token;}
 try { out.textContent=JSON.stringify(await request('/api/import/csv',{method:'POST',body:data,headers:headers}),null,2); }
 catch(e) { out.textContent=e.message; }
}
async function importRuns() {
 const out=document.getElementById('runs-result');
 try { out.textContent=JSON.stringify(await request('/api/import/runs'),null,2); }
 catch(e) { out.textContent=e.message; }
}
async function priceHistory() {
 const out=document.getElementById('history-result');
 const id=parseInt(document.getElementById('hid').value,10);
 if(!id){out.textContent='Enter a product id from the search results.';return;}
 try { out.textContent=JSON.stringify(await request('/api/products/'+id+'/history'),null,2); }
 catch(e) { out.textContent=e.message; }
}
async function groups() {
 const out=document.getElementById('groups-result');
 const n=document.getElementById('minsrc').value||1;
 try { out.textContent=JSON.stringify(await request('/api/groups?min_sources='+encodeURIComponent(n)),null,2); }
 catch(e) { out.textContent=e.message; }
}
async function health() {
 const out=document.getElementById('health-result');
 try { out.textContent=JSON.stringify(await request('/health'),null,2); }
 catch(e) { out.textContent=e.message; }
}
</script>
</body>
</html>`))
}
