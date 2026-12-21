package icims

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCompaniesLoaded(t *testing.T) {
	require.NotEmpty(t, Companies)
	for i, c := range Companies {
		assert.NotEmpty(t, c.Name)
		assert.True(t, strings.HasSuffix(c.Host, ".icims.com"))
		assert.Equal(t, strings.ToLower(c.Host), c.Host)
		_, ok := CompaniesByHost[c.Host]
		assert.True(t, ok, "host index missing %q", c.Host)
		if i > 0 {
			// Sorted by name.
			assert.LessOrEqual(t, Companies[i-1].Name, c.Name)
		}
	}
	_, err := loadCompanies([]byte("- company: X\n  host: not-icims.example.com\n"))
	require.ErrorContains(t, err, ".icims.com")
	assert.Equal(t, "https://careers-peraton.icims.com/jobs/search?ss=1", Company{Name: "Peraton", Host: "careers-peraton.icims.com"}.CareersURL())
}
