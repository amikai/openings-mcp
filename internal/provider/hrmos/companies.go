package hrmos

import (
	_ "embed"
	"fmt"

	"github.com/amikai/openings-mcp/internal/provider/roster"
)

//go:embed companies.yaml
var companiesYAML []byte

// RosterCompany is a confirmed organization hosting a public HRMOS 採用
// tenant, drawn from a curated list (internal/provider/hrmos/companies.yaml).
// Every entry was verified live: /pages/{slug}/jobs returns HTTP 200 with
// jobs present and a matching company name (see cmd/verify-companies).
type RosterCompany struct {
	Name string `yaml:"company" json:"company"`
	Slug string `yaml:"slug" json:"slug"`
}

// CareersURL returns the company's human-facing jobs page, e.g.
// https://hrmos.co/pages/moneyforward/jobs.
func (c RosterCompany) CareersURL() string {
	return fmt.Sprintf("https://hrmos.co/pages/%s/jobs", c.Slug)
}

var (
	Companies = roster.MustLoad("hrmos", companiesYAML, func(c RosterCompany) string { return c.Name })
	// CompaniesBySlug looks up a confirmed company by slug. Keys are
	// lowercased, so callers must lowercase their input before indexing.
	CompaniesBySlug = buildSlugIndex(Companies)
)

// buildSlugIndex keeps the first row on a duplicate slug, so a data bug in
// companies.yaml degrades to "one entry ignored" rather than an
// unpredictable pick between rows.
func buildSlugIndex(cs []RosterCompany) map[string]RosterCompany {
	return roster.Index(cs, func(c RosterCompany) string { return c.Slug })
}
