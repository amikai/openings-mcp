package jobicy

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClient(t *testing.T) {
	srv := NewMockServer()
	t.Cleanup(srv.Close)
	c, err := NewClient(srv.URL)
	require.NoError(t, err)
	ctx := t.Context()
	callOK := func(p GetRemoteJobsParams) *GetRemoteJobsOK {
		res, err := c.GetRemoteJobs(ctx, p)
		require.NoError(t, err)
		return res.(*GetRemoteJobsOK)
	}

	got, ok := callOK(GetRemoteJobsParams{Count: NewOptInt(3)}).GetJobsResponse()
	require.True(t, ok)
	require.Len(t, got.Jobs, 3)
	// Display names carry HTML entities, the quirk documented on the Job
	// schema. Salary fields are optional per row within the same response.
	first := got.Jobs[0]
	assert.Equal(t, 3, got.JobCount)
	assert.True(t, got.Success)
	assert.Equal(t, "2026-07-18T09:40:07+00:00", got.LastUpdate)
	assert.Equal(t, AppliedFilters{Count: NewOptInt(3)}, got.AppliedFilters)
	assert.False(t, got.StatusCode.Set)
	assert.Equal(t, 144808, first.ID)
	assert.Equal(t, "https://jobicy.com/jobs/144808-senior-cloud-engineer-aws", first.URL)
	assert.Equal(t, "144808-senior-cloud-engineer-aws", first.JobSlug)
	assert.Equal(t, "Senior Cloud Engineer (AWS)", first.JobTitle)
	assert.Equal(t, "Leidos", first.CompanyName)
	assert.Equal(t, []string{"DevOps &amp; Infrastructure"}, first.JobIndustry)
	assert.Equal(t, []string{"Full-Time"}, first.JobType)
	assert.Equal(t, "USA", first.JobGeo)
	assert.Equal(t, "Senior", first.JobLevel)
	assert.Equal(t, "2026-07-18T09:40:07+00:00", first.PubDate)
	assert.Equal(t, NewOptFloat64(107900), first.SalaryMin)
	assert.Equal(t, NewOptFloat64(195050), first.SalaryMax)
	assert.Equal(t, NewOptString("USD"), first.SalaryCurrency)
	assert.Equal(t, NewOptString("yearly"), first.SalaryPeriod)
	assert.False(t, got.Jobs[2].SalaryMin.Set)
	assert.False(t, got.Jobs[2].SalaryMax.Set)
	assert.Contains(t, first.JobExcerpt, "Senior Cloud Engineer")
	assert.Contains(t, first.JobDescription, "<p>")

	filterParams := GetRemoteJobsParams{
		Count:    NewOptInt(3),
		Geo:      NewOptString("usa"),
		Industry: NewOptString("dev"),
		Tag:      NewOptString("golang"),
	}
	filtered, ok := callOK(filterParams).GetJobsResponse()
	require.True(t, ok)
	require.Len(t, filtered.Jobs, 3)
	assert.Equal(t, AppliedFilters{
		Count:    NewOptInt(3),
		Geo:      NewOptString("usa"),
		Industry: NewOptString("dev"),
		Tag:      NewOptString("golang"),
	}, filtered.AppliedFilters)
	assert.Equal(t, 145145, filtered.Jobs[0].ID)
	assert.Equal(t, "MTS Cloud Test", filtered.Jobs[0].JobTitle)
	assert.Equal(t, "Aviatrix", filtered.Jobs[0].CompanyName)

	// Zero matches is HTTP 404 but still the jobs envelope, so the client
	// returns it as a result, not an error.
	eres, err := c.GetRemoteJobs(ctx, GetRemoteJobsParams{Count: NewOptInt(3), Tag: NewOptString("zzzznomatchzzz")})
	require.NoError(t, err)
	empty := eres.(*JobsResponse)
	assert.Equal(t, []any{false, NewOptInt(404), NewOptString("Nothing found. Please modify or simplify your request."), 0, 0, ""},
		[]any{empty.Success, empty.StatusCode, empty.Message, empty.JobCount, len(empty.Jobs), empty.LastUpdate})

	_, err = c.GetRemoteJobs(ctx, GetRemoteJobsParams{Count: NewOptInt(3), Industry: NewOptString("not-a-real-industry")})
	apiErr, ok := errors.AsType[*ErrorResponseStatusCode](err)
	require.True(t, ok)
	assert.Equal(t, []any{400, false}, []any{apiErr.StatusCode, apiErr.Response.Success})
	assert.Contains(t, apiErr.Response.Error, "Invalid 'industry' value")

	locs, ok := callOK(GetRemoteJobsParams{Get: NewOptGetRemoteJobsGet(GetRemoteJobsGetLocations)}).GetLocationsResponse()
	require.True(t, ok)
	require.Len(t, locs.Locations, 54)
	assert.Equal(t, Location{GeoID: 446, GeoName: "APAC", GeoSlug: "apac"}, locs.Locations[0])

	inds, ok := callOK(GetRemoteJobsParams{Get: NewOptGetRemoteJobsGet(GetRemoteJobsGetIndustries)}).GetIndustriesResponse()
	require.True(t, ok)
	require.Len(t, inds.Industries, 27)
	assert.Equal(t, Industry{IndustryID: 6346, IndustryName: "Admin & Virtual Assistant", IndustrySlug: "admin-support"}, inds.Industries[0])
}
