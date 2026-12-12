package quanta

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFilterJobsAndFindBySerial(t *testing.T) {
	srv := NewMockServer()
	defer srv.Close()
	c, err := NewClient(srv.URL)
	require.NoError(t, err)
	res, err := c.ListJobs(t.Context())
	require.NoError(t, err)
	jobs := res.GetJobResult()

	for _, tc := range []struct {
		name      string
		opts      FilterOptions
		wantLen   int
		firstCode string
	}{
		{"all", FilterOptions{}, 239, ""},
		{"title", FilterOptions{Keyword: "伺服器"}, 68, "J0106"},
		{"requirements", FilterOptions{Keyword: "多益"}, 48, "J0106"},
		{"location", FilterOptions{LocationIDs: []string{"3"}}, 173, ""},
		{"category", FilterOptions{CategoryIDs: []string{"1"}}, 29, ""},
		{"categories OR", FilterOptions{CategoryIDs: []string{"1", "2"}}, 62, ""},
		{"AND", FilterOptions{Keyword: "伺服器", LocationIDs: []string{"3"}}, 53, ""},
		{"no match", FilterOptions{Keyword: "this keyword does not exist anywhere"}, 0, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := FilterJobs(jobs, tc.opts)
			require.Len(t, got, tc.wantLen)
			if tc.firstCode != "" {
				assert.Equal(t, tc.firstCode, got[0].GetJobCode())
			}
		})
	}
	assert.NotEmpty(t, FilterJobs(jobs, FilterOptions{Keyword: "SOFTWARE ENGINEER"}))
	assert.Greater(t, len(FilterJobs(jobs, FilterOptions{LocationIDs: []string{"3", "0"}})), 173)

	j, ok := FindBySerial(jobs, "106")
	require.True(t, ok)
	assert.Equal(t, "J0106", j.GetJobCode())
	assert.Equal(t, "雲端伺服器硬體設計", j.GetTitle())

	j, ok = FindBySerial(jobs, "2194")
	require.True(t, ok)
	assert.True(t, j.GetRequirements().IsNull())

	_, ok = FindBySerial(jobs, "no-such-serial")
	assert.False(t, ok)
}
