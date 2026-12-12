package recruitee

import (
	_ "embed"
	"fmt"

	"github.com/amikai/openings-mcp/internal/provider/roster"
)

//go:embed companies.yaml
var companiesYAML []byte

// Company is a confirmed organization with a public Recruitee career site.
// Slug is the career site's subdomain and the provider's tenant key.
// Every curated entry was verified against /api/offers: HTTP 200, and a non-empty
// offers array.
type Company struct {
	Name string `yaml:"company" json:"company"`
	Slug string `yaml:"slug" json:"slug"`
}

// CareersURL returns the company's human-facing Recruitee jobs page, e.g.
// "https://mous.recruitee.com".
func (c Company) CareersURL() string {
	return fmt.Sprintf("https://%s.recruitee.com", c.Slug)
}

var (
	// Companies holds every confirmed Recruitee career site, sorted by company
	// name.
	Companies = roster.MustLoadWith("recruitee", companiesYAML, roster.Spec[Company]{
		Name:       func(c Company) string { return c.Name },
		Key:        func(c Company) string { return c.Slug },
		KeyLabel:   "slug",
		UniqueName: true,
		Validate:   func(c *Company) error { return roster.ValidateSubdomain(c.Name, c.Slug, "recruitee.com") },
	})
	// CompaniesBySlug looks up a confirmed company by lowercase career-site slug.
	CompaniesBySlug = roster.Index(Companies, func(c Company) string { return c.Slug })
)
