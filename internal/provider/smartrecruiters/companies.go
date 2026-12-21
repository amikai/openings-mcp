package smartrecruiters

import (
	_ "embed"
	"fmt"

	"github.com/amikai/openings-mcp/internal/provider/roster"
)

//go:embed companies.yaml
var companiesYAML []byte

// RosterCompany is a confirmed organization hosting a public SmartRecruiters
// career site, drawn from a curated list
// (internal/provider/smartrecruiters/companies.yaml). Every entry was
// discovered live off the public cross-company feed
// (jobs.smartrecruiters.com/sr-jobs/search) and verified against the
// per-company Posting API — HTTP 200 with totalFound > 0 and a matching
// company name. Named RosterCompany, not Company, because the generated
// Company schema type already names the postings' {identifier, name}
// object.
// CompanyIdentifier is the identifier the API takes as its
// companyIdentifier path parameter, e.g. "Equinox" for
// api.smartrecruiters.com/v1/companies/Equinox/postings.
type RosterCompany struct {
	Name              string `yaml:"company" json:"company"`
	CompanyIdentifier string `yaml:"company_identifier" json:"company_identifier"`
}

// CareersURL returns the company's human-facing career site, e.g.
// https://jobs.smartrecruiters.com/Equinox. API calls instead pass
// CompanyIdentifier directly as the companyIdentifier parameter.
func (c RosterCompany) CareersURL() string {
	return fmt.Sprintf("https://jobs.smartrecruiters.com/%s", c.CompanyIdentifier)
}

var (
	// Companies holds every confirmed SmartRecruiters company, sorted by
	// company name.
	Companies = roster.MustLoad("smartrecruiters", companiesYAML, func(c RosterCompany) string { return c.Name })
	// CompaniesByIdentifier looks up a confirmed company by companyIdentifier.
	// Keys are lowercased, so callers must lowercase their input before
	// indexing.
	CompaniesByIdentifier = buildIdentifierIndex(Companies)
)

// buildIdentifierIndex keeps the first row on a duplicate companyIdentifier,
// so a data bug in companies.yaml degrades to "one entry ignored" rather
// than an unpredictable pick between rows.
func buildIdentifierIndex(cs []RosterCompany) map[string]RosterCompany {
	return roster.Index(cs, func(c RosterCompany) string { return c.CompanyIdentifier })
}
