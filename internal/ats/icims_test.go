package ats

import (
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/amikai/openings-mcp/internal/provider/icims"
)

// mockFixtureHost is a roster host used only for mock-backed tests. The
// adapter overrides baseURL to the mock server, so live DNS is never hit.
const mockFixtureHost = "careers-peraton.icims.com"

func testICIMSAdapter(t *testing.T) *ICIMSAdapter {
	t.Helper()
	mock := icims.NewMockServer()
	t.Cleanup(mock.Close)
	a := NewICIMSAdapter(testHTTP)
	a.baseURL = func(string) string { return mock.URL }
	return a
}

func TestICIMSContract(t *testing.T) {
	a := testICIMSAdapter(t)
	runAdapterContract(t, adapterContract{
		name: "icims", adapter: a, buildRegistry: true, rosterCheck: map[string]string{mockFixtureHost: "Peraton"},
		parseURLs: []urlCase{
			{"https://careers-peraton.icims.com/jobs/search?ss=1", mockFixtureHost},
			{"https://uscareers-example.icims.com/jobs/1/x/job", "uscareers-example.icims.com"},
			{"https://login.icims.com/", ""}, {"https://boards.greenhouse.io/x", ""},
		},
		slug: mockFixtureHost, searchTotal: 3, searchJobsLen: 3,
		firstJob: &JobSummary{
			JobID: "1977",
			Title: "Senior Product Manager",
			URL:   "https://careers-peraton.icims.com/jobs/1977/job/job",
		},
		query: "Product", location: "Austin", locationTotal: 2,
		filterContains: map[string][]string{
			"category":     {"Sales & Communication - Sales", "Technology - Product Management"},
			"positionType": {"Full-Time", "Part-Time"},
		},
		detailID: "1977", detail: &JobDetail{
			JobID:   "1977",
			Title:   "Senior Product Manager",
			Company: "Peraton",
			URL:     "https://careers-peraton.icims.com/jobs/1977/job/job",
		},
		detailNotFoundID: "999999999", detailNotFound: "not found", unknownSlug: "not-a-company", unknownSlugErr: "unknown company",
	})

	ctx := t.Context()
	// "US" hits the Austin and Lorton options; both ride one query as
	// repeated searchLocation params, returning all three board jobs.
	res, err := a.Search(ctx, mockFixtureHost, SearchParams{Location: "US"})
	require.NoError(t, err)
	assert.Equal(t, []string{"1977", "1925", "1922"}, jobIDs(res.Jobs))

	// The "posted" keyword routes the mock to the Peraton Lorton capture,
	// whose single card carries a posted-date span.
	res, err = a.Search(ctx, mockFixtureHost, SearchParams{Query: "posted"})
	require.NoError(t, err)
	assertJobSummary(t, JobSummary{JobID: "167924", PostedAt: "2026-06-25"}, res.Jobs[0])

	res, err = a.Search(ctx, mockFixtureHost, SearchParams{Query: "zzzznonexistentkeyword12345"})
	require.NoError(t, err)
	assert.Equal(t, 0, res.TotalCount)

	_, err = a.Search(ctx, mockFixtureHost, SearchParams{Page: math.MaxInt})
	require.ErrorContains(t, err, "too large")
	_, err = a.Detail(ctx, mockFixtureHost, "not-a-number")
	require.Error(t, err)
}

func TestICIMSSearchFiltersAndPagination(t *testing.T) {
	type job struct {
		id    string
		title string
		cat   string
		ptype string
	}
	jobs := []job{{"1", "Backend Engineer", "100", "2049"}, {"2", "Frontend Engineer", "100", "2050"}, {"3", "Account Manager", "200", "2049"}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		var b strings.Builder
		b.WriteString(`<!DOCTYPE html><html><body><form id="searchForm"><input name="searchKeyword"/><select name="searchCategory"><option value="">(All)</option><option value="100">Engineering</option><option value="200">Sales</option></select><select name="searchPositionType"><option value="">(All)</option><option value="2049">Full-Time</option><option value="2050">Part-Time</option></select></form><ul class="iCIMS_JobsTable">`)
		for _, j := range jobs {
			if (len(q["searchCategory"]) > 0 && !slices.Contains(
				q["searchCategory"],
				j.cat,
			)) || (len(q["searchPositionType"]) > 0 && !slices.Contains(q["searchPositionType"], j.ptype)) {
				continue
			}
			fmt.Fprintf(
				&b,
				`<li class="iCIMS_JobCardItem"><span class="sr-only field-label">Location</span><span>US-TX-Austin</span><a class="iCIMS_Anchor" href="/jobs/%s/x/job"><h3>%s</h3></a></li>`,
				j.id,
				j.title,
			)
		}
		b.WriteString(`</ul></body></html>`)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte(b.String()))
	}))
	t.Cleanup(srv.Close)
	a := NewICIMSAdapter(testHTTP)
	a.baseURL = func(string) string { return srv.URL }
	ctx := t.Context()

	for _, tc := range []struct {
		f      FilterSet
		wantID []string
	}{
		{FilterSet{"category": {"Engineering"}}, []string{"1", "2"}},
		{FilterSet{"category": {"engineering"}, "positionType": {"Part-Time"}}, []string{"2"}},
		{FilterSet{"category": {"Engineering", "Sales"}}, []string{"1", "2", "3"}},
	} {
		res, err := a.Search(ctx, mockFixtureHost, SearchParams{Filters: tc.f})
		require.NoError(t, err)
		assert.Equal(t, tc.wantID, jobIDs(res.Jobs))
	}
	_, err := a.Search(ctx, mockFixtureHost, SearchParams{Filters: FilterSet{"department": {"Engineering"}}})
	require.ErrorContains(t, err, "unknown filter key")
	_, err = a.Search(ctx, mockFixtureHost, SearchParams{Filters: FilterSet{"category": {"Nonexistent"}}})
	require.ErrorContains(t, err, `filter value "Nonexistent" not found`)

	for _, up := range []int{1, 5, 10, 17, 20, 50} {
		for _, total := range []int{0, 1, 20, 41, 60, 101} {
			t.Run(fmt.Sprintf("up%d_total%d", up, total), func(t *testing.T) {
				totalPagesUp := (total + up - 1) / up
				ms := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					pr, _ := strconv.Atoi(r.URL.Query().Get("pr"))
					pr = max(pr, 0)
					start, end := pr*up, min((pr+1)*up, total)
					var b strings.Builder
					fmt.Fprintf(
						&b,
						`<!DOCTYPE html><html><body><form id="searchForm"><input name="searchKeyword"/><select name="searchLocation"><option value=""></option><option value="1-1-Austin">TX Austin US</option></select></form><div class="iCIMS_PagingBatch">Page %d of %d</div><ul class="iCIMS_JobsTable">`,
						pr+1,
						totalPagesUp,
					)
					for id := start + 1; id <= end; id++ {
						fmt.Fprintf(
							&b,
							`<li class="iCIMS_JobCardItem"><span class="sr-only field-label">Location</span><span>US-TX-Austin</span><a class="iCIMS_Anchor" href="/jobs/%d/job-title/job"><h3>Job %d</h3></a></li>`,
							id,
							id,
						)
					}
					b.WriteString(`</ul></body></html>`)
					w.Header().Set("Content-Type", "text/html; charset=utf-8")
					w.Write([]byte(b.String()))
				}))
				t.Cleanup(ms.Close)
				ap := NewICIMSAdapter(testHTTP)
				ap.baseURL = func(string) string { return ms.URL }
				assertPaginationSweep(t, ap, mockFixtureHost, total, true)
			})
		}
	}
}
