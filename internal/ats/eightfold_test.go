package ats

import (
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/amikai/openings-mcp/internal/provider/eightfold"
)

func TestEightfoldContract(t *testing.T) {
	mock := eightfold.NewMockServer()
	t.Cleanup(mock.Close)
	a := NewEightfoldAdapter(testHTTP)
	a.baseURL = func(string) string { return mock.URL }

	runAdapterContract(t, adapterContract{
		name: "eightfold", adapter: a, buildRegistry: true, rosterCheck: map[string]string{"eaton": "Eaton"},
		parseURLs: []urlCase{
			{"https://eaton.eightfold.ai/careers/job/687237347150", "eaton"},
			{"https://some-other-tenant.eightfold.ai/careers", ""}, {"https://jobs.lever.co/acme", ""},
		},
		slug: "eaton", searchTotal: 1330, searchJobsLen: 20,
		firstJob:       &JobSummary{JobID: "549798858854", Title: "Vice President - Prin Software Eng"},
		filterContains: map[string][]string{"businessarea": {"Technology"}, "country": {"Taiwan"}},
		detailID:       strconv.Itoa(eightfold.MockPositionID), detail: &JobDetail{Title: "Vice President - Prin Software Eng", Company: "Eaton"},
		detailNoHTML: true, detailNotFoundID: "1", detailNotFound: "not found", unknownSlug: "not-a-tenant", unknownSlugErr: "roster tenant slug",
	})

	assert.Contains(t, mustSearch(t, a, "eaton", SearchParams{}).Jobs[0].URL, "/careers/job/549798858854")
	res := mustSearch(t, a, "eaton", SearchParams{Query: "engineer", Location: "New York"})
	assert.Equal(t, 43, res.TotalCount)
	for _, j := range res.Jobs {
		assert.Contains(t, j.Location, "New York")
	}
	assert.NotContains(t, mustFilters(t, a, "eaton"), "include_remote")
	mustSearch(t, a, "eaton", SearchParams{Filters: FilterSet{"country": {"Taiwan"}}})
	assert.Equal(t, 112, mustSearch(t, a, "eaton", SearchParams{Filters: FilterSet{"businessarea": {"Technology"}}}).TotalCount)
	assertSearchErr(t, a, "eaton", SearchParams{Filters: FilterSet{"bogus": {"x"}}}, "businessarea")
	assertSearchErr(t, a, "eaton", SearchParams{Filters: FilterSet{"businessarea": {"Not A Real Area"}}}, "Technology")
	assertDetailErr(t, a, "eaton", "garbage", "")
	mustSearch(t, a, "eaton", SearchParams{Page: 1 << 40})
}
