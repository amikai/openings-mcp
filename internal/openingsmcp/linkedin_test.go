package openingsmcp

import (
	"testing"

	"github.com/amikai/openings-mcp/internal/provider/linkedin"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testLinkedinMCPClientServer(t *testing.T) *mcp.ClientSession {
	t.Helper()
	srv := linkedin.NewMockServer()
	t.Cleanup(srv.Close)
	return newTestMCPClient(t, func(s *mcp.Server) { RegisterLinkedin(s, linkedin.NewClient(srv.URL, srv.Client())) })
}

func TestRegisterLinkedin(t *testing.T) {
	assertRegisteredTools(t, func(s *mcp.Server) {
		RegisterLinkedin(s, linkedin.NewClient("https://www.linkedin.com", nil))
	}, "linkedin_search_jobs", "linkedin_get_job_detail")
}

func TestLinkedinMCPToHTTPRequest(t *testing.T) {
	got, err := linkedinMCPToHTTPRequest(&linkedinSearchInput{
		Keyword:       "software engineer",
		Location:      "Taiwan",
		WorkplaceType: "Remote",
		JobType:       "Full-time",
		CompanyIDs:    []string{"1441", "162479"},
		PostedWithin:  "Past week",
		Start:         10,
	})
	require.NoError(t, err)
	assert.Equal(t, &linkedin.JobsRequest{
		Keywords:            "software engineer",
		Location:            "Taiwan",
		WorkplaceType:       linkedin.WorkplaceRemote,
		JobType:             linkedin.JobTypeFullTime,
		CompanyIDs:          []string{"1441", "162479"},
		PostedWithinSeconds: 604800,
		Start:               10,
	}, got)

	minimal, err := linkedinMCPToHTTPRequest(&linkedinSearchInput{})
	require.NoError(t, err)
	assert.Equal(t, &linkedin.JobsRequest{}, minimal)

	for _, tc := range []struct {
		name string
		in   linkedinSearchInput
		want string
	}{
		{"workplace_type", linkedinSearchInput{WorkplaceType: "Space"}, `invalid workplace_type "Space"`},
		{"job_type", linkedinSearchInput{JobType: "Volunteer"}, `invalid job_type "Volunteer"`},
		{"posted_within", linkedinSearchInput{PostedWithin: "Past year"}, `invalid posted_within "Past year"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := linkedinMCPToHTTPRequest(&tc.in)
			require.ErrorContains(t, err, tc.want)
		})
	}
}

func TestLinkedinHTTPToMCPResponseAndDetail(t *testing.T) {
	assert.Equal(t, &linkedinSearchOutput{
		Data: []linkedinJobSummary{
			{ID: "1", Title: "t1", Company: "c1", CompanyURL: "cu1", Location: "l1", PostedDate: "d1", Remote: true, URL: "https://www.linkedin.com/jobs/view/1"},
			{ID: "2", Title: "t2", URL: "https://www.linkedin.com/jobs/view/2"},
		},
	}, linkedinHTTPToMCPResponse(&linkedin.JobsResponse{Jobs: []linkedin.Job{
		{ID: "1", Title: "t1", Company: "c1", CompanyURL: "cu1", Location: "l1", PostedDate: "d1", Remote: true},
		{ID: "2", Title: "t2"},
	}}))

	// CompanyLogo has no output field and must remain omitted.
	assert.Equal(t, &linkedinDetailOutput{
		ID:             "7",
		URL:            "https://www.linkedin.com/jobs/view/7",
		Title:          "t",
		Company:        "c",
		Location:       "l",
		Posted:         "p",
		SeniorityLevel: "sl",
		EmploymentType: "et",
		JobFunction:    "jf",
		Industries:     "ind",
		Description:    "desc",
		ApplyURL:       "apply-url",
		Remote:         true,
	}, linkedinHTTPToMCPDetail(&linkedin.JobDetailResponse{
		ID:             "7",
		Title:          "t",
		Company:        "c",
		Location:       "l",
		Posted:         "p",
		SeniorityLevel: "sl",
		EmploymentType: "et",
		JobFunction:    "jf",
		Industries:     "ind",
		Description:    "desc",
		CompanyLogo:    "logo-url",
		ApplyURL:       "apply-url",
		Remote:         true,
	}))
}

func TestLinkedinSearchJobsE2E(t *testing.T) {
	cs := testLinkedinMCPClientServer(t)
	assertSchemaJSON(t, cs, "linkedin_search_jobs", `{"type":"object","properties":{"keyword":{"type":"string","description":"Free-text search query: role titles, skills, or technologies.","minLength":1},"location":{"type":"string","description":"Free-text location, e.g. 'Taipei, Taiwan'; omit to search worldwide.","minLength":1},"workplace_type":{"type":"string","description":"Workplace type filter.","enum":["On-site","Remote","Hybrid"]},"job_type":{"type":"string","description":"Job type filter.","enum":["Full-time","Part-time","Contract","Temporary","Internship"]},"company_ids":{"type":"array","description":"LinkedIn numeric company IDs, e.g. 1441. IDs are opaque and must come from a company's LinkedIn page, never guessed; search results do not include them.","minItems":1,"uniqueItems":true,"items":{"type":"string"}},"posted_within":{"type":"string","description":"Only jobs posted within this window.","enum":["Past day","Past week","Past month"]},"start":{"type":"integer","description":"Zero-based result offset. Each call returns exactly 10 results; increment by 10 each page (0, 10, 20, ...).","minimum":0}},"additionalProperties":false}`)

	got := callTool[linkedinSearchOutput](t, cs, "linkedin_search_jobs", map[string]any{
		"keyword":        "software engineer",
		"location":       "Taiwan",
		"workplace_type": "Remote",
		"job_type":       "Full-time",
		"posted_within":  "Past week",
		"start":          0,
	})
	require.Len(t, got.Data, 10)
	assert.Equal(t, linkedinJobSummary{
		ID:         "4422697744",
		Title:      "Software Engineer",
		Company:    "BoostDraft",
		CompanyURL: "https://www.linkedin.com/company/boostdraft",
		Location:   "Taiwan",
		PostedDate: "2026-06-03",
		URL:        "https://www.linkedin.com/jobs/view/4422697744",
	}, got.Data[0])
	assert.Equal(t, "4401701902", got.Data[9].ID)
	for _, j := range got.Data {
		assert.NotEmpty(t, j.ID)
		assert.NotEmpty(t, j.URL)
	}

	assert.Contains(t, callToolErr(t, cs, "linkedin_search_jobs", map[string]any{"workplace_type": "valueNotInEnum"}),
		"validating /properties/workplace_type: enum")
}

func TestLinkedinGetJobDetailE2E(t *testing.T) {
	got := callTool[linkedinDetailOutput](t, testLinkedinMCPClientServer(t), "linkedin_get_job_detail", map[string]any{"job_id": "4422697744"})
	// The fixture's description is a very large bilingual blob; asserted via
	// assert.Contains below rather than pinned verbatim, same as
	// internal/provider/linkedin/parse_test.go's TestParseDetailHTML.
	desc := got.Description
	got.Description = ""
	assert.Equal(t, linkedinDetailOutput{
		ID:             "4422697744",
		URL:            "https://www.linkedin.com/jobs/view/4422697744",
		Title:          "Software Engineer",
		Company:        "BoostDraft",
		Location:       "Taiwan",
		Posted:         "1 month ago",
		SeniorityLevel: "Entry level",
		EmploymentType: "Full-time",
		JobFunction:    "Other",
		Industries:     "IT Services and IT Consulting",
	}, got)
	assert.Contains(t, desc, "BoostDraft is a software engineering company")
	assert.Contains(t, desc, "Fluent in coding with C#")
}
