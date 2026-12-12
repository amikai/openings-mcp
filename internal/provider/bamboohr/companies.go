// Package bamboohr provides a public hosted-careers API client and curated
// company roster.
//
// Each customer board lives at https://{subdomain}.bamboohr.com/careers.
// The public surface is a full dump of sparse summaries at /careers/list plus
// a per-job /careers/{id}/detail; there is no server-side search. Quirks
// (302 on unknown tenants, locationType codes, sparse list fields) are
// documented on openapi.yaml.
package bamboohr

import (
	"embed"
	"net/http"
	"net/http/httptest"

	"github.com/amikai/openings-mcp/internal/provider/mockhttp"
	"github.com/amikai/openings-mcp/internal/provider/roster"
)

const (
	// MockSlug is the live tenant whose board is captured in
	// testdata/list_rsp.json (see testdata/list_req.hurl).
	MockSlug = "giatecscientific"
	// MockVarietySlug is the live tenant whose board is captured in
	// testdata/list_variety_rsp.json: all three locationType codes, null
	// location.city rows, and populated atsLocation rows.
	MockVarietySlug = "curtinmaritime"
	// MockNonRosterSlug is deliberately absent from companies.yaml so ATS tests
	// can exercise a URL-resolved BambooHR tenant outside the curated roster.
	MockNonRosterSlug = "somestartup"
	// MockJobID is the job served with every optional detail field populated
	// (testdata/detail_rsp.json, a MockVarietySlug posting).
	MockJobID = "201"
	// MockNullsJobID is the job served with the optional detail fields nulled
	// out (testdata/detail_nulls_rsp.json, a MockSlug posting also present in
	// the list fixture).
	MockNullsJobID = "167"
)

//go:embed companies.yaml
var companiesYAML []byte

//go:embed testdata/*.json
var mockFS embed.FS

func fixture(name string) []byte {
	b, _ := mockFS.ReadFile("testdata/" + name)
	return b
}

// Company is a confirmed organization with a public BambooHR hosted careers
// site. Slug is the site's subdomain and the provider's tenant key. Every
// curated entry was verified against /careers/list (HTTP 200 with a
// non-empty result array) and its careers page's og:site_name checked
// against the expected company name; cmd/verify-companies re-verifies the
// roster.
type Company struct {
	Name string `yaml:"company" json:"company"`
	Slug string `yaml:"slug" json:"slug"`
}

func (c Company) CareersURL() string {
	return "https://" + c.Slug + ".bamboohr.com/careers"
}

// WorkModeLabel translates the API's numeric-string locationType ("0"
// on-site, "1" remote, "2" hybrid; see openapi.yaml) into a display label.
// Unknown or null codes return "".
func WorkModeLabel(locationType string) string { return workModeLabels[locationType] }

var (
	companySpec = roster.Spec[Company]{
		Name:       func(c Company) string { return c.Name },
		Key:        func(c Company) string { return c.Slug },
		KeyLabel:   "slug",
		UniqueName: true,
		Validate:   func(c *Company) error { return roster.ValidateSubdomain(c.Name, c.Slug, "bamboohr.com") },
	}
	Companies       = roster.MustLoadWith("bamboohr", companiesYAML, companySpec)
	CompaniesBySlug = roster.Index(Companies, func(c Company) string { return c.Slug })
	workModeLabels  = map[string]string{
		"0": "On-site",
		"1": "Remote",
		"2": "Hybrid",
	}
)

// NewMockServer returns a fixture-replaying BambooHR careers site for the
// MockSlug tenant. Both fixture details are served so tests can pick either
// variant; unknown job ids get the captured 404 body. The caller owns the
// server and must close it.
func NewMockServer() *httptest.Server { return newTenantServer("list_rsp.json") }

// NewVarietyMockServer returns a fixture-replaying careers site for the
// MockVarietySlug tenant, whose board exercises the list feed's value
// variety.
func NewVarietyMockServer() *httptest.Server { return newTenantServer("list_variety_rsp.json") }

// NewEmptyMockServer returns a fixture-replaying careers site for a tenant
// whose board has no public postings (HTTP 200, totalCount 0).
func NewEmptyMockServer() *httptest.Server { return newTenantServer("list_empty_rsp.json") }

// NewRedirectMockServer replays the unknown-tenant behavior: every path
// 302-redirects to the marketing site instead of returning an error status
// (see testdata/list_unknown_company_req.hurl).
func NewRedirectMockServer() *httptest.Server {
	return httptest.NewServer(mockhttp.Redirect("https://www.bamboohr.com", http.StatusFound))
}

func newTenantServer(listFile string) *httptest.Server {
	return mockhttp.Server(map[string]http.HandlerFunc{
		"/careers/list":                          mockhttp.JSON(fixture(listFile)),
		"/careers/" + MockJobID + "/detail":      mockhttp.JSON(fixture("detail_rsp.json")),
		"/careers/" + MockNullsJobID + "/detail": mockhttp.JSON(fixture("detail_nulls_rsp.json")),
		"/careers/":                              mockhttp.JSONStatus(http.StatusNotFound, fixture("detail_not_found_rsp.json")),
	})
}
