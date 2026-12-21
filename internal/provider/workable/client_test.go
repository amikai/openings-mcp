package workable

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

	res, err := c.SearchJobs(t.Context(), &SearchRequest{}, SearchJobsParams{Account: "blueground"})
	require.NoError(t, err)
	page := res.(*SearchResponse)
	assert.Equal(t, 29, page.Total)
	require.Len(t, page.Results, 10)
	assert.Equal(t, NewOptString(MockPage2Token), page.NextPage)

	first := page.Results[0]
	assert.Equal(t, 5954363, first.ID)
	assert.Equal(t, "264C395E51", first.Shortcode)
	assert.Equal(t, "Senior Performance Marketing Strategist", first.Title)
	assert.Equal(t, NewOptBool(false), first.Remote)
	assert.Equal(t, NewOptLocation(Location{
		Country: NewOptNilString("Greece"), CountryCode: NewOptNilString("GR"),
		City: NewOptNilString("Athens"), Region: NewOptNilString("Attica"), Display: NewOptNilString("Athens, Greece"),
	}), first.Location)
	require.Len(t, first.Locations, 1)
	assert.Equal(t, NewOptBool(false), first.Locations[0].Hidden)
	assert.Equal(t, NewOptString("published"), first.State)
	// code is present-but-null when the account sets no requisition code.
	assert.True(t, first.Code.Set && first.Code.Null)
	assert.Equal(t, NewOptString("2026-07-14T00:00:00.000Z"), first.Published)
	assert.Equal(t, NewOptString("full"), first.Type)
	assert.Equal(t, []string{"Shared Services"}, first.Department)
	assert.Equal(t, NewOptJobSummaryWorkplace(JobSummaryWorkplaceOnSite), first.Workplace)

	// Cursor round-trip: sending page 1's nextPage back as the token body field
	// yields the next 10 jobs, not page 1 again.
	p2Res, err := c.SearchJobs(t.Context(), &SearchRequest{Token: NewOptString(MockPage2Token)}, SearchJobsParams{Account: "blueground"})
	require.NoError(t, err)
	p2 := p2Res.(*SearchResponse)
	assert.Equal(t, 29, p2.Total)
	require.Len(t, p2.Results, 10)
	assert.Equal(t, "9D3D73F77D", p2.Results[0].Shortcode)
	assert.Equal(t, "Operations Partner (Flexible Contract - Emeryville)", p2.Results[0].Title)
	assert.True(t, p2.NextPage.Set)
	assert.NotEqual(t, NewOptString(MockPage2Token), p2.NextPage)

	// query is a real server-side filter rather than an ignored field: the
	// fixture's total narrows from 29 to 9, and the whole result fits one page,
	// so nextPage disappears.
	filtRes, err := c.SearchJobs(t.Context(), &SearchRequest{Query: NewOptString("engineer")}, SearchJobsParams{Account: "blueground"})
	require.NoError(t, err)
	filt := filtRes.(*SearchResponse)
	assert.Equal(t, 9, filt.Total)
	require.Len(t, filt.Results, 9)
	assert.False(t, filt.NextPage.Set)

	// 404 quirk: an unknown account is a text/plain 404, unlike
	// SmartRecruiters' 200-with-empty-page.
	unkRes, err := c.SearchJobs(t.Context(), &SearchRequest{}, SearchJobsParams{Account: MockUnknownCompany})
	require.NoError(t, err)
	_, ok := unkRes.(*NotFound)
	assert.True(t, ok)

	fRes, err := c.ListJobFilters(t.Context(), ListJobFiltersParams{Account: "blueground"})
	require.NoError(t, err)
	facets := fRes.(*FiltersResponse)
	require.Len(t, facets.Locations, 16)
	assert.Equal(t, FacetLocation{Country: NewOptNilString("United States"), CountryCode: NewOptNilString("US"), Display: NewOptNilString("United States")}, facets.Locations[0])
	require.Len(t, facets.Departments, 2)
	assert.Equal(t, 435335, facets.Departments[0].ID)
	assert.Equal(t, "City Core", facets.Departments[0].Name)
	// The filter id set covers the department and its descendants; sending it,
	// not the bare id, is what matches every job under the department.
	assert.Equal(t, []int{435335, 435336}, facets.Departments[0].Filter)
	assert.True(t, facets.Departments[0].ParentID.Set && facets.Departments[0].ParentID.Null)
	assert.Equal(t, []string{"full", "contract", "temporary"}, facets.Worktypes)
	assert.Equal(t, []bool{false, true}, facets.Remotes)
	assert.Equal(t, []string{"on_site", "hybrid", "remote"}, facets.Workplaces)

	jRes, err := c.GetJob(t.Context(), GetJobParams{Account: "blueground", Shortcode: "B02DA69C8F"})
	require.NoError(t, err)
	job := jRes.(*JobDetail)
	assert.Equal(t, "B02DA69C8F", job.Shortcode)
	assert.Equal(t, "Senior Software Engineer, iOS", job.Title)
	assert.Equal(t, NewOptBool(true), job.Remote)
	assert.Equal(t, NewOptJobDetailWorkplace(JobDetailWorkplaceRemote), job.Workplace)
	assert.Contains(t, job.Description.Value, "Redefining how people live")
	// The three body fields are always present but may be empty: this posting
	// keeps its whole body in description.
	assert.Equal(t, NewOptString(""), job.Requirements)
	assert.Equal(t, NewOptString(""), job.Benefits)

	nfRes, err := c.GetJob(t.Context(), GetJobParams{Account: "blueground", Shortcode: "0000000000"})
	require.NoError(t, err)
	_, ok = nfRes.(*NotFound)
	assert.True(t, ok)
}
