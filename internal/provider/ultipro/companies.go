package ultipro

import (
	_ "embed"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/amikai/openings-mcp/internal/provider/roster"
)

//go:embed companies.yaml
var companiesYAML []byte

var (
	// hostRE matches the two UltiPro hosts observed in live traffic
	// (recruiting.ultipro.com, recruiting2.ultipro.com); an optional trailing
	// digit tolerates further numbered hosts UKG may add.
	hostRE = regexp.MustCompile(`^recruiting\d*\.ultipro\.com$`)

	// boardIDRE matches a lowercase GUID, the observed board-id shape.
	boardIDRE = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
)

// Company is a confirmed UltiPro tenant board. Host varies per tenant
// (recruiting.ultipro.com vs recruiting2.ultipro.com, verified live — see
// companies.yaml), so it is stored explicitly alongside CompanyCode and
// BoardID rather than derived.
type Company struct {
	Name        string `yaml:"company" json:"company"`
	Host        string `yaml:"host" json:"host"`
	CompanyCode string `yaml:"company_code" json:"company_code"`
	BoardID     string `yaml:"board_id" json:"board_id"`
}

// CareersURL returns the company's human-facing job board page, e.g.
// "https://recruiting.ultipro.com/TEC1006TESER/JobBoard/<board-id>/".
func (c Company) CareersURL() string {
	return fmt.Sprintf("https://%s/%s/JobBoard/%s/", c.Host, c.CompanyCode, c.BoardID)
}

// BaseURL returns the board's API base URL, for [NewClient], e.g.
// "https://recruiting.ultipro.com/TEC1006TESER/JobBoard/<board-id>".
func (c Company) BaseURL() string {
	return fmt.Sprintf("https://%s/%s/JobBoard/%s", c.Host, c.CompanyCode, c.BoardID)
}

var (
	companySpec = roster.Spec[Company]{
		Name:       func(c Company) string { return c.Name },
		Key:        func(c Company) string { return c.CompanyCode },
		KeyLabel:   "company_code",
		UniqueName: true,
		Validate: func(c *Company) error {
			switch {
			case strings.TrimSpace(c.Name) == "":
				return errors.New("company name is required")
			case c.Host == "":
				return fmt.Errorf("company %q: host is required", c.Name)
			case !hostRE.MatchString(c.Host):
				return fmt.Errorf("company %q: host %q must match recruiting<N>.ultipro.com", c.Name, c.Host)
			case c.CompanyCode == "":
				return fmt.Errorf("company %q: company_code is required", c.Name)
			case c.BoardID == "":
				return fmt.Errorf("company %q: board_id is required", c.Name)
			case !boardIDRE.MatchString(c.BoardID):
				return fmt.Errorf("company %q: board_id %q must be a lowercase GUID", c.Name, c.BoardID)
			}
			return nil
		},
	}
	// Companies holds every confirmed UltiPro board, sorted by company name.
	Companies = roster.MustLoadWith("ultipro", companiesYAML, companySpec)
	// CompaniesByCode looks up a confirmed company by lowercase company code.
	CompaniesByCode = roster.Index(Companies, func(c Company) string { return c.CompanyCode })
)

func loadCompanies(data []byte) ([]Company, error) { return roster.Load(data, companySpec) }
