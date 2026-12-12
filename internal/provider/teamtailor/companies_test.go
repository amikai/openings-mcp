package teamtailor

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCompanies(t *testing.T) {
	require.NotEmpty(t, Companies)
	for i, c := range Companies {
		assert.Equal(t, c, CompaniesByHost[c.Host])
		if i > 0 {
			assert.Less(t, Companies[i-1].Name, c.Name)
		}
	}
	assert.Equal(t, "https://career.teamtailor.com/jobs", Company{Name: "Teamtailor", Host: "career.teamtailor.com"}.CareersURL())
}

func TestLoadCompaniesErrors(t *testing.T) {
	for _, tc := range []struct{ name, data, want string }{
		{"duplicate", "- company: Acme\n  host: acme.teamtailor.com\n- company: Other\n  host: acme.teamtailor.com\n", "duplicate host"},
		{"uppercase", "- company: Acme\n  host: Acme.teamtailor.com\n", "lowercase"},
		{"port", "- company: Acme\n  host: acme.teamtailor.com:443\n", "invalid host"},
		{"missing", "- company: Acme\n  host: \"\"\n", "host is required"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := loadCompanies([]byte(tc.data))
			assert.ErrorContains(t, err, tc.want)
		})
	}
}
