package workday

import (
	_ "embed"
	"fmt"

	"github.com/amikai/openings-mcp/internal/provider/roster"
)

//go:embed companies.yaml
var companiesYAML []byte

// Company is a confirmed Workday CXS tenant for a public company, drawn from
// a curated S&P 500 list (internal/provider/workday/companies.yaml). It's
// keyed by tenant slug (e.g. "3m", "att") rather than display name — tenant
// slugs are unique*, lowercase, and punctuation-free, unlike display names
// such as "AT&T" or "Workday, Inc.".
//
// *Two harmless exceptions share a tenant across two rows with an identical
// instance/site (Fox Corporation's two share classes under "fox", News
// Corp's two share classes under "dowjones") — both rows resolve to the same
// BaseURL. Lookups keep the first row so the display name matches the one
// rosters advertise.
type Company struct {
	Name     string `yaml:"company" json:"company"`
	Tenant   string `yaml:"tenant" json:"tenant"`
	Instance string `yaml:"instance" json:"instance"`
	Site     string `yaml:"site" json:"site"`
}

// BaseURL builds this company's Workday CXS base URL, e.g.
// https://3m.wd1.myworkdayjobs.com/wday/cxs/3m/Search — the same
// {tenant}.{instance}.myworkdayjobs.com/wday/cxs/{tenant}/{site} shape
// documented on PublicSiteURL in path.go.
func (c Company) BaseURL() string {
	return fmt.Sprintf("https://%s.%s.myworkdayjobs.com/wday/cxs/%s/%s", c.Tenant, c.Instance, c.Tenant, c.Site)
}

// CareersURL returns the company's human-facing career site, e.g.
// https://3m.wd1.myworkdayjobs.com/en-US/3M. The locale segment is
// mandatory here, unlike BaseURL: [ParseCareersURL] rejects a bare
// two-letter site path as a locale-only path with no site (see
// careers_url.go), which a locale-less URL would trip for a site as short
// as Johnson & Johnson's "JJ".
func (c Company) CareersURL() string {
	return fmt.Sprintf("https://%s.%s.myworkdayjobs.com/en-US/%s", c.Tenant, c.Instance, c.Site)
}

var (
	// Companies holds every confirmed Workday tenant, sorted by company name.
	Companies = roster.MustLoad("workday", companiesYAML, func(c Company) string { return c.Name })
	// CompaniesByTenant looks up a confirmed tenant by slug. Keys are
	// lowercased, so callers must lowercase their input before indexing.
	CompaniesByTenant = buildTenantIndex(Companies)
)

// buildTenantIndex keeps the first row on a duplicate tenant (the fox and
// dowjones share-class rows).
func buildTenantIndex(cs []Company) map[string]Company {
	return roster.Index(cs, func(c Company) string { return c.Tenant })
}
