package successfactors

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/PuerkitoBio/goquery"
	"github.com/amikai/openings-mcp/internal/provider/mockhttp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClientParseAndCompanies(t *testing.T) {
	srv := NewMockServer()
	t.Cleanup(srv.Close)
	c := NewClient(srv.URL, srv.Client())

	got, err := c.Search(t.Context(), &SearchRequest{Query: "engineer"})
	require.NoError(t, err)
	assert.Equal(t, 633, got.TotalCount)
	require.Len(t, got.Jobs, 25)
	assert.Equal(t, Job{"1414343333", "Developer Associate", "Bangalore, IN, 560066"}, got.Jobs[0])

	filtered, err := c.Search(t.Context(), &SearchRequest{Query: "engineer", Filters: map[string]string{"department": "Software-Design and Development", "country": "DE"}})
	require.NoError(t, err)
	assert.NotEmpty(t, filtered.Jobs)
	empty, err := c.Search(t.Context(), &SearchRequest{Query: "zzzznonexistentkeyword12345"})
	require.NoError(t, err)
	assert.Empty(t, empty.Jobs)
	assert.Zero(t, empty.TotalCount)

	det, err := c.JobDetail(t.Context(), "1414343333")
	require.NoError(t, err)
	assert.Equal(t, "1414343333", det.ID)
	assert.Equal(t, "Developer Associate", det.Title)
	assert.Equal(t, "Bangalore, IN, 560066", det.Location)
	assert.Equal(t, "SAP", det.Employer)
	assert.NotEmpty(t, det.DescriptionHTML)
	_, err = c.JobDetail(t.Context(), "999999999")
	require.ErrorIs(t, err, ErrJobNotFound)

	// A 5xx (or any non-parse failure) is a distinct error from ErrJobNotFound,
	// so callers checking errors.Is don't mistake an outage for an expired job ID.
	for _, tc := range []struct {
		h    http.HandlerFunc
		want string
	}{
		{mockhttp.Status(http.StatusInternalServerError), "500"},
		{mockhttp.HTML([]byte(`<html><title>Maintenance</title><body>Try again later</body></html>`)), "unrecognized detail page"},
	} {
		s := httptest.NewServer(tc.h)
		_, err := NewClient(s.URL, s.Client()).JobDetail(t.Context(), "1")
		s.Close()
		require.ErrorContains(t, err, tc.want)
		assert.NotErrorIs(t, err, ErrJobNotFound)
	}

	fv, err := c.FacetValues(t.Context(), &SearchRequest{Query: "engineer"})
	require.NoError(t, err)
	assert.Contains(t, fv.Facets["country"], FacetOption{"DE", "Germany", 192})
	assert.Contains(t, fv.Facets["department"], FacetOption{"Software-Design and Development", "", 208})

	doc := func(s string) *goquery.Document {
		d, err := goquery.NewDocumentFromReader(strings.NewReader(s))
		require.NoError(t, err)
		return d
	}
	fileDoc := func(p string) *goquery.Document {
		b, err := os.ReadFile(p)
		require.NoError(t, err)
		return doc(string(b))
	}

	jobs, total, err := parseSearchHTML(fileDoc("testdata/search_rsp.html"))
	require.NoError(t, err)
	assert.Equal(t, 633, total)
	assert.Equal(t, Job{"1414343333", "Developer Associate", "Bangalore, IN, 560066"}, jobs[0])
	for _, tc := range []struct {
		d       *goquery.Document
		total   int
		wantErr bool
	}{
		// parseResultsTotal must not hardcode the English connector word between
		// the two <b> tags: RWE's site defaults to German ("Ergebnisse <b>1 – 25</b>
		// von <b>205</b>"), observed live returning total=0 before this was fixed
		// to just take the last <b>-tagged number regardless of locale text.
		{doc(`<span class="keywordsearch-icon"></span><span class="paginationLabel">Ergebnisse <b>1 – 25</b> von <b>205</b></span>`), 205, false},
		// A tenant that configures no department dropdown at all (observed live on
		// Borealis and E.ON) must not be mistaken for an unrecognized page — only
		// the keyword search icon is a reliable "this is the search form" signal.
		{doc(`<span class="keywordsearch-icon"></span><select id="optionsFacetsDD_country"></select>`), 0, false},
		// A genuine zero-result page keeps the search form (and its department
		// dropdown) but has no result rows and no pagination label; that must read
		// as an empty search, not an error.
		{fileDoc("testdata/search_no_results_rsp.html"), 0, false},
		{doc(`<html><body>unusual response</body></html>`), 0, true},
	} {
		gj, gt, err := parseSearchHTML(tc.d)
		if tc.wantErr {
			require.Error(t, err)
			continue
		}
		require.NoError(t, err)
		assert.Empty(t, gj)
		assert.Equal(t, tc.total, gt)
	}

	d, ok := parseJobDetailHTML(fileDoc("testdata/job_detail_rsp.html"), "1414343333")
	require.True(t, ok)
	assert.Equal(t, "Developer Associate", d.Title)
	assert.Equal(t, "Bangalore, IN, 560066", d.Location)
	assert.Equal(t, "SAP", d.Employer)
	assert.NotEmpty(t, d.PostedAtRaw)
	assert.Contains(t, d.DescriptionHTML, "Application Engineering")
	// The errorpage a not-found job ID redirects to (see openapi.yaml) renders
	// 200 but carries no itemprop="title" marker at all.
	_, ok = parseJobDetailHTML(fileDoc("testdata/job_detail_not_found_rsp.html"), "999999999")
	assert.False(t, ok)

	for _, tc := range []struct {
		id, html string
		want     *JobDetailResponse
	}{
		// Some tenants (e.g. adidas, Eastman) omit the location/employer/date meta
		// tags entirely from their detail-page template; those fields must come
		// back empty rather than erroring.
		{"1382210733", `<div itemscope itemtype="http://schema.org/JobPosting"><h1><span itemprop="title">Senior Manager, Materials Innovation Scaling</span></h1><span itemprop="description"><span class="jobdescription"><p>Job summary.</p></span></span></div>`, &JobDetailResponse{ID: "1382210733", Title: "Senior Manager, Materials Innovation Scaling", DescriptionHTML: "<p>Job summary.</p>"}},
		// Some tenants (e.g. jobs.telefonica.com, issue #196) render the title as
		// <h1 itemprop="title"> instead of a span, put the jobdescription class on
		// the itemprop="description" element itself instead of a nested span, and
		// carry the address in addressLocality/addressRegion/addressCountry metas
		// with no streetAddress.
		{"1395282033", `<div itemscope itemtype="http://schema.org/JobPosting"><meta itemprop="addressLocality" content="LIMA"><meta itemprop="addressRegion" content="LIM"><meta itemprop="addressCountry" content="PE"><meta itemprop="datePosted" content="Thu Jul 16 02:01:00 UTC 2026"><meta itemprop="hiringOrganization" content="Telefónica"><h1 itemprop="title">Ejecutivo Asociado de Nómina</h1><span itemprop="description" class="jobdescription"><p><strong>Misión del puesto:</strong></p></span></div>`, &JobDetailResponse{"1395282033", "Ejecutivo Asociado de Nómina", "LIMA, LIM, PE", "Telefónica", "Thu Jul 16 02:01:00 UTC 2026", "<p><strong>Misión del puesto:</strong></p>"}},
		// Multi-brand SuccessFactors tenants (Endress+Hauser, Knorr-Bremse,
		// MediaMarktSaturn) omit itemprop="title" while still setting og:title and a
		// "… Détails du poste | Company" document title. Description remains on
		// itemprop="description".
		{"1385729333", `<html><head><title>Pilote S&amp;OP &amp; Planification (h/f) Détails du poste | Endress+Hauser</title><meta property="og:title" content="Pilote S&amp;OP &amp; Planification (h/f)"></head><body><span itemprop="description" class="jobdescription"><p>Chez Endress+Hauser.</p></span></body></html>`, &JobDetailResponse{ID: "1385729333", Title: "Pilote S&OP & Planification (h/f)", DescriptionHTML: "<p>Chez Endress+Hauser.</p>"}},
	} {
		g, ok := parseJobDetailHTML(doc(tc.html), tc.id)
		require.True(t, ok)
		assert.Equal(t, tc.want, g)
	}
	assert.Equal(t, "Account Manager", titleFromDocumentTitle("Account Manager Job Details | Knorr-Bremse"))
	assert.Equal(t, "Pilote S&OP", titleFromDocumentTitle("Pilote S&OP Détails du poste | Endress+Hauser"))
	assert.Empty(t, titleFromDocumentTitle("Jobs at Endress+Hauser"))
	assert.Empty(t, titleFromDocumentTitle(""))

	// facetValues can return an empty facets.map on tenants/queries with no
	// configured or matching filter dimensions (observed live on adidas and
	// Eastman); that must decode as an empty, non-nil map, not an error.
	var emptyFV facetValuesJSON
	require.NoError(t, json.Unmarshal([]byte(`{"facets":{"map":{}}}`), &emptyFV))
	assert.Empty(t, emptyFV.toResponse().Facets)

	require.NotEmpty(t, Companies)
	for i, co := range Companies {
		assert.Equal(t, co, CompaniesByHost[co.Host])
		if i > 0 {
			assert.Less(t, Companies[i-1].Name, co.Name)
		}
	}
	assert.Equal(t, "https://jobs.sap.com/search/", Company{Name: "SAP", Host: "jobs.sap.com"}.CareersURL())
	for _, tc := range []struct{ data, want string }{
		{"- company: Acme\n  host: jobs.acme.com\n- company: Other\n  host: jobs.acme.com\n", "duplicate host"},
		{"- company: Acme\n  host: Jobs.acme.com\n", "lowercase"},
		{"- company: Acme\n  host: jobs.acme.com:443\n", "invalid host"},
		{"- company: Acme\n  host: \"\"\n", "host is required"},
	} {
		_, err := loadCompanies([]byte(tc.data))
		assert.ErrorContains(t, err, tc.want)
	}
}
