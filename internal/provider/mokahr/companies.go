package mokahr

import (
	_ "embed"
	"fmt"

	"github.com/amikai/openings-mcp/internal/provider/roster"
)

//go:embed companies.yaml
var companiesYAML []byte

// Company is a confirmed organization hosting a public MokaHR careers site
// (internal/provider/mokahr/companies.yaml). Every entry was verified against
// the live job API — a successful envelope with at least one open posting —
// and its careers-page title checked against the expected company;
// cmd/verify-companies re-verifies the roster.
//
// A tenant can own several careers sites with different job sets, and the one
// a bare /social-recruitment/<org> URL redirects to is not always the largest,
// so an entry names the site as well as the tenant.
type Company struct {
	Name string `yaml:"company" json:"company"`
	Org  string `yaml:"org"     json:"org"`
	Site string `yaml:"site"    json:"site"`
}

// Slug is the company's key across this package and the ATS registry. The
// site id is part of it because a tenant alone does not identify a job set.
func (c Company) Slug() string {
	return c.Org + "/" + c.Site
}

// CareersURL returns the company's human-facing job-listing page.
func (c Company) CareersURL() string {
	return CareersURL(c.Org, c.Site)
}

var (
	// Companies holds every confirmed MokaHR careers site, sorted by company name.
	Companies = roster.MustLoadWith("mokahr", companiesYAML, roster.Spec[Company]{
		Name: func(c Company) string { return c.Name },
		Validate: func(c *Company) error {
			if c.Name == "" || c.Org == "" || c.Site == "" {
				return fmt.Errorf("entry %+v is missing company, org, or site", *c)
			}
			return nil
		},
	})
	// CompaniesBySlug looks up a confirmed company by "<org>/<site>" slug. Keys
	// are lowercased, so callers must lowercase their input before indexing.
	CompaniesBySlug = roster.Index(Companies, func(c Company) string { return c.Slug() })
)
