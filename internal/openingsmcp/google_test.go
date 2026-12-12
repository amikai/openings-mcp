package openingsmcp

import (
	"testing"

	"github.com/amikai/openings-mcp/internal/provider/google"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testGoogleMCPClientServer(t *testing.T) *mcp.ClientSession {
	t.Helper()
	srv := google.NewMockServer()
	t.Cleanup(srv.Close)
	return newTestMCPClient(t, func(s *mcp.Server) { RegisterGoogle(s, google.NewClient(srv.URL, srv.Client())) })
}

func TestRegisterGoogle(t *testing.T) {
	assertRegisteredTools(t, func(s *mcp.Server) {
		RegisterGoogle(s, google.NewClient("https://www.google.com/about/careers/applications", nil))
	}, "google_search_jobs", "google_get_job_detail")
}

func TestGoogleSearchJobsE2E(t *testing.T) {
	cs := testGoogleMCPClientServer(t)
	assertSchemaJSON(t, cs, "google_search_jobs", `{"type":"object","properties":{"keyword":{"type":"string","description":"Free-text search query matched against job title and description.","minLength":1},"location":{"type":"string","description":"Location filter; a city, region, or country name (e.g. \"Taiwan\", \"New York, NY, USA\").","minLength":1},"has_remote":{"type":"boolean","description":"When true, restricts results to jobs marked Remote eligible."},"target_level":{"type":"string","description":"Experience level filter.","enum":["EARLY","MID","ADVANCED","INTERN_AND_APPRENTICE","DIRECTOR_PLUS"]},"skills":{"type":"string","description":"Free-text skills and qualifications filter."},"degree":{"type":"string","description":"Minimum education level filter.","enum":["PURSUING_DEGREE","ASSOCIATE","BACHELORS","MASTERS","PHD"]},"employment_type":{"type":"string","description":"Job type filter.","enum":["FULL_TIME","PART_TIME","TEMPORARY","INTERN"]},"company":{"type":"string","description":"Organization (sub-company) filter.","enum":["DeepMind","GFiber","Google","Verily Life Sciences","Waymo","Wing","YouTube"]},"sort_by":{"type":"string","description":"Sort order. Defaults to relevance; date sorts newest first.","enum":["relevance","date"],"default":"relevance"},"page":{"type":"integer","description":"1-based page number; 20 results per page.","minimum":1,"default":1}},"required":["keyword","location"],"additionalProperties":false}`)

	got := callTool[googleSearchOutput](t, cs, "google_search_jobs", map[string]any{"keyword": "software engineer", "location": "Taiwan"})
	require.Len(t, got.Data, 20)
	assert.Equal(t, googleJobSummary{
		ID:              "106863362666570438",
		URL:             "https://www.google.com/about/careers/applications/jobs/results/106863362666570438",
		Title:           "Software Engineer, GPU System Software",
		Company:         "Google",
		Location:        "Taipei, Taiwan",
		ExperienceLevel: "Mid",
		MinimumQualifications: []string{
			"Bachelor's degree in Electrical Engineering, Computer Science, a related technical field, or equivalent practical experience.",
			"2 years of experience in software, firmware and driver development in languages such as C/C++.",
		},
	}, got.Data[0])
	assert.Equal(t, "141781579927036614", got.Data[19].ID)
	assert.Equal(t, "Senior Software Engineer, Emerging On-prem AI Infrastructure", got.Data[19].Title)
	for _, job := range got.Data {
		assert.NotEmpty(t, job.ID)
		assert.NotEmpty(t, job.URL)
		assert.NotEmpty(t, job.Title)
		assert.Equal(t, "Google", job.Company)
		assert.NotEmpty(t, job.Location)
	}
	detail := callTool[googleDetailOutput](t, cs, "google_get_job_detail", map[string]any{"job_id": "106863362666570438"})
	assert.Equal(t, []string{
		"106863362666570438",
		"https://www.google.com/about/careers/applications/jobs/results/106863362666570438",
		"Software Engineer, GPU System Software",
		"Google",
		"Taipei, Taiwan",
	},
		[]string{detail.ID, detail.URL, detail.Title, detail.Company, detail.Location})
	assert.Contains(t, detail.About, "The GPU System Software team")
	assert.Contains(t, detail.Qualifications, "Minimum qualifications:")
	assert.Contains(t, detail.Qualifications, "Preferred qualifications:")
	assert.Contains(t, detail.Responsibilities, "Design, develop and maintain the system software stack for GPU system software.")

	for _, tc := range []struct {
		name string
		args map[string]any
		want string
	}{
		{"no keyword", map[string]any{"location": "Taiwan"}, `validating "arguments": validating root: required: missing properties: ["keyword"]`},
		{"no location", map[string]any{"keyword": "software engineer"}, `validating "arguments": validating root: required: missing properties: ["location"]`},
		{"empty args", map[string]any{}, `validating "arguments": validating root: required: missing properties: ["keyword" "location"]`},
		{
			"invalid enum",
			map[string]any{"keyword": "software engineer", "location": "Taiwan", "employment_type": "valueNotInEnum"},
			`validating "arguments": validating root: validating /properties/employment_type: enum: valueNotInEnum does not equal any of: [FULL_TIME PART_TIME TEMPORARY INTERN]`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) { assert.Equal(t, tc.want, callToolErr(t, cs, "google_search_jobs", tc.args)) })
	}
}

func TestGoogleUnitTranslations(t *testing.T) {
	assert.Equal(t, &googleSearchOutput{
		Data: []googleJobSummary{
			{ID: "1", URL: "https://www.google.com/about/careers/applications/jobs/results/1", Title: "t1", Company: "Google", Location: "Taipei, Taiwan", Remote: true, ExperienceLevel: "Mid", MinimumQualifications: []string{"q1", "q2"}},
			{Title: "t2"},
		},
	}, googleHTTPToMCPResponse(&google.JobsResponse{Jobs: []google.Job{
		{ID: "1", Title: "t1", Company: "Google", Location: "Taipei, Taiwan", Remote: true, ExperienceLevel: "Mid", MinimumQualifications: []string{"q1", "q2"}},
		{Title: "t2"},
	}}))

	assert.Equal(t, &googleDetailOutput{
		ID:               "7",
		URL:              "https://www.google.com/about/careers/applications/jobs/results/7",
		Title:            "t",
		Company:          "Google",
		Location:         "Taipei, Taiwan",
		Remote:           true,
		About:            "a",
		Qualifications:   "q",
		Responsibilities: "r",
	}, googleHTTPToMCPDetail(&google.JobDetailResponse{
		ID:               "7",
		Title:            "t",
		Company:          "Google",
		Location:         "Taipei, Taiwan",
		Remote:           true,
		About:            "a",
		Qualifications:   "q",
		Responsibilities: "r",
	}))

	got, err := googleMCPToHTTPRequest(&googleSearchInput{
		Keyword:        "software engineer",
		Location:       "Taiwan",
		HasRemote:      true,
		TargetLevel:    "MID",
		Skills:         "Python",
		Degree:         "MASTERS",
		EmploymentType: "FULL_TIME",
		Company:        "Google",
		SortBy:         "date",
		Page:           2,
	})
	require.NoError(t, err)
	assert.Equal(t, &google.JobsRequest{
		Query:          "software engineer",
		Locations:      []string{"Taiwan"},
		HasRemote:      true,
		TargetLevels:   []string{"MID"},
		Skills:         "Python",
		Degrees:        []string{"MASTERS"},
		EmploymentType: []string{"FULL_TIME"},
		Companies:      []string{"Google"},
		SortBy:         "date",
		Page:           2,
	}, got)

	minGot, err := googleMCPToHTTPRequest(&googleSearchInput{Keyword: "software engineer", Location: "Taiwan"})
	require.NoError(t, err)
	assert.Equal(t, google.JobsRequest{Query: "software engineer", Locations: []string{"Taiwan"}}, *minGot)

	for _, tc := range []struct {
		name string
		in   googleSearchInput
		want string
	}{
		{"all empty", googleSearchInput{}, "keyword is required"},
		{"filters only", googleSearchInput{Location: "Taiwan", Company: "Google", Page: 2}, "keyword is required"},
		{"keyword only", googleSearchInput{Keyword: "software engineer"}, "location is required"},
		{"target_level", googleSearchInput{Keyword: "x", Location: "Taiwan", TargetLevel: "JUNIOR"}, `invalid target_level "JUNIOR"`},
		{"degree", googleSearchInput{Keyword: "x", Location: "Taiwan", Degree: "HIGH_SCHOOL"}, `invalid degree "HIGH_SCHOOL"`},
		{"employment_type", googleSearchInput{Keyword: "x", Location: "Taiwan", EmploymentType: "CONTRACT"}, `invalid employment_type "CONTRACT"`},
		{"company", googleSearchInput{Keyword: "x", Location: "Taiwan", Company: "Alphabet"}, `invalid company "Alphabet"`},
		{"sort_by", googleSearchInput{Keyword: "x", Location: "Taiwan", SortBy: "newest"}, `invalid sort_by "newest"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := googleMCPToHTTPRequest(&tc.in)
			require.ErrorContains(t, err, tc.want)
		})
	}
}
