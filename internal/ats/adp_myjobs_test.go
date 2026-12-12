package ats

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/amikai/openings-mcp/internal/provider/adp_myjobs"
)

func TestADPMyJobsContract(t *testing.T) {
	srv := adp_myjobs.NewMockServer()
	t.Cleanup(srv.Close)
	a := NewADPMyJobsAdapter(testHTTP, nil)
	a.careerBase, a.listingBase = srv.URL, srv.URL

	runAdapterContract(t, adapterContract{
		name: "adp_myjobs", adapter: a, rosterLen: -1, buildRegistry: true, hostPattern: true,
		parseURLs: []urlCase{
			{"https://myjobs.adp.com/guitarcenterexternal/cx", "guitarcenterexternal"},
			{"https://myjobs.adp.com/GuitarCenterExternal/cx/job/123", "guitarcenterexternal"},
			{"https://workforcenow.adp.com/mascsr/default/mdf/recruitment/recruitment.html?cid=abc", ""},
			{"https://jobs.adp.com/en/jobs/", ""}, {"https://example.com/guitarcenterexternal", ""},
		},
		slug: adp_myjobs.MockSlug, searchTotal: 3, searchJobsLen: 3, query: "teacher", queryTotal: 1,
		detailID: "1002", detail: &JobDetail{JobID: "1002"},
	})

	fs := mustFilters(t, a, adp_myjobs.MockSlug)
	assert.Equal(t, []string{"Pennsylvania", "Utah"}, fs["state"])
	assert.Equal(t, []string{"Full-time", "Part-time"}, fs["position_type"])
	// A board may configure two dimensions under one label; both stay reachable.
	assert.Equal(t, []string{"Nebraska"}, fs["state_2"])
	assert.Contains(t, strings.ToLower(mustSearch(t, a, adp_myjobs.MockSlug, SearchParams{Query: "teacher"}).Jobs[0].Title), "teacher")

	utah := mustSearch(t, a, adp_myjobs.MockSlug, SearchParams{Filters: FilterSet{"state": {"Utah"}}})
	assert.Equal(t, 1, utah.TotalCount)
	assert.Contains(t, utah.Jobs[0].Location, "Orem")
	assert.Equal(t, 1, mustSearch(t, a, adp_myjobs.MockSlug, SearchParams{Filters: FilterSet{"state": {"utah"}}}).TotalCount)
	assert.Equal(
		t,
		0,
		mustSearch(t, a, adp_myjobs.MockSlug, SearchParams{Filters: FilterSet{"state": {"Utah"}, "position_type": {"Full-time"}}}).TotalCount,
	)

	assertSearchErr(t, a, adp_myjobs.MockSlug, SearchParams{Location: "Orem"}, "location is not supported")
	assertSearchErr(t, a, adp_myjobs.MockSlug, SearchParams{Filters: FilterSet{"brand": {"anything"}}}, `unknown filter key "brand"`)
	assertSearchErr(t, a, adp_myjobs.MockSlug, SearchParams{Filters: FilterSet{"state": {"Atlantis"}}}, "not found")
	assertSearchErr(t, a, adp_myjobs.MockSlug, SearchParams{Filters: FilterSet{"state": {"Utah", "Pennsylvania"}}}, "one value per search")

	assert.Equal(t, "area_of_interest", adpFilterKey("Area of Interest", "FIELD3"))
	assert.Equal(t, "full_time_part_time", adpFilterKey("Full-Time/Part-Time", "FIELD3"))
	assert.Equal(t, "salaried_hourly", adpFilterKey("Salaried / Hourly", "FIELD2"))
	// A label that normalizes to nothing falls back to the slot code.
	assert.Equal(t, "field4", adpFilterKey("  ", "FIELD4"))
}
