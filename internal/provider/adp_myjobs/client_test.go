package adp_myjobs

import (
	"net/http"
	"strings"
	"testing"

	"github.com/amikai/openings-mcp/internal/provider/httpx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type rtFunc func(*http.Request) (*http.Response, error)

func (f rtFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func newTestClient(t *testing.T, hc *http.Client) *Client {
	t.Helper()
	srv := NewMockServer()
	t.Cleanup(srv.Close)
	return NewClient(Config{HTTPClient: hc, CareerSiteBase: srv.URL, ListingBase: srv.URL, PageSize: 5})
}

func TestClient(t *testing.T) {
	c, ctx := newTestClient(t, nil), t.Context()

	cs, err := c.GetCareerSite(ctx, MockSlug)
	require.NoError(t, err)
	assert.Equal(t, []string{"Guitar Center", "TEST_MYJOBS_TOKEN"}, []string{cs.ClientName, cs.MyJobsToken})

	page, err := c.ListJobRequisitions(ctx, MockSlug, ListParams{Top: 5})
	require.NoError(t, err)
	assert.Equal(t, 3, page.Count)
	assert.Len(t, page.JobRequisitions, 3)

	catalog, err := c.GetCustomFilters(ctx, MockSlug)
	require.NoError(t, err)
	require.Len(t, catalog.FilterList, 3)
	first := catalog.FilterList[0]
	assert.Equal(t, []string{"FIELD1", "State", "Pennsylvania"}, []string{first.Category, first.CategoryLabel, first.FilterList[0].Value})

	j, err := c.GetJobRequisition(ctx, MockSlug, "1002")
	require.NoError(t, err)
	assert.Equal(t, "1002", j.ReqIDString())
	assert.Contains(t, j.Title(), "Teacher")
	assert.NotEmpty(t, j.JobDescription)

	_, err = c.GetCareerSite(ctx, MockUnknownSlug)
	var se *httpx.StatusError
	require.ErrorAs(t, err, &se)
	assert.Equal(t, http.StatusBadRequest, se.Code)

	// The slot code is the field name and clauses AND with "&&"; upstream
	// answers any other shape with the whole board.
	assert.Equal(t,
		"FIELD1 eq 'Pennsylvania' && FIELD2 eq 'Full-time'",
		filterExpr([]CustomFilter{{"FIELD1", "Pennsylvania"}, {"FIELD2", "Full-time"}}),
	)
	for _, tc := range []struct {
		name      string
		params    ListParams
		wantCount int
		wantTitle string
	}{
		{"server search", ListParams{Search: "teacher", Top: 10}, 1, "Teacher"},
		{"custom filter", ListParams{CustomFilters: []CustomFilter{{"FIELD1", "Utah"}}, Top: 10}, 1, "Teacher"},
		// Clauses AND, so a combination no job satisfies is empty.
		{"and mismatch", ListParams{
			CustomFilters: []CustomFilter{{"FIELD1", "Utah"}, {"FIELD2", "Full-time"}},
			Top:           10,
		}, 0, ""},
		// $search and a filter are applied together, in one request.
		{"search and filter", ListParams{
			Search:        "teacher",
			CustomFilters: []CustomFilter{{"FIELD1", "Utah"}},
			Top:           10,
		}, 1, ""},
		// A value whose case is off matches nothing rather than erroring, which
		// is why the adapter canonicalizes before sending.
		{"case sensitive", ListParams{CustomFilters: []CustomFilter{{"FIELD1", "utah"}}, Top: 10}, 0, ""},
		// The trap this provider is built around: upstream does not reject a
		// slot code the board never configured, it ignores the filter entirely.
		{"unconfigured field ignored", ListParams{CustomFilters: []CustomFilter{{"FIELD9", "anything"}}, Top: 10}, 3, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := c.ListJobRequisitions(ctx, MockSlug, tc.params)
			require.NoError(t, err)
			assert.Equal(t, tc.wantCount, p.Count)
			if tc.wantTitle != "" {
				assert.Contains(t, p.JobRequisitions[0].Title(), tc.wantTitle)
			}
		})
	}

	var reqs []*http.Request
	c2 := newTestClient(t, &http.Client{Transport: rtFunc(func(r *http.Request) (*http.Response, error) {
		reqs = append(reqs, r)
		return http.DefaultTransport.RoundTrip(r)
	})})
	_, err = c2.ListJobRequisitions(ctx, MockSlug, ListParams{
		Search:        "teacher",
		CustomFilters: []CustomFilter{{"FIELD1", "Pennsylvania"}},
		Top:           10,
	})
	require.NoError(t, err)
	require.Len(t, reqs, 2)
	// Upstream reads a "+" in $filter as part of the value, not as a space, and
	// answers the whole unfiltered board. Every facet value with a space would
	// silently stop filtering, so the raw query must carry %20.
	raw := reqs[1].URL.RawQuery
	assert.Contains(t, raw, "%24filter=FIELD1%20eq%20%27Pennsylvania%27")
	assert.NotContains(t, raw, "+eq+")
	assert.Equal(t, "teacher", reqs[1].URL.Query().Get("$search"))
	assert.Equal(t, "FIELD1 eq 'Pennsylvania'", reqs[1].URL.Query().Get("$filter"))

	require.GreaterOrEqual(t, len(Companies), 5)
	seen := map[string]bool{}
	for _, co := range Companies {
		assert.Equal(t, strings.ToLower(co.Slug), co.Slug)
		assert.False(t, seen[co.Slug], "duplicate slug %q", co.Slug)
		assert.NotEmpty(t, co.Name)
		assert.Contains(t, co.CareersURL(), co.Slug)
		seen[co.Slug] = true
	}
	assert.Contains(t, CompaniesBySlug, "guitarcenterexternal")
}
