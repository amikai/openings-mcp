package openingsmcp

import (
	"errors"
	"fmt"

	"github.com/amikai/openings-mcp/internal/provider/tsmc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// tsmcSearchInputSchema is hand-written JSON kept aligned with
// openapi.yaml's SearchJobs parameters: label enums instead of the site's
// numeric form-field IDs, which the converter maps back via the provider's
// lookup tables.
var tsmcSearchInputSchema = mustSchema([]byte(`{"type":"object","properties":{"keyword":{"type":"string","description":"Free-text keyword search across job titles.","minLength":1},"location":{"type":"string","description":"Location filter.","enum":["Taiwan","Canada","China","Germany-Dresden","Germany-Munich","Japan-Yokohama","Japan-Osaka","Japan-Tsukuba","Japan-Kumamoto","Korea","Netherlands","USA-Arizona","USA-California","USA-Massachusetts","USA-Texas","USA-Washington","USA-Washington, D.C."]},"category":{"type":"string","description":"Job category filter.","enum":["R&D","Specialty Technology","IC Design Technology","Manufacturing (fabs)","Facility & Industrial Safety / Environmental Protection","Product Development","R&D Advanced Packaging Technology Development","Testing Development and Technology","Quality and Reliability","Information Technology","Internal Audit","Business Development","Customer Service","Corporate Planning","Finance / Accounting / Risk Management","Human Resources","Legal","Materials Management","Corporate Sustainability (ESG)","Administration","Accessibility Inclusion"]},"job_type":{"type":"string","description":"Job level filter.","enum":["Technician","Associate Engineer / Admin","Engineer / Admin","Manager / Executive","Others"]},"employment_type":{"type":"string","description":"Employment type filter.","enum":["Regular","Temporary","Intern","Apprenticeship"]},"page":{"type":"integer","description":"1-based page number; 10 results per page.","minimum":1,"default":1}},"required":["keyword","location"],"additionalProperties":false}`))

type tsmcSearchInput struct {
	Keyword        string `json:"keyword"`
	Location       string `json:"location"`
	Category       string `json:"category,omitempty"`
	JobType        string `json:"job_type,omitempty"`
	EmploymentType string `json:"employment_type,omitempty"`
	Page           int    `json:"page,omitempty"`
}

type tsmcSearchOutput struct {
	Total int              `json:"total"`
	Data  []tsmcJobSummary `json:"data"`
}

type tsmcJobSummary struct {
	ID             string `json:"id" jsonschema:"Job ID; pass to tsmc_get_job_detail."`
	URL            string `json:"url,omitempty" jsonschema:"Public TSMC careers job posting URL."`
	Title          string `json:"title"`
	Location       string `json:"location,omitempty"`
	CareerArea     string `json:"career_area,omitempty"`
	EmploymentType string `json:"employment_type,omitempty"`
	Posted         string `json:"posted,omitempty"`
}

type tsmcDetailInput struct {
	JobID string `json:"job_id" jsonschema:"TSMC job ID (id from search results, e.g. 21826)."`
}

type tsmcDetailOutput struct {
	ID               string `json:"id"`
	URL              string `json:"url,omitempty" jsonschema:"Public TSMC careers job posting URL."`
	Title            string `json:"title"`
	Company          string `json:"company,omitempty"`
	Location         string `json:"location,omitempty"`
	CareerArea       string `json:"career_area,omitempty"`
	JobType          string `json:"job_type,omitempty"`
	EmploymentType   string `json:"employment_type,omitempty"`
	Posted           string `json:"posted,omitempty"`
	Responsibilities string `json:"responsibilities,omitempty" jsonschema:"Job responsibilities as plain text."`
	Qualifications   string `json:"qualifications,omitempty" jsonschema:"Job qualifications as plain text."`
}

func tsmcMCPToHTTPRequest(in *tsmcSearchInput) (*tsmc.JobsRequest, error) {
	// The schema already marks keyword and location required; this guards
	// direct callers and clients that skip schema validation.
	if in.Keyword == "" {
		return nil, errors.New("keyword is required")
	}
	if in.Location == "" {
		return nil, errors.New("location is required")
	}
	req := &tsmc.JobsRequest{Keyword: in.Keyword, Page: in.Page}
	set := func(dst *[]string) func(string) { return func(id string) { *dst = []string{id} } }
	if err := firstErr(
		lookupAssign(tsmc.LocationIDs, in.Location, "location", set(&req.Locations)),
		lookupAssign(tsmc.CategoryIDs, in.Category, "category", set(&req.Categories)),
		lookupAssign(tsmc.JobTypeIDs, in.JobType, "job_type", set(&req.JobTypes)),
		lookupAssign(tsmc.EmploymentTypeIDs, in.EmploymentType, "employment_type", set(&req.EmploymentTypes)),
	); err != nil {
		return nil, err
	}
	return req, nil
}

func tsmcJobURL(slug, id string) string {
	if slug == "" || id == "" {
		return ""
	}
	return fmt.Sprintf("https://careers.tsmc.com/zh_TW/careers/JobDetail/%s/%s", slug, id)
}

func tsmcHTTPToMCPResponse(resp *tsmc.JobsResponse) *tsmcSearchOutput {
	return &tsmcSearchOutput{
		Total: resp.Total,
		Data: mapSlice(resp.Jobs, func(j tsmc.Job) tsmcJobSummary {
			return tsmcJobSummary{
				ID:             j.ID,
				URL:            tsmcJobURL(j.Slug, j.ID),
				Title:          j.Title,
				Location:       j.Location,
				CareerArea:     j.CareerArea,
				EmploymentType: j.EmploymentType,
				Posted:         j.Posted,
			}
		}),
	}
}

func tsmcHTTPToMCPDetail(detail *tsmc.JobDetailResponse) *tsmcDetailOutput {
	return &tsmcDetailOutput{
		ID:               detail.ID,
		URL:              tsmcJobURL(detail.Slug, detail.ID),
		Title:            detail.Title,
		Company:          detail.Company,
		Location:         detail.Location,
		CareerArea:       detail.CareerArea,
		JobType:          detail.JobType,
		EmploymentType:   detail.EmploymentType,
		Posted:           detail.Posted,
		Responsibilities: detail.Responsibilities,
		Qualifications:   detail.Qualifications,
	}
}

// RegisterTsmc registers the TSMC search and job-detail tools.
func RegisterTsmc(s *mcp.Server, c *tsmc.Client) {
	addMappedReadTool(s, "tsmc_search_jobs", "Search TSMC jobs",
		"Search jobs on the TSMC careers site.", tsmcSearchInputSchema,
		tsmcMCPToHTTPRequest, c.Jobs, tsmcHTTPToMCPResponse)
	addMappedReadTool(s, "tsmc_get_job_detail", "Get TSMC job details",
		"Get the full job description and requirements for a TSMC job by job ID.", nil,
		func(in *tsmcDetailInput) (string, error) { return in.JobID, nil }, c.JobDetail, tsmcHTTPToMCPDetail)
}
