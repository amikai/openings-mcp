package teamtailor

import (
	_ "embed"
	"fmt"

	"github.com/amikai/openings-mcp/internal/provider/roster"
)

//go:embed companies.yaml
var companiesYAML []byte

// Company is a confirmed organization with a public Teamtailor career site.
// Host is the career site's lowercase hostname and the provider's tenant key.
// Every curated entry was verified against /jobs.json: HTTP 200, a non-empty
// items array, and a feed title matching Name.
type Company struct {
	Name string `yaml:"company" json:"company"`
	Host string `yaml:"host" json:"host"`
}

// CareersURL returns the company's human-facing Teamtailor jobs page, e.g.
// "https://career.teamtailor.com/jobs".
func (c Company) CareersURL() string {
	return fmt.Sprintf("https://%s/jobs", c.Host)
}

var (
	companySpec = roster.Spec[Company]{
		Name:       func(c Company) string { return c.Name },
		Key:        func(c Company) string { return c.Host },
		KeyLabel:   "host",
		UniqueName: true,
		Validate:   func(c *Company) error { return roster.ValidateHost(c.Name, c.Host, "") },
	}
	// Companies holds every confirmed Teamtailor career site, sorted by company
	// name.
	Companies = roster.MustLoadWith("teamtailor", companiesYAML, companySpec)
	// CompaniesByHost looks up a confirmed company by lowercase career-site host.
	CompaniesByHost = roster.Index(Companies, func(c Company) string { return c.Host })
)

func loadCompanies(data []byte) ([]Company, error) { return roster.Load(data, companySpec) }
