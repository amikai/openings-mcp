package openingsmcp

import (
	"testing"

	"github.com/amikai/openings-mcp/internal/provider/job104"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testJob104MCPClientServer(t *testing.T) *mcp.ClientSession {
	t.Helper()
	srv := job104.NewMockServer()
	t.Cleanup(srv.Close)
	c, err := job104.NewClient(srv.URL, job104.WithClient(srv.Client()))
	require.NoError(t, err)
	return newTestMCPClient(t, func(s *mcp.Server) { RegisterJob104(s, c) })
}

func TestRegisterJob104(t *testing.T) {
	c, err := job104.NewClient("https://www.104.com.tw")
	require.NoError(t, err)
	assertRegisteredTools(t, func(s *mcp.Server) { RegisterJob104(s, c) }, "104_search_jobs", "104_get_job_detail")
}

func TestJob104SearchJobE2E(t *testing.T) {
	cs := testJob104MCPClientServer(t)
	assertSchemaJSON(t, cs, "104_search_jobs", `{"type":"object","properties":{"keyword":{"type":"string","description":"Free-text keyword search.","minLength":1},"area":{"type":"string","description":"City/region filter.","enum":["Taipei","NewTaipei","Yilan","Keelung","Taoyuan","Hsinchu","Miaoli","Taichung","Changhua","Nantou","Yunlin","Chiayi","Tainan","Kaohsiung","Pingtung","Taitung","Hualien","Penghu","Kinmen","Lienchiang","Beijing","Tianjin","Shanghai","Chongqing","Guangdong","Fujian","Hainan","Zhejiang","Jiangsu","Shandong","Hebei","Liaoning","Jilin","Heilongjiang","Hunan","Hubei","Jiangxi","Anhui","Henan","Shanxi","Shaanxi","Gansu","Qinghai","Sichuan","Guizhou","Yunnan","InnerMongolia","Tibet","Ningxia","Xinjiang","Guangxi","HongKong","Macao","NortheastAsia","SoutheastAsia","OtherAsia","AustraliaNZ","OtherOceania","Canada","EasternUS","WesternUS","MidwesternUS","CentralAmerica","SouthAmerica","NorthernEurope","SouthernEurope","EasternEurope","WesternEurope","CentralEurope","NorthAfrica","CentralAfrica","SouthAfrica","EastAfrica","WestAfrica"]},"job_type":{"type":"string","description":"Employment basis. Soft filter — verify each result's job_type.","enum":["Full-time","Part-time","Senior","Dispatch"]},"sort":{"type":"string","description":"Result order. SalaryHigh also excludes postings without a disclosed salary (待遇面議), not just sorting.","enum":["Relevance","Newest","SalaryHigh"]},"remote":{"type":"string","description":"Remote-work preference. Full and Partial are soft filters — verify each result's remote. Omit to include all workplace arrangements; no on-site-only filter is available.","enum":["Full","Partial"]},"edu":{"type":"array","description":"Education levels, OR'd together.","minItems":1,"uniqueItems":true,"items":{"type":"string","enum":["HighSchoolBelow","HighSchool","College","University","Master","Doctorate"]}},"experience":{"type":"array","description":"Minimum-experience brackets, OR'd together. Soft filter — verify each result's experience.","minItems":1,"uniqueItems":true,"items":{"type":"string","enum":["Under1Year","1To3Years","3To5Years","5To10Years","Over10Years"]}},"page":{"type":"integer","description":"1-based page number.","minimum":1,"default":1}},"required":["keyword","area"],"additionalProperties":false}`)

	got := callTool[job104SearchOutput](t, cs, "104_search_jobs", map[string]any{"keyword": "Golang", "area": "Taipei"})
	assert.Equal(t, job104SearchMetadata{Pagination: job104Pagination{CurrentPage: 1, LastPage: 7, Total: 189}}, got.Metadata)
	require.Len(t, got.Data, 30)
	assert.Equal(t, job104JobSummary{
		JobCode:       "624o1",
		JobName:       "GoLang Developer",
		CompanyName:   "曜驊智能股份有限公司",
		URL:           "https://www.104.com.tw/job/624o1",
		CompanyURL:    "https://www.104.com.tw/company/1a2x6biwgs",
		SalaryType:    "Negotiable",
		JobAddrNoDesc: "台北市內湖區",
		AppearDate:    "20260515",
		ApplyCnt:      3,
		JobType:       "Full-time",
		Experience:    "Under1Year",
	}, got.Data[0])
	assert.Equal(t, "Full", got.Data[17].Remote)
	assert.Equal(t, "8ejup", got.Data[29].JobCode)
	for _, j := range got.Data {
		assert.NotEmpty(t, j.JobCode)
		assert.NotEmpty(t, j.URL)
	}

	// ExcludeCompanyKeyword avoids 104's pagination-less companyKeyword payload.
	ckOut := callTool[job104SearchOutput](t, cs, "104_search_jobs", map[string]any{"keyword": job104.MockCompanyKeyword, "area": "Hsinchu"})
	assert.NotEmpty(t, ckOut.Data)
	assert.Equal(t, job104Pagination{CurrentPage: 1, LastPage: 7, Total: 189}, ckOut.Metadata.Pagination)
}

func TestJob104ErrorsAndValidationE2E(t *testing.T) {
	cs := testJob104MCPClientServer(t)
	for _, tc := range []struct {
		name, tool string
		args       map[string]any
		want       string
	}{
		{"no keyword", "104_search_jobs", map[string]any{"area": "Taipei"}, `validating "arguments": validating root: required: missing properties: ["keyword"]`},
		{"no area", "104_search_jobs", map[string]any{"keyword": "Golang"}, `validating "arguments": validating root: required: missing properties: ["area"]`},
		{"empty args", "104_search_jobs", map[string]any{}, `validating "arguments": validating root: required: missing properties: ["keyword" "area"]`},
		{
			"invalid enum",
			"104_search_jobs",
			map[string]any{"keyword": "Golang", "area": "Taipei", "job_type": "valueNotInEnum"},
			`validating "arguments": validating root: validating /properties/job_type: enum: valueNotInEnum does not equal any of: [Full-time Part-time Senior Dispatch]`,
		},
		{"search 500", "104_search_jobs", map[string]any{"keyword": job104.MockErrorKeyword, "area": "Taipei"}, "upstream error: 500"},
		{"detail 404", "104_get_job_detail", map[string]any{"job_code": job104.MockNotFoundJobCode}, "upstream error: 404"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, callToolErr(t, cs, tc.tool, tc.args))
		})
	}
}

func TestJob104GetJobDetailE2E(t *testing.T) {
	got := callTool[job104DetailOutput](t, testJob104MCPClientServer(t), "104_get_job_detail", map[string]any{"job_code": "624o1"})
	desc, other, welfare := got.JobDescription, got.Other, got.Welfare
	got.JobDescription, got.Other, got.Welfare = "", "", ""
	assert.Equal(t, job104DetailOutput{
		JobName:       "軟體工程師 (數位工程發展部)",
		CompanyName:   "亞新工程顧問股份有限公司",
		URL:           "https://www.104.com.tw/job/624o1",
		CompanyURL:    "https://www.104.com.tw/company/264c9zc",
		AppearDate:    "2026/06/22",
		JobCategory:   []string{"軟體工程師"},
		Salary:        "待遇面議",
		JobType:       "Full-time",
		AddressRegion: "新北市汐止區",
		AddressDetail: "新台五路一段112號22樓",
		WorkExp:       "不拘",
		Edu:           "大學以上",
		Major:         []string{"資訊工程相關"},
		Specialty:     []string{"C#", "ASP.NET", "MS SQL", "Python", "GIS", "IoT", "Revit"},
		Skill:         []string{"軟體程式設計", "軟體工程系統開發", "AI"},
		Certificate:   []string{"丙級會計事務技術士"},
		DriverLicense: []string{"普通重型機車", "普通小型車"},
		Language:      []string{"英文 — 聽:中等、說:略懂、讀:中等、寫:略懂"},
		LocalLanguage: []string{"台語 — 精通"},
		AcceptRole:    []string{"原住民"},
		ManageResp:    "不需負擔管理責任",
		NeedEmp:       "2~3人",
		Industry:      "建築及工程技術服務業",
		Employees:     "1200人",
	}, got)
	assert.Contains(t, desc, "【工作內容】")
	assert.Contains(t, other, "高度邏輯思考能力")
	assert.Contains(t, welfare, "【薪酬與獎金】")
}

func TestJob104LabelsAndTranslations(t *testing.T) {
	for _, tc := range []struct {
		period int
		want   string
	}{
		{0, "Under1Year"},
		{1, "Under1Year"},
		{2, "1To3Years"},
		{3, "1To3Years"},
		{4, "3To5Years"},
		{5, "3To5Years"},
		{6, "5To10Years"},
		{10, "5To10Years"},
		{11, "Over10Years"},
		{12, "Over10Years"},
	} {
		assert.Equal(t, tc.want, job104ExperienceLabel(job104.NewNilInt(tc.period)), "period=%d", tc.period)
	}
	// A null period is distinct from a real 0 (no requirement) and must not
	// be fabricated into "Under1Year".
	assert.Equal(t, "", job104ExperienceLabel(job104.NilInt{Null: true}))

	for _, tc := range []struct {
		s10  int
		want string
	}{{10, "Negotiable"}, {30, "Hourly"}, {40, "Daily"}, {50, "Monthly"}, {60, "Yearly"}, {70, "PartTimeMonthly"}, {9, ""}, {0, ""}} {
		assert.Equal(t, tc.want, job104SalaryTypeLabels[tc.s10], "s10=%d", tc.s10)
	}

	assert.Equal(t, &job104SearchOutput{
		Data: []job104JobSummary{
			{JobCode: "j1", JobName: "onsite", CompanyName: "c1", URL: "j1", CompanyURL: "u1", SalaryHigh: 2, SalaryLow: 1, SalaryType: "Hourly", JobAddrNoDesc: "a1", AppearDate: "20260101", ApplyCnt: 3, JobType: "Full-time", Experience: "Under1Year"},
			{JobCode: "j2", JobName: "full-remote", CompanyName: "c2", URL: "j2", CompanyURL: "u2", SalaryHigh: 0, SalaryLow: 0, SalaryType: "Negotiable", JobAddrNoDesc: "a2", AppearDate: "20260102", ApplyCnt: 4, Remote: "Full", JobType: "Part-time", Experience: "3To5Years"},
			{JobCode: "j3", JobName: "hybrid", CompanyName: "c3", URL: "j3", CompanyURL: "u3", SalaryHigh: 9, SalaryLow: 5, SalaryType: "Monthly", JobAddrNoDesc: "a3", AppearDate: "20260103", ApplyCnt: 5, Remote: "Partial", JobType: "Dispatch", Experience: "Over10Years"},
			{JobCode: "j4", JobName: "unknown-codes", CompanyName: "c4", URL: "j4", CompanyURL: "u4", SalaryHigh: 0, SalaryLow: 0, JobAddrNoDesc: "a4", AppearDate: "20260104", ApplyCnt: 6, Experience: "5To10Years"},
		},
		Metadata: job104SearchMetadata{Pagination: job104Pagination{CurrentPage: 1, LastPage: 2, Total: 34}},
	}, job104HTTPToMCPResponse(&job104.JobsResponse{
		Data: []job104.JobSummary{
			{JobNo: job104.NewNilString("1"), JobName: job104.NewNilString("onsite"), CustName: job104.NewNilString("c1"), CustNo: job104.NewNilString("n1"), Link: job104.JobSummaryLink{Job: "j1", Cust: job104.NewNilString("u1")}, SalaryHigh: job104.NewNilInt(2), SalaryLow: job104.NewNilInt(1), S10: job104.NewNilInt(30), JobAddrNoDesc: job104.NewNilString("a1"), AppearDate: job104.NewNilString("20260101"), ApplyCnt: job104.NewNilInt(3), RemoteWorkType: job104.NewNilInt(0), JobRo: job104.NewNilInt(1), Period: job104.NewNilInt(0)},
			{JobNo: job104.NewNilString("2"), JobName: job104.NewNilString("full-remote"), CustName: job104.NewNilString("c2"), CustNo: job104.NewNilString("n2"), Link: job104.JobSummaryLink{Job: "j2", Cust: job104.NewNilString("u2")}, SalaryHigh: job104.NewNilInt(0), SalaryLow: job104.NewNilInt(0), S10: job104.NewNilInt(10), JobAddrNoDesc: job104.NewNilString("a2"), AppearDate: job104.NewNilString("20260102"), ApplyCnt: job104.NewNilInt(4), RemoteWorkType: job104.NewNilInt(1), JobRo: job104.NewNilInt(2), Period: job104.NewNilInt(4)},
			{JobNo: job104.NewNilString("3"), JobName: job104.NewNilString("hybrid"), CustName: job104.NewNilString("c3"), CustNo: job104.NewNilString("n3"), Link: job104.JobSummaryLink{Job: "j3", Cust: job104.NewNilString("u3")}, SalaryHigh: job104.NewNilInt(9), SalaryLow: job104.NewNilInt(5), S10: job104.NewNilInt(50), JobAddrNoDesc: job104.NewNilString("a3"), AppearDate: job104.NewNilString("20260103"), ApplyCnt: job104.NewNilInt(5), RemoteWorkType: job104.NewNilInt(2), JobRo: job104.NewNilInt(4), Period: job104.NewNilInt(11)},
			{JobNo: job104.NewNilString("4"), JobName: job104.NewNilString("unknown-codes"), CustName: job104.NewNilString("c4"), CustNo: job104.NewNilString("n4"), Link: job104.JobSummaryLink{Job: "j4", Cust: job104.NewNilString("u4")}, SalaryHigh: job104.NewNilInt(0), SalaryLow: job104.NewNilInt(0), S10: job104.NewNilInt(9), JobAddrNoDesc: job104.NewNilString("a4"), AppearDate: job104.NewNilString("20260104"), ApplyCnt: job104.NewNilInt(6), RemoteWorkType: job104.NewNilInt(9), JobRo: job104.NewNilInt(9), Period: job104.NewNilInt(7)},
		},
		Metadata: job104.JobsResponseMetadata{Pagination: job104.JobsResponseMetadataPagination{
			CurrentPage: job104.NewNilInt(1),
			LastPage:    job104.NewNilInt(2),
			Total:       job104.NewNilInt(34),
		}},
	}))

	assert.Equal(t, &job104DetailOutput{
		JobName:                "j",
		CompanyName:            "c",
		URL:                    "https://www.104.com.tw/job/jc1",
		CompanyURL:             "u",
		AppearDate:             "2026/01/01",
		JobDescription:         "desc",
		JobCategory:            []string{"kd1"},
		Salary:                 "sal",
		SalaryMin:              10,
		SalaryMax:              20,
		JobType:                "Full-time",
		Remote:                 "Full",
		AddressRegion:          "region",
		AddressDetail:          "detail",
		WorkExp:                "exp",
		Edu:                    "edu",
		Major:                  []string{"m1"},
		Specialty:              []string{"d1"},
		Skill:                  []string{"skill1"},
		Certificate:            []string{"cert1"},
		DriverLicense:          []string{"dl1"},
		Language:               []string{"英文 — 聽:中等、說:略懂、讀:中等、寫:略懂"},
		LocalLanguage:          []string{"台語 — 精通"},
		Other:                  "other1",
		AcceptRole:             []string{"原住民"},
		NeedHandicapCompendium: true,
		ManageResp:             "mr",
		NeedEmp:                "ne",
		Welfare:                "w",
		Industry:               "ind",
		Employees:              "9人",
	}, job104HTTPToMCPDetail(&job104.JobDetailResponse{Data: job104.JobDetail{
		Header: job104.JobDetailHeader{
			JobName:    job104.NewNilString("j"),
			CustName:   job104.NewNilString("c"),
			CustUrl:    job104.NewNilString("u"),
			AppearDate: job104.NewNilString("2026/01/01"),
			IsSaved:    job104.NewNilBool(true),
			IsApplied:  job104.NewNilBool(false),
		},
		Contact: job104.JobDetailContact{
			HrName: job104.NewOptNilString("hr"),
			Email:  job104.NewOptNilString("e@x"),
			Reply:  job104.NewOptNilString(""),
		},
		Condition: job104.JobDetailCondition{
			WorkExp:       job104.NewOptNilString("exp"),
			Edu:           job104.NewOptNilString("edu"),
			Major:         []string{"m1"},
			Specialty:     []job104.CodeDescription{{Code: job104.NewOptNilString("s1"), Description: job104.NewOptNilString("d1")}},
			Skill:         []job104.CodeDescription{{Code: job104.NewOptNilString("k1"), Description: job104.NewOptNilString("skill1")}},
			Certificate:   []job104.JobDetailConditionCertificateItem{{Code: job104.NewOptNilInt(1), Name: job104.NewOptNilString("cert1")}},
			DriverLicense: []string{"dl1"},
			Language: []job104.JobDetailConditionLanguageItem{{
				Code:     job104.NewOptNilInt(1),
				Language: job104.NewOptNilString("英文"),
				Ability: job104.NewOptJobDetailConditionLanguageItemAbility(job104.JobDetailConditionLanguageItemAbility{
					Listening: job104.NewOptNilString("中等"),
					Speaking:  job104.NewOptNilString("略懂"),
					Reading:   job104.NewOptNilString("中等"),
					Writing:   job104.NewOptNilString("略懂"),
				}),
			}},
			LocalLanguage: []job104.JobDetailConditionLocalLanguageItem{{
				Code:     job104.NewOptNilInt(1),
				Language: job104.NewOptNilString("台語"),
				Ability:  job104.NewOptNilString("精通"),
			}},
			Other: job104.NewOptNilString("other1"),
			AcceptRole: job104.NewOptJobDetailConditionAcceptRole(job104.JobDetailConditionAcceptRole{
				Role:    []job104.JobDetailConditionAcceptRoleRoleItem{{Code: job104.NewOptNilInt(64), Description: job104.NewOptNilString("原住民")}},
				DisRole: job104.NewOptJobDetailConditionAcceptRoleDisRole(job104.JobDetailConditionAcceptRoleDisRole{NeedHandicapCompendium: job104.NewOptNilBool(true)}),
			}),
		},
		Welfare: job104.JobDetailWelfare{Welfare: job104.NewOptNilString("w")},
		JobDetail: job104.JobDetailJobDetail{
			JobDescription: job104.NewOptNilString("desc"),
			JobCategory:    []job104.CodeDescription{{Code: job104.NewOptNilString("k1"), Description: job104.NewOptNilString("kd1")}},
			Salary:         job104.NewOptNilString("sal"),
			SalaryMin:      job104.NewOptNilInt(10),
			SalaryMax:      job104.NewOptNilInt(20),
			JobType:        job104.NewOptNilInt(1),
			AddressRegion:  job104.NewOptNilString("region"),
			AddressDetail:  job104.NewOptNilString("detail"),
			ManageResp:     job104.NewOptNilString("mr"),
			NeedEmp:        job104.NewOptNilString("ne"),
			RemoteWork: job104.OptNilJobDetailJobDetailRemoteWork{
				Set:   true,
				Value: job104.JobDetailJobDetailRemoteWork{Type: job104.NewOptNilInt(1), Description: job104.NewOptNilString("遠端")},
			},
		},
		Industry:  job104.NewNilString("ind"),
		Employees: job104.NewNilString("9人"),
		CustNo:    job104.NewNilString("cn"),
	}}, "jc1"))

	assert.Equal(t, &job104DetailOutput{
		JobName:     "j",
		CompanyName: "c",
		URL:         "https://www.104.com.tw/job/jc1",
		CompanyURL:  "u",
		AppearDate:  "2026/01/01",
		Industry:    "ind",
		Employees:   "9人",
	},
		job104HTTPToMCPDetail(&job104.JobDetailResponse{Data: job104.JobDetail{
			Header: job104.JobDetailHeader{JobName: job104.NewNilString("j"), CustName: job104.NewNilString("c"), CustUrl: job104.NewNilString("u"), AppearDate: job104.NewNilString("2026/01/01")},
			JobDetail: job104.JobDetailJobDetail{
				JobType:    job104.NewOptNilInt(9),
				RemoteWork: job104.OptNilJobDetailJobDetailRemoteWork{Set: true, Null: true},
			},
			Industry:  job104.NewNilString("ind"),
			Employees: job104.NewNilString("9人"),
			CustNo:    job104.NewNilString("cn"),
		}}, "jc1"))
}

func TestJob104MCPToHTTPRequest(t *testing.T) {
	got, err := job104MCPToHTTPRequest(&job104SearchInput{
		Keyword:    "golang",
		Area:       "Taipei",
		JobType:    "Part-time",
		Sort:       "Newest",
		Remote:     "Full",
		Edu:        []string{"University", "Master"},
		Experience: []string{"Under1Year", "1To3Years"},
		Page:       2,
	})
	require.NoError(t, err)
	assert.Equal(t, &job104.SearchJobsParams{
		Keyword:               job104.NewOptString("golang"),
		ExcludeCompanyKeyword: job104.NewOptBool(true),
		Area:                  job104.NewOptSearchJobsArea(job104.AreaIDs["Taipei"]),
		Ro:                    job104.NewOptSearchJobsRo(job104.SearchJobsRo2),
		Order:                 job104.NewOptSearchJobsOrder(job104.SearchJobsOrder2),
		RemoteWork:            job104.NewOptSearchJobsRemoteWork(job104.SearchJobsRemoteWork1),
		Page:                  job104.NewOptInt(2),
		Edu: []job104.SearchJobsEduItem{
			job104.SearchJobsEduItem4,
			job104.SearchJobsEduItem5,
		},
		Jobexp: []job104.SearchJobsJobexpItem{
			job104.SearchJobsJobexpItem1,
			job104.SearchJobsJobexpItem3,
		},
	}, got)

	salGot, err := job104MCPToHTTPRequest(&job104SearchInput{Keyword: "golang", Area: "Taipei", Sort: "SalaryHigh"})
	require.NoError(t, err)
	assert.Equal(t, job104.NewOptSearchJobsOrder(job104.SearchJobsOrder13), salGot.Order)

	minGot, err := job104MCPToHTTPRequest(&job104SearchInput{Keyword: "golang", Area: "Taipei"})
	require.NoError(t, err)
	assert.Equal(t, &job104.SearchJobsParams{
		Keyword:               job104.NewOptString("golang"),
		ExcludeCompanyKeyword: job104.NewOptBool(true),
		Area:                  job104.NewOptSearchJobsArea(job104.AreaIDs["Taipei"]),
	}, minGot)

	for _, tc := range []struct {
		name string
		in   job104SearchInput
		want string
	}{
		{"all empty", job104SearchInput{}, "keyword is required"},
		{"filters only", job104SearchInput{Area: "Taipei", Sort: "Newest", Page: 2}, "keyword is required"},
		{"keyword only", job104SearchInput{Keyword: "golang"}, `invalid area ""`},
		{"area", job104SearchInput{Keyword: "x", Area: "Mars"}, `invalid area "Mars"`},
		{"job_type", job104SearchInput{Keyword: "x", Area: "Taipei", JobType: "full"}, `invalid job_type "full"`},
		{"sort", job104SearchInput{Keyword: "x", Area: "Taipei", Sort: "newest"}, `invalid sort "newest"`},
		{"remote", job104SearchInput{Keyword: "x", Area: "Taipei", Remote: "hybrid"}, `invalid remote "hybrid"`},
		{"edu", job104SearchInput{Keyword: "x", Area: "Taipei", Edu: []string{"University", "PhD"}}, `invalid edu "PhD"`},
		{"experience", job104SearchInput{Keyword: "x", Area: "Taipei", Experience: []string{"Under1Year", "Decades"}}, `invalid experience "Decades"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := job104MCPToHTTPRequest(&tc.in)
			require.ErrorContains(t, err, tc.want)
		})
	}
}
