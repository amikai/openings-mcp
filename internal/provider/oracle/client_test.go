package oracle

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/PuerkitoBio/goquery"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAPI(t *testing.T) {
	srv := NewMockServer()
	t.Cleanup(srv.Close)
	c, err := NewClient(srv.URL, WithClient(srv.Client()))
	require.NoError(t, err)
	lang := NewOptString("en")
	sp := func(f string) SearchJobsParams {
		return SearchJobsParams{
			OnlyData:       SearchJobsOnlyDataTrue,
			Fields:         NewOptString(siteSearchFields),
			Finder:         f,
			AcceptLanguage: lang,
			OraIrcLanguage: lang,
		}
	}
	dp := func(f string) GetJobDetailParams {
		return GetJobDetailParams{
			OnlyData:       GetJobDetailOnlyDataTrue,
			Fields:         NewOptString(siteDetailFields),
			Finder:         f,
			AcceptLanguage: lang,
			OraIrcLanguage: lang,
		}
	}

	got, err := c.SearchJobs(t.Context(), sp("findReqs;siteNumber=CX_1,facetsList=NONE,limit=3,offset=0"))
	require.NoError(t, err)
	require.Len(t, got.Items, 1)
	p := got.Items[0]
	assert.Equal(t, 1330, p.TotalJobsCount)
	assert.Equal(t, 3, p.Limit)
	require.Len(t, p.RequisitionList, 3)
	first := p.RequisitionList[0]
	assert.Equal(t, "361564", first.ID.Or(""))
	assert.Equal(t, "Cardiologist - Echo / Imaging", first.Title.Or(""))
	assert.Equal(t, "Phoenix, AZ, United States", first.PrimaryLocation.Or(""))
	assert.Equal(t, time.Date(2026, time.July, 14, 0, 0, 0, 0, time.UTC), first.PostedDate.Or(time.Time{}))
	assert.True(t, first.WorkplaceTypeCode.IsNull())

	got, err = c.SearchJobs(t.Context(), sp(`findReqs;siteNumber=CX_1,facetsList=NONE,limit=3,offset=0,keyword="analyst"`))
	require.NoError(t, err)
	assert.Equal(t, 33, got.Items[0].TotalJobsCount)
	assert.Contains(t, got.Items[0].RequisitionList[0].Title.Or(""), "Analyst")

	got, err = c.SearchJobs(t.Context(), sp("findReqs;siteNumber=CX_1,facetsList=TITLES;LOCATIONS;CATEGORIES;WORKPLACE_TYPES;POSTING_DATES;WORK_LOCATIONS;ORGANIZATIONS,limit=1,offset=0"))
	require.NoError(t, err)
	p = got.Items[0]
	assert.Len(t, p.TitlesFacet, 10)
	assert.Len(t, p.LocationsFacet, 10)
	assert.Len(t, p.CategoriesFacet, 10)
	assert.Len(t, p.WorkplaceTypesFacet, 1)
	assert.Len(t, p.PostingDatesFacet, 3)
	assert.Len(t, p.WorkLocationsFacet, 10)
	assert.Len(t, p.OrganizationsFacet, 8)
	assert.Equal(t, "NURSING", p.TitlesFacet[0].ID.Or(""))
	assert.EqualValues(t, 300000006426003, p.LocationsFacet[2].ID.Or(0))
	assert.Equal(t, "Rochester, MN, United States", p.LocationsFacet[2].Name.Or(""))
	assert.Equal(t, "ORA_ON_SITE", p.WorkplaceTypesFacet[0].ID.Or(""))
	assert.EqualValues(t, 7, p.PostingDatesFacet[0].ID.Or(0))
	assert.EqualValues(t, 300000034547579, p.WorkLocationsFacet[0].ID.Or(0))
	assert.EqualValues(t, 1, p.OrganizationsFacet[0].ID.Or(0))

	det, err := c.GetJobDetail(t.Context(), dp(`ById;Id="386920",siteNumber=CX_1`))
	require.NoError(t, err)
	require.Len(t, det.Items, 1)
	job := det.Items[0]
	assert.Equal(t, "386920", job.ID.Or(""))
	assert.Equal(t, "Senior Analyst - ATS", job.Title.Or(""))
	assert.Equal(t, "Phoenix, AZ, United States", job.PrimaryLocation.Or(""))
	assert.Contains(t, job.ExternalDescriptionStr.Or(""), "Access Technologies and Systems")
	assert.Contains(t, job.ExternalQualificationsStr.Or(""), "Cadence/Epic certification")
	assert.Equal(t, "2026-07-14T14:00:09Z", job.ExternalPostedStartDate.Or(time.Time{}).Format(time.RFC3339))

	det, err = c.GetJobDetail(t.Context(), dp(`ById;Id="999999999999",siteNumber=CX_1`))
	require.NoError(t, err)
	assert.Empty(t, det.Items)
}

func TestSiteAndDiscovery(t *testing.T) {
	for _, tc := range []struct {
		name, html, rawURL, wantErr, wantJobURL string
		want                                    Site
	}{
		{
			"modern", string(readMock("careers_page_rsp.html")),
			"https://fa-euwp-saasfaprod1.fa.ocs.oraclecloud.com/hcmUI/CandidateExperience/en/sites/Mayo-US/jobs", "",
			"https://fa-euwp-saasfaprod1.fa.ocs.oraclecloud.com/hcmUI/CandidateExperience/en/sites/Mayo-US/job/386920",
			Site{"https://fa-euwp-saasfaprod1.fa.ocs.oraclecloud.com/hcmUI/CandidateExperience/en/sites/Mayo-US/jobs", "https://fa-euwp-saasfaprod1.fa.ocs.oraclecloud.com:443", "Mayo-US", "CX_1", "en"},
		},
		{
			"legacy", `<html><head><base href="/hcmUI/CandidateExperience/en/sites/CX_1001"/></head></html>`,
			"https://elzw.fa.em8.oraclecloud.com/hcmUI/CandidateExperience/en/sites/CX_1001/jobs", "", "",
			Site{"https://elzw.fa.em8.oraclecloud.com/hcmUI/CandidateExperience/en/sites/CX_1001/jobs", "https://elzw.fa.em8.oraclecloud.com", "CX_1001", "CX_1001", "en"},
		},
		{"unrecognized", `<html><head><base href="/careers"/></head></html>`, "https://example.com/careers", "unrecognized candidate experience path", "", Site{}},
	} {
		doc, err := goquery.NewDocumentFromReader(strings.NewReader(tc.html))
		require.NoError(t, err)
		u, err := url.Parse(tc.rawURL)
		require.NoError(t, err)
		got, err := parseSiteDocument(doc, u)
		if tc.wantErr != "" {
			assert.ErrorContains(t, err, tc.wantErr)
			continue
		}
		require.NoError(t, err)
		assert.Equal(t, tc.want, got)
		if tc.wantJobURL != "" {
			assert.Equal(t, tc.wantJobURL, got.JobURL("386920"))
		}
	}

	sc := &SiteClient{site: Site{SiteNumber: "CX_1"}}
	gotFinder, err := sc.searchFinder(SearchRequest{
		Keyword: `analyst "data"`, Limit: 25, Offset: 50, Facets: []Facet{FacetTitle, FacetLocation, FacetTitle},
		Filters: map[Facet][]string{FacetLocation: {"300000006426003"}, FacetWorkplaceType: {"ORA_ON_SITE", "ORA_REMOTE"}},
	})
	require.NoError(t, err)
	assert.Equal(t, `findReqs;siteNumber=CX_1,facetsList=TITLES;LOCATIONS,limit=25,offset=50,sortBy=POSTING_DATES_DESC,keyword="analyst \"data\"",selectedLocationsFacet=300000006426003,selectedWorkplaceTypesFacet=ORA_ON_SITE;ORA_REMOTE`, gotFinder)
	_, err = sc.searchFinder(SearchRequest{Limit: 20, Filters: map[Facet][]string{FacetLocation: {"1,siteNumber=CX_2"}}})
	assert.ErrorContains(t, err, "contains finder syntax")

	srv := NewMockServer()
	t.Cleanup(srv.Close)
	c, err := DiscoverClient(t.Context(), srv.URL+"/hcmUI/CandidateExperience/en/sites/Mayo-US/jobs", srv.Client())
	require.NoError(t, err)
	assert.Equal(t, "CX_1", c.Site().SiteNumber)
	assert.Equal(t, srv.URL, c.Site().APIBaseURL)
	search, err := c.Search(t.Context(), SearchRequest{Limit: 3})
	require.NoError(t, err)
	assert.Equal(t, 1330, search.Total)
	require.Len(t, search.Jobs, 3)
	assert.Equal(t, "361564", search.Jobs[0].ID)
	assert.Equal(t, "Cardiologist - Echo / Imaging", search.Jobs[0].Title)
	facets, err := c.Search(t.Context(), SearchRequest{Limit: 1, Facets: AllFacets()})
	require.NoError(t, err)
	assert.Equal(t, "7", facets.Facets[FacetPostingDate][0].ID)
	assert.Equal(t, "300000034547579", facets.Facets[FacetWorkLocation][0].ID)
	assert.Equal(t, "1", facets.Facets[FacetOrganization][0].ID)
	detail, err := c.Detail(t.Context(), "386920")
	require.NoError(t, err)
	assert.Equal(t, "Senior Analyst - ATS", detail.Title)
	assert.Contains(t, detail.DescriptionHTML, "Access Technologies and Systems")
	assert.Equal(t, srv.URL+"/hcmUI/CandidateExperience/en/sites/Mayo-US/job/386920", detail.URL)
	_, err = c.Detail(t.Context(), "999999999999")
	assert.True(t, errors.Is(err, ErrJobNotFound))

	jc, err := NewSiteClient(Site{APIBaseURL: "https://example.com", SiteNumber: "CX_1"}, &http.Client{Transport: rtFunc(func(r *http.Request) (*http.Response, error) {
		assert.Equal(t, "application/json", r.Header.Get("Accept"))
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"items":[{"TotalJobsCount":0,"Limit":1,"Offset":0,"requisitionList":[],"titlesFacet":[],"locationsFacet":[],"categoriesFacet":[],"postingDatesFacet":[],"workLocationsFacet":[],"organizationsFacet":[],"workplaceTypesFacet":[]}]}`))}, nil
	})})
	require.NoError(t, err)
	_, err = jc.Search(t.Context(), SearchRequest{Limit: 1})
	require.NoError(t, err)

	for _, limit := range []int{-1, 0, 101} {
		_, err := sc.Search(t.Context(), SearchRequest{Limit: limit})
		assert.ErrorContains(t, err, "limit must be between 1 and 100")
	}
	_, err = sc.Search(t.Context(), SearchRequest{Limit: 20, Offset: -1})
	assert.ErrorContains(t, err, "offset must be >= 0")
	for _, tc := range []struct {
		in, wantErr string
		want        Facet
	}{{"location", "", FacetLocation}, {" WORKPLACE-TYPE ", "", FacetWorkplaceType}, {"salary", "unknown facet", ""}} {
		got, err := ParseFacet(tc.in)
		if tc.wantErr != "" {
			require.ErrorContains(t, err, tc.wantErr)
			continue
		}
		require.NoError(t, err)
		assert.Equal(t, tc.want, got)
	}
}

func TestCompanies(t *testing.T) {
	require.NotEmpty(t, Companies)
	for i, c := range Companies {
		assert.NotEmpty(t, c.Name)
		assert.True(t, strings.HasSuffix(c.Host, ".oraclecloud.com") && c.Host == strings.ToLower(c.Host))
		assert.NotEmpty(t, c.Site)
		assert.NotEmpty(t, c.SiteNumber)
		_, ok := CompaniesByKey[companyKey(c.Host, c.SiteNumber)]
		assert.True(t, ok)
		if i > 0 {
			assert.LessOrEqual(t, Companies[i-1].Name, c.Name)
		}
	}
	c := Company{"Mayo Clinic", "fa-euwp-saasfaprod1.fa.ocs.oraclecloud.com", "Mayo-US", "CX_1"}
	assert.Equal(t, "https://fa-euwp-saasfaprod1.fa.ocs.oraclecloud.com/hcmUI/CandidateExperience/en/sites/Mayo-US/jobs", c.CareersURL())
	assert.Equal(t, "https://fa-euwp-saasfaprod1.fa.ocs.oraclecloud.com", c.APIBaseURL())
	for _, tc := range []struct{ yaml, wantErr string }{
		{"- company: X\n  host: example.com\n  site: CX_1\n  site_number: CX_1\n", "oraclecloud.com"},
		{"- company: X\n  host: foo.oraclecloud.com.example.com\n  site: CX_1\n  site_number: CX_1\n", "oraclecloud.com"},
		{"- company: A\n  host: jpmc.fa.oraclecloud.com\n  site: CX_1001\n  site_number: CX_1001\n- company: B\n  host: jpmc.fa.oraclecloud.com\n  site: other\n  site_number: CX_1001\n", "duplicate host/site_number"},
	} {
		_, err := loadCompanies([]byte(tc.yaml))
		require.ErrorContains(t, err, tc.wantErr)
	}
}

type rtFunc func(*http.Request) (*http.Response, error)

func (f rtFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
