// Package lever provides a Lever postings API client and curated site roster.
package lever

import (
	"embed"
	"net/http"
	"net/http/httptest"

	"github.com/amikai/openings-mcp/internal/provider/mockhttp"
	"github.com/amikai/openings-mcp/internal/provider/roster"
)

// MockNotFoundSite and MockNotFoundPostingID trigger the mock server's
// error path so tests can exercise non-200 handling: listing
// MockNotFoundSite's postings or requesting MockNotFoundPostingID's detail
// returns a 404 with the same JSON error body the real API sends for an
// unknown site or posting.
const (
	MockNotFoundSite      = "mock-404-site"
	MockNotFoundPostingID = "mock-404-posting"
)

//go:embed companies.yaml
var companiesYAML []byte

//go:embed testdata/*.json
var mockFS embed.FS

func fixture(name string) []byte {
	b, _ := mockFS.ReadFile("testdata/" + name)
	return b
}

// Company is a confirmed Lever tenant from the curated
// internal/provider/lever/companies.yaml. Site is the slug that namespaces
// the company's postings, e.g. "leverdemo" for jobs.lever.co/leverdemo —
// slugs are unique and lowercase, unlike display names. Every entry was
// verified to return a non-empty postings array from the global instance
// (api.lever.co) at collection time.
type Company struct {
	Name string `yaml:"company" json:"company"`
	Site string `yaml:"site" json:"site"`
}

// CareersURL returns the company's human-facing job board page, e.g.
// https://jobs.lever.co/leverdemo. API calls instead pass Site directly.
func (c Company) CareersURL() string {
	return "https://jobs.lever.co/" + c.Site
}

var (
	// Companies holds every confirmed Lever tenant, sorted by company name.
	Companies = roster.MustLoad("lever", companiesYAML, func(c Company) string { return c.Name })
	// CompaniesBySite looks up a confirmed tenant by site slug. Keys are
	// lowercase slugs as they appear in companies.yaml.
	CompaniesBySite = roster.IndexExact(Companies, func(c Company) string { return c.Site })
)

// NewMockServer returns an httptest.Server that mimics the Lever Postings
// API with canned leverdemo fixture responses, so tests never hit the real
// site. The caller owns the server and must Close it.
func NewMockServer() *httptest.Server {
	notFound := []byte(`{"ok":false,"error":"Document not found"}`)
	serve := func(param, nf, file string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.PathValue(param) == nf {
				mockhttp.WriteJSON(w, http.StatusNotFound, notFound)
				return
			}
			mockhttp.WriteJSON(w, http.StatusOK, fixture(file))
		}
	}
	return mockhttp.Server(map[string]http.HandlerFunc{
		"/v0/postings/{site}":             serve("site", MockNotFoundSite, "postings_rsp.json"),
		"/v0/postings/{site}/{postingId}": serve("postingId", MockNotFoundPostingID, "posting_detail_rsp.json"),
	})
}
