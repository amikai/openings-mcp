// Package greenhouse provides a Greenhouse Job Board API client and curated board roster.
package greenhouse

import (
	_ "embed"
	"fmt"

	"github.com/amikai/openings-mcp/internal/provider/roster"
)

//go:embed companies.yaml
var companiesYAML []byte

// Company is a confirmed organization hosting a public Greenhouse job
// board, drawn from a curated list (internal/provider/greenhouse/companies.yaml).
// Every entry was verified against the live Job Board API (HTTP 200 with
// a non-empty jobs array); cmd/verify-companies re-verifies the roster.
// BoardToken is the identifier the API takes as its board_token
// path parameter, e.g. "anthropic" for boards-api.greenhouse.io/v1/boards/anthropic/jobs.
type Company struct {
	Name       string `yaml:"company" json:"company"`
	BoardToken string `yaml:"board_token" json:"board_token"`
}

// CareersURL returns the company's human-facing job board page, e.g.
// https://job-boards.greenhouse.io/anthropic. API calls instead pass
// BoardToken directly as the board_token parameter.
func (c Company) CareersURL() string {
	return fmt.Sprintf("https://job-boards.greenhouse.io/%s", c.BoardToken)
}

var (
	Companies = roster.MustLoad("greenhouse", companiesYAML, func(c Company) string { return c.Name })
	// CompaniesByBoardToken looks up a confirmed company by board token. Keys
	// are lowercased, so callers must lowercase their input before indexing.
	CompaniesByBoardToken = roster.Index(Companies, func(c Company) string { return c.BoardToken })
)
