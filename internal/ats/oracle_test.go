package ats

import (
	"context"
	"math"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/amikai/openings-mcp/internal/provider/oracle"
)

const oracleMayoKey = "fa-euwp-saasfaprod1.fa.ocs.oraclecloud.com/CX_1"

func TestOracleContract(t *testing.T) {
	mock := oracle.NewMockServer()
	t.Cleanup(mock.Close)
	proxy, urls := recordingQueryProxy(t, mock.URL)
	a := NewOracleAdapter(testHTTP)
	a.baseURL = func(oracle.Company) string { return proxy.URL }
	mayo := oracleCompanySlug(oracle.CompaniesByKey[oracleMayoKey])

	runAdapterContract(t, adapterContract{
		name: "oracle", adapter: a, rosterLen: len(oracle.Companies), buildRegistry: true,
		parseURLs: []urlCase{
			{"https://fa-euwp-saasfaprod1.fa.ocs.oraclecloud.com/hcmUI/CandidateExperience/en/sites/Mayo-US/job/386920", mayo},
			{
				"https://fa-example.fa.us2.oraclecloud.com/hcmUI/CandidateExperience/en-US/sites/Acme/jobs",
				"https://fa-example.fa.us2.oraclecloud.com/hcmUI/CandidateExperience/en-US/sites/Acme/jobs",
			},
			{
				"http://fa-example.fa.us2.oraclecloud.com/hcmUI/CandidateExperience/en/sites/Acme/job/123?source=test",
				"https://fa-example.fa.us2.oraclecloud.com/hcmUI/CandidateExperience/en/sites/Acme/jobs",
			},
			{"https://fa-example.oraclecloud.com.example.com/hcmUI/CandidateExperience/en/sites/Acme/jobs", ""},
			{"https://fa-example.fa.us2.oraclecloud.com:8443/hcmUI/CandidateExperience/en/sites/Acme/jobs", ""},
			{"https://fa-example.fa.us2.oraclecloud.com/fscmUI/faces/FuseWelcome", ""},
			{"https://objectstorage.us-phoenix-1.oraclecloud.com/hcmUI/CandidateExperience/en/sites/Acme/jobs", ""},
			{"https://jobs.lever.co/acme", ""},
		},
		slug: mayo,
		filterContains: map[string][]string{
			"location": {"Rochester, MN, United States"}, "category": {"Direct Patient Care"},
			"workplace-type": {"On-site"}, "posting-date": {"Less than 7 days"},
		},
		detailID: "386920", detail: &JobDetail{
			JobID:    "386920",
			Title:    "Senior Analyst - ATS",
			Company:  "Mayo Clinic",
			Location: "Phoenix, AZ, United States",
			PostedAt: "2026-07-14",
		},
		detailNoHTML: true, detailContains: []string{"Access Technologies and Systems", "Qualifications"},
		detailNotFoundID: "999999999999", detailNotFound: "pass a job_id exactly as returned",
		unknownSlug: "not-a-company", unknownSlugErr: "careers URL",
	})

	roster := a.Roster()
	orig := roster[0]
	roster[0] = CompanyInfo{Slug: "mutated", Name: "Mutated"}
	assert.Equal(t, orig, a.Roster()[0])

	*urls = nil
	res := mustSearch(t, a, mayo, SearchParams{Query: " analyst ", Page: 2})
	assert.Equal(t, 33, res.TotalCount)
	assert.Equal(t, 2, res.TotalPages)
	assertJobSummary(
		t,
		JobSummary{
			JobID:    "385004",
			Title:    "Quality Analyst - FDA Regulated Manufacturing",
			Location: "Rochester, MN, United States",
			PostedAt: "2026-06-23",
		},
		res.Jobs[0],
	)
	assert.Contains(t, res.Jobs[0].URL, "/sites/Mayo-US/job/385004")
	finder := lastQueryParams(t, *urls).Get("finder")
	assert.Contains(t, finder, "limit=20,offset=20")
	assert.Contains(t, finder, `keyword="analyst"`)

	*urls = nil
	assertSearchErr(t, a, mayo, SearchParams{Page: math.MaxInt}, "smaller page")
	assert.Empty(t, *urls)

	*urls = nil
	mustSearch(t, a, mayo, SearchParams{Location: "Rochester", Filters: FilterSet{"workplace-type": {"on-SITE"}}})
	require.Len(t, *urls, 2)
	finder = lastQueryParams(t, *urls).Get("finder")
	assert.Contains(t, finder, "selectedLocationsFacet=300000006426003")
	assert.Contains(t, finder, "selectedWorkplaceTypesFacet=ORA_ON_SITE")

	assertSearchErr(t, a, mayo, SearchParams{Filters: FilterSet{"bogus": {"x"}}}, "workplace-type")
	assertSearchErr(t, a, mayo, SearchParams{Filters: FilterSet{"category": {"Not a category"}}}, "Direct Patient Care")
	assertSearchErr(t, a, mayo, SearchParams{Location: "Rochester", Filters: FilterSet{"location": {"United States"}}}, "also set in filters")

	rawURL := "https://fa-example.fa.us2.oraclecloud.com/hcmUI/CandidateExperience/en/sites/Acme/jobs"
	called := false
	a.discoverSite = func(_ context.Context, u string, _ *http.Client) (oracle.Site, error) {
		called = true
		return oracle.Site{
			CareersURL: u,
			APIBaseURL: a.baseURL(oracle.Company{}),
			Site:       "Acme",
			SiteNumber: "CX_1",
			Language:   "en",
		}, nil
	}
	assert.Equal(t, 1330, mustSearch(t, a, rawURL, SearchParams{}).TotalCount)
	assert.True(t, called)

	desc := oracleDescription(&oracle.Job{
		DescriptionHTML:      "<p>Main description.</p>",
		QualificationsHTML:   "<p>Must know Go.</p>",
		ResponsibilitiesHTML: " ",
	})
	assert.Contains(t, desc, "Main description.")
	assert.Contains(t, desc, "Qualifications")
	assert.NotContains(t, desc, "Responsibilities")
	assert.NotContains(t, desc, "<p>")
}
