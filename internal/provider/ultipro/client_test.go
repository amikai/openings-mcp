package ultipro

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/amikai/openings-mcp/internal/provider/mockhttp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClientAndHelpers(t *testing.T) {
	srv := NewMockServer()
	t.Cleanup(srv.Close)
	c := NewClient(srv.URL+"/"+MockCompanyCode+"/JobBoard/"+MockBoardID, srv.Client())

	got, err := c.Search(t.Context(), SearchRequest{Top: 20})
	require.NoError(t, err)
	assert.Equal(t, 90, got.TotalCount)
	require.Len(t, got.Opportunities, 20)
	assert.NotEmpty(t, got.Opportunities[0].ID)
	assert.NotEmpty(t, got.Opportunities[0].Title)
	assert.NotEmpty(t, got.Opportunities[0].Locations[0].Display())

	filtered, err := c.Search(t.Context(), SearchRequest{Top: 20, Filters: []SearchFilter{{5, []string{MockFilteredCategoryID}}}})
	require.NoError(t, err)
	require.NotEmpty(t, filtered.Opportunities)
	for _, o := range filtered.Opportunities {
		assert.Equal(t, "Finance", o.JobCategoryName)
	}
	_, err = NewClient(srv.URL+"/"+MockUnknownCompanyCode+"/JobBoard/"+MockBoardID, srv.Client()).Search(t.Context(), SearchRequest{Top: 20})
	require.ErrorIs(t, err, ErrCompanyNotFound)

	locs, err := c.Locations(t.Context())
	require.NoError(t, err)
	assert.Len(t, locs, 44)
	for _, l := range locs {
		assert.NotEmpty(t, l.ID)
		assert.NotEmpty(t, l.Label)
	}
	cats, err := c.Categories(t.Context())
	require.NoError(t, err)
	assert.Contains(t, cats, FilterCatalog{MockFilteredCategoryID, "Finance"})

	det, err := c.Detail(t.Context(), MockOpportunityID)
	require.NoError(t, err)
	assert.Equal(t, MockOpportunityID, det.ID)
	assert.Equal(t, "Conseiller Senior en Partenariat-BeniBiz", det.Title)
	assert.Contains(t, det.Description, "TechnoServe")
	assert.NotEmpty(t, det.Locations)
	_, err = c.Detail(t.Context(), MockNotFoundOpportunityID)
	require.ErrorIs(t, err, ErrJobNotFound)

	// A response where the marker is present but the embedded object is broken
	// (e.g. an upstream template regression) must not be reported as
	// ErrJobNotFound, or callers can't tell "bad job id" apart from
	// "upstream/parser broke".
	badSrv := mockhttp.Server(map[string]http.HandlerFunc{
		"/OpportunityDetail": mockhttp.HTML([]byte(`new US.Opportunity.CandidateOpportunityDetail({"Id":"x","Title":`)),
	})
	t.Cleanup(badSrv.Close)
	_, err = NewClient(badSrv.URL, badSrv.Client()).Detail(t.Context(), "x")
	require.Error(t, err)
	assert.NotErrorIs(t, err, ErrJobNotFound)

	d, err := extractOpportunityDetail([]byte(`<script>new US.Opportunity.CandidateOpportunityDetail({"Id":"abc-123","Title":"Engineer"});</script>`))
	require.NoError(t, err)
	assert.Equal(t, "abc-123", d.ID)
	assert.Equal(t, "Engineer", d.Title)
	d, err = extractOpportunityDetail([]byte(`CandidateOpportunityDetail({"Id":"a","Title":"say \"hi}\" {x"});`))
	require.NoError(t, err)
	assert.Equal(t, `say "hi}" {x`, d.Title)
	// The genuine not-found shape: no marker anywhere in the page.
	_, err = extractOpportunityDetail([]byte(`<!DOCTYPE html><html><body>no posting here</body></html>`))
	require.ErrorIs(t, err, ErrJobNotFound)
	// The marker is present but the payload broken in each way the parser can
	// fail — none of these are the not-found case, so none may be ErrJobNotFound.
	for _, h := range []string{
		`new US.Opportunity.CandidateOpportunityDetail({"Id":"abc-123","Title":"Engineer"`,
		`new US.Opportunity.CandidateOpportunityDetail({"Id":"abc-123","Title":});`,
		`new US.Opportunity.CandidateOpportunityDetail({"RequisitionNumber":"R1"});`,
	} {
		_, err := extractOpportunityDetail([]byte(h))
		require.Error(t, err)
		assert.NotErrorIs(t, err, ErrJobNotFound)
	}

	for _, tc := range []struct {
		raw  string
		want CareersSite
		ok   bool
	}{
		{"https://recruiting.ultipro.com/TEC1006TESER/JobBoard/18180d88-ced0-4361-bd09-d5eef66dab24/", CareersSite{"recruiting.ultipro.com", "TEC1006TESER", "18180d88-ced0-4361-bd09-d5eef66dab24"}, true},
		{"https://recruiting2.ultipro.com/SAL1002/JobBoard/bcc2e2d1-d94c-2041-4126-28086417eb0a/OpportunityDetail?opportunityId=abc", CareersSite{"recruiting2.ultipro.com", "SAL1002", "bcc2e2d1-d94c-2041-4126-28086417eb0a"}, true},
		{"https://recruiting.ultipro.com/TEC1006TESER/JobBoard/18180D88-CED0-4361-BD09-D5EEF66DAB24/", CareersSite{"recruiting.ultipro.com", "TEC1006TESER", "18180d88-ced0-4361-bd09-d5eef66dab24"}, true},
		{"https://recruiting.example.com/TEC1006TESER/JobBoard/18180d88-ced0-4361-bd09-d5eef66dab24/", CareersSite{}, false},
		{"https://recruiting.ultipro.com/TEC1006TESER/", CareersSite{}, false},
		{"https://jobs.smartrecruiters.com/Equinox", CareersSite{}, false},
	} {
		u, err := url.Parse(tc.raw)
		require.NoError(t, err)
		s, ok := ParseCareersURL(u)
		require.Equal(t, tc.ok, ok)
		if ok {
			assert.Equal(t, tc.want, s)
		}
	}
	s := CareersSite{"recruiting.ultipro.com", "TEC1006TESER", "18180d88-ced0-4361-bd09-d5eef66dab24"}
	assert.Equal(t, "https://recruiting.ultipro.com/TEC1006TESER/JobBoard/18180d88-ced0-4361-bd09-d5eef66dab24", s.BaseURL())
	assert.Equal(t, "https://recruiting.ultipro.com/TEC1006TESER/JobBoard/18180d88-ced0-4361-bd09-d5eef66dab24/", s.CanonicalURL())
	u, _ := url.Parse(s.CanonicalURL())
	again, ok := ParseCareersURL(u)
	require.True(t, ok)
	assert.Equal(t, s, again)

	require.NotEmpty(t, Companies)
	for i, co := range Companies {
		assert.NotEmpty(t, co.Name)
		assert.Regexp(t, hostRE, co.Host)
		assert.Regexp(t, boardIDRE, co.BoardID)
		assert.Equal(t, co, CompaniesByCode[strings.ToLower(co.CompanyCode)])
		// Sorted by name.
		if i > 0 {
			assert.LessOrEqual(t, Companies[i-1].Name, co.Name)
		}
	}
	co := Company{"TechnoServe", "recruiting.ultipro.com", "TEC1006TESER", "18180d88-ced0-4361-bd09-d5eef66dab24"}
	assert.Equal(t, s.CanonicalURL(), co.CareersURL())
	assert.Equal(t, s.BaseURL(), co.BaseURL())
	for _, tc := range []struct{ data, want string }{
		{"- company: X\n  host: not-ultipro.example.com\n  company_code: X1\n  board_id: 18180d88-ced0-4361-bd09-d5eef66dab24\n", "recruiting<N>.ultipro.com"},
		{"- company: X\n  host: recruiting.ultipro.com\n  company_code: X1\n  board_id: not-a-guid\n", "board_id"},
		{"- company: X\n  host: recruiting.ultipro.com\n  company_code: X1\n  board_id: 18180d88-ced0-4361-bd09-d5eef66dab24\n- company: Y\n  host: recruiting.ultipro.com\n  company_code: x1\n  board_id: 26bbbd4e-7790-a471-7482-a40a1f3f8f25\n", "duplicate company_code"},
	} {
		_, err := loadCompanies([]byte(tc.data))
		require.ErrorContains(t, err, tc.want)
	}
}
