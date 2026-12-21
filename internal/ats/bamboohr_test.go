package ats

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/amikai/openings-mcp/internal/provider/bamboohr"
)

func testBambooHRAdapter(t *testing.T, srv *httptest.Server) *BambooHRAdapter {
	t.Helper()
	t.Cleanup(srv.Close)
	a := NewBambooHRAdapter(testHTTP, nil)
	a.baseURL = func(string) string { return srv.URL }
	return a
}

func TestBambooHRContract(t *testing.T) {
	a := testBambooHRAdapter(t, bamboohr.NewMockServer())
	runAdapterContract(t, adapterContract{
		name: "bamboohr", adapter: a, rosterLen: len(bamboohr.Companies),
		parseURLs: []urlCase{
			{"https://concept2.bamboohr.com/careers/43", "concept2"},
			{"https://" + bamboohr.MockNonRosterSlug + ".bamboohr.com/careers", bamboohr.MockNonRosterSlug},
			{"https://www.bamboohr.com/careers/", ""}, {"https://documentation.bamboohr.com/reference", ""}, {"https://careers.google.com/jobs", ""},
		},
		slug: bamboohr.MockSlug, searchTotal: 5, searchJobsLen: 5, searchCheckAll: true,
		query: "IT Operations", queryFirstTitle: "IT Operations Lead", location: "Ottawa",
		filterContains: map[string][]string{
			"department":     {"Software Development - SmartMix"},
			"employmentType": {"Full-Time"},
			"workplaceType":  {"Hybrid"},
		},
		detailNotFoundID: "999999", detailNotFound: "pass a job_id exactly as returned",
	})

	for _, j := range mustSearch(t, a, bamboohr.MockSlug, SearchParams{}).Jobs {
		assert.NotEmpty(t, j.Location)
		// The list feed carries no posting date, so summaries can't either.
		assert.Empty(t, j.PostedAt)
	}
	assert.NotEmpty(t, mustSearch(t, a, bamboohr.MockSlug, SearchParams{Query: "SmartMix"}).Jobs)
	assert.Equal(t, bamboohr.MockNullsJobID, mustSearch(t, a, bamboohr.MockSlug, SearchParams{Query: "concrete"}).Jobs[0].JobID)
	assert.Equal(
		t,
		"292",
		mustSearch(t, a, bamboohr.MockSlug, SearchParams{Filters: FilterSet{"department": {"Software Development - SmartMix"}}}).Jobs[0].JobID,
	)
	assertSearchErr(
		t,
		a,
		bamboohr.MockSlug,
		SearchParams{Filters: FilterSet{"unsupported-bamboohr-filter": {"unused"}}},
		"department, employmentType, workplaceType",
	)

	d := mustDetail(t, a, "curtinmaritime", bamboohr.MockJobID)
	assertJobDetail(
		t,
		JobDetail{
			Title:    "Vessel Chef",
			Company:  "Curtin Maritime",
			Location: "Long Beach, California, United States",
			PostedAt: "2025-04-22",
			URL:      "https://curtinmaritime.bamboohr.com/careers/201",
		},
		*d,
	)
	assert.Contains(t, d.Description, "Curtin Maritime")
	assert.NotContains(t, d.Description, "<p>")
	assert.Equal(t, bamboohr.MockNonRosterSlug, mustDetail(t, a, bamboohr.MockNonRosterSlug, bamboohr.MockJobID).Company)

	aVar := testBambooHRAdapter(t, bamboohr.NewVarietyMockServer())
	assert.NotEmpty(t, mustSearch(t, aVar, bamboohr.MockVarietySlug, SearchParams{Location: remoteLocation}).Jobs)
	tug := mustSearch(t, aVar, bamboohr.MockVarietySlug, SearchParams{Query: "Tugboat Engineer"}).Jobs[0]
	assertJobSummary(t, JobSummary{JobID: "339", Location: "Long Beach, California, United States"}, tug)

	aFb := testBambooHRAdapter(t, httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"meta":{"totalCount":1},"result":{"jobOpening":{"jobOpeningShareUrl":"https://ashteadtechnology.bamboohr.com/careers/35","jobOpeningName":"Workshop Technician","jobOpeningStatus":"Open","jobCategoryId":null,"departmentId":null,"departmentLabel":"","employmentStatusLabel":"Full-Time","location":{"city":null,"state":null,"postalCode":null,"addressCountry":null},"atsLocation":{"country":"United Kingdom","countryId":"GB","state":null,"city":null},"description":"<p>Workshop role</p>","compensation":null,"datePosted":"2025-01-15","minimumExperience":null,"locationType":"0","seekPromoted":false},"formFields":{}}}`))
	})))
	assertJobDetail(t, JobDetail{Title: "Workshop Technician", Location: "United Kingdom"}, *mustDetail(t, aFb, "ashteadtechnology", "35"))

	assert.Zero(t, mustSearch(t, testBambooHRAdapter(t, bamboohr.NewEmptyMockServer()), "zapier", SearchParams{}).TotalCount)
	aRedir := testBambooHRAdapter(t, bamboohr.NewRedirectMockServer())
	assertSearchErr(t, aRedir, "no-such-tenant", SearchParams{}, `"no-such-tenant" not found upstream`)
	assertDetailErr(t, aRedir, "no-such-tenant", "1", `"no-such-tenant" not found upstream`)
}
