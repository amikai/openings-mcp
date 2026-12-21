package main

import (
	"bytes"
	"testing"
	"time"

	"github.com/amikai/openings-mcp/internal/provider/apple"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidation(t *testing.T) {
	for _, tc := range []struct {
		name  string
		flags searchFlags
		want  string
	}{
		{"keyword", searchFlags{country: "TWN", page: 1}, "--keyword is required"},
		{"country or location", searchFlags{keyword: "camera", page: 1}, "--country or --location is required"},
		{"page", searchFlags{keyword: "sensor", country: "TWN"}, "--page must be >= 1"},
		{"team", searchFlags{
			keyword: "sensor",
			country: "TWN",
			page:    1,
			teams:   []string{"HRDWR"},
		}, "team filter must be TEAM/SUBTEAM"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.ErrorContains(t, runSearch(t.Context(), tc.flags, &bytes.Buffer{}), tc.want)
		})
	}
	err := runSearch(t.Context(), searchFlags{
		baseURL:   "https://127.0.0.1:0",
		timeout:   time.Second,
		keyword:   "distributed engineer",
		locations: []string{"TPEI", "NTC9"},
		page:      1,
	}, &bytes.Buffer{})
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "is required")
	assert.ErrorContains(t, runDetail(t.Context(), detailFlags{timeout: time.Second}, &bytes.Buffer{}), "--job-id is required")
}

func TestWritersAndLocationLabel(t *testing.T) {
	srv := apple.NewMockServer()
	t.Cleanup(srv.Close)
	c, err := apple.NewJobsClient(srv.URL, srv.Client())
	require.NoError(t, err)

	searchRes, err := c.SearchJobs(t.Context(), apple.SearchRequest{Keyword: "software engineer", CountryCode: "TWN"})
	require.NoError(t, err)
	var out bytes.Buffer
	require.NoError(t, writeSearch(&out, "text", 1, searchRes))
	for _, want := range []string{"total=11 page=1 jobs=11", "[200624996] SoC Packaging Engineer", "Taipei, Taiwan"} {
		assert.Contains(t, out.String(), want)
	}

	detailRes, err := c.JobDetail(t.Context(), apple.MockJobID)
	require.NoError(t, err)
	out.Reset()
	require.NoError(t, writeDetail(&out, "text", detailRes))
	for _, want := range []string{"[200624996] SoC Packaging Engineer", "Responsibilities", "Minimum qualifications"} {
		assert.Contains(t, out.String(), want)
	}

	teams, err := c.ListTeams(t.Context())
	require.NoError(t, err)
	out.Reset()
	require.NoError(t, writeFilters(&out, "text", teams))
	assert.Contains(t, out.String(), "HRDWR/CAM\tHardware: Camera Technologies")
	assert.Contains(t, out.String(), "IPHN\tiPhone")

	assert.Equal(t, "Taipei, Taiwan", locationLabel("Taipei", "Taiwan"))
	assert.Equal(t, "Taiwan", locationLabel("Taiwan", "Taiwan"))
	assert.Equal(t, "Taiwan", locationLabel("", "Taiwan"))
}
