package openingsmcp

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"github.com/amikai/openings-mcp/internal/ats"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// stubAdapter returns canned results so tests exercise only the MCP
// translation layer. name and roster default to the single-company shape
// most tests need; set them explicitly to build a colliding roster across
// two stub adapters.
type stubAdapter struct {
	name, host    string
	roster        []ats.CompanyInfo
	searchResult  *ats.SearchResult
	filterSet     ats.FilterSet
	detail        *ats.JobDetail
	gotParams     ats.SearchParams
	searchCalled  bool
	filtersCalled bool
	detailCalled  bool
	filterCompany string
}

func (s *stubAdapter) Name() string {
	if s.name != "" {
		return s.name
	}
	return "stub"
}

func (s *stubAdapter) Roster() []ats.CompanyInfo {
	if s.roster != nil {
		return s.roster
	}
	return []ats.CompanyInfo{{Slug: "acme", Name: "Acme Corp"}}
}

func (s *stubAdapter) ParseCareersURL(u *url.URL) (string, bool) {
	if s.host == "" || u.Hostname() != s.host {
		return "", false
	}
	slug := strings.Trim(u.Path, "/")
	return slug, slug != ""
}

func (s *stubAdapter) CareersURL(slug string) (string, bool) {
	return "https://" + s.host + "/" + slug, s.host != ""
}

func (s *stubAdapter) Search(_ context.Context, _ string, p ats.SearchParams) (*ats.SearchResult, error) {
	s.searchCalled, s.gotParams = true, p
	return s.searchResult, nil
}

func (s *stubAdapter) Filters(_ context.Context, company string) (ats.FilterSet, error) {
	s.filtersCalled, s.filterCompany = true, company
	return s.filterSet, nil
}

func (s *stubAdapter) Detail(context.Context, string, string) (*ats.JobDetail, error) {
	s.detailCalled = true
	return s.detail, nil
}

func testCompanyRegistry(t *testing.T, adapters ...ats.Adapter) *ats.Registry {
	t.Helper()
	r, err := ats.NewRegistry(adapters...)
	require.NoError(t, err)
	return r
}

func resolveSingleStub(t *testing.T, stub *stubAdapter, input string) (ats.Adapter, string) {
	t.Helper()
	res, err := testCompanyRegistry(t, stub).Resolve(input)
	require.NoError(t, err)
	a, slug, ok := res.Single()
	require.True(t, ok)
	return a, slug
}

func TestCompanyUnitHandlers(t *testing.T) {
	stub := &stubAdapter{
		searchResult: &ats.SearchResult{
			Jobs: []ats.JobSummary{{
				JobID:    "j1",
				Title:    "Engineer",
				Location: "Taipei",
				PostedAt: "2026-07-01",
				URL:      "https://x/j1",
			}},
			TotalCount: 41,
			Page:       2,
			TotalPages: 3,
		},
		filterSet: ats.FilterSet{"team": {"ML", "Web"}},
		detail:    &ats.JobDetail{JobID: "j1", Title: "Engineer", Company: "Acme Corp", Description: "plain text"},
	}

	a, slug := resolveSingleStub(t, stub, "Acme Corp")
	out, err := companySearch(t.Context(), a, slug, &companySearchInput{
		Company:  "Acme Corp",
		Query:    "golang",
		Location: "taipei",
		Filters:  map[string][]string{"team": {"Platform"}},
		Page:     2,
	})
	require.NoError(t, err)
	assert.Equal(t, "golang", stub.gotParams.Query)
	assert.Equal(t, 2, stub.gotParams.Page)
	assert.Equal(t, []string{"Platform"}, stub.gotParams.Filters["team"])
	assert.Equal(t, &companySearchOutput{
		TotalCount: 41,
		Page:       2,
		TotalPages: 3,
		Data: []companyJobSummary{{
			JobID:    "j1",
			Title:    "Engineer",
			Location: "Taipei",
			PostedAt: "2026-07-01",
			URL:      "https://x/j1",
		}},
	}, out)

	_, _, err = resolveCompany(testCompanyRegistry(t, stub), "acme corp intl", "")
	require.ErrorContains(t, err, "acme", "want teaching error")

	a, slug = resolveSingleStub(t, stub, "acme")
	fOut, err := companyFilters(t.Context(), a, slug)
	require.NoError(t, err)
	assert.Len(t, fOut.Filters["team"], 2)

	dOut, err := companyDetail(t.Context(), a, slug, &companyDetailInput{Company: "acme", JobID: "j1"})
	require.NoError(t, err)
	assert.Equal(t, "Engineer", dOut.Title)
	assert.Equal(t, "plain text", dOut.Description)
}

// TestCompanyToolsRejectedWhileAmbiguous asserts that every unified company
// tool turns an ambiguous company into a teaching error listing all
// candidates, and that none of them reaches an adapter first.
func TestCompanyToolsRejectedWhileAmbiguous(t *testing.T) {
	const detailHint = "Use the same company value that produced this job_id."
	for _, tt := range []struct {
		name, tool string
		args       map[string]any
		wantHint   bool
	}{
		{"search", "search_jobs_by_company", map[string]any{"company": "nature"}, false},
		{"filters", "get_filters_by_company", map[string]any{"company": "nature"}, false},
		{"detail", "get_job_detail_by_company", map[string]any{"company": "nature", "job_id": "j1"}, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			stubA := &stubAdapter{
				name:         "stubA",
				host:         "nature-a.example",
				roster:       []ats.CompanyInfo{{Slug: "nature", Name: "Nature A"}},
				searchResult: &ats.SearchResult{},
				detail:       &ats.JobDetail{},
			}
			stubB := &stubAdapter{
				name:         "stubB",
				host:         "nature-b.example",
				roster:       []ats.CompanyInfo{{Slug: "nature", Name: "Nature B"}},
				searchResult: &ats.SearchResult{},
				detail:       &ats.JobDetail{},
			}
			cs := newTestMCPClient(t, func(s *mcp.Server) { RegisterCompany(s, testCompanyRegistry(t, stubA, stubB)) })

			text := callToolErr(t, cs, tt.tool, tt.args)
			for _, want := range []string{`ambiguous company "nature"`, "Nature A", "https://nature-a.example/nature", "Nature B", "https://nature-b.example/nature"} {
				assert.Contains(t, text, want)
			}
			assert.NotContains(t, text, "stubA")
			assert.NotContains(t, text, "stubB")
			if tt.wantHint {
				assert.Contains(t, text, detailHint)
			} else {
				assert.NotContains(t, text, detailHint)
			}
			assert.False(t, stubA.searchCalled || stubA.filtersCalled || stubA.detailCalled)
			assert.False(t, stubB.searchCalled || stubB.filtersCalled || stubB.detailCalled)
		})
	}
}

// TestAmbiguousCompanyErrorNamesCandidateWithoutCareersURL covers the
// candidate an adapter cannot render a URL for: its display name is the
// retry key, and the internal provider stays out of the message.
func TestAmbiguousCompanyErrorNamesCandidateWithoutCareersURL(t *testing.T) {
	err := &AmbiguousCompanyError{
		Input: "nature",
		Candidates: []ats.CompanyCandidate{
			{Name: "Nature A", Provider: "internal-a"},
			{Name: "Nature B", CareersURL: "https://nature-b.example/nature", Provider: "internal-b"},
		},
	}
	assert.ErrorContains(t, err, `retry with company="Nature A"`)
	assert.ErrorContains(t, err, "https://nature-b.example/nature")
	assert.NotContains(t, err.Error(), "internal-a")
	assert.NotContains(t, err.Error(), "internal-b")
}

// TestCompanyToolResolvesUniqueCompany pins the other side of the same
// wiring: a company matching one roster entry reaches its adapter.
func TestCompanyToolResolvesUniqueCompany(t *testing.T) {
	stub := &stubAdapter{filterSet: ats.FilterSet{"team": {"ML"}}}
	cs := newTestMCPClient(t, func(s *mcp.Server) { RegisterCompany(s, testCompanyRegistry(t, stub)) })
	out := callTool[companyFiltersOutput](t, cs, "get_filters_by_company", map[string]any{"company": "acme"})
	assert.Equal(t, []string{"ML"}, out.Filters["team"])
	assert.Equal(t, "acme", stub.filterCompany)
}
