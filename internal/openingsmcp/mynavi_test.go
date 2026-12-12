package openingsmcp

import (
	"testing"

	"github.com/amikai/openings-mcp/internal/provider/mynavi"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testMynaviMCPClientServer(t *testing.T) *mcp.ClientSession {
	t.Helper()
	srv := mynavi.NewMockServer()
	t.Cleanup(srv.Close)
	return newTestMCPClient(t, func(s *mcp.Server) { RegisterMynavi(s, mynavi.NewClient(srv.URL, srv.Client())) })
}

func TestRegisterMynavi(t *testing.T) {
	assertRegisteredTools(t, func(s *mcp.Server) {
		RegisterMynavi(s, mynavi.NewClient("https://tenshoku.mynavi.jp", nil))
	}, "mynavi_search_jobs", "mynavi_get_job_detail")
}

func TestMynaviMCPToHTTPRequest(t *testing.T) {
	assert.Equal(t, &mynavi.JobsRequest{
		Keywords:  "Python 機械学習",
		MinSalary: 700,
		Page:      2,
	},
		mynaviMCPToHTTPRequest(&mynaviSearchInput{
			Keyword:   "Python 機械学習",
			MinSalary: 700,
			Page:      2,
		}))
	assert.Equal(t, &mynavi.JobsRequest{}, mynaviMCPToHTTPRequest(&mynaviSearchInput{}))
}

func TestMynaviHTTPToMCPResponse(t *testing.T) {
	got := mynaviHTTPToMCPResponse(&mynavi.JobsResponse{
		Total: 2,
		Jobs: []mynavi.Job{
			{
				ID:               "1-2-3-4",
				Title:            "t1",
				Company:          "c1",
				CatchCopy:        "cc1",
				EmploymentStatus: "正社員",
				Conditions:       []string{"転勤なし"},
				Description:      "d1",
				Target:           "tg1",
				Location:         "l1",
				Salary:           "s1",
				FirstYearIncome:  "400万円～",
				UpdatedDate:      "2026/07/15",
				EndDate:          "2026/07/30",
			},
			{ID: "5-6-7-8", Title: "t2"},
		},
	})
	assert.Equal(t, &mynaviSearchOutput{
		Total: 2,
		Data: []mynaviJobSummary{
			{
				ID:               "1-2-3-4",
				Title:            "t1",
				Company:          "c1",
				CatchCopy:        "cc1",
				EmploymentStatus: "正社員",
				Conditions:       []string{"転勤なし"},
				Description:      "d1",
				Target:           "tg1",
				Location:         "l1",
				Salary:           "s1",
				FirstYearIncome:  "400万円～",
				UpdatedDate:      "2026/07/15",
				EndDate:          "2026/07/30",
				URL:              "https://tenshoku.mynavi.jp/jobinfo-1-2-3-4/",
			},
			{ID: "5-6-7-8", Title: "t2", URL: "https://tenshoku.mynavi.jp/jobinfo-5-6-7-8/"},
		},
	}, got)
}

func TestMynaviHTTPToMCPDetail(t *testing.T) {
	got := mynaviHTTPToMCPDetail(&mynavi.JobDetailResponse{
		ID:                     "1-2-3-4",
		URL:                    "https://tenshoku.mynavi.jp/jobinfo-1-2-3-4/",
		Title:                  "t",
		Company:                "c",
		CompanyURL:             "cu",
		EmploymentType:         "FULL_TIME",
		Industry:               "ind",
		OccupationalCategory:   "occ",
		DatePosted:             "2026-07-03",
		ValidThrough:           "2026-07-30",
		Locations:              []mynavi.Location{{Region: "東京都", Locality: "渋谷区"}, {Region: "大阪府"}},
		SalaryCurrency:         "JPY",
		SalaryMin:              "4200000",
		SalaryMax:              "10000000",
		SalaryUnit:             "YEAR",
		Description:            "desc",
		ExperienceRequirements: "req",
		WorkHours:              "wh",
		JobBenefits:            "jb",
	})
	assert.Equal(t, &mynaviDetailOutput{
		ID:                     "1-2-3-4",
		URL:                    "https://tenshoku.mynavi.jp/jobinfo-1-2-3-4/",
		Title:                  "t",
		Company:                "c",
		CompanyURL:             "cu",
		EmploymentType:         "FULL_TIME",
		Industry:               "ind",
		Occupation:             "occ",
		DatePosted:             "2026-07-03",
		ValidThrough:           "2026-07-30",
		Locations:              []mynaviLocation{{Region: "東京都", Locality: "渋谷区"}, {Region: "大阪府"}},
		SalaryCurrency:         "JPY",
		SalaryMin:              "4200000",
		SalaryMax:              "10000000",
		SalaryUnit:             "YEAR",
		Description:            "desc",
		ExperienceRequirements: "req",
		WorkHours:              "wh",
		JobBenefits:            "jb",
	}, got)
}

func TestMynaviSearchJobsE2E(t *testing.T) {
	cs := testMynaviMCPClientServer(t)
	assertSchemaJSON(t, cs, "mynavi_search_jobs", string(mynaviSearchInputRawSchema))

	got := callTool[mynaviSearchOutput](t, cs, "mynavi_search_jobs", map[string]any{"keyword": "Python"})
	assert.Equal(t, 2111, got.Total)
	require.Len(t, got.Data, 50)
	first := got.Data[0]
	assert.Equal(t, "348855-1-29-1", first.ID)
	assert.Equal(t, "【ITエンジニア】還元率80%超！フルリモOK☆初年度年収420万円～", first.Title)
	assert.Equal(t, "ウィンヴォルブ株式会社", first.Company)
	assert.Equal(t, "正社員", first.EmploymentStatus)
	assert.Equal(t, "420万円～1000万円", first.FirstYearIncome)
	assert.Equal(t, "https://tenshoku.mynavi.jp/jobinfo-348855-1-29-1/", first.URL)
}

func TestMynaviGetJobDetailAndErrorsE2E(t *testing.T) {
	cs := testMynaviMCPClientServer(t)
	got := callTool[mynaviDetailOutput](t, cs, "mynavi_get_job_detail", map[string]any{"job_id": "348855-1-29-1"})
	assert.Equal(t, "348855-1-29-1", got.ID)
	assert.Equal(t, "ITエンジニア／システムエンジニア（アプリ設計／WEB・オープン・モバイル系）", got.Title)
	assert.Equal(t, "ウィンヴォルブ株式会社", got.Company)
	assert.Equal(t, "FULL_TIME", got.EmploymentType)
	assert.Equal(t, "2026-07-30", got.ValidThrough)
	assert.Len(t, got.Locations, 47)
	assert.Equal(t, mynaviLocation{Region: "北海道", Locality: "札幌市"}, got.Locations[0])
	assert.Equal(t, "4200000", got.SalaryMin)
	assert.Contains(t, got.Description, "この求人のポイント")

	assert.Contains(t, callToolErr(t, cs, "mynavi_search_jobs", map[string]any{"min_salary": 720}), "validating /properties/min_salary: enum")
	assert.Contains(t, callToolErr(t, cs, "mynavi_get_job_detail", map[string]any{"job_id": mynavi.MockNotFoundJobID}), "404")
}
