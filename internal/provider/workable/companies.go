// Package workable provides a public job board API client and curated
// company roster for Workable-hosted careers pages (apply.workable.com).
//
// Quirks observed live (2026-07-18):
//
//   - Search is POST /api/v3/accounts/{account}/jobs with a fixed page size of
//     10 and cursor pagination via nextPage → body token. There is no limit.
//   - Location objects frequently ship null region (and empty city) even when
//     country/city are set; the OpenAPI schema marks those fields nullable.
//   - Facet location display is account-inconsistent — present for blueground,
//     absent on zego — so consumers rebuild labels from structured fields.
//   - Cloudflare 403-blocks some client User-Agents (Python-urllib observed);
//     Go's default UA and curl pass.
package workable

import (
	_ "embed"
	"fmt"

	"github.com/amikai/openings-mcp/internal/provider/roster"
)

//go:embed companies.yaml
var companiesYAML []byte

// RosterCompany is a confirmed organization hosting a public Workable careers
// page (internal/provider/workable/companies.yaml). Every entry was verified
// against the live job board API — HTTP 200 with total > 0 and a display name
// matching the account metadata endpoint.
// Account is the subdomain the API takes as its account path parameter, e.g.
// "blueground" for apply.workable.com/api/v3/accounts/blueground/jobs.
type RosterCompany struct {
	Name    string `yaml:"company" json:"company"`
	Account string `yaml:"account" json:"account"`
}

// CareersURL returns the company's human-facing careers page, e.g.
// https://apply.workable.com/blueground/. API calls instead pass Account
// directly as the account parameter.
func (c RosterCompany) CareersURL() string {
	return fmt.Sprintf("https://apply.workable.com/%s/", c.Account)
}

var (
	// Companies holds every confirmed Workable company, sorted by company name.
	Companies = roster.MustLoad("workable", companiesYAML, func(c RosterCompany) string { return c.Name })
	// CompaniesByAccount looks up a confirmed company by account subdomain. Keys
	// are lowercased, so callers must lowercase their input before indexing.
	CompaniesByAccount = buildAccountIndex(Companies)
)

// buildAccountIndex keeps the first row on a duplicate account, so a data bug
// in companies.yaml degrades to "one entry ignored" rather than an
// unpredictable pick between rows.
func buildAccountIndex(cs []RosterCompany) map[string]RosterCompany {
	return roster.Index(cs, func(c RosterCompany) string { return c.Account })
}
