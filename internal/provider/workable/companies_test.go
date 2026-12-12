package workable

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCompanies(t *testing.T) {
	// A duplicate account must resolve to the roster's first row, or search and
	// detail would report different names for one account.
	idx := buildAccountIndex([]RosterCompany{
		{Name: "Acme Inc (old listing)", Account: "acme"},
		{Name: "Acme Inc (new listing)", Account: "acme"},
	})
	assert.Equal(t, "Acme Inc (old listing)", idx["acme"].Name)

	// A duplicate account in companies.yaml (same company added twice under
	// different display names) is a data bug, not something buildAccountIndex
	// should silently paper over.
	seen := make(map[string]string)
	for _, c := range Companies {
		slug := strings.ToLower(c.Account)
		prev, dup := seen[slug]
		assert.Falsef(t, dup, "account %q appears twice: %q and %q", slug, prev, c.Name)
		seen[slug] = c.Name
		assert.Equal(t, seen[slug], CompaniesByAccount[slug].Name)
	}
	require.NotEmpty(t, seen)
}
