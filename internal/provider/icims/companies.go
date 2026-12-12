package icims

import (
	_ "embed"
	"fmt"

	"github.com/amikai/openings-mcp/internal/provider/roster"
)

//go:embed companies.yaml
var companiesYAML []byte

// Company is a confirmed organization with a public iCIMS career portal.
// Host is the portal hostname (e.g. "careers-peraton.icims.com").
// Every curated entry was verified against /jobs/search?ss=1&pr=0&in_iframe=1:
// HTTP 200 and at least one iCIMS_JobCardItem.
type Company struct {
	Name string `yaml:"company" json:"company"`
	Host string `yaml:"host" json:"host"`
}

// CareersURL returns the company's human-facing job search page.
func (c Company) CareersURL() string {
	return fmt.Sprintf("https://%s/jobs/search?ss=1", c.Host)
}

var (
	companySpec = roster.Spec[Company]{
		Name:       func(c Company) string { return c.Name },
		Key:        func(c Company) string { return c.Host },
		KeyLabel:   "host",
		UniqueName: true,
		Validate:   func(c *Company) error { return roster.ValidateHost(c.Name, c.Host, ".icims.com") },
	}
	// Companies holds every confirmed iCIMS career portal, sorted by company name.
	Companies = roster.MustLoadWith("icims", companiesYAML, companySpec)
	// CompaniesByHost looks up a confirmed company by lowercase host.
	CompaniesByHost = roster.Index(Companies, func(c Company) string { return c.Host })
)

func loadCompanies(data []byte) ([]Company, error) { return roster.Load(data, companySpec) }
