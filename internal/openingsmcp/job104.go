package openingsmcp

import (
	"context"
	"errors"
	"fmt"

	"github.com/amikai/openings-mcp/internal/provider/job104"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// job104SearchInputSchema is hand-written JSON kept aligned with openapi.yaml's
// searchJobs parameters: friendly property names, human labels instead of 104
// codes (the ids.go maps translate labels back to codes — enum labels here
// must match those map keys). Descriptions carry semantics only, never
// id=label tables.
var job104SearchInputSchema = mustSchema([]byte(`{"type":"object","properties":{"keyword":{"type":"string","description":"Free-text keyword search.","minLength":1},"area":{"type":"string","description":"City/region filter.","enum":["Taipei","NewTaipei","Yilan","Keelung","Taoyuan","Hsinchu","Miaoli","Taichung","Changhua","Nantou","Yunlin","Chiayi","Tainan","Kaohsiung","Pingtung","Taitung","Hualien","Penghu","Kinmen","Lienchiang","Beijing","Tianjin","Shanghai","Chongqing","Guangdong","Fujian","Hainan","Zhejiang","Jiangsu","Shandong","Hebei","Liaoning","Jilin","Heilongjiang","Hunan","Hubei","Jiangxi","Anhui","Henan","Shanxi","Shaanxi","Gansu","Qinghai","Sichuan","Guizhou","Yunnan","InnerMongolia","Tibet","Ningxia","Xinjiang","Guangxi","HongKong","Macao","NortheastAsia","SoutheastAsia","OtherAsia","AustraliaNZ","OtherOceania","Canada","EasternUS","WesternUS","MidwesternUS","CentralAmerica","SouthAmerica","NorthernEurope","SouthernEurope","EasternEurope","WesternEurope","CentralEurope","NorthAfrica","CentralAfrica","SouthAfrica","EastAfrica","WestAfrica"]},"job_type":{"type":"string","description":"Employment basis. Soft filter — verify each result's job_type.","enum":["Full-time","Part-time","Senior","Dispatch"]},"sort":{"type":"string","description":"Result order. SalaryHigh also excludes postings without a disclosed salary (待遇面議), not just sorting.","enum":["Relevance","Newest","SalaryHigh"]},"remote":{"type":"string","description":"Remote-work preference. Full and Partial are soft filters — verify each result's remote. Omit to include all workplace arrangements; no on-site-only filter is available.","enum":["Full","Partial"]},` + enumArrayProp("edu", "Education levels, OR'd together.", "HighSchoolBelow", "HighSchool", "College", "University", "Master", "Doctorate") + `,` + enumArrayProp("experience", "Minimum-experience brackets, OR'd together. Soft filter — verify each result's experience.", "Under1Year", "1To3Years", "3To5Years", "5To10Years", "Over10Years") + `,"page":{"type":"integer","description":"1-based page number.","minimum":1,"default":1}},"required":["keyword","area"],"additionalProperties":false}`))

type job104SearchInput struct {
	Keyword    string   `json:"keyword"`
	Area       string   `json:"area"`
	JobType    string   `json:"job_type,omitempty"`
	Sort       string   `json:"sort,omitempty"`
	Remote     string   `json:"remote,omitempty"`
	Edu        []string `json:"edu,omitempty"`
	Experience []string `json:"experience,omitempty"`
	Page       int      `json:"page,omitempty"`
}

type job104SearchOutput struct {
	Data     []job104JobSummary   `json:"data"`
	Metadata job104SearchMetadata `json:"metadata"`
}

type job104DetailInput struct {
	JobCode string `json:"job_code" jsonschema:"104 job code, from a search result's jobCode field (not jobNo)."`
}

type job104DetailOutput struct {
	JobName                string   `json:"jobName"`
	CompanyName            string   `json:"companyName"`
	URL                    string   `json:"url" jsonschema:"Public job posting URL."` // built from the job_code input; the 104 response has no posting URL
	CompanyURL             string   `json:"companyUrl" jsonschema:"Company profile page URL."`
	AppearDate             string   `json:"appearDate"`
	JobDescription         string   `json:"jobDescription,omitempty"`
	JobCategory            []string `json:"jobCategory,omitempty"`
	Salary                 string   `json:"salary,omitempty"`
	SalaryMin              int      `json:"salaryMin,omitempty"`
	SalaryMax              int      `json:"salaryMax,omitempty"`
	JobType                string   `json:"job_type,omitempty" jsonschema:"Employment-basis label; matches the job_type input values."`            // jobType code → label; unknown code drops the field
	Remote                 string   `json:"remote,omitempty" jsonschema:"Remote-work label; matches the remote input values. Absent for on-site."` // remoteWork.type code → label; null/unknown drops the field
	AddressRegion          string   `json:"addressRegion,omitempty"`
	AddressDetail          string   `json:"addressDetail,omitempty"`
	WorkExp                string   `json:"workExp,omitempty"`
	Edu                    string   `json:"edu,omitempty"`
	Major                  []string `json:"major,omitempty"`
	Specialty              []string `json:"specialty,omitempty"`
	Skill                  []string `json:"skill,omitempty"`
	Certificate            []string `json:"certificate,omitempty"`
	DriverLicense          []string `json:"driverLicense,omitempty"`
	Language               []string `json:"language,omitempty"`      // condition.language, flattened to 語言 — 聽:…、說:…、讀:…、寫:…
	LocalLanguage          []string `json:"localLanguage,omitempty"` // condition.localLanguage, flattened to 語言 — 能力
	Other                  string   `json:"other,omitempty" jsonschema:"其他條件 — free-text requirements such as shift work or cleanroom duty."`
	AcceptRole             []string `json:"acceptRole,omitempty" jsonschema:"接受身份 — identity groups the posting accepts."`
	NeedHandicapCompendium bool     `json:"needHandicapCompendium,omitempty" jsonschema:"True when applying requires a disability handbook (身心障礙手冊)."`
	ManageResp             string   `json:"manageResp,omitempty"`
	NeedEmp                string   `json:"needEmp,omitempty"`
	Welfare                string   `json:"welfare,omitempty"`
	Industry               string   `json:"industry,omitempty"`
	Employees              string   `json:"employees,omitempty"`
}

type job104JobSummary struct {
	JobCode       string `json:"jobCode" jsonschema:"104 job code — pass this to 104_get_job_detail's job_code param."`
	JobName       string `json:"jobName"`
	CompanyName   string `json:"companyName"`
	URL           string `json:"url" jsonschema:"Public job posting URL."`
	CompanyURL    string `json:"companyUrl" jsonschema:"Company profile page URL."`
	SalaryHigh    int    `json:"salaryHigh" jsonschema:"Salary upper bound, in TWD per the salaryType period. 9999999 = no disclosed upper bound, not an actual figure."`
	SalaryLow     int    `json:"salaryLow" jsonschema:"Salary lower bound, in TWD per the salaryType period."`
	SalaryType    string `json:"salaryType,omitempty" jsonschema:"Salary period label for salaryLow/salaryHigh: Negotiable (待遇面議; both bounds are 0), Hourly, Daily, Monthly, Yearly, or PartTimeMonthly."` // s10 code → label; unknown code drops the field
	JobAddrNoDesc string `json:"jobAddrNoDesc"`
	AppearDate    string `json:"appearDate" jsonschema:"Posting date, YYYYMMDD."`
	ApplyCnt      int    `json:"applyCnt"`
	Remote        string `json:"remote,omitempty" jsonschema:"Remote-work label; matches the remote input values. Absent for on-site."`                                   // remoteWorkType code → label; unknown code drops the field
	JobType       string `json:"job_type,omitempty" jsonschema:"Employment-basis label; matches the job_type input values."`                                              // jobRo code → label; unknown code drops the field
	Experience    string `json:"experience" jsonschema:"Minimum-experience bracket label; matches the experience input values. Soft filter — verify against this field."` // period bucketed into the same brackets as the experience input
}

type job104SearchMetadata struct {
	Pagination job104Pagination `json:"pagination"`
}

type job104Pagination struct {
	CurrentPage int `json:"currentPage"`
	LastPage    int `json:"lastPage"`
	Total       int `json:"total"`
}

func job104MapEnum[T interface{ Validate() error }](m map[string]T, label, field string) (T, error) {
	v := m[label]
	if err := v.Validate(); err != nil {
		return v, fmt.Errorf("invalid %s %q: %w", field, label, err)
	}
	return v, nil
}

func job104MapOpt[T interface{ Validate() error }, O any](m map[string]T, label, field string, mk func(T) O, dst *O) error {
	if label == "" {
		return nil
	}
	v, err := job104MapEnum(m, label, field)
	if err == nil {
		*dst = mk(v)
	}
	return err
}

func job104MapEnums[T interface{ Validate() error }](m map[string]T, labels []string, field string) ([]T, error) {
	return mapSliceErr(labels, func(label string) (T, error) { return job104MapEnum(m, label, field) })
}

func job104MCPToHTTPRequest(in *job104SearchInput) (*job104.SearchJobsParams, error) {
	// The schema already marks keyword and area required; this guards direct
	// callers and clients that skip schema validation — a missing area fails
	// its enum Validate below (empty label maps to the zero value).
	if in.Keyword == "" {
		return nil, errors.New("keyword is required")
	}
	// Always on: without it, a keyword 104 recognizes as a company name (e.g.
	// 聯發科) gets a pagination-less companyKeyword response instead of job
	// results, which fails JobsResponse decoding. See the parameter's
	// description in openapi.yaml.
	params := job104.SearchJobsParams{Keyword: job104.NewOptString(in.Keyword), ExcludeCompanyKeyword: job104.NewOptBool(true)}
	area, err := job104MapEnum(job104.AreaIDs, in.Area, "area")
	if err != nil {
		return nil, err
	}
	params.Area = job104.NewOptSearchJobsArea(area)
	if err := firstErr(
		job104MapOpt(job104.RoIDs, in.JobType, "job_type", job104.NewOptSearchJobsRo, &params.Ro),
		job104MapOpt(job104.OrderIDs, in.Sort, "sort", job104.NewOptSearchJobsOrder, &params.Order),
		job104MapOpt(job104.RemoteWorkIDs, in.Remote, "remote", job104.NewOptSearchJobsRemoteWork, &params.RemoteWork),
	); err != nil {
		return nil, err
	}
	if params.Edu, err = job104MapEnums(job104.EduIDs, in.Edu, "edu"); err != nil {
		return nil, err
	}
	if params.Jobexp, err = job104MapEnums(job104.JobExpIDs, in.Experience, "experience"); err != nil {
		return nil, err
	}
	if in.Page > 0 {
		params.Page = job104.NewOptInt(in.Page)
	}
	return &params, nil
}

func job104InvertMap[V comparable](m map[string]V) map[V]string {
	out := make(map[V]string, len(m))
	for k, v := range m {
		out[v] = k
	}
	return out
}

var (
	// job104RoLabels and job104RemoteWorkLabels invert the ids.go request maps
	// for response conversion, keeping ids.go the single source of truth.
	job104RoLabels         = job104InvertMap(job104.RoIDs)
	job104RemoteWorkLabels = job104InvertMap(job104.RemoteWorkIDs)
	// job104SalaryTypeLabels maps a JobSummary's raw s10 salary-type code to the
	// salaryType output label, per the code table on JobSummary.s10 in
	// openapi.yaml. There is no matching request parameter, so unlike the maps
	// above there is no ids.go map to invert.
	job104SalaryTypeLabels = map[int]string{
		10: "Negotiable",      // 待遇面議
		30: "Hourly",          // 時薪
		40: "Daily",           // 日薪
		50: "Monthly",         // 月薪
		60: "Yearly",          // 年薪
		70: "PartTimeMonthly", // 部分工時(月薪)
	}
)

// job104ExperienceLabel buckets a JobSummary's raw period value into the
// same labels as the experience input, mirroring the jobexp/period mapping
// documented on JobSummary.period in openapi.yaml (jobexp 1 → period 0-1,
// 3 → 2-3, 5 → 4-5, 10 → 6-10, 99 → 11+). A null period is distinct from
// a real 0 (no requirement) and returns "" rather than a fabricated bucket.
func job104ExperienceLabel(nilPeriod job104.NilInt) string {
	p, ok := nilPeriod.Get()
	if !ok {
		return ""
	}
	for _, b := range []struct {
		max   int
		label string
	}{{1, "Under1Year"}, {3, "1To3Years"}, {5, "3To5Years"}, {10, "5To10Years"}} {
		if p <= b.max {
			return b.label
		}
	}
	return "Over10Years"
}

func job104HTTPToMCPResponse(resp *job104.JobsResponse) *job104SearchOutput {
	return &job104SearchOutput{
		Metadata: job104SearchMetadata{Pagination: job104Pagination{
			CurrentPage: resp.Metadata.Pagination.CurrentPage.Value,
			LastPage:    resp.Metadata.Pagination.LastPage.Value,
			Total:       resp.Metadata.Pagination.Total.Value,
		}},
		Data: mapSlice(resp.Data, func(j job104.JobSummary) job104JobSummary {
			return job104JobSummary{
				JobCode:       job104.JobCodeFromURL(j.Link.Job),
				JobName:       j.JobName.Value,
				CompanyName:   j.CustName.Value,
				URL:           j.Link.Job,
				CompanyURL:    j.Link.Cust.Value,
				SalaryHigh:    j.SalaryHigh.Value,
				SalaryLow:     j.SalaryLow.Value,
				SalaryType:    job104SalaryTypeLabels[j.S10.Value],
				JobAddrNoDesc: j.JobAddrNoDesc.Value,
				AppearDate:    j.AppearDate.Value,
				ApplyCnt:      j.ApplyCnt.Value,
				Remote:        job104RemoteWorkLabels[job104.SearchJobsRemoteWork(j.RemoteWorkType.Value)],
				JobType:       job104RoLabels[job104.SearchJobsRo(j.JobRo.Value)],
				Experience:    job104ExperienceLabel(j.Period),
			}
		}),
	}
}

func job104HTTPToMCPDetail(resp *job104.JobDetailResponse, jobCode string) *job104DetailOutput {
	d := resp.Data
	desc := func(cd job104.CodeDescription) string { return cd.Description.Or("") }
	out := &job104DetailOutput{
		JobName:        d.Header.JobName.Value,
		CompanyName:    d.Header.CustName.Value,
		URL:            "https://www.104.com.tw/job/" + jobCode,
		CompanyURL:     d.Header.CustUrl.Value,
		AppearDate:     d.Header.AppearDate.Value,
		JobDescription: d.JobDetail.JobDescription.Or(""),
		JobCategory:    mapNonEmptySlice(d.JobDetail.JobCategory, desc),
		Salary:         d.JobDetail.Salary.Or(""),
		SalaryMin:      d.JobDetail.SalaryMin.Or(0),
		SalaryMax:      d.JobDetail.SalaryMax.Or(0),
		JobType:        job104RoLabels[job104.SearchJobsRo(d.JobDetail.JobType.Or(0))],
		AddressRegion:  d.JobDetail.AddressRegion.Or(""),
		AddressDetail:  d.JobDetail.AddressDetail.Or(""),
		WorkExp:        d.Condition.WorkExp.Or(""),
		Edu:            d.Condition.Edu.Or(""),
		Major:          d.Condition.Major,
		Specialty:      mapNonEmptySlice(d.Condition.Specialty, desc),
		Skill:          mapNonEmptySlice(d.Condition.Skill, desc),
		Certificate:    mapNonEmptySlice(d.Condition.Certificate, func(c job104.JobDetailConditionCertificateItem) string { return c.Name.Or("") }),
		DriverLicense:  d.Condition.DriverLicense,
		Language: mapNonEmptySlice(d.Condition.Language, func(l job104.JobDetailConditionLanguageItem) string {
			s := l.Language.Or("")
			if a, ok := l.Ability.Get(); ok {
				s += " — 聽:" + a.Listening.Or("") + "、說:" + a.Speaking.Or("") + "、讀:" + a.Reading.Or("") + "、寫:" + a.Writing.Or("")
			}
			return s
		}),
		LocalLanguage: mapNonEmptySlice(d.Condition.LocalLanguage, func(l job104.JobDetailConditionLocalLanguageItem) string {
			if a := l.Ability.Or(""); a != "" {
				return l.Language.Or("") + " — " + a
			}
			return l.Language.Or("")
		}),
		Other:      d.Condition.Other.Or(""),
		ManageResp: d.JobDetail.ManageResp.Or(""),
		NeedEmp:    d.JobDetail.NeedEmp.Or(""),
		Welfare:    d.Welfare.Welfare.Or(""),
		Industry:   d.Industry.Value,
		Employees:  d.Employees.Value,
	}
	if rw, ok := d.JobDetail.RemoteWork.Get(); ok {
		out.Remote = job104RemoteWorkLabels[job104.SearchJobsRemoteWork(rw.Type.Or(0))]
	}
	if ar, ok := d.Condition.AcceptRole.Get(); ok {
		out.AcceptRole = mapNonEmptySlice(ar.Role, func(r job104.JobDetailConditionAcceptRoleRoleItem) string { return r.Description.Or("") })
		if dr, ok := ar.DisRole.Get(); ok {
			out.NeedHandicapCompendium = dr.NeedHandicapCompendium.Or(false)
		}
	}
	return out
}

func job104WrapErr(err error) error {
	if ue, ok := errors.AsType[*job104.ErrorResponseStatusCode](err); ok {
		return fmt.Errorf("upstream error: %d", ue.StatusCode)
	}
	return err
}

// RegisterJob104 registers the 104 search and job-detail tools.
func RegisterJob104(s *mcp.Server, c *job104.Client) {
	addReadTool(s, "104_search_jobs", "Search 104 jobs",
		"Search jobs on 104 (Taiwan's largest job board).", job104SearchInputSchema,
		func(ctx context.Context, in *job104SearchInput) (*job104SearchOutput, error) {
			p, err := job104MCPToHTTPRequest(in)
			if err != nil {
				return nil, err
			}
			res, err := c.SearchJobs(ctx, *p)
			if err != nil {
				return nil, job104WrapErr(err)
			}
			return job104HTTPToMCPResponse(res), nil
		})
	addReadTool(s, "104_get_job_detail", "Get 104 job details",
		"Get the full job description for a 104 job code (jobCode from 104_search_jobs results, not jobNo).", nil,
		func(ctx context.Context, in *job104DetailInput) (*job104DetailOutput, error) {
			resp, err := c.GetJobDetail(ctx, job104.GetJobDetailParams{JobCode: in.JobCode})
			if err != nil {
				return nil, job104WrapErr(err)
			}
			return job104HTTPToMCPDetail(resp, in.JobCode), nil
		})
}
