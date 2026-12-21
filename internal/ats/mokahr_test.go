package ats

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/amikai/openings-mcp/internal/provider/mokahr"
)

// mockMokaHRSlug is the careers site the provider mock server serves: two
// captured pages of five postings each on a board that reports 35, then a
// captured past-the-end page.
const mockMokaHRSlug = mokahr.MockOrgID + "/" + mokahr.MockSiteID

func testMokaHRAdapter(t *testing.T) *MokaHRAdapter {
	t.Helper()
	srv := mokahr.NewMockServer()
	t.Cleanup(srv.Close)
	a, err := NewMokaHRAdapter(srv.URL, testHTTP)
	require.NoError(t, err)
	// The captured pages hold five postings each, so the board read only
	// spans more than one request at this size.
	a.dumpPageSize = mokahr.MockPageSize
	return a
}

func TestMokaHRContract(t *testing.T) {
	a := testMokaHRAdapter(t)
	runAdapterContract(t, adapterContract{
		name: "mokahr", adapter: a, rosterLen: len(mokahr.Companies),
		parseURLs: []urlCase{
			{"https://app.mokahr.com/social-recruitment/high-flyer/140576", "high-flyer/140576"},
			{"https://app.mokahr.com/social-recruitment/high-flyer/140576#/job/7dcd6fde-84f1-4deb-890c-f1f275df", "high-flyer/140576"},
			{"https://APP.MokaHR.com/social-recruitment/Moka/118263", "moka/118263"},
			{"https://app.mokahr.com/campus_apply/moka/118263", "moka/118263"},
			{"https://app.mokahr.com/campus-recruitment/moka/118263", "moka/118263"},
			{"https://app.mokahr.com/social-recruitment/high-flyer", ""}, {"https://app.mokahr.com/login", ""},
			{"https://jobs.example.com/social-recruitment/high-flyer/140576", ""},
		},
		slug: mockMokaHRSlug, searchTotal: mokahr.MockTotal, searchJobsLen: mokahr.MockPageSize,
		firstJob: &JobSummary{
			JobID:    mokahr.MockJobID,
			Title:    "多模态理解（数据/算法）研究员",
			PostedAt: "2026-06-25",
			Location: "Beijing, China; Hangzhou, Zhejiang, China",
			URL:      "https://app.mokahr.com/social-recruitment/high-flyer/140576#/job/" + mokahr.MockJobID,
		},
		query: "CLIP", queryTotal: 1, queryFirstTitle: "多模态理解（数据/算法）研究员",
		filterContains: map[string][]string{"category": {"深度学习研究员", "职能部门", "法务团队"}},
		detailID:       mokahr.MockJobID, detailNoHTML: true, detailContains: []string{"【团队使命】"},
		detail: &JobDetail{
			JobID:    mokahr.MockJobID,
			Title:    "多模态理解（数据/算法）研究员",
			Company:  "DeepSeek",
			PostedAt: "2026-06-25",
			Location: "Beijing, China; Hangzhou, Zhejiang, China",
			URL:      "https://app.mokahr.com/social-recruitment/high-flyer/140576#/job/" + mokahr.MockJobID,
		},
		detailNotFoundID: mokahr.MockUnknownJobID, detailNotFound: "job_id exactly as returned by the job search",
		unknownSlug: mokahr.MockUnknownOrgID + "/1", unknownSlugErr: "not found upstream",
	})
	for _, c := range a.Roster() {
		assert.Contains(t, c.Slug, "/")
	}

	for _, j := range mustSearch(t, a, mockMokaHRSlug, SearchParams{Query: "研究员"}).Jobs {
		assert.Contains(t, j.Title, "研究员")
	}

	facets, err := a.facets(t.Context(), mokaHRSite{org: mokahr.MockOrgID, site: mokahr.MockSiteID})
	require.NoError(t, err)
	for _, tc := range []struct {
		loc string
		ids []int
	}{{"hangzhou", []int{31373}}, {"Zhejiang", []int{31373}}, {"Gongshu", nil}} {
		ids, ok := facets.locationIDsFor(tc.loc)
		assert.Equal(t, tc.ids != nil, ok)
		if tc.ids != nil {
			assert.Equal(t, tc.ids, ids)
		}
	}

	district := mustSearch(t, a, mockMokaHRSlug, SearchParams{Location: "Gongshu"})
	assert.Equal(t, 9, district.TotalCount)
	for _, j := range district.Jobs {
		assert.Contains(t, j.Location, "Hangzhou")
		assert.NotContains(t, j.Location, "Gongshu")
	}

	for _, slug := range []string{mockMokaHRSlug, mokahr.MockOrgID + "/" + mokahr.MockZeroTotalSiteID} {
		all := mustSearch(t, a, slug, SearchParams{Query: "团队"})
		assert.Equal(t, 2*mokahr.MockPageSize, all.TotalCount)
		assert.Len(t, all.Jobs, all.TotalCount)
	}

	noLoc := mokahr.MockNoLocationOrgID + "/" + mokahr.MockNoLocationSiteID
	assert.Empty(t, mustSearch(t, a, noLoc, SearchParams{}).Jobs[0].Location)
	assertSearchErr(t, a, noLoc, SearchParams{Location: "Shanghai"}, "does not publish per-job locations")
	assert.Empty(t, mustFilters(t, a, noLoc))
	assertSearchErr(t, a, noLoc, SearchParams{Filters: FilterSet{"city": {"Shanghai"}}}, "publishes no filter dimensions at all")

	fs := mustFilters(t, a, mockMokaHRSlug)
	assert.Equal(t, []string{"Beijing", "Hangzhou", "Ulanqab"}, fs["city"])
	for key, vals := range fs {
		for _, v := range vals {
			mustSearch(t, a, mockMokaHRSlug, SearchParams{Filters: FilterSet{key: {v}}})
		}
	}
	assert.Equal(t, "采购团队", mustSearch(t, a, mockMokaHRSlug, SearchParams{Filters: FilterSet{"city": {"Ulanqab"}}}).Jobs[0].Title)
	assert.Equal(t, 2, mustSearch(t, a, mockMokaHRSlug, SearchParams{Filters: FilterSet{"category": {"运维"}}}).TotalCount)
	assertSearchErr(t, a, mockMokaHRSlug, SearchParams{Filters: FilterSet{"department": {"DeepSeek"}}}, "valid keys: category, city")
	assertSearchErr(t, a, mockMokaHRSlug, SearchParams{Filters: FilterSet{"city": {"Shenzhen"}}}, "Beijing, Hangzhou, Ulanqab")
	assertSearchErr(t, a, "high-flyer", SearchParams{}, "including its site id")

	for _, tc := range []struct {
		total int
		ps    int
		want  int
	}{
		{0, 50, 1}, {1, 50, 1}, {50, 50, 1}, {51, 50, 2}, {100, 50, 2}, {1284, 50, 26}, {maxMokaHRCandidates, 50, 40}, {-1, 50, 1}, {35, 0, 1},
	} {
		got := mokaHRPageCount(tc.total, tc.ps)
		assert.Equal(t, tc.want, got)
		if tc.total > 0 && tc.ps > 0 {
			assert.GreaterOrEqual(t, got*tc.ps, tc.total)
			assert.Less(t, (got-1)*tc.ps, tc.total)
		}
	}
	// A roster company resolves by slug and keeps its display name; an
	// unlisted site falls back to naming itself after its tenant.
	site, err := resolveMokaHRSite("HIGH-FLYER/140576")
	require.NoError(t, err)
	assert.Equal(t, mokaHRSite{
		org:  "high-flyer",
		site: "140576",
		name: "DeepSeek",
	}, site)
	site, err = resolveMokaHRSite("someco/99")
	require.NoError(t, err)
	assert.Equal(t, mokaHRSite{
		org:  "someco",
		site: "99",
		name: "someco",
	}, site)
	_, err = resolveMokaHRSite("someco")
	require.ErrorContains(t, err, "unknown company")
}
