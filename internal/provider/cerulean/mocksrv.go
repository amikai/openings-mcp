package cerulean

import (
	"embed"
	"net/http"
	"net/http/httptest"
)

//go:embed testdata/*.json
var captured embed.FS

// NewMockServer replays public search and detail responses captured on 2026-12-02.
func NewMockServer() *httptest.Server {
	mux := http.NewServeMux()
	serve := func(w http.ResponseWriter, name string, status int) {
		data, err := captured.ReadFile("testdata/" + name + ".json")
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if _, err := w.Write(data); err != nil {
			return
		}
	}
	mux.HandleFunc("GET /api/search", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("brand") {
		case "unknown-openings-mcp-brand":
			serve(w, "warning", http.StatusOK)
		case "audemars-piguet":
			serve(w, "filtered", http.StatusOK)
		default:
			serve(w, "search", http.StatusOK)
		}
	})
	mux.HandleFunc("GET /api/jobs/{slug}", func(w http.ResponseWriter, r *http.Request) {
		switch r.PathValue("slug") {
		case "audemars-piguet-boutique-technical-advisor-new-york-2026-12-01":
			serve(w, "detail", http.StatusOK)
		case "puig-global-head-of-media-data-barcelona-2026-09-17":
			serve(w, "closed", http.StatusOK)
		default:
			serve(w, "not_found", http.StatusNotFound)
		}
	})
	return httptest.NewServer(mux)
}
