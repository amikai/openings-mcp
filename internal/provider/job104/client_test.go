package job104

import (
	"errors"
	"net/http"
	"testing"

	"github.com/amikai/openings-mcp/internal/provider/mockhttp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClient(t *testing.T) {
	srv := mockhttp.Server(map[string]http.HandlerFunc{
		"/jobs/search/api/jobs": func(w http.ResponseWriter, r *http.Request) {
			q := r.URL.Query()
			assert.Equal(t, []string{http.MethodGet, "Golang", "6001001000", "1,3", "13"},
				[]string{r.Method, q.Get("keyword"), q.Get("area"), q.Get("jobexp"), q.Get("order")})
			mockhttp.WriteJSON(w, http.StatusOK, fixture("jobs_rsp.json"))
		},
		"/job/ajax/content/": func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, http.MethodGet, r.Method)
			mockhttp.WriteJSON(w, http.StatusOK, fixture("job_detail_rsp.json"))
		},
	})
	t.Cleanup(srv.Close)
	c, err := NewClient(srv.URL, WithClient(srv.Client()))
	require.NoError(t, err)
	ctx := t.Context()

	got, err := c.SearchJobs(ctx, SearchJobsParams{
		Keyword: NewOptString("Golang"), Area: NewOptSearchJobsArea(AreaIDs["Taipei"]),
		Jobexp: []SearchJobsJobexpItem{JobExpIDs["Under1Year"], JobExpIDs["1To3Years"]}, Order: NewOptSearchJobsOrder(OrderIDs["SalaryHigh"]),
	})
	require.NoError(t, err)
	require.Len(t, got.Data, 30)
	assert.Equal(t, JobsResponseMetadata{Pagination: JobsResponseMetadataPagination{CurrentPage: NewNilInt(1), LastPage: NewNilInt(7), Total: NewNilInt(189)}}, got.Metadata)
	assert.Equal(t, JobSummary{
		JobNo: NewNilString("10177057"), JobName: NewNilString("GoLang Developer"), CustName: NewNilString("曜驊智能股份有限公司"),
		CustNo: NewNilString("130000000042972"), Link: JobSummaryLink{Job: "https://www.104.com.tw/job/624o1", Cust: NewNilString("https://www.104.com.tw/company/1a2x6biwgs")},
		SalaryHigh: NewNilInt(0), SalaryLow: NewNilInt(0), S10: NewNilInt(10), JobAddrNoDesc: NewNilString("台北市內湖區"),
		AppearDate: NewNilString("20260515"), ApplyCnt: NewNilInt(3), RemoteWorkType: NewNilInt(0), JobRo: NewNilInt(1), Period: NewNilInt(0),
	}, got.Data[0])
	assert.Equal(t, NewNilInt(60000), got.Data[1].SalaryLow)
	assert.Equal(t, NewNilInt(120000), got.Data[1].SalaryHigh)
	assert.Equal(t, NewNilInt(50), got.Data[1].S10)
	assert.Equal(t, NewNilInt(2), got.Data[5].RemoteWorkType)
	assert.Equal(t, NewNilInt(1), got.Data[17].RemoteWorkType)
	assert.Equal(t, NewNilString("14115841"), got.Data[29].JobNo)

	det, err := c.GetJobDetail(ctx, GetJobDetailParams{JobCode: "624o1"})
	require.NoError(t, err)
	d := det.Data
	assert.Equal(t, JobDetailHeader{JobName: NewNilString("軟體工程師 (數位工程發展部)"), CustName: NewNilString("亞新工程顧問股份有限公司"), CustUrl: NewNilString("https://www.104.com.tw/company/264c9zc"), AppearDate: NewNilString("2026/06/22"), IsSaved: NewNilBool(false), IsApplied: NewNilBool(false)}, d.Header)
	assert.Equal(t, JobDetailContact{HrName: NewOptNilString("Rachel Chiu 邱小姐"), Email: NewOptNilString("personnel@maaconsultants.com,cj.yu@maaconsultants.com,eugene.shen@maaconsultants.com,fred.chou@maaconsultants.com"), Reply: NewOptNilString("")}, d.Contact)
	assert.Equal(t, NewOptNilString("不拘"), d.Condition.WorkExp)
	assert.Equal(t, NewOptNilString("大學以上"), d.Condition.Edu)
	assert.Equal(t, []string{"資訊工程相關"}, d.Condition.Major)
	assert.Equal(t, 1, len(d.Condition.Language))
	assert.Equal(t, NewOptNilString("英文"), d.Condition.Language[0].Language)
	assert.Equal(t, 7, len(d.Condition.Specialty))
	assert.Equal(t, 3, len(d.Condition.Skill))
	assert.Equal(t, []string{"普通重型機車", "普通小型車"}, d.Condition.DriverLicense)
	assert.Equal(t, NewOptNilString("待遇面議"), d.JobDetail.Salary)
	assert.Equal(t, NewOptNilString("新北市汐止區"), d.JobDetail.AddressRegion)
	assert.Equal(t, OptNilJobDetailJobDetailRemoteWork{Null: true, Set: true}, d.JobDetail.RemoteWork)
	assert.Equal(t, NewNilString("建築及工程技術服務業"), d.Industry)
	assert.Equal(t, NewNilString("1200人"), d.Employees)
	assert.Equal(t, NewNilString("264c9zc"), d.CustNo)
	// The fixture's certificate, driverLicense, and localLanguage
	// values were spliced in from live captures (jobs 85tm8 and
	// 6tdvl) — the original capture had them empty, which would
	// leave those decode paths untested.
	assert.Equal(t, []JobDetailConditionLocalLanguageItem{{Code: NewOptNilInt(1), Language: NewOptNilString("台語"), Ability: NewOptNilString("精通")}}, d.Condition.LocalLanguage)
	assert.Equal(t, []JobDetailConditionCertificateItem{{Code: NewOptNilInt(4006001025), Name: NewOptNilString("丙級會計事務技術士")}}, d.Condition.Certificate)
	assert.Equal(t, NewOptJobDetailConditionAcceptRole(JobDetailConditionAcceptRole{Role: []JobDetailConditionAcceptRoleRoleItem{{Code: NewOptNilInt(64), Description: NewOptNilString("原住民")}}, DisRole: NewOptJobDetailConditionAcceptRoleDisRole(JobDetailConditionAcceptRoleDisRole{NeedHandicapCompendium: NewOptNilBool(false)})}), d.Condition.AcceptRole)
	assert.Equal(t, []CodeDescription{{Code: NewOptNilString("2007001004"), Description: NewOptNilString("軟體工程師")}}, d.JobDetail.JobCategory)
	assert.Contains(t, d.Condition.Other.Or(""), "Azure DevOps")
	assert.Contains(t, d.Welfare.Welfare.Or(""), "薪酬與獎金")
	assert.Contains(t, d.JobDetail.JobDescription.Or(""), "智慧工程數位平台")
	assert.Equal(t, "abc123", JobCodeFromURL("https://www.104.com.tw/job/abc123?jobsource=foo"))
}

func TestUpstreamErrors(t *testing.T) {
	srv := NewMockServer()
	t.Cleanup(srv.Close)
	c, err := NewClient(srv.URL, WithClient(srv.Client()))
	require.NoError(t, err)
	for _, tc := range []struct {
		name, wantMsg string
		wantCode      int
		call          func() error
	}{
		{"search 500", "internal error", 500, func() error {
			_, err := c.SearchJobs(t.Context(), SearchJobsParams{Keyword: NewOptString(MockErrorKeyword), Area: NewOptSearchJobsArea(AreaIDs["Taipei"])})
			return err
		}},
		{"detail 404", "job not found", 404, func() error {
			_, err := c.GetJobDetail(t.Context(), GetJobDetailParams{JobCode: MockNotFoundJobCode})
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ue, ok := errors.AsType[*ErrorResponseStatusCode](tc.call())
			require.True(t, ok)
			assert.Equal(t, &ErrorResponseStatusCode{StatusCode: tc.wantCode, Response: ErrorResponse{Message: NewOptNilString(tc.wantMsg), AdditionalProps: ErrorResponseAdditional{}}}, ue)
		})
	}
}
