package successfactors

import (
	_ "embed"
	"fmt"

	"github.com/amikai/openings-mcp/internal/provider/roster"
)

//go:embed companies.yaml
var companiesYAML []byte

// Company is a confirmed organization with a public SuccessFactors Career
// Site Builder tenant. Host is the career site's own custom domain (e.g.
// "jobs.sap.com") — unlike Greenhouse or Lever, there is no shared host
// across tenants (see openapi.yaml). Every curated entry was verified
// against /search/: HTTP 200 and at least one tr.data-row result.
type Company struct {
	Name string `yaml:"company" json:"company"`
	Host string `yaml:"host" json:"host"`
}

// CareersURL returns the company's human-facing job search page, e.g.
// "https://jobs.sap.com/search/".
func (c Company) CareersURL() string {
	return fmt.Sprintf("https://%s/search/", c.Host)
}

var (
	companySpec = roster.Spec[Company]{
		Name:       func(c Company) string { return c.Name },
		Key:        func(c Company) string { return c.Host },
		KeyLabel:   "host",
		UniqueName: true,
		Validate:   func(c *Company) error { return roster.ValidateHost(c.Name, c.Host, "") },
	}
	// Companies holds every confirmed SuccessFactors career site, sorted by
	// company name.
	Companies = roster.MustLoadWith("successfactors", companiesYAML, companySpec)
	// CompaniesByHost looks up a confirmed company by lowercase career-site host.
	CompaniesByHost = roster.Index(Companies, func(c Company) string { return c.Host })
)

func loadCompanies(data []byte) ([]Company, error) { return roster.Load(data, companySpec) }
