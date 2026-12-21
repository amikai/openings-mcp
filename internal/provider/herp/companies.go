package herp

import (
	"embed"
	"net/http"
	"net/http/httptest"

	"github.com/amikai/openings-mcp/internal/provider/mockhttp"
	"github.com/amikai/openings-mcp/internal/provider/roster"
)

const (
	// MockSlug is the live company whose board is captured in
	// testdata/company_rsp.json. It was picked for its field spread: full-remote,
	// hybrid, and remote-less postings; two prefectures; postings with and
	// without a city; and several job-role parents.
	MockSlug = "notainc"
	// MockSparseSlug is the company captured in testdata/company_sparse_rsp.json,
	// which carries a posting with no structured location, no free-text location,
	// and no remote type. It is deliberately absent from companies.yaml so ATS
	// tests can also exercise a URL-resolved company outside the curated roster.
	MockSparseSlug = "resmahr"
	// MockMediaOptOutSlug is the company captured in
	// testdata/company_media_optout_rsp.json, whose
	// companyIsApplicationEnabled is false: its HERP Career media pages render
	// without an apply action even though its postings are open and its HERP
	// Hire career pages still accept applications.
	MockMediaOptOutSlug = "unifa"
	// MockOutsideFounderSlug is the company captured in
	// testdata/company_outside_founder_rsp.json. One of its directors carries
	// isFounder for a previous company with isInside false, which is the shape
	// that makes a naive founder check misattribute the founding.
	MockOutsideFounderSlug = "kaminashi"
	// MockUnknownSlug is a slug the mock server 404s, replaying the upstream's
	// message-less error body.
	MockUnknownSlug = "this-company-does-not-exist-xyz"
)

//go:embed companies.yaml
var companiesYAML []byte

//go:embed testdata/*.json
var mockFS embed.FS

func fixture(name string) []byte {
	b, _ := mockFS.ReadFile("testdata/" + name)
	return b
}

// Company is a confirmed organization listed on HERP Career. Slug is the
// path segment in herp.careers/careers/companies/{slug} and the provider's
// tenant key. Name is the company's own legal name, exactly as HERP Career
// renders it. Every curated entry was verified against
// /careers/api/v1/companies/{slug}: HTTP 200, a matching companyName, and a
// non-empty jobs array.
type Company struct {
	Name string `yaml:"company" json:"company"`
	Slug string `yaml:"slug" json:"slug"`
}

func (c Company) CareersURL() string { return "https://herp.careers/careers/companies/" + c.Slug }

var (
	Companies = roster.MustLoadWith("herp", companiesYAML, roster.Spec[Company]{
		Name:       func(c Company) string { return c.Name },
		Key:        func(c Company) string { return c.Slug },
		KeyLabel:   "slug",
		UniqueName: true,
		Validate:   func(c *Company) error { return roster.ValidateSlug(c.Name, c.Slug) },
	})
	CompaniesBySlug = roster.Index(Companies, func(c Company) string { return c.Slug })
)

// NewMockServer returns a fixture-replaying HERP Career API. The caller owns
// the server and must close it.
func NewMockServer() *httptest.Server {
	j := func(f string) http.HandlerFunc { return mockhttp.JSONUTF8(fixture(f)) }
	return mockhttp.Server(map[string]http.HandlerFunc{
		"/careers/api/v1/companies/" + MockSlug:               j("company_rsp.json"),
		"/careers/api/v1/companies/" + MockSparseSlug:         j("company_sparse_rsp.json"),
		"/careers/api/v1/companies/" + MockMediaOptOutSlug:    j("company_media_optout_rsp.json"),
		"/careers/api/v1/companies/" + MockOutsideFounderSlug: j("company_outside_founder_rsp.json"),
		"/careers/api/v1/jobs":                                j("jobs_rsp.json"),
		"/careers/api/v1/companies/": mockhttp.JSONUTF8Status(
			http.StatusNotFound,
			fixture("company_not_found_rsp.json"),
		),
		"/": mockhttp.Status(http.StatusNotFound),
	})
}
