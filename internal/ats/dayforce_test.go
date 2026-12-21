package ats

import (
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/amikai/openings-mcp/internal/provider/dayforce"
)

func newTestDayforceAdapter(t *testing.T) *DayforceAdapter {
	t.Helper()
	srv := dayforce.NewMockServer()
	t.Cleanup(srv.Close)
	a, err := NewDayforceAdapter(srv.URL, srv.Client())
	require.NoError(t, err)
	return a
}

func TestDayforceContract(t *testing.T) {
	a := newTestDayforceAdapter(t)
	runAdapterContract(t, adapterContract{
		name: "dayforce", adapter: a, rosterCheck: map[string]string{"pca": "Packaging Corporation of America"},
		careersURLs: map[string]string{
			"pca":   "https://jobs.dayforcehcm.com/en-US/pca/CANDIDATEPORTAL",
			"costa": "https://jobs.dayforcehcm.com/en-GB/costa/CANDIDATEPORTAL", "no-such-company": "",
		},
		parseURLs: []urlCase{
			{"https://jobs.dayforcehcm.com/en-US/pca/CANDIDATEPORTAL", "pca"},
			{"https://jobs.dayforcehcm.com/en-GB/costa/CANDIDATEPORTAL", "costa"},
			{"https://jobs.dayforcehcm.com/en-US/pca/CANDIDATEPORTAL/jobs/62374", "pca"},
			{"https://jobs.dayforcehcm.com/pca/CANDIDATEPORTAL", "pca"},
			{"https://jobs.dayforcehcm.com/en-US/PCA/candidateportal", "pca"},
			{"https://jobs.dayforcehcm.com/en-US/notinaroster/CANDIDATEPORTAL", "notinaroster/candidateportal"},
			{"https://jobs.dayforcehcm.com/unknown/CANDIDATEPORTAL", "unknown/candidateportal"},
			{"https://jobs.dayforcehcm.com/fr-CA/unknown/CANDIDATEPORTAL", "unknown/candidateportal/fr-CA"},
			{"https://jobs.dayforcehcm.com/en-US/unknown/CANDIDATEPORTAL", "unknown/candidateportal"},
			{"https://jobs.dayforcehcm.com/FR-ca/unknown/CANDIDATEPORTAL", "unknown/candidateportal/fr-CA"},
			{"https://jobs.dayforcehcm.com/en-US/pca/someotherboard", "pca/someotherboard"},
			{"https://us1234.dayforcehcm.com/CandidatePortal/en-US/pca", "pca"},
			{"https://us1234.dayforcehcm.com/CandidatePortal/en-US/mydayforce/Site/alljobs", "mydayforce/alljobs"},
			{"https://us1234.dayforcehcm.com/CandidatePortal/fr-ca/unknown/Site/CANDIDATEPORTAL", "unknown/candidateportal/fr-CA"},
			{"https://www.mydayforce.com/CandidatePortal/en-US/pca", "pca"},
			{"https://jobs.dayforcehcm.com/", ""}, {"https://jobs.dayforcehcm.com/api/geo/pca/jobposting/search", ""},
			{"https://jobs.dayforcehcm.com/api/auth/csrf", ""}, {"https://jobs.dayforcehcm.com/_next/static/chunks/foo.js", ""},
			{"https://jobs.dayforcehcm.com/_next/foo", ""}, {"https://jobs.dayforcehcm.com/profile", ""},
			{"https://jobs.dayforcehcm.com/en-US/pca", ""}, {"https://jobs.dayforcehcm.com/en-US/pca/jobs/62374", ""},
			{"https://jobs.dayforcehcm.com/en-US/profile", ""}, {"https://jobs.dayforcehcm.com", ""},
			{"https://example.com/pca/CANDIDATEPORTAL", ""}, {"https://us1234.dayforcehcm.com/CandidatePortal/en-US", ""},
		},
		slug: "pca", searchTotal: 352, searchJobsLen: pageSize,
		firstJob: &JobSummary{
			JobID: "62333",
			Title: "General Laborer- Wallula",
			URL:   "https://jobs.dayforcehcm.com/en-US/pca/CANDIDATEPORTAL/jobs/62333",
		},
		filterKeys: []string{"department"}, filterContains: map[string][]string{"pay_class": {"Full-time"}, "pay_type": {"Salary"}},
		detailID: strconv.Itoa(dayforce.MockJobID), detailNoHTML: true,
		detail: &JobDetail{
			JobID:   strconv.Itoa(dayforce.MockJobID),
			Title:   "Electrical Engineering Co Op/Intern - All Mills",
			Company: "Packaging Corporation of America",
			URL:     "https://jobs.dayforcehcm.com/en-US/pca/CANDIDATEPORTAL/jobs/62374",
		},
		detailNotFoundID: strconv.Itoa(dayforce.MockNotFoundJobID), unknownSlug: "no-such-company",
	})

	p1, p2 := mustSearch(t, a, "pca", SearchParams{Page: 1}), mustSearch(t, a, "pca", SearchParams{Page: 2})
	assert.Equal(t, "60828", p1.Jobs[pageSize-1].JobID)
	assert.Equal(t, "62244", p2.Jobs[0].JobID)
	assert.NotContains(t, jobIDs(p1.Jobs), p2.Jobs[0].JobID)

	findJob := func(slug string, page int, id string) JobSummary {
		for _, j := range mustSearch(t, a, slug, SearchParams{Page: page}).Jobs {
			if j.JobID == id {
				return j
			}
		}
		t.Fatalf("job %s not found", id)
		return JobSummary{}
	}
	assert.Contains(t, findJob("pca", 1, "62239").Location, "Remote")
	assert.Contains(t, findJob("pca", 1, "62239").Location, "Tomahawk, WI 54487, USA")
	assert.Equal(t, "Europe", findJob("mymilacron", 1, strconv.Itoa(dayforce.MockNullLocationJobID)).Location)
	assert.Equal(t, "Remote", findJob("mymilacron", 2, strconv.Itoa(dayforce.MockNullPostingLocationsJobID)).Location)

	assert.NotEqual(t, p1.Jobs[0].JobID, mustSearch(t, a, "pca", SearchParams{Location: "Chicago, Illinois, United States"}).Jobs[0].JobID)
	assert.Equal(t, "62239", mustSearch(t, a, "pca", SearchParams{Location: "  Remote  "}).Jobs[0].JobID)
	assert.Equal(t, 0, mustSearch(t, a, "emptyboard/candidateportal", SearchParams{}).TotalCount)
	assertSearchErr(t, a, "badculture/candidateportal", SearchParams{}, "site-info")
	nossr1 := mustSearch(t, a, "nossr/candidateportal", SearchParams{Page: 1})
	nossr99 := mustSearch(t, a, "nossr/candidateportal", SearchParams{Page: 99})
	assert.Empty(t, nossr99.Jobs)
	assert.Equal(t, nossr1.TotalCount, nossr99.TotalCount)

	assert.Equal(t, []string{"true", "false"}, mustFilters(t, a, "pca")["travel_required"])
	for _, tc := range []struct {
		f       FilterSet
		wantErr bool
	}{
		{FilterSet{"pay_type": {"Salary"}}, false}, {FilterSet{"pay_type": {"NoSuchPayType"}}, true},
		{FilterSet{"travel_required": {"true"}}, false}, {FilterSet{"travel_required": {"maybe"}}, true},
		{FilterSet{"unknown_key": {"x"}}, true}, {FilterSet{"pay_type": {"Salary", "Hourly"}}, true},
	} {
		_, err := a.Search(t.Context(), "pca", SearchParams{Filters: tc.f})
		assert.Equal(t, tc.wantErr, err != nil)
	}

	assert.Empty(t, mustDetail(t, a, "jdemea/candidateportal", strconv.Itoa(dayforce.MockNullCurrencyJobID)).Location)
	dNullHdr := mustDetail(t, a, "ara/candidateportal", strconv.Itoa(dayforce.MockNullDescriptionHeaderJobID))
	assert.NotEmpty(t, dNullHdr.Description)
	assert.NotContains(t, dNullHdr.Description, "<p")
	assertDetailErr(t, a, "pca", "not-a-number", "")

	for _, tc := range []struct {
		slug    string
		culture string
	}{{"otherns/otherboard", "en-US"}, {"otherns/otherboard/fr-CA", "fr-CA"}} {
		_, board, err := a.resolveSlug(tc.slug)
		require.NoError(t, err)
		assert.Equal(t, tc.culture, board.Culture())
		assert.Zero(t, board.JobBoardID)
	}
	assert.NotEmpty(t, mustFilters(t, a, "otherns/otherboard"))
	_, board, err := a.resolveSlug("otherns/otherboard")
	require.NoError(t, err)
	id, err := a.jobBoardID(t.Context(), &board)
	require.NoError(t, err)
	assert.Equal(t, 1, id)
}
