package openingsmcp

import (
	"testing"

	"github.com/amikai/openings-mcp/internal/provider/cake"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testCakeMCPClientServer(t *testing.T) *mcp.ClientSession {
	t.Helper()
	srv := cake.NewMockServer()
	t.Cleanup(srv.Close)
	c, err := cake.NewClient(srv.URL, cake.WithClient(srv.Client()))
	require.NoError(t, err)
	return newTestMCPClient(t, func(s *mcp.Server) { RegisterCake(s, c) })
}

func TestRegisterCake(t *testing.T) {
	c, err := cake.NewClient("https://api.cake.me")
	require.NoError(t, err)
	assertRegisteredTools(t, func(s *mcp.Server) { RegisterCake(s, c) }, "cake_search_jobs", "cake_get_job_detail")
}

func TestCakeSearchJobsE2E(t *testing.T) {
	cs := testCakeMCPClientServer(t)
	assertSchemaJSON(t, cs, "cake_search_jobs", `{"type":"object","properties":{"keyword":{"type":"string","description":"Free-text keyword search.","minLength":1},"location":{"type":"string","description":"Location name as shown on Cake.me, localized English or Chinese, e.g. \"Taiwan\", \"台灣\", \"Taipei City, Taiwan\".","minLength":1},"job_type":{"type":"string","description":"Employment type.","enum":["full_time","part_time","internship","contract","freelance","temporary","volunteer"]},"seniority":{"type":"array","description":"Seniority levels, OR'd together.","minItems":1,"uniqueItems":true,"items":{"type":"string","enum":["internship_level","entry_level","associate","mid_senior_level","director","executive"]}},"remote":{"type":"string","description":"Remote-work policy. Omit to include all.","enum":["no_remote_work","partial_remote_work","optional_remote_work","full_remote_work"]},"sort":{"type":"string","description":"Result order. Defaults to popularity.","enum":["popularity","latest"],"default":"popularity"},"page":{"type":"integer","description":"1-based page number.","minimum":1,"default":1}},"required":["keyword","location"],"additionalProperties":false}`)

	got := callTool[cakeSearchOutput](t, cs, "cake_search_jobs", map[string]any{"keyword": "Golang", "location": "台灣"})
	assert.Equal(t, []int{360, 18, 20, 1, 20}, []int{got.TotalEntries, got.TotalPages, got.PerPage, got.CurrentPage, len(got.Data)})
	assert.Equal(t, []string{
		"senior-golang-web-backend-engineer-taoyuan",
		"https://www.cake.me/companies/lctech_/jobs/senior-golang-web-backend-engineer-taoyuan",
		"資深 Golang 網頁後端工程師(桃園)",
		"senior-golang-engineer-6f8",
		"https://www.cake.me/companies/d38998/jobs/senior-golang-engineer-6f8",
	},
		[]string{got.Data[0].Path, got.Data[0].URL, got.Data[0].Title, got.Data[19].Path, got.Data[19].URL})
	assert.Contains(t, got.Data[0].Description, "【職務內容】")
	for _, job := range got.Data {
		assert.NotEmpty(t, job.Path)
		assert.NotEmpty(t, job.URL)
		assert.NotEmpty(t, job.Title)
		assert.NotEmpty(t, job.Description)
	}

	detail := callTool[cakeDetailOutput](t, cs, "cake_get_job_detail", map[string]any{"path": "senior-golang-web-backend-engineer-taoyuan"})
	assert.Equal(t, []any{
		46590,
		"senior-golang-web-backend-engineer-taoyuan",
		"https://www.cake.me/companies/lctech_/jobs/senior-golang-web-backend-engineer-taoyuan",
		"lctech_",
		"資深 Golang 網頁後端工程師(桃園)",
	},
		[]any{detail.ID, detail.Path, detail.URL, detail.PagePath, detail.Title})
	assert.Contains(t, detail.Description, "【職務內容】")
	assert.Contains(t, detail.Description, "每年都有員工旅遊")
	assert.Contains(t, detail.Requirements, "理解通達 Go 1.23 以上")
	assert.Contains(t, detail.Requirements, "【加分條件】")

	for _, tc := range []struct {
		name string
		args map[string]any
		want string
	}{
		{"no keyword", map[string]any{"location": "台灣"}, `validating "arguments": validating root: required: missing properties: ["keyword"]`},
		{"no location", map[string]any{"keyword": "Golang"}, `validating "arguments": validating root: required: missing properties: ["location"]`},
		{"empty args", map[string]any{}, `validating "arguments": validating root: required: missing properties: ["keyword" "location"]`},
		{
			"invalid enum",
			map[string]any{"keyword": "Golang", "location": "台灣", "job_type": "valueNotInEnum"},
			`validating "arguments": validating root: validating /properties/job_type: enum: valueNotInEnum does not equal any of: [full_time part_time internship contract freelance temporary volunteer]`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) { assert.Equal(t, tc.want, callToolErr(t, cs, "cake_search_jobs", tc.args)) })
	}
}

func TestCakeUnitTranslations(t *testing.T) {
	assert.Equal(t, &cakeSearchOutput{
		TotalEntries: 2,
		TotalPages:   1,
		PerPage:      20,
		CurrentPage:  1,
		Data: []cakeJobSummary{
			{Path: "p1", URL: "https://www.cake.me/companies/pp1/jobs/p1", Title: "t1", Description: "d1"},
			{Path: "p2", Title: "t2", Description: "d2"},
		},
	}, cakeHTTPToMCPResponse(&cake.JobSearchResponse{
		TotalEntries: cake.NewNilInt(2),
		TotalPages:   cake.NewNilInt(1),
		PerPage:      cake.NewNilInt(20),
		CurrentPage:  cake.NewNilInt(1),
		Data: []cake.JobSearchItem{
			{Path: "p1", Title: cake.NewNilString("t1"), Description: cake.NewNilString("d1"), Page: cake.NewOptJobSearchPage(cake.JobSearchPage{Path: cake.NewNilString("pp1")})},
			{Path: "p2", Title: cake.NewNilString("t2"), Description: cake.NewNilString("d2")},
		},
	}))

	assert.Equal(t, &cakeDetailOutput{
		ID:           7,
		Path:         "p",
		URL:          "https://www.cake.me/companies/pp/jobs/p",
		PagePath:     "pp",
		Title:        "t",
		Description:  "d",
		Requirements: "r",
	}, cakeHTTPToMCPDetail(&cake.JobDetail{
		ID:           cake.NewNilInt(7),
		Path:         cake.NewNilString("p"),
		PagePath:     cake.NewNilString("pp"),
		Title:        cake.NewNilString("t"),
		Description:  cake.NewNilString("<p>d</p>"),
		Requirements: cake.NewNilString("<p>r</p>"),
	}))

	got, err := cakeMCPToHTTPRequest(&cakeSearchInput{
		Keyword:   "golang",
		Location:  "Taiwan",
		JobType:   "part_time",
		Seniority: []string{"mid_senior_level", "director"},
		Remote:    "full_remote_work",
		Sort:      "latest",
		Page:      2,
	})
	require.NoError(t, err)
	assert.Equal(t, &cake.JobSearchRequest{
		Query:  "golang",
		Page:   cake.NewOptInt(2),
		SortBy: cake.JobSearchRequestSortByLatest,
		Filters: cake.JobSearchFilters{
			Locations:       []string{"Taiwan"},
			JobTypes:        []cake.JobSearchFiltersJobTypesItem{cake.JobSearchFiltersJobTypesItemPartTime},
			SeniorityLevels: []cake.JobSearchFiltersSeniorityLevelsItem{cake.JobSearchFiltersSeniorityLevelsItemMidSeniorLevel, cake.JobSearchFiltersSeniorityLevelsItemDirector},
			Remote:          []cake.JobSearchFiltersRemoteItem{cake.JobSearchFiltersRemoteItemFullRemoteWork},
		},
	}, got)

	minGot, err := cakeMCPToHTTPRequest(&cakeSearchInput{Keyword: "golang", Location: "台灣"})
	require.NoError(t, err)
	assert.Equal(t, cake.JobSearchRequest{
		Query:   "golang",
		SortBy:  cake.JobSearchRequestSortByPopularity,
		Filters: cake.JobSearchFilters{Locations: []string{"台灣"}},
	}, *minGot)

	for _, tc := range []struct {
		name string
		in   cakeSearchInput
		want string
	}{
		{"all empty", cakeSearchInput{}, "keyword is required"},
		{"filters only", cakeSearchInput{Location: "Taiwan", Sort: "latest", Page: 2}, "keyword is required"},
		{"keyword only", cakeSearchInput{Keyword: "golang"}, "location is required"},
		{"job_type", cakeSearchInput{Keyword: "x", Location: "Taiwan", JobType: "Full-time"}, `invalid job_type "Full-time"`},
		{"seniority", cakeSearchInput{Keyword: "x", Location: "Taiwan", Seniority: []string{"mid_senior_level", "staff"}}, `invalid seniority "staff"`},
		{"remote", cakeSearchInput{Keyword: "x", Location: "Taiwan", Remote: "hybrid"}, `invalid remote "hybrid"`},
		{"sort", cakeSearchInput{Keyword: "x", Location: "Taiwan", Sort: "newest"}, `invalid sort "newest"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := cakeMCPToHTTPRequest(&tc.in)
			require.ErrorContains(t, err, tc.want)
		})
	}
}
