package apple

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAppleClient(t *testing.T) {
	srv := NewMockServer()
	t.Cleanup(srv.Close)
	c, err := NewJobsClient(srv.URL, srv.Client())
	require.NoError(t, err)
	ctx := t.Context()

	rsp, err := c.SearchJobs(ctx, SearchRequest{Keyword: "software engineer", CountryCode: "twn"})
	require.NoError(t, err)
	require.Len(t, rsp.Res.SearchResults, 11)
	first := rsp.Res.SearchResults[0]
	assert.Equal(t, 11, rsp.Res.TotalRecords)
	assert.Equal(t, MockJobID, first.PositionId)
	assert.Equal(t, "SoC Packaging Engineer", first.PostingTitle)
	assert.Equal(t, "Hardware", first.Team.TeamName)
	require.Len(t, first.Locations, 1)
	assert.Equal(t, "Taipei", first.Locations[0].Name)

	filtered, err := c.SearchJobs(ctx, SearchRequest{
		Keyword:     "engineer",
		CountryCode: "USA",
		Sort:        SortNewest,
		Page:        2,
		Keywords:    []string{"camera"},
		Teams:       []TeamFilter{{TeamCode: "hrdwr", SubTeamCode: "cam"}},
		Products:    []string{"iphn"},
		Languages:   []string{"en_US"},
	})
	require.NoError(t, err)
	assert.Equal(t, 63, filtered.Res.TotalRecords)
	require.Len(t, filtered.Res.SearchResults, 20)
	assert.Equal(t, "200666897", filtered.Res.SearchResults[0].PositionId)

	multi, err := c.SearchJobs(ctx, SearchRequest{Keyword: "distributed engineer", Locations: []string{"TPEI", "NTC9"}})
	require.NoError(t, err)
	assert.Equal(t, 11, multi.Res.TotalRecords)

	teams, err := c.ListTeams(ctx)
	require.NoError(t, err)
	require.Len(t, teams.Res, 11)
	assert.Equal(t, "teamsAndSubTeams-MLAI", teams.Res[0].ID)
	assert.Equal(t, "Machine Learning and AI", teams.Res[0].Type)
	require.NotEmpty(t, teams.Res[0].Teams)
	assert.Equal(t, "MLI", teams.Res[0].Teams[0].Code)
	assert.Equal(t, "MLAI", teams.Res[0].Teams[0].TeamCode)
	assert.Equal(t, "Machine Learning and AI: Machine Learning Infrastructure", teams.Res[0].Teams[0].DisplayName)

	detail, err := c.JobDetail(ctx, MockJobID)
	require.NoError(t, err)
	assert.Equal(t, MockJobID, detail.Res.PositionId)
	assert.Equal(t, "SoC Packaging Engineer", detail.Res.PostingTitle)
	assert.Equal(t, "Taiwan", detail.Res.Locations[0].CountryName)
	assert.NotEmpty(t, detail.Res.Responsibilities.Or(""))
	_, err = c.JobDetail(ctx, MockNotFoundJobID)
	assert.ErrorIs(t, err, ErrJobNotFound)

	req, err := searchAPIRequest(SearchRequest{Keyword: "go", CountryCode: "TWN", HomeOffice: true})
	require.NoError(t, err)
	assert.True(t, req.Filters.HomeOffice.Or(false))

	req, err = searchAPIRequest(SearchRequest{Keyword: "go", CountryCode: "TWN", Locations: []string{"TPEI", "state953"}})
	require.NoError(t, err)
	assert.False(t, req.Filters.HomeOffice.Set)
	assert.Empty(t, req.Filters.Keywords)
	assert.Empty(t, req.Filters.Teams)
	assert.Empty(t, req.Filters.Products)
	assert.Empty(t, req.Filters.Languages)
	assert.Equal(t, []string{"postLocation-TWN", "postLocation-TPEI", "postLocation-state953"}, req.Filters.Locations)

	// Apple location codes are case-sensitive: postLocation-state953 and
	// postLocation-STATE953 are different filters, and only the correctly
	// cased one returns live matches. Unlike team, sub-team, and product
	// codes, location codes must never be uppercased.
	req, err = searchAPIRequest(SearchRequest{Keyword: "go", Locations: []string{"state953"}})
	require.NoError(t, err)
	assert.Equal(t, []string{"postLocation-state953"}, req.Filters.Locations)

	plain, err := NewJobsClient("https://jobs.apple.com", http.DefaultClient)
	require.NoError(t, err)
	for _, tc := range []struct {
		want string
		req  SearchRequest
	}{
		{"keyword is required", SearchRequest{CountryCode: "TWN"}},
		{"at least one of country code or locations is required", SearchRequest{Keyword: "go"}},
		{"three ascii letters", SearchRequest{Keyword: "go", CountryCode: "TW"}},
		{"three ascii letters", SearchRequest{Keyword: "go", CountryCode: "台灣"}},
		{
			"location code must contain only ascii letters and digits",
			SearchRequest{Keyword: "go", Locations: []string{"tpei!"}},
		},
		{"page must be >= 1", SearchRequest{Keyword: "go", CountryCode: "TWN", Page: -1}},
		{"invalid sort", SearchRequest{Keyword: "go", CountryCode: "TWN", Sort: Sort("oldest")}},
		{
			"keyword filters must not be blank",
			SearchRequest{Keyword: "go", CountryCode: "TWN", Keywords: []string{" "}},
		},
		{
			"team code must not be blank",
			SearchRequest{Keyword: "go", CountryCode: "TWN", Teams: []TeamFilter{{SubTeamCode: "AF"}}},
		},
		{
			"sub-team code must contain only ascii letters and digits",
			SearchRequest{Keyword: "go", CountryCode: "TWN", Teams: []TeamFilter{{TeamCode: "SFTWR", SubTeamCode: "A-F"}}},
		},
		{
			"product code must contain only ascii letters and digits",
			SearchRequest{Keyword: "go", CountryCode: "TWN", Products: []string{"iPhone 17"}},
		},
		{
			"language code must contain only ascii letters and underscores",
			SearchRequest{Keyword: "go", CountryCode: "TWN", Languages: []string{"zh-TW"}},
		},
	} {
		_, err := plain.SearchJobs(ctx, tc.req)
		assert.ErrorContains(t, err, tc.want)
	}
	for _, id := range []string{"", "PIPE-200624996", "200624996-3950"} {
		_, err := plain.JobDetail(ctx, id)
		require.NotErrorIs(t, err, ErrJobNotFound)
		assert.ErrorContains(t, err, "only digits")
	}
	team, err := ParseTeamFilter("HRDWR/CAM")
	require.NoError(t, err)
	assert.Equal(t, TeamFilter{TeamCode: "HRDWR", SubTeamCode: "CAM"}, team)
	_, err = ParseTeamFilter("HRDWR")
	assert.ErrorContains(t, err, "TEAM/SUBTEAM")
	assert.Equal(t, "https://jobs.apple.com/en-us/details/200624996/soc-packaging-engineer", JobURL("200624996", "soc-packaging-engineer"))
}
