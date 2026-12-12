package realtek

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClient(t *testing.T) {
	srv := NewMockServer()
	t.Cleanup(srv.Close)
	c, err := NewClient(srv.URL)
	require.NoError(t, err)

	jobs, err := c.ListJobs(t.Context())
	require.NoError(t, err)
	assert.True(t, jobs.Pass)
	require.NotEmpty(t, jobs.Data)
	assert.Equal(t, JobSummary{
		JobOppId: "18", JobId: "22", JobTypeId: "4", JobLocationId: "1",
		JobTitle: "IC Layout工程師", JobType: "設計技術服務", Degree: "大學", Exp: "0", Location: "新竹科學園區",
		ModDate: OptNilString{Set: true, Null: true},
	}, jobs.Data[0])
	assert.True(t, jobs.Data[0].ModDate.Null)

	// The form-urlencoded keyword filter is a real server-side narrowing,
	// matching the site's startJobSearch() semantics. The keyword matches
	// substrings of title/requirement server-side; requirement text isn't
	// exposed on this list endpoint, so not every title visibly contains the
	// keyword, but the result set (43) is narrower than the capped dump (200).
	filtered, err := c.FilterJobs(t.Context(), &FilterJobsReq{Keyword: NewOptString("verification"), Xp: NewOptString("-1")})
	require.NoError(t, err)
	assert.True(t, filtered.Pass)
	assert.Len(t, filtered.Data, 43)

	types, err := c.ListJobTypes(t.Context())
	require.NoError(t, err)
	assert.True(t, types.Pass)
	require.NotEmpty(t, types.Data)
	assert.Equal(t, JobType{JobTypeId: "3", JobType: "財務、會計"}, types.Data[0])

	locs, err := c.ListJobLocations(t.Context())
	require.NoError(t, err)
	assert.True(t, locs.Pass)
	require.NotEmpty(t, locs.Data)
	assert.Equal(t, JobLocation{JobLocationId: "1", JobLocation: "新竹科學園區"}, locs.Data[0])

	detail, err := c.GetVacancyDetail(t.Context(), GetVacancyDetailParams{JobOppId: "18"})
	require.NoError(t, err)
	assert.True(t, detail.Pass)
	assert.Equal(t, NewOptNilString("IC Layout工程師"), detail.Data.JobTitle)
	assert.NotEmpty(t, detail.Data.Requirement.Value)
	assert.Equal(t, NewOptNilString("大學"), detail.Data.Degree)

	// No-404 quirk: an unrecognized JobOppId is HTTP 200 with Pass true and an
	// all-null Data object; JobTitle == null is the not-found signal.
	missing, err := c.GetVacancyDetail(t.Context(), GetVacancyDetailParams{JobOppId: "999999"})
	require.NoError(t, err)
	assert.True(t, missing.Pass)
	assert.True(t, missing.Data.JobTitle.Null)
}
