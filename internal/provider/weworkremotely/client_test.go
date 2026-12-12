package weworkremotely

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/amikai/openings-mcp/internal/provider/mockhttp"
)

func testClient(t *testing.T) *Client {
	t.Helper()
	srv := NewMockServer()
	t.Cleanup(srv.Close)
	return NewClient(srv.URL, srv.Client())
}

// failingClient behaves like testClient, except the given category's feed
// answers HTTP 500 instead of its fixture — for exercising
// AllJobs/Search/Detail's partial-failure handling.
func failingClient(t *testing.T, failSlug string) *Client {
	t.Helper()
	fixtures := map[string][]byte{
		"remote-full-stack-programming-jobs": mockFullStackRsp,
		"remote-design-jobs":                 mockDesignRsp,
		"remote-back-end-programming-jobs":   mockBackEndRsp,
	}
	routes := make(map[string]http.HandlerFunc, len(Categories))
	for _, cat := range Categories {
		p := "/categories/" + cat.Slug + ".rss"
		if cat.Slug == failSlug {
			routes[p] = mockhttp.Status(http.StatusInternalServerError)
			continue
		}
		body := fixtures[cat.Slug]
		if body == nil {
			body = []byte(emptyFeed)
		}
		routes[p] = mockhttp.Static("application/rss+xml; charset=UTF-8", body)
	}
	srv := mockhttp.Server(routes)
	t.Cleanup(srv.Close)
	return NewClient(srv.URL, srv.Client())
}

func TestClient(t *testing.T) {
	c := testClient(t)

	jobs, err := c.Jobs(t.Context(), Categories[5])
	require.NoError(t, err)
	require.Len(t, jobs, 42)
	assert.NotEmpty(t, jobs[0].ID)
	assert.NotEmpty(t, jobs[0].Company)
	assert.NotEmpty(t, jobs[0].Title)
	assert.False(t, jobs[0].PostedAt.IsZero())
	assert.NotEmpty(t, jobs[0].URL)

	design, err := c.Jobs(t.Context(), Categories[2])
	require.NoError(t, err)
	var multiColon *Job
	for i := range design {
		if design[i].Company == "Education Sub Saharan Africa" {
			multiColon = &design[i]
			break
		}
	}
	require.NotNil(t, multiColon)
	assert.Equal(t, "Consultancy: Design and Implementation of ACSL Impact Studies", multiColon.Title)

	// 42 (full-stack) + 23 (design) + 7 (back-end) minus 1: the captured
	// full-stack fixture itself contains one job listed twice (a real WWR
	// duplicate-listing quirk, not a fixture-capture error — the raw per-feed
	// count above is 42). Every other category serves the mock's empty feed.
	all, err := c.AllJobs(t.Context())
	require.NoError(t, err)
	require.Len(t, all, 42+23+7-1)
	seen := make(map[string]bool)
	for _, j := range all {
		assert.False(t, seen[j.ID], "duplicate job ID %q", j.ID)
		seen[j.ID] = true
	}

	byCat, err := c.Search(t.Context(), FilterOptions{Category: "Design"})
	require.NoError(t, err)
	require.Len(t, byCat, 23)
	for _, j := range byCat {
		assert.Equal(t, "Design", j.Category)
	}

	// The captured fixture has 42 raw items but one duplicate — Search's
	// recognized-category fast path must dedupe the same way the
	// AllJobs-backed full-dump path does, not just return the raw feed.
	deduped, err := c.Search(t.Context(), FilterOptions{Category: "Full-Stack Programming"})
	require.NoError(t, err)
	require.Len(t, deduped, 41)

	unknownCat, err := c.Search(t.Context(), FilterOptions{Category: "Not A Real Category"})
	require.NoError(t, err)
	assert.Empty(t, unknownCat)

	detail, err := c.Detail(t.Context(), jobs[0].ID)
	require.NoError(t, err)
	assert.Equal(t, jobs[0].ID, detail.ID)
	assert.Equal(t, jobs[0].Title, detail.Title)
	assert.Equal(t, jobs[0].Description, detail.Description)

	_, err = c.Detail(t.Context(), "no-such-job-slug")
	require.Error(t, err)
}

func TestPartialFailure(t *testing.T) {
	designJobs, err := testClient(t).Jobs(t.Context(), Categories[2])
	require.NoError(t, err)

	fc := failingClient(t, "remote-full-stack-programming-jobs")

	// Design (23) + Back-End (7); Full-Stack's feed failed and every other
	// category serves the mock's empty feed.
	all, err := fc.AllJobs(t.Context())
	require.Error(t, err)
	assert.Len(t, all, 23+7)

	searched, err := fc.Search(t.Context(), FilterOptions{})
	require.Error(t, err)
	assert.Len(t, searched, 23+7)

	// The wanted job lives in Design, which stays healthy; only Full-Stack's
	// feed fails.
	got, err := fc.Detail(t.Context(), designJobs[0].ID)
	require.NoError(t, err)
	assert.Equal(t, designJobs[0].ID, got.ID)

	_, err = fc.Detail(t.Context(), "no-such-job-slug")
	require.ErrorContains(t, err, "some category feeds could not be fetched")
}
