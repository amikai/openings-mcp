package smartrecruiters

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCompanies(t *testing.T) {
	// A duplicate companyIdentifier must resolve to the roster's first row, or
	// search and detail would report different names for one identifier.
	idx := buildIdentifierIndex([]RosterCompany{
		{Name: "Acme Inc (old listing)", CompanyIdentifier: "Acme"},
		{Name: "Acme Inc (new listing)", CompanyIdentifier: "Acme"},
	})
	assert.Equal(t, "Acme Inc (old listing)", idx["acme"].Name)

	// companies.yaml was hand-assembled from a live discovery feed, so a
	// duplicate companyIdentifier (same company harvested twice under different
	// display names) is a data bug, not something buildIdentifierIndex should
	// silently paper over.
	seen := make(map[string]string)
	for _, c := range Companies {
		slug := strings.ToLower(c.CompanyIdentifier)
		prev, dup := seen[slug]
		assert.Falsef(t, dup, "duplicate company_identifier %q: %q and %q", c.CompanyIdentifier, prev, c.Name)
		seen[slug] = c.Name
		assert.Equal(t, seen[slug], CompaniesByIdentifier[slug].Name)
	}
	require.NotEmpty(t, seen)
	assert.Equal(t, "https://jobs.smartrecruiters.com/Equinox", RosterCompany{Name: "Equinox", CompanyIdentifier: "Equinox"}.CareersURL())
}
