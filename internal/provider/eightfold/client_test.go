package eightfold

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/amikai/openings-mcp/internal/provider/roster"
	"github.com/go-faster/jx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClient(t *testing.T) {
	srv := NewMockServer()
	t.Cleanup(srv.Close)
	c, err := NewClient(srv.URL)
	require.NoError(t, err)
	ctx := t.Context()

	res, err := c.Search(ctx, SearchParams{Domain: MockDomain})
	require.NoError(t, err)
	assert.Equal(t, 1330, res.Data.Count)
	require.Len(t, res.Data.Positions, 10)
	first := res.Data.Positions[0]
	assert.Equal(t, []any{
		int64(MockPositionID),
		"Vice President - Prin Software Eng",
		[]string{"Bengaluru, Karnataka, India"},
		"Software Engineering",
		"hybrid",
		"/careers/job/549798858854",
	},
		[]any{first.ID, first.Name, first.Locations, first.Department.Value, first.WorkLocationOption.Value, first.PositionUrl})
	// Facet dimensions come back on every search response, not just a dedicated
	// filters endpoint: Filters() reads them from here.
	var names []string
	for _, f := range res.Data.FilterDef.SmartFilters {
		names = append(names, f.FilterName)
	}
	assert.Subset(t, names, []string{"businessarea", "employmenttype", "city"})

	// Query and location are real server-side filters: count narrows from 1330
	// to 43 and every result matches both.
	qres, err := c.Search(ctx, SearchParams{
		Domain:   MockDomain,
		Query:    NewOptString("engineer"),
		Location: NewOptString("New York"),
	})
	require.NoError(t, err)
	assert.Equal(t, 43, qres.Data.Count)
	require.Len(t, qres.Data.Positions, 10)
	for _, p := range qres.Data.Positions {
		assert.Contains(t, p.Locations[0], "New York")
	}

	// The hand-built filter_<facetName> query param (undocumented, recovered from
	// live browser traffic; see testdata/search_filter_req.hurl) actually
	// narrows results server-side.
	fres, err := SearchFiltered(ctx, FilteredSearch{
		BaseURL: srv.URL,
		Params:  SearchParams{Domain: MockDomain},
		Filters: map[string][]string{"businessarea": {"technology"}},
	})
	require.NoError(t, err)
	assert.Equal(t, 112, fres.Data.Count)

	dres, err := c.PositionDetails(ctx, PositionDetailsParams{PositionID: MockPositionID, Domain: MockDomain})
	require.NoError(t, err)
	got := dres.(*PositionDetailsResponse)
	assert.Equal(t, []any{
		int64(MockPositionID),
		"Vice President - Prin Software Eng",
		"https://morganstanley.eightfold.ai/careers/job/" + strconv.Itoa(MockPositionID),
	},
		[]any{got.Data.ID, got.Data.Name, got.Data.PublicUrl.Value})
	assert.Contains(t, got.Data.JobDescription, "<")

	nf, err := c.PositionDetails(ctx, PositionDetailsParams{PositionID: 1, Domain: MockDomain})
	require.NoError(t, err)
	assert.Equal(t, 404, nf.(*PositionNotFoundResponse).Status)
	assert.Equal(t, "Position not found", nf.(*PositionNotFoundResponse).Error.Message)

	// Some tenants (NetApp, Houston ISD) send publicUrl: null while still
	// filling positionUrl; decoding must not fail.
	nsrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":200,"data":{"id":42830280,"name":"Global Supply Manager","locations":["Taipei"],"postedTs":1782864873,"positionUrl":"/careers/job/42830280","jobDescription":"<p>Summary</p>","publicUrl":null}}`))
	}))
	t.Cleanup(nsrv.Close)
	nc, err := NewClient(nsrv.URL)
	require.NoError(t, err)
	nres, err := nc.PositionDetails(ctx, PositionDetailsParams{PositionID: 42830280, Domain: "netapp.com"})
	require.NoError(t, err)
	ngot := nres.(*PositionDetailsResponse)
	assert.True(t, ngot.Data.PublicUrl.IsNull())
	assert.Equal(t, "/careers/job/42830280", ngot.Data.PositionUrl)
}

func TestCompaniesAndMergedFacets(t *testing.T) {
	// A duplicate tenant slug must resolve to the roster's first row, or search
	// and detail would report different names for one tenant.
	idx := roster.Index([]RosterCompany{
		{Name: "Acme Inc (old)", Tenant: "acme"},
		{Name: "Acme Inc (new)", Tenant: "acme"},
	}, func(c RosterCompany) string { return c.Tenant })
	assert.Equal(t, "Acme Inc (old)", idx["acme"].Name)
	// A duplicate tenant slug in companies.yaml itself is a data bug, not
	// something the index should silently paper over.
	seen := map[string]string{}
	for _, c := range Companies {
		slug := strings.ToLower(c.Tenant)
		require.NotContains(t, seen, slug)
		seen[slug] = c.Name
		assert.Equal(t, c.Name, CompaniesByTenant[slug].Name)
	}
	assert.Equal(t, "https://morganstanley.eightfold.ai/careers", RosterCompany{Tenant: "morganstanley"}.CareersURL())

	// smartFilters and allFilters are concatenated, covering tenants (Eaton,
	// Infineon, Qualcomm) that populate only allFilters and would otherwise
	// expose no facets at all.
	facets := MergedFacets(FilterDef{
		SmartFilters: []SmartFilter{{
			FilterName: "businessarea",
			Title:      "Business Area",
			Options:    []SmartFilterOption{{Label: "Technology", Value: "technology"}},
		}},
		AllFilters: []AllFilter{{
			FilterName: "country",
			Title:      "Country",
			Options:    []AllFilterOption{{Label: jx.Raw(`"Taiwan"`), Value: "Taiwan"}},
		}},
	})
	assert.Equal(t, []string{"businessarea", "country"}, []string{facets[0].FilterName, facets[1].FilterName})
	// Found by hitting the live API: Eaton's and Qualcomm's latlong_non_remote
	// facet sends an integer nearby-postings count as label, e.g.
	// {"label": 72, "value": "47.49,19.02"}. Decoding that straight into a string
	// field failed the entire search response, so MergedFacets must drop the bad
	// option without erroring and keep any well-formed ones alongside it.
	mixed := MergedFacets(FilterDef{AllFilters: []AllFilter{{
		FilterName: "latlong_non_remote",
		Title:      "LatLong",
		Options: []AllFilterOption{
			{Label: jx.Raw("72"), Value: "47.49,19.02"},
			{Label: jx.Raw(`"United States of America"`), Value: "United States of America"},
		},
	}}})
	require.Len(t, mixed, 1)
	assert.Equal(t, []SmartFilterOption{{Label: "United States of America", Value: "United States of America"}}, mixed[0].Options)
	// When every option in a facet has a non-string label (e.g. Eaton's
	// latlong_non_remote, where all 662 observed options are integer counts), the
	// whole facet must disappear, not surface as an empty, unusable entry.
	assert.Empty(t, MergedFacets(FilterDef{AllFilters: []AllFilter{{
		FilterName: "latlong_non_remote",
		Title:      "LatLong",
		Options: []AllFilterOption{
			{Label: jx.Raw("72"), Value: "47.49,19.02"},
			{Label: jx.Raw("67"), Value: "18.50,73.92"},
		},
	}}}))
}
