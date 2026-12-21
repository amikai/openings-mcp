package jobindex

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestJobindex(t *testing.T) {
	srv := NewMockServer()
	t.Cleanup(srv.Close)
	c, ctx := NewClient(srv.URL, srv.Client()), t.Context()

	got, err := c.Jobs(ctx, &JobsRequest{Keyword: "backend", Page: 1})
	require.NoError(t, err)
	require.Len(t, got.Results, 5)
	assert.Equal(t, []int{70, 1}, []int{got.Hitcount, got.Page})
	// total_pages comes from Stash, not a local fallback.
	assert.Positive(t, got.TotalPages)
	first := got.Results[0]
	// Upstream names, not a renamed card schema; single apply/open URL only (no
	// tracking /c?t=, no share_url twin), and no card HTML.
	for k, want := range map[string]any{
		"tid":                 "h1683131",
		"headline":            "Senior Backend Engineer",
		"area":                "Aarhus N",
		"posted_at":           "2026-07-15",
		"apply_deadline_asap": true,
		"expired_at":          "2026-08-12",
		"url":                 "https://www.jobindex.dk/vis-job/h1683131",
		"company":             map[string]any{"name": "Whiteaway Group"},
	} {
		assert.Equal(t, want, first[k])
	}
	for _, absent := range []string{"firstdate", "lastdate", "share_url", "html"} {
		assert.NotContains(t, first, absent)
	}

	filtered, err := c.Jobs(ctx, &JobsRequest{Keyword: "python", JobAgeDays: 7, Sort: SortDate})
	require.NoError(t, err)
	require.NotEmpty(t, filtered.Results)
	assert.Equal(t, "h1675903", filtered.Results[0]["tid"])

	areaRes, err := c.Jobs(ctx, &JobsRequest{Keyword: "backend", Area: "storkoebenhavn"})
	require.NoError(t, err)
	require.NotEmpty(t, areaRes.Results)

	_, err = NewClient("https://example.invalid", http.DefaultClient).Jobs(ctx, &JobsRequest{Sort: "nope"})
	require.ErrorContains(t, err, "invalid sort")

	d, err := c.JobDetail(ctx, "h1683131")
	require.NoError(t, err)
	// Prefer the "Se jobbet" deep link as the single apply/open URL. No ASAP
	// deadline may be invented when the HTML page has no deadline label.
	assert.Equal(t, &JobDetail{
		Tid:            "h1683131",
		Headline:       "Senior Backend Engineer",
		Company:        map[string]any{"name": "Whiteaway Group"},
		Area:           "Aarhus N",
		PostedAt:       "2026-07-15",
		URL:            "https://career.whiteawaygroup.com/ad/senior-backend-engineer/t0ta4w/en",
		Description:    d.Description,
		EmploymentType: d.EmploymentType,
		Hours:          d.Hours,
	}, d)
	assert.Contains(t, d.Description, "Whiteaway Group")

	fromURL, err := c.JobDetail(ctx, "https://www.jobindex.dk/vis-job/h1683131")
	require.NoError(t, err)
	assert.Equal(t, "h1683131", fromURL.Tid)

	robot, err := c.JobDetail(ctx, "r13911770")
	require.NoError(t, err)
	assert.Equal(t, []string{"r13911770", "Senior Software Developer", "København"}, []string{robot.Tid, robot.Headline, robot.Area})
	assert.NotEmpty(t, robot.Company["name"])
	assert.NotContains(t, robot.Company, "homeurl")
	assert.NotEmpty(t, robot.Description)
	assert.NotEmpty(t, robot.URL)

	nolink, err := c.JobDetail(ctx, "r13913566")
	require.NoError(t, err)
	// Plain-text company (employer has no Jobindex profile): name only, no homeurl.
	assert.Equal(t, map[string]any{"name": "ClinicDrive ApS"}, nolink.Company)

	_, err = NewClient("https://example.invalid", http.DefaultClient).JobDetail(ctx, "")
	assert.Error(t, err)
	_, err = c.JobDetail(ctx, "missing999")
	require.ErrorContains(t, err, "not found")

	_, err = parseSearchHTML([]byte("<html><body>no stash</body></html>"), 1)
	require.ErrorContains(t, err, "Stash")
	for in, want := range map[string]string{
		"https://www.jobindex.dk/vis-job/h1683131":         "h1683131",
		"https://www.jobindex.dk/jobannonce/r13911770?x=1": "r13911770",
		"https://example.com/other":                        "",
	} {
		assert.Equal(t, want, tidFromURL(in))
	}
}
