package remotefirstjobs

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

	res, err := c.SearchJobs(t.Context(), SearchJobsParams{})
	require.NoError(t, err)
	r := res.(*SearchJobsResult)
	assert.Equal(t, 0, r.Page)
	assert.Equal(t, 100, r.JobsCount)
	require.Len(t, r.Jobs, 100)
	assert.Contains(t, r.README.Value, "Remote First Jobs API")

	first := r.Jobs[0]
	assert.Equal(t, "senior-product-manager-ai-platform-837752", first.ID)
	assert.Equal(t, "https://remotefirstjobs.com/companies/campminder/jobs/senior-product-manager-ai-platform-837752", first.URL)
	assert.Equal(t, "CampMinder", first.CompanyName)
	assert.Equal(t, NewOptNilString("https://cdn.remotefirstjobs.com/logo/campminder-e075-0.webp"), first.CompanyLogo)
	assert.Equal(t, "Senior Product Manager, AI Platform", first.Title)
	assert.Equal(t, "product", first.Category)
	assert.Equal(t, "senior", first.Seniority)
	assert.Contains(t, first.Description, "Campminder")
	assert.Equal(t, NewOptNilInt(180000), first.SalaryMin)
	assert.Equal(t, NewOptNilInt(220000), first.SalaryMax)
	assert.Equal(t, []string{"United States"}, first.Locations)
	// No timezone offset — plain string on purpose, see openapi.yaml.
	assert.Equal(t, "2026-07-17T21:33:30", first.PublishedAt)
	// locations may be empty — 84 of 500 sampled jobs, see openapi.yaml.
	assert.Equal(t, "associate-copywriting-837749", r.Jobs[3].ID)
	assert.Empty(t, r.Jobs[3].Locations)

	res, err = c.SearchJobs(t.Context(), SearchJobsParams{Query: NewOptString("golang"), Page: NewOptInt(1)})
	require.NoError(t, err)
	paged := res.(*SearchJobsResult)
	assert.Equal(t, 1, paged.Page)
	require.Len(t, paged.Jobs, 100)
	assert.Equal(t, "staff-software-engineer-agentic-ai-systems-moveworks-822985", paged.Jobs[0].ID)

	res, err = c.SearchJobs(t.Context(), SearchJobsParams{Query: NewOptString("zzzzqqqqxxxx")})
	require.NoError(t, err)
	// Zero-hit quirk: HTTP 200 with jobs null, not an empty array and not an error.
	empty := res.(*SearchJobsResult)
	assert.Equal(t, 0, empty.JobsCount)
	assert.Nil(t, empty.Jobs)

	res, err = c.SearchJobs(t.Context(), SearchJobsParams{Category: NewOptString("doesnotexist")})
	require.NoError(t, err)
	apiErr := res.(*Error)
	assert.Equal(t, "invalid_argument", apiErr.Kind)
	assert.Contains(t, apiErr.Message, "invalid category")

	// Found on the first (default) page — no narrowing needed.
	job, err := c.FindJob(t.Context(), "associate-copywriting-837749", FindOptions{})
	require.NoError(t, err)
	assert.Equal(t, "Associate, Copywriting", job.Title)
	assert.Equal(t, "United States Department of Defense", job.CompanyName)

	// Found on page 1 of the narrowed search that surfaced it (the mock
	// serves the query fixture only for query=golang&page=1, so this
	// exercises the multi-page scan).
	job, err = c.FindJob(t.Context(), "staff-software-engineer-agentic-ai-systems-moveworks-822985", FindOptions{Query: "golang"})
	require.NoError(t, err)
	assert.NotEmpty(t, job.Title)

	_, err = c.FindJob(t.Context(), "no-such-job-000000", FindOptions{})
	require.ErrorContains(t, err, `job "no-such-job-000000" not found`)

	// A 400 during the scan comes back as the API's own error, not a generic decode failure.
	_, err = c.FindJob(t.Context(), "anything", FindOptions{Category: "doesnotexist"})
	require.ErrorContains(t, err, "invalid category")
}
