package oracle

import (
	_ "embed"
	"fmt"
	"strings"

	"github.com/amikai/openings-mcp/internal/provider/roster"
)

//go:embed companies.yaml
var companiesYAML []byte

// Company is a confirmed organization with a public Oracle Recruiting Cloud
// career site. Host is the Fusion API/career hostname (e.g.
// "jpmc.fa.oraclecloud.com"). Site is the public /sites/<site> path segment;
// SiteNumber is the internal finder value from the career-site HTML
// (data-sitenumber), which can differ from Site.
type Company struct {
	Name       string `yaml:"company" json:"company"`
	Host       string `yaml:"host" json:"host"`
	Site       string `yaml:"site" json:"site"`
	SiteNumber string `yaml:"site_number" json:"site_number"`
}

// CareersURL returns the company's human-facing job search page, e.g.
// "https://jpmc.fa.oraclecloud.com/hcmUI/CandidateExperience/en/sites/CX_1/jobs".
func (c Company) CareersURL() string {
	return fmt.Sprintf("https://%s/hcmUI/CandidateExperience/en/sites/%s/jobs", c.Host, c.Site)
}

// APIBaseURL returns the Fusion origin used for Candidate Experience REST calls.
func (c Company) APIBaseURL() string { return "https://" + c.Host }

var (
	companySpec = roster.Spec[Company]{
		Name:       func(c Company) string { return c.Name },
		Key:        func(c Company) string { return companyKey(c.Host, c.SiteNumber) },
		KeyLabel:   "host/site_number",
		UniqueName: true,
		Validate: func(c *Company) error {
			if err := roster.ValidateHost(c.Name, c.Host, ".oraclecloud.com"); err != nil {
				return err
			}
			if strings.TrimSpace(c.Site) == "" {
				return fmt.Errorf("company %q: site is required", c.Name)
			}
			if strings.TrimSpace(c.SiteNumber) == "" {
				return fmt.Errorf("company %q: site_number is required", c.Name)
			}
			return nil
		},
	}
	// Companies holds every confirmed Oracle career site, sorted by company name.
	Companies = roster.MustLoadWith("oracle", companiesYAML, companySpec)
	// CompaniesByKey looks up a confirmed company by "host/site_number" (lowercase host).
	CompaniesByKey = roster.IndexExact(Companies, func(c Company) string { return companyKey(c.Host, c.SiteNumber) })
)

func loadCompanies(data []byte) ([]Company, error) { return roster.Load(data, companySpec) }

func companyKey(host, siteNumber string) string {
	return strings.ToLower(host) + "/" + siteNumber
}
