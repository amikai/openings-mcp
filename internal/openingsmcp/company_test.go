package openingsmcp

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/amikai/openings-mcp/internal/ats"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// stubAdapter returns canned results so tests exercise only the MCP
// translation layer. name and roster default to the single-company shape
// most tests need; set them explicitly to build a colliding roster across
// two stub adapters.
type stubAdapter struct {
	name         string
	host         string
	roster       []ats.CompanyInfo
	searchResult *ats.SearchResult
	filterSet    ats.FilterSet
	detail       *ats.JobDetail
	gotParams    ats.SearchParams

	searchCalled  bool
	filtersCalled bool
	detailCalled  bool
	searchCompany string
	filterCompany string
	detailCompany string
	detailJobID   string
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
	if s.host == "" {
		return "", false
	}
	return "https://" + s.host + "/" + slug, true
}
func (s *stubAdapter) Search(_ context.Context, company string, p ats.SearchParams) (*ats.SearchResult, error) {
	s.searchCalled = true
	s.searchCompany = company
	s.gotParams = p
	return s.searchResult, nil
}
func (s *stubAdapter) Filters(_ context.Context, company string) (ats.FilterSet, error) {
	s.filtersCalled = true
	s.filterCompany = company
	return s.filterSet, nil
}
func (s *stubAdapter) Detail(_ context.Context, company, jobID string) (*ats.JobDetail, error) {
	s.detailCalled = true
	s.detailCompany = company
	s.detailJobID = jobID
	return s.detail, nil
}

func testCompanyRegistry(t *testing.T, stub *stubAdapter) *ats.Registry {
	t.Helper()
	r, err := ats.NewRegistry(stub)
	require.NoError(t, err)
	return r
}

func TestCompanySearchMapsParamsAndResult(t *testing.T) {
	stub := &stubAdapter{searchResult: &ats.SearchResult{
		Jobs: []ats.JobSummary{{
			JobID: "j1", Title: "Engineer", Location: "Taipei", PostedAt: "2026-07-01", URL: "https://x/j1",
		}},
		TotalCount: 41, Page: 2, TotalPages: 3,
	}}
	reg := testCompanyRegistry(t, stub)
	resolution, err := reg.Resolve("Acme Corp")
	require.NoError(t, err)
	adapter, slug, ok := resolution.Single()
	require.True(t, ok)

	out, err := companySearch(t.Context(), adapter, slug, &companySearchInput{
		Company:  "Acme Corp",
		Query:    "golang",
		Location: "taipei",
		Filters:  map[string][]string{"team": {"Platform"}},
		Page:     2,
	})
	require.NoError(t, err)

	assert.Equal(t, "golang", stub.gotParams.Query)
	assert.Equal(t, 2, stub.gotParams.Page)
	require.Contains(t, stub.gotParams.Filters, "team")
	assert.Equal(t, "Platform", stub.gotParams.Filters["team"][0])

	assert.Equal(t, 41, out.TotalCount)
	assert.Equal(t, 2, out.Page)
	assert.Equal(t, 3, out.TotalPages)
	require.Len(t, out.Data, 1)
	assert.Equal(t, "j1", out.Data[0].JobID)
	assert.Equal(t, "https://x/j1", out.Data[0].URL)
}

func TestCompanySearchUnknownCompanyTeaches(t *testing.T) {
	reg := testCompanyRegistry(t, &stubAdapter{})
	_, err := resolveCompanyForTool(
		&mcp.CallToolRequest{},
		reg,
		"acme corp intl",
		companyToolSearch,
		"",
		"",
	)
	require.ErrorContains(t, err, "acme", "want teaching error")
}

func TestCompanyFilters(t *testing.T) {
	stub := &stubAdapter{filterSet: ats.FilterSet{"team": {"ML", "Web"}}}
	reg := testCompanyRegistry(t, stub)
	resolution, err := reg.Resolve("acme")
	require.NoError(t, err)
	adapter, slug, ok := resolution.Single()
	require.True(t, ok)
	out, err := companyFilters(t.Context(), adapter, slug)
	require.NoError(t, err)
	assert.Len(t, out.Filters["team"], 2)
}

func TestCompanyDetail(t *testing.T) {
	stub := &stubAdapter{detail: &ats.JobDetail{JobID: "j1", Title: "Engineer", Company: "Acme Corp", Description: "plain text"}}
	reg := testCompanyRegistry(t, stub)
	resolution, err := reg.Resolve("acme")
	require.NoError(t, err)
	adapter, slug, ok := resolution.Single()
	require.True(t, ok)
	out, err := companyDetail(t.Context(), adapter, slug, &companyDetailInput{Company: "acme", JobID: "j1"})
	require.NoError(t, err)
	assert.Equal(t, "Engineer", out.Title)
	assert.Equal(t, "plain text", out.Description)
}

// ambiguousCompanyRegistry builds a registry from two stub adapters whose
// rosters collide on the same slug, so every Resolve("nature") call is
// ambiguous.
func ambiguousCompanyRegistry(t *testing.T) (*ats.Registry, *stubAdapter, *stubAdapter) {
	t.Helper()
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
	reg, err := ats.NewRegistry(stubA, stubB)
	require.NoError(t, err)
	return reg, stubA, stubB
}

func TestCompanySearchElicitsAmbiguousCompany(t *testing.T) {
	for _, tc := range []struct {
		name            string
		protocolVersion string
	}{
		{name: "mrtr_2026_07_28", protocolVersion: ""},
		{name: "legacy_2025_11_25_server_shim", protocolVersion: "2025-11-25"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg, stubA, stubB := ambiguousCompanyRegistry(t)
			stubA.searchResult = &ats.SearchResult{Jobs: []ats.JobSummary{{JobID: "a", Title: "From A"}}}
			stubB.searchResult = &ats.SearchResult{Jobs: []ats.JobSummary{{JobID: "b", Title: "From B"}}}

			var sessionOpts *mcp.ClientSessionOptions
			if tc.protocolVersion != "" {
				sessionOpts = &mcp.ClientSessionOptions{ProtocolVersion: tc.protocolVersion}
			}
			result := callCompanyToolWithSessionOptions(
				t,
				reg,
				acceptCompanyChoice("2", nil),
				sessionOpts,
				"search_jobs_by_company",
				map[string]any{"company": "nature", "query": "go"},
			)

			assert.False(t, result.IsError)
			var out companySearchOutput
			decodeStructuredContent(t, result, &out)
			require.Len(t, out.Data, 1)
			assert.Equal(t, "From B", out.Data[0].Title)
			assert.False(t, stubA.searchCalled)
			assert.True(t, stubB.searchCalled)
			assert.Equal(t, "nature", stubB.searchCompany)
			assert.Equal(t, "go", stubB.gotParams.Query)
		})
	}
}

func TestCompanyFiltersElicitsAmbiguousCompany(t *testing.T) {
	reg, stubA, stubB := ambiguousCompanyRegistry(t)
	stubA.filterSet = ats.FilterSet{"team": {"A"}}
	stubB.filterSet = ats.FilterSet{"team": {"B"}}

	var elicitationMessage string
	result := callCompanyToolWithOptions(
		t,
		reg,
		acceptCompanyChoice("2", func(message string) {
			elicitationMessage = message
		}),
		"get_filters_by_company",
		map[string]any{"company": "nature"},
	)

	assert.False(t, result.IsError)
	var out companyFiltersOutput
	decodeStructuredContent(t, result, &out)
	assert.Equal(t, []string{"B"}, out.Filters["team"])

	assert.Contains(t, elicitationMessage, "1. Nature A")
	assert.Contains(t, elicitationMessage, "2. Nature B")
	assert.Contains(t, elicitationMessage, "https://nature-a.example/nature")
	assert.Contains(t, elicitationMessage, "https://nature-b.example/nature")
	assert.NotContains(t, elicitationMessage, "stubA", "provider names must stay internal")
	assert.NotContains(t, elicitationMessage, "stubB", "provider names must stay internal")

	assert.False(t, stubA.filtersCalled)
	assert.True(t, stubB.filtersCalled)
	assert.Equal(t, "nature", stubB.filterCompany)
}

func TestCompanyDetailElicitsAmbiguousCompany(t *testing.T) {
	reg, stubA, stubB := ambiguousCompanyRegistry(t)
	stubA.detail = &ats.JobDetail{JobID: "j1", Title: "From A"}
	stubB.detail = &ats.JobDetail{JobID: "j1", Title: "From B"}

	var elicitationMessage string
	result := callCompanyToolWithOptions(
		t,
		reg,
		acceptCompanyChoice("2", func(message string) {
			elicitationMessage = message
		}),
		"get_job_detail_by_company",
		map[string]any{"company": "nature", "job_id": "j1"},
	)

	assert.False(t, result.IsError)
	var out companyDetailOutput
	decodeStructuredContent(t, result, &out)
	assert.Equal(t, "From B", out.Title)
	assert.Contains(t, elicitationMessage, "Choose the same company that produced this job_id.")
	assert.False(t, stubA.detailCalled)
	assert.True(t, stubB.detailCalled)
	assert.Equal(t, "nature", stubB.detailCompany)
	assert.Equal(t, "j1", stubB.detailJobID)
}

func TestCompanyFiltersElicitationCancellation(t *testing.T) {
	reg, stubA, stubB := ambiguousCompanyRegistry(t)
	result := callCompanyToolWithOptions(
		t,
		reg,
		&mcp.ClientOptions{
			ElicitationHandler: func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
				return &mcp.ElicitResult{Action: "cancel"}, nil
			},
		},
		"get_filters_by_company",
		map[string]any{"company": "nature"},
	)

	assert.True(t, result.IsError)
	require.Len(t, result.Content, 1)
	text, ok := result.Content[0].(*mcp.TextContent)
	require.True(t, ok)
	assert.Contains(t, text.Text, "the user cancelled company selection")
	assert.Contains(t, text.Text, "instead of retrying the tool")
	assert.False(t, stubA.filtersCalled)
	assert.False(t, stubB.filtersCalled)
}

func TestCompanySelectionResponses(t *testing.T) {
	tests := []struct {
		name           string
		responses      mcp.InputResponseMap
		candidateCount int
		wantChoice     int
		wantAnswered   bool
		wantError      string
	}{
		{
			name:           "first pass",
			candidateCount: 2,
		},
		{
			name: "missing response key",
			responses: mcp.InputResponseMap{
				"other": &mcp.ElicitResult{Action: "accept"},
			},
			candidateCount: 2,
			wantAnswered:   true,
			wantError:      "company selection response is missing",
		},
		{
			name: "wrong response type",
			responses: mcp.InputResponseMap{
				companySelectionRequestID: &mcp.ListRootsResult{},
			},
			candidateCount: 2,
			wantAnswered:   true,
			wantError:      "unexpected type",
		},
		{
			name: "decline",
			responses: mcp.InputResponseMap{
				companySelectionRequestID: &mcp.ElicitResult{Action: "decline"},
			},
			candidateCount: 2,
			wantAnswered:   true,
			wantError:      "ask them which company they meant instead of retrying the tool",
		},
		{
			name: "cancel",
			responses: mcp.InputResponseMap{
				companySelectionRequestID: &mcp.ElicitResult{Action: "cancel"},
			},
			candidateCount: 2,
			wantAnswered:   true,
			wantError:      "ask them which company they meant instead of retrying the tool",
		},
		{
			name: "unknown action",
			responses: mcp.InputResponseMap{
				companySelectionRequestID: &mcp.ElicitResult{Action: "later"},
			},
			candidateCount: 2,
			wantAnswered:   true,
			wantError:      `unknown action "later"`,
		},
		{
			name: "choice is not a string",
			responses: mcp.InputResponseMap{
				companySelectionRequestID: &mcp.ElicitResult{
					Action:  "accept",
					Content: map[string]any{"choice": 2},
				},
			},
			candidateCount: 2,
			wantAnswered:   true,
			wantError:      "choice must be a string",
		},
		{
			name: "choice is not numeric",
			responses: mcp.InputResponseMap{
				companySelectionRequestID: &mcp.ElicitResult{
					Action:  "accept",
					Content: map[string]any{"choice": "second"},
				},
			},
			candidateCount: 2,
			wantAnswered:   true,
			wantError:      `choice "second" is out of range`,
		},
		{
			name: "choice is below range",
			responses: mcp.InputResponseMap{
				companySelectionRequestID: &mcp.ElicitResult{
					Action:  "accept",
					Content: map[string]any{"choice": "0"},
				},
			},
			candidateCount: 2,
			wantAnswered:   true,
			wantError:      `choice "0" is out of range`,
		},
		{
			name: "choice is above range",
			responses: mcp.InputResponseMap{
				companySelectionRequestID: &mcp.ElicitResult{
					Action:  "accept",
					Content: map[string]any{"choice": "3"},
				},
			},
			candidateCount: 2,
			wantAnswered:   true,
			wantError:      `choice "3" is out of range`,
		},
		{
			name: "accept",
			responses: mcp.InputResponseMap{
				companySelectionRequestID: &mcp.ElicitResult{
					Action:  "accept",
					Content: map[string]any{"choice": "2"},
				},
			},
			candidateCount: 2,
			wantChoice:     1,
			wantAnswered:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := &mcp.CallToolRequest{
				Params: &mcp.CallToolParamsRaw{InputResponses: tt.responses},
			}
			choice, answered, err := companySelection(req, tt.candidateCount)

			assert.Equal(t, tt.wantChoice, choice)
			assert.Equal(t, tt.wantAnswered, answered)
			if tt.wantError == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tt.wantError)
		})
	}
}

func TestURLOnlyElicitationCapabilityUsesFallback(t *testing.T) {
	reg, stubA, stubB := ambiguousCompanyRegistry(t)
	handlerCalled := false
	result := callCompanyToolWithOptions(
		t,
		reg,
		&mcp.ClientOptions{
			Capabilities: &mcp.ClientCapabilities{
				Elicitation: &mcp.ElicitationCapabilities{
					URL: &mcp.URLElicitationCapabilities{},
				},
			},
			ElicitationHandler: func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
				handlerCalled = true
				return &mcp.ElicitResult{Action: "cancel"}, nil
			},
		},
		"get_filters_by_company",
		map[string]any{"company": "nature"},
	)

	assert.True(t, result.IsError)
	require.Len(t, result.Content, 1)
	text, ok := result.Content[0].(*mcp.TextContent)
	require.True(t, ok)
	assert.Contains(t, text.Text, `ambiguous company "nature"`)
	assert.Contains(t, text.Text, "https://nature-a.example/nature")
	assert.Contains(t, text.Text, "https://nature-b.example/nature")
	assert.False(t, handlerCalled)
	assert.False(t, stubA.filtersCalled)
	assert.False(t, stubB.filtersCalled)
}

func TestCompanySelectionRequestLabelsChoiceValues(t *testing.T) {
	result := companySelectionRequest("nature", []ats.CompanyCandidate{
		{
			Name:       "Nature A",
			CareersURL: "https://nature-a.example/nature",
			Provider:   "internal-a",
		},
		{
			Name:     "Nature B",
			Provider: "internal-b",
		},
	}, "")

	params, ok := result.InputRequests[companySelectionRequestID].(*mcp.ElicitParams)
	require.True(t, ok)
	schema, ok := params.RequestedSchema.(*jsonschema.Schema)
	require.True(t, ok)
	choice := schema.Properties["choice"]
	require.NotNil(t, choice)
	assert.Empty(t, choice.Enum)
	require.Len(t, choice.OneOf, 2)

	require.NotNil(t, choice.OneOf[0].Const)
	assert.Equal(t, "1", *choice.OneOf[0].Const)
	assert.Equal(t, "Nature A — https://nature-a.example/nature", choice.OneOf[0].Title)
	require.NotNil(t, choice.OneOf[1].Const)
	assert.Equal(t, "2", *choice.OneOf[1].Const)
	assert.Equal(t, "Nature B", choice.OneOf[1].Title)

	assert.NotContains(t, choice.OneOf[0].Title, "internal-a")
	assert.NotContains(t, choice.OneOf[1].Title, "internal-b")
}

// TestCompanyToolsRejectedWhileAmbiguous asserts that when the client does
// not support form elicitation, every unified company tool turns an ambiguous
// company into a teaching error listing all candidates, and that none of them
// reaches an adapter first.
func TestCompanyToolsRejectedWhileAmbiguous(t *testing.T) {
	const detailHint = "Use the same company value that produced this job_id."

	tests := []struct {
		name      string
		tool      string
		arguments map[string]any
		wantHint  bool
	}{
		{
			name:      "search",
			tool:      "search_jobs_by_company",
			arguments: map[string]any{"company": "nature"},
		},
		{
			name:      "filters",
			tool:      "get_filters_by_company",
			arguments: map[string]any{"company": "nature"},
		},
		{
			name:      "detail",
			tool:      "get_job_detail_by_company",
			arguments: map[string]any{"company": "nature", "job_id": "j1"},
			wantHint:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reg, stubA, stubB := ambiguousCompanyRegistry(t)
			result := callCompanyTool(t, reg, tt.tool, tt.arguments)

			require.True(t, result.IsError)
			require.Len(t, result.Content, 1)
			text, ok := result.Content[0].(*mcp.TextContent)
			require.True(t, ok)

			assert.Contains(t, text.Text, `ambiguous company "nature"`)
			assert.Contains(t, text.Text, "Nature A")
			assert.Contains(t, text.Text, "https://nature-a.example/nature")
			assert.Contains(t, text.Text, "Nature B")
			assert.Contains(t, text.Text, "https://nature-b.example/nature")
			assert.NotContains(t, text.Text, "stubA", "provider names must stay internal")
			assert.NotContains(t, text.Text, "stubB", "provider names must stay internal")

			if tt.wantHint {
				assert.Contains(t, text.Text, detailHint)
			} else {
				assert.NotContains(t, text.Text, detailHint)
			}

			assert.False(t, stubA.searchCalled)
			assert.False(t, stubA.filtersCalled)
			assert.False(t, stubA.detailCalled)
			assert.False(t, stubB.searchCalled)
			assert.False(t, stubB.filtersCalled)
			assert.False(t, stubB.detailCalled)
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
	reg := testCompanyRegistry(t, stub)

	result := callCompanyTool(t, reg, "get_filters_by_company", map[string]any{"company": "acme"})

	assert.False(t, result.IsError)
	var out companyFiltersOutput
	decodeStructuredContent(t, result, &out)
	assert.Equal(t, []string{"ML"}, out.Filters["team"])
	assert.Equal(t, "acme", stub.filterCompany)
}

func acceptCompanyChoice(choice string, inspectMessage func(string)) *mcp.ClientOptions {
	return &mcp.ClientOptions{
		ElicitationHandler: func(_ context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			if inspectMessage != nil {
				inspectMessage(req.Params.Message)
			}
			return &mcp.ElicitResult{
				Action:  "accept",
				Content: map[string]any{"choice": choice},
			}, nil
		},
	}
}

func decodeStructuredContent(t *testing.T, result *mcp.CallToolResult, target any) {
	t.Helper()
	data, err := json.Marshal(result.StructuredContent)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(data, target))
}

func callCompanyTool(
	t *testing.T,
	reg *ats.Registry,
	name string,
	arguments map[string]any,
) *mcp.CallToolResult {
	t.Helper()
	return callCompanyToolWithOptions(t, reg, nil, name, arguments)
}

func callCompanyToolWithOptions(
	t *testing.T,
	reg *ats.Registry,
	options *mcp.ClientOptions,
	name string,
	arguments map[string]any,
) *mcp.CallToolResult {
	t.Helper()
	return callCompanyToolWithSessionOptions(t, reg, options, nil, name, arguments)
}

func callCompanyToolWithSessionOptions(
	t *testing.T,
	reg *ats.Registry,
	options *mcp.ClientOptions,
	sessionOptions *mcp.ClientSessionOptions,
	name string,
	arguments map[string]any,
) *mcp.CallToolResult {
	t.Helper()

	server := mcp.NewServer(&mcp.Implementation{Name: "test-server", Version: "v0"}, nil)
	RegisterCompany(server, reg)

	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(t.Context(), serverTransport, nil)
	require.NoError(t, err)
	defer serverSession.Close()

	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "v0"}, options)
	clientSession, err := client.Connect(t.Context(), clientTransport, sessionOptions)
	require.NoError(t, err)
	defer clientSession.Close()

	result, err := clientSession.CallTool(t.Context(), &mcp.CallToolParams{
		Name:      name,
		Arguments: arguments,
	})
	require.NoError(t, err)
	require.NotNil(t, result)
	return result
}

func TestCompanyToolsTeachFirstPartyDedicatedTools(t *testing.T) {
	tests := []struct {
		name      string
		tool      string
		arguments map[string]any
		wantTool  string
		wantSite  string
	}{
		{
			name:      "amazon_name_search",
			tool:      "search_jobs_by_company",
			arguments: map[string]any{"company": "Amazon"},
			wantTool:  "amazon_search_jobs",
			wantSite:  "https://www.amazon.jobs",
		},
		{
			name:      "amazon_url_search",
			tool:      "search_jobs_by_company",
			arguments: map[string]any{"company": "https://www.amazon.jobs/en/search?base_query=golang"},
			wantTool:  "amazon_search_jobs",
			wantSite:  "https://www.amazon.jobs",
		},
		{
			name:      "apple_filters",
			tool:      "get_filters_by_company",
			arguments: map[string]any{"company": "https://jobs.apple.com/en-us/search"},
			wantTool:  "apple_get_search_filters",
			wantSite:  "https://jobs.apple.com",
		},
		{
			name:      "google_url_search",
			tool:      "search_jobs_by_company",
			arguments: map[string]any{"company": "https://www.google.com/about/careers/applications/jobs/results"},
			wantTool:  "google_search_jobs",
			wantSite:  "https://www.google.com/about/careers/applications/jobs",
		},
		{
			name:      "meta_filters",
			tool:      "get_filters_by_company",
			arguments: map[string]any{"company": "Meta Platforms, Inc."},
			wantTool:  "meta_get_search_filters",
			wantSite:  "https://www.metacareers.com",
		},
		{
			name:      "tsmc_cjk_detail",
			tool:      "get_job_detail_by_company",
			arguments: map[string]any{"company": "台積電", "job_id": "12345"},
			wantTool:  "tsmc_get_job_detail",
			wantSite:  "https://careers.tsmc.com",
		},
		{
			name:      "tsmc_filters_without_separate_filter_tool",
			tool:      "get_filters_by_company",
			arguments: map[string]any{"company": "TSMC"},
			wantTool:  "tsmc_search_jobs",
			wantSite:  "https://careers.tsmc.com",
		},
		{
			name:      "bare_host_jobs_apple_com",
			tool:      "search_jobs_by_company",
			arguments: map[string]any{"company": "jobs.apple.com"},
			wantTool:  "apple_search_jobs",
			wantSite:  "https://jobs.apple.com",
		},
		{
			name:      "bare_host_careers_google_com",
			tool:      "search_jobs_by_company",
			arguments: map[string]any{"company": "careers.google.com"},
			wantTool:  "google_search_jobs",
			wantSite:  "https://www.google.com/about/careers/applications/jobs",
		},
		{
			name:      "bare_host_metacareers_com",
			tool:      "search_jobs_by_company",
			arguments: map[string]any{"company": "metacareers.com"},
			wantTool:  "meta_search_jobs",
			wantSite:  "https://www.metacareers.com",
		},
		{
			name:      "bare_host_careers_tsmc_com",
			tool:      "search_jobs_by_company",
			arguments: map[string]any{"company": "careers.tsmc.com"},
			wantTool:  "tsmc_search_jobs",
			wantSite:  "https://careers.tsmc.com",
		},
		{
			name:      "localized_apple_careers_path",
			tool:      "search_jobs_by_company",
			arguments: map[string]any{"company": "https://www.apple.com/tw/careers/"},
			wantTool:  "apple_search_jobs",
			wantSite:  "https://jobs.apple.com",
		},
		{
			name:      "localized_google_careers_path",
			tool:      "search_jobs_by_company",
			arguments: map[string]any{"company": "https://www.google.com/intl/zh-TW/about/careers/applications/jobs/results"},
			wantTool:  "google_search_jobs",
			wantSite:  "https://www.google.com/about/careers/applications/jobs",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stub := &stubAdapter{}
			reg := testCompanyRegistry(t, stub)

			result := callCompanyTool(t, reg, tt.tool, tt.arguments)
			require.True(t, result.IsError)
			require.Len(t, result.Content, 1)
			text, ok := result.Content[0].(*mcp.TextContent)
			require.True(t, ok)

			assert.Contains(t, text.Text, tt.wantTool)
			assert.Contains(t, text.Text, tt.wantSite)
			assert.False(t, stub.searchCalled)
			assert.False(t, stub.filtersCalled)
			assert.False(t, stub.detailCalled)
		})
	}
}

func TestCompanyToolsFirstPartyCollisionDisambiguatesATSURL(t *testing.T) {
	stub := &stubAdapter{
		name:         "avature",
		host:         "tsmc.avature.example",
		roster:       []ats.CompanyInfo{{Slug: "careers", Name: "TSMC"}},
		searchResult: &ats.SearchResult{Jobs: []ats.JobSummary{{JobID: "av-1", Title: "Regional Role"}}},
	}
	reg := testCompanyRegistry(t, stub)

	// Bare "TSMC" teaches tsmc_search_jobs rather than silently routing to Avature,
	// while surfacing the Avature careers URL as an explicit escape hatch.
	blocked := callCompanyTool(t, reg, "search_jobs_by_company", map[string]any{"company": "TSMC"})
	require.True(t, blocked.IsError)
	text, ok := blocked.Content[0].(*mcp.TextContent)
	require.True(t, ok)
	assert.Contains(t, text.Text, "tsmc_search_jobs")
	assert.Contains(t, text.Text, "https://tsmc.avature.example/careers")
	assert.False(t, stub.searchCalled)

	// Passing the explicit ATS careers URL bypasses the bare-name guard and resolves.
	allowed := callCompanyTool(t, reg, "search_jobs_by_company", map[string]any{
		"company": "https://tsmc.avature.example/careers",
	})
	require.False(t, allowed.IsError)
	assert.True(t, stub.searchCalled)
	assert.Equal(t, "careers", stub.searchCompany)
}
