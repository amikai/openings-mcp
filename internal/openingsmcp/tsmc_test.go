package openingsmcp

import (
	"testing"

	"github.com/amikai/openings-mcp/internal/provider/tsmc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testTsmcMCPClientServer(t *testing.T) *mcp.ClientSession {
	t.Helper()
	srv := tsmc.NewMockServer()
	t.Cleanup(srv.Close)
	return newTestMCPClient(t, func(s *mcp.Server) { RegisterTsmc(s, tsmc.NewClient(srv.URL, srv.Client())) })
}

func TestRegisterTsmc(t *testing.T) {
	assertRegisteredTools(t, func(s *mcp.Server) {
		RegisterTsmc(s, tsmc.NewClient("https://careers.tsmc.com", nil))
	}, "tsmc_search_jobs", "tsmc_get_job_detail")
}

func TestTsmcSearchJobsE2E(t *testing.T) {
	cs := testTsmcMCPClientServer(t)
	assertSchemaJSON(t, cs, "tsmc_search_jobs", `{"type":"object","properties":{"keyword":{"type":"string","description":"Free-text keyword search across job titles.","minLength":1},"location":{"type":"string","description":"Location filter.","enum":["Taiwan","Canada","China","Germany-Dresden","Germany-Munich","Japan-Yokohama","Japan-Osaka","Japan-Tsukuba","Japan-Kumamoto","Korea","Netherlands","USA-Arizona","USA-California","USA-Massachusetts","USA-Texas","USA-Washington","USA-Washington, D.C."]},"category":{"type":"string","description":"Job category filter.","enum":["R&D","Specialty Technology","IC Design Technology","Manufacturing (fabs)","Facility & Industrial Safety / Environmental Protection","Product Development","R&D Advanced Packaging Technology Development","Testing Development and Technology","Quality and Reliability","Information Technology","Internal Audit","Business Development","Customer Service","Corporate Planning","Finance / Accounting / Risk Management","Human Resources","Legal","Materials Management","Corporate Sustainability (ESG)","Administration","Accessibility Inclusion"]},"job_type":{"type":"string","description":"Job level filter.","enum":["Technician","Associate Engineer / Admin","Engineer / Admin","Manager / Executive","Others"]},"employment_type":{"type":"string","description":"Employment type filter.","enum":["Regular","Temporary","Intern","Apprenticeship"]},"page":{"type":"integer","description":"1-based page number; 10 results per page.","minimum":1,"default":1}},"required":["keyword","location"],"additionalProperties":false}`)

	got := callTool[tsmcSearchOutput](t, cs, "tsmc_search_jobs", map[string]any{"keyword": "engineer", "location": "Taiwan"})
	assert.Equal(t, 22, got.Total)
	require.Len(t, got.Data, 10)
	assert.Equal(t, tsmcJobSummary{
		ID:             "21826",
		URL:            "https://careers.tsmc.com/zh_TW/careers/JobDetail/R-D-Advanced-Packaging-Integration-Engineer/21826",
		Title:          "R&D Advanced Packaging Integration Engineer",
		Location:       "台灣",
		CareerArea:     "研究發展",
		EmploymentType: "正職",
		Posted:         "2026/05/28",
	}, got.Data[0])
	assert.Equal(t, "6154", got.Data[9].ID)
	for _, j := range got.Data {
		assert.NotEmpty(t, j.ID)
		assert.NotEmpty(t, j.URL)
	}
}

func TestTsmcSearchJobsValidationE2E(t *testing.T) {
	cs := testTsmcMCPClientServer(t)
	for _, tc := range []struct {
		name string
		args map[string]any
		want string
	}{
		{"no keyword", map[string]any{"location": "Taiwan"}, `validating "arguments": validating root: required: missing properties: ["keyword"]`},
		{"no location", map[string]any{"keyword": "engineer"}, `validating "arguments": validating root: required: missing properties: ["location"]`},
		{"empty args", map[string]any{}, `validating "arguments": validating root: required: missing properties: ["keyword" "location"]`},
		{
			"invalid enum",
			map[string]any{"keyword": "engineer", "location": "Taiwan", "employment_type": "valueNotInEnum"},
			`validating "arguments": validating root: validating /properties/employment_type: enum: valueNotInEnum does not equal any of: [Regular Temporary Intern Apprenticeship]`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, callToolErr(t, cs, "tsmc_search_jobs", tc.args))
		})
	}
}

func TestTsmcGetJobDetailE2E(t *testing.T) {
	got := callTool[tsmcDetailOutput](t, testTsmcMCPClientServer(t), "tsmc_get_job_detail", map[string]any{"job_id": "21826"})
	assert.Equal(t, tsmcDetailOutput{
		ID:               "21826",
		URL:              "https://careers.tsmc.com/zh_TW/careers/JobDetail/R-D-Advanced-Packaging-Integration-Engineer/21826",
		Title:            "R&D Advanced Packaging Integration Engineer",
		Company:          "台灣積體電路製造股份有限公司",
		Location:         "台灣",
		CareerArea:       "研究發展",
		JobType:          "工程師/管理師",
		EmploymentType:   "正職",
		Posted:           "2026/05/28",
		Responsibilities: "1. Lead the development and integration of novel advanced packaging technologies, processes, and materials.\n2. Design, execute, and analyze experiments to optimize packaging performance, reliability, and cost.\n3. Collaborate cross-functionally with design, module, and operations teams to ensure seamless integration and manufacturability.\n4. Identify and troubleshoot complex technical challenges in packaging integration, driving root cause analysis and solutions.\n5. Contribute to the strategic roadmap for advanced packaging, evaluating new technologies and intellectual property.",
		Qualifications:   "1. MS or Ph.D. in Electrical, Mechanical, Chemical, Materials Science, Physics, or a related engineering/science discipline.\n2. Possesses strong technical problem-solving and analytical skills, grounded in fundamental principles, with a proactive, hands-on approach and a strong sense of ownership; consistently demonstrates a growth mindset for continuous learning and development.\n3. Exceptional team player who fosters trust, drives innovation with disciplined execution, and is fluent in both Mandarin and English with excellent cross-functional communication skills.",
	}, got)
}

func TestTsmcUnitTranslations(t *testing.T) {
	assert.Equal(t, &tsmcSearchOutput{
		Total: 2,
		Data: []tsmcJobSummary{
			{ID: "1", URL: "https://careers.tsmc.com/zh_TW/careers/JobDetail/Some-Engineer/1", Title: "t1", Location: "台灣", CareerArea: "研究發展", EmploymentType: "正職", Posted: "2026/01/01"},
			{ID: "2", Title: "t2"},
		},
	}, tsmcHTTPToMCPResponse(&tsmc.JobsResponse{Total: 2, Jobs: []tsmc.Job{
		{ID: "1", Slug: "Some-Engineer", Title: "t1", Location: "台灣", CareerArea: "研究發展", EmploymentType: "正職", Posted: "2026/01/01"},
		{ID: "2", Title: "t2"},
	}}))

	assert.Equal(t, &tsmcDetailOutput{
		ID:               "7",
		URL:              "https://careers.tsmc.com/zh_TW/careers/JobDetail/Some-Engineer/7",
		Title:            "t",
		Company:          "c",
		Location:         "台灣",
		CareerArea:       "研究發展",
		JobType:          "工程師/管理師",
		EmploymentType:   "正職",
		Posted:           "2026/01/01",
		Responsibilities: "r",
		Qualifications:   "q",
	}, tsmcHTTPToMCPDetail(&tsmc.JobDetailResponse{
		ID:               "7",
		Slug:             "Some-Engineer",
		Title:            "t",
		Company:          "c",
		Location:         "台灣",
		CareerArea:       "研究發展",
		JobType:          "工程師/管理師",
		EmploymentType:   "正職",
		Posted:           "2026/01/01",
		Responsibilities: "r",
		Qualifications:   "q",
	}))

	got, err := tsmcMCPToHTTPRequest(&tsmcSearchInput{
		Keyword:        "engineer",
		Location:       "Taiwan",
		Category:       "R&D",
		JobType:        "Engineer / Admin",
		EmploymentType: "Regular",
		Page:           2,
	})
	require.NoError(t, err)
	assert.Equal(t, &tsmc.JobsRequest{
		Keyword:         "engineer",
		Locations:       []string{"13209"},
		Categories:      []string{"38617"},
		JobTypes:        []string{"5709"},
		EmploymentTypes: []string{"5701"},
		Page:            2,
	}, got)

	minGot, err := tsmcMCPToHTTPRequest(&tsmcSearchInput{Keyword: "engineer", Location: "Japan-Kumamoto"})
	require.NoError(t, err)
	assert.Equal(t, &tsmc.JobsRequest{Keyword: "engineer", Locations: []string{"13217"}}, minGot)

	for _, tc := range []struct {
		name string
		in   tsmcSearchInput
		want string
	}{
		{"all empty", tsmcSearchInput{}, "keyword is required"},
		{"filters only", tsmcSearchInput{Location: "Taiwan", Category: "R&D", Page: 2}, "keyword is required"},
		{"keyword only", tsmcSearchInput{Keyword: "engineer"}, "location is required"},
		{"location", tsmcSearchInput{Keyword: "x", Location: "Tainan"}, `invalid location "Tainan"`},
		{"category", tsmcSearchInput{Keyword: "x", Location: "Taiwan", Category: "HR"}, `invalid category "HR"`},
		{"job_type", tsmcSearchInput{Keyword: "x", Location: "Taiwan", JobType: "Boss"}, `invalid job_type "Boss"`},
		{"employment_type", tsmcSearchInput{Keyword: "x", Location: "Taiwan", EmploymentType: "Contract"}, `invalid employment_type "Contract"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := tsmcMCPToHTTPRequest(&tc.in)
			require.ErrorContains(t, err, tc.want)
		})
	}
}
