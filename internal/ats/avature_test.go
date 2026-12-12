package ats

import (
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/amikai/openings-mcp/internal/provider/avature"
)

// avatureMockSlug is a roster slug used only for mock-backed tests. The
// adapter overrides baseURL to the mock server, so live DNS is never hit.
const avatureMockSlug = "bloomberg.avature.net/careers"

func testAvatureAdapter(t *testing.T, mockPortal string) *AvatureAdapter {
	t.Helper()
	mock := avature.NewMockServer()
	t.Cleanup(mock.Close)
	a := NewAvatureAdapter(testHTTP)
	a.baseURL = func(string) string { return mock.URL + mockPortal }
	return a
}

func TestAvatureContract(t *testing.T) {
	a := testAvatureAdapter(t, "/careers")
	runAdapterContract(t, adapterContract{
		name: "avature", adapter: a, buildRegistry: true, rosterCheck: map[string]string{"koch.avature.net/careers": "Koch Industries"},
		parseURLs: []urlCase{
			{"https://koch.avature.net/en_US/careers/SearchJobs", "koch.avature.net/careers"},
			{"https://bloomberg.avature.net/careers/JobDetail/Some-Job/123", "bloomberg.avature.net/careers"},
			{"https://dpdhlgroup.avature.net/en_US/jobs/SearchJobs", "dpdhlgroup.avature.net/jobs"},
			{"https://careers.unifiservice.com/careers/SearchJobs", "careers.unifiservice.com/careers"},
			{"https://bloomberg.avature.net/", ""}, {"https://www.avature.net/career-sites/", ""},
			{"https://unknown-custom-domain.example.com/careers/SearchJobs", ""}, {"https://boards.greenhouse.io/x", ""},
		},
		slug: avatureMockSlug, searchTotal: 436, searchJobsLen: pageSize,
		firstJob: &JobSummary{
			JobID:    "20873",
			Title:    "Enterprise Services - FXGO Tradedesk, Client Services Specialist - Singapore",
			Location: "Singapore, Singapore",
		},
		query: "engineer", queryTotal: 281, detailID: "20873",
		detail: &JobDetail{
			JobID:    "20873",
			Title:    "Enterprise Services - FXGO Tradedesk, Client Services Specialist - Singapore",
			Company:  "Bloomberg",
			Location: "Singapore",
		},
		detailContains: []string{"FXGO"}, detailNotFoundID: "999999999", detailNotFound: "not found",
		unknownSlug: "not-a-company", unknownSlugErr: "unknown company",
	})

	ctx := t.Context()
	res, err := a.Search(ctx, avatureMockSlug, SearchParams{})
	require.NoError(t, err)
	assert.Equal(t, 22, res.TotalPages)
	assert.Contains(t, res.Jobs[0].URL, "/JobDetail/")
	// Job 13 comes from the second upstream fetch (jobOffset=12).
	assert.Equal(t, "20826", res.Jobs[12].JobID)

	res, err = a.Search(ctx, avatureMockSlug, SearchParams{Query: "engineer"})
	require.NoError(t, err)
	assert.Equal(t, "18312", res.Jobs[0].JobID)

	res, err = a.Search(ctx, avatureMockSlug, SearchParams{Query: "zzzznonexistentkeyword12345"})
	require.NoError(t, err)
	assert.Equal(t, 0, res.TotalCount)

	fs, err := a.Filters(ctx, avatureMockSlug)
	require.NoError(t, err)
	assert.Empty(t, fs)

	for _, tc := range []struct {
		slug string
		p    SearchParams
		err  string
	}{
		{avatureMockSlug, SearchParams{Location: "London"}, "location filtering is not supported"},
		{avatureMockSlug, SearchParams{Filters: FilterSet{"category": {"x"}}}, "no filters are available"},
		{avatureMockSlug, SearchParams{Page: math.MaxInt}, "too large"},
		{"careers.example.com/careers", SearchParams{}, "unknown company"},
	} {
		_, err := a.Search(ctx, tc.slug, tc.p)
		require.ErrorContains(t, err, tc.err)
	}

	res, err = testAvatureAdapter(t, "/nolegend").Search(ctx, avatureMockSlug, SearchParams{})
	require.NoError(t, err)
	// The fixture replays the same 6 jobs for any offset, so the dedupe
	// guard stops the walk after one fetch.
	require.Len(t, res.Jobs, 6)
	assert.Equal(t, 7, res.TotalCount)
	assert.Equal(t, "Atlanta, Georgia", res.Jobs[0].Location)
}

// TestAvatureSearchPaginationSweep walks every unified page over a grid of
// portal page sizes and board sizes, with and without the results legend.
// The union must be exactly jobs 1..N in order; legend portals must report
// exact totals on every page.
func TestAvatureSearchPaginationSweep(t *testing.T) {
	for _, legend := range []bool{true, false} {
		for _, up := range []int{1, 6, 12, 20, 25} {
			for _, total := range []int{0, 1, 20, 41, 60} {
				t.Run(fmt.Sprintf("legend%v_up%d_total%d", legend, up, total), func(t *testing.T) {
					srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						off, _ := strconv.Atoi(r.URL.Query().Get("jobOffset"))
						off = max(off, 0)
						end := min(off+up, total)
						var b strings.Builder
						b.WriteString(`<!DOCTYPE html><html><body>`)
						if legend {
							fmt.Fprintf(
								&b,
								`<div class="list-controls__text__legend" aria-label="%d results">%d-%d of %d results</div>`,
								total,
								off+1,
								end,
								total,
							)
						}
						for id := off + 1; id <= end; id++ {
							fmt.Fprintf(
								&b,
								`<article class="article article--result"><h3><a class="link" href="https://mock.avature.net/careers/JobDetail/Job-%d/%d">Job %d</a></h3><span class="list-item-location">Testville</span></article>`,
								id,
								id,
								id,
							)
						}
						if end < total {
							fmt.Fprintf(&b, `<a class="paginationNextLink" href="/careers/SearchJobs/?jobOffset=%d">Next</a>`, end)
						}
						b.WriteString(`</body></html>`)
						w.Header().Set("Content-Type", "text/html; charset=utf-8")
						w.Write([]byte(b.String()))
					}))
					t.Cleanup(srv.Close)
					a := NewAvatureAdapter(testHTTP)
					a.baseURL = func(string) string { return srv.URL + "/careers" }
					assertPaginationSweep(t, a, avatureMockSlug, total, legend)
				})
			}
		}
	}
}
