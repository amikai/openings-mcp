package ats

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/amikai/openings-mcp/internal/provider/recruitee"
)

const remoteLocation = "remote"

func TestRecruiteeContract(t *testing.T) {
	srv := recruitee.NewMockServer()
	t.Cleanup(srv.Close)
	a := NewRecruiteeAdapter(testHTTP, nil)
	a.baseURL = func(string) string { return srv.URL }

	runAdapterContract(t, adapterContract{
		name: "recruitee", adapter: a, rosterLen: len(recruitee.Companies),
		parseURLs: []urlCase{
			{"https://bunq.recruitee.com/o/role-1", "bunq"},
			{"https://" + recruitee.MockNonRosterSlug + ".recruitee.com/o/job", recruitee.MockNonRosterSlug},
			{"https://www.recruitee.com", ""}, {"https://api.recruitee.com", ""}, {"https://careers.google.com/jobs", ""},
		},
		slug: recruitee.MockSlug, searchTotal: -1, searchCheckAll: true, searchCheckDate: true,
		query: "Fraud Ops Expert", queryFirstTitle: "Fraud Ops Expert", location: "Amsterdam",
		filterContains: map[string][]string{"city": {"Amsterdam"}, "country": {"Netherlands"}, "department": {"Support & Operations"}},
		detailID:       "2675345", detail: &JobDetail{
			Title:    "Fraud Ops Expert",
			Company:  "bunq",
			Location: "Sofia, Bulgaria; Amsterdam, Netherlands; İstanbul, Türkiye",
			PostedAt: "2026-07-13",
		},
		detailNoHTML: true, detailNotFoundID: "no-such-id", detailNotFound: "pass a job_id exactly as returned",
	})

	r1, r2 := mustSearch(t, a, recruitee.MockSlug, SearchParams{}), mustSearch(t, a, recruitee.MockSlug, SearchParams{})
	assert.Equal(t, jobIDs(r1.Jobs), jobIDs(r2.Jobs))
	assert.True(t, strings.HasPrefix(r1.Jobs[0].PostedAt, "20"))

	assert.NotEmpty(t, mustSearch(t, a, recruitee.MockSlug, SearchParams{Filters: FilterSet{"city": {"Sofia"}}}).Jobs)
	for _, tc := range []struct {
		key string
		val string
	}{{"city", "Amsterdam"}, {"country", "Netherlands"}} {
		assert.Contains(t, jobIDs(allSearchJobs(t, a, recruitee.MockSlug, SearchParams{Filters: FilterSet{tc.key: {tc.val}}})), "2675345")
	}

	jobs, _, err := a.dump(t.Context(), recruitee.MockSlug)
	require.NoError(t, err)
	for _, j := range jobs {
		if j.summary.JobID == "2675345" {
			assert.Equal(t, "Support & Operations", j.orgUnit)
		}
	}
	assertSearchErr(
		t,
		a,
		recruitee.MockSlug,
		SearchParams{Filters: FilterSet{"unsupported-recruitee-filter": {"unused"}}},
		"city, country, department, employmentType, experience",
	)

	a.baseURL = func(slug string) string {
		if slug == "missing" {
			return srv.URL + "/missing"
		}
		return srv.URL
	}
	assertSearchErr(t, a, "missing", SearchParams{}, "not found upstream")

	nullSrv := recruitee.NewNullMockServer()
	t.Cleanup(nullSrv.Close)
	aNull := NewRecruiteeAdapter(testHTTP, nil)
	aNull.baseURL = func(string) string { return nullSrv.URL }
	assert.Zero(t, mustSearch(t, aNull, "minimal", SearchParams{Location: remoteLocation}).TotalCount)
	assert.Empty(t, mustSearch(t, aNull, "minimal", SearchParams{}).Jobs[0].Location)
}
