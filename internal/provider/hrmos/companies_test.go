package hrmos

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCompanies(t *testing.T) {
	idx := buildSlugIndex([]RosterCompany{
		{Name: "Acme Inc (old listing)", Slug: "acme"},
		{Name: "Acme Inc (new listing)", Slug: "acme"},
	})
	assert.Equal(t, "Acme Inc (old listing)", idx["acme"].Name)

	require.NotEmpty(t, Companies)
	seen := make(map[string]string)
	for _, c := range Companies {
		assert.NotEmpty(t, c.Slug, "company %q missing slug", c.Name)
		assert.NotEmpty(t, c.Name, "slug %q missing company name", c.Slug)
		slug := strings.ToLower(c.Slug)
		if prev, ok := seen[slug]; ok {
			t.Errorf("duplicate slug %q: %q and %q", c.Slug, prev, c.Name)
		}
		seen[slug] = c.Name
	}

	c := RosterCompany{Name: "株式会社マネーフォワード", Slug: "moneyforward"}
	assert.Equal(t, "https://hrmos.co/pages/moneyforward/jobs", c.CareersURL())
}
