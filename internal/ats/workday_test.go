package ats

import (
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/amikai/openings-mcp/internal/provider/workday"
)

func testWorkdayAdapter(t *testing.T) (*WorkdayAdapter, *[][]byte) {
	t.Helper()
	mock := workday.NewMockServer(workday.MockNvidiaJobsRsp, workday.MockNvidiaJobDetailRsp)
	t.Cleanup(mock.Close)
	var bodies [][]byte
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		bodies = append(bodies, body)
		req, _ := http.NewRequestWithContext(r.Context(), r.Method, mock.URL+r.URL.Path, strings.NewReader(string(body)))
		req.Header = r.Header.Clone()
		rsp, err := http.DefaultClient.Do(req)
		if !assert.NoError(t, err) {
			return
		}
		defer rsp.Body.Close()
		w.Header().Set("Content-Type", rsp.Header.Get("Content-Type"))
		w.WriteHeader(rsp.StatusCode)
		io.Copy(w, rsp.Body)
	}))
	t.Cleanup(proxy.Close)
	a := NewWorkdayAdapter(testHTTP)
	a.baseURL = func(workday.Company) string { return proxy.URL }
	a.siteBaseURL = func(workday.CareersSite) string { return proxy.URL }
	return a, &bodies
}

func TestWorkdayContract(t *testing.T) {
	a, bodies := testWorkdayAdapter(t)
	runAdapterContract(t, adapterContract{
		name: "workday", adapter: a, rosterLower: true, rosterCheck: map[string]string{"fox": "", "dowjones": ""}, buildRegistry: true,
		parseURLs: []urlCase{
			{"https://nvidia.wd5.myworkdayjobs.com/en-US/NVIDIAExternalCareerSite", "nvidia"},
			{"https://stripe.wd5.myworkdayjobs.com/en-US/Stripe_Careers/job/SF/Eng_1", "https://stripe.wd5.myworkdayjobs.com/Stripe_Careers"},
			{"https://jobs.lever.co/acme", ""},
		},
		slug: "nvidia", filterKeys: []string{"jobFamilyGroup", "timeType"}, filterContains: map[string][]string{"jobFamilyGroup": {"Engineering"}},
		detailID: "/job/Israel-Tel-Aviv/Software-Golang-Kubernetes-Engineer_JR2020442", detail: &JobDetail{Title: "Senior Software Golang Kubernetes Engineer"},
		detailNoHTML: true, detailContains: []string{"NVIDIA Networking"}, unknownSlug: "not-a-tenant", unknownSlugErr: "careers URL",
	})

	roster := a.Roster()
	orig := roster[0]
	roster[0] = CompanyInfo{Slug: "mutated", Name: "Mutated"}
	assert.Equal(t, orig, a.Roster()[0])

	*bodies = nil
	res := mustSearch(t, a, "nvidia", SearchParams{Query: "golang"})
	require.Len(t, *bodies, 1)
	assert.Equal(t, 27, res.TotalCount)
	assertJobSummary(
		t,
		JobSummary{JobID: "/job/Israel-Tel-Aviv/Software-Golang-Kubernetes-Engineer_JR2020442", Title: "Software Golang Kubernetes Engineer"},
		res.Jobs[0],
	)

	*bodies = nil
	mustSearch(t, a, "nvidia", SearchParams{Location: "   "})
	require.Len(t, *bodies, 1)

	*bodies = nil
	assertSearchErr(t, a, "nvidia", SearchParams{Page: math.MaxInt}, "smaller page")
	assert.Empty(t, *bodies)

	for _, tc := range []struct {
		p   SearchParams
		key string
		id  string
	}{
		{SearchParams{Filters: FilterSet{"timeType": {"Full time"}}}, "timeType", "5509c0b5959810ac0029943377d47364"},
		{SearchParams{Location: "Tel Aviv"}, "locations", "c7769ee377291036b08490819096b8bf"},
	} {
		*bodies = nil
		mustSearch(t, a, "nvidia", tc.p)
		require.Len(t, *bodies, 2)
		var real struct {
			AppliedFacets map[string][]string
		}
		require.NoError(t, json.Unmarshal((*bodies)[1], &real))
		assert.Equal(t, []string{tc.id}, real.AppliedFacets[tc.key])
	}

	for _, tc := range []struct {
		p   SearchParams
		err string
	}{
		{SearchParams{Location: "Tel Aviv", Filters: FilterSet{"locations": {"Israel, Tel Aviv"}}}, "locations"},
		{SearchParams{Filters: FilterSet{"timeType": {"Part time"}}}, "Full time"},
		{SearchParams{Filters: FilterSet{"bogus": {"x"}}}, "jobFamilyGroup"},
	} {
		assertSearchErr(t, a, "nvidia", tc.p, tc.err)
	}
	assertDetailErr(t, a, "nvidia", "garbage", "")

	urlSlug := "https://stripe.wd5.myworkdayjobs.com/Stripe_Careers"
	res = mustSearch(t, a, urlSlug, SearchParams{})
	assert.Equal(t, "stripe", mustDetail(t, a, urlSlug, res.Jobs[0].JobID).Company)

	// Empty externalPath skipped; null facetParameter / descriptor handled.
	mock := workday.NewMockServer(
		[]byte(`{"total":3,"jobPostings":[{"title":"Kept","externalPath":"/job/Somewhere/Kept_JR1","locationsText":"Somewhere","postedOn":"Posted Today"},{"title":"Empty","externalPath":""},{"title":"NoPath"}]}`),
		nil,
	)
	t.Cleanup(mock.Close)
	aSkip := NewWorkdayAdapter(testHTTP)
	aSkip.baseURL = func(workday.Company) string { return mock.URL }
	assert.Equal(t, []string{"/job/Somewhere/Kept_JR1"}, jobIDs(mustSearch(t, aSkip, "nvidia", SearchParams{}).Jobs))

	flat := flattenFacets([]workday.FacetNode{{FacetParameter: workday.NewOptNilString("jobFamilyGroup"), Values: []workday.FacetNode{{FacetParameter: workday.OptNilString{
		Set:  true,
		Null: true,
	}, Values: []workday.FacetNode{
		{Descriptor: workday.NewOptNilString("Engineering"), ID: workday.NewOptString("guid-1")},
		{Descriptor: workday.OptNilString{Set: true, Null: true}, ID: workday.NewOptString("guid-2")},
	}}}}})
	assert.Equal(t, []flatFacet{{param: "jobFamilyGroup", label: "Engineering", id: "guid-1"}}, flat)
}
