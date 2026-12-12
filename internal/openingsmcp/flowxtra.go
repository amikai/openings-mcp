package openingsmcp

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/amikai/openings-mcp/internal/provider/flowxtra"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// flowxtraPageSize matches the package-wide pageSize convention in
// internal/ats; the upstream API accepts larger pages but 20 keeps tool
// results economical.
const flowxtraPageSize = 20

var flowxtraSearchInputSchema = mustSchema([]byte(`{"type":"object","properties":{"query":{"type":"string","description":"Free-text job-title search."},"location":{"type":"string","description":"Location search matching company city, state, or country, e.g. 'Spain' or 'Barcelona'."},"workplace":{"type":"string","description":"Exact workplace filter.","enum":["On-site","Hybrid","Remote"]},"company":{"type":"string","description":"Company-name search."},"page":{"type":"integer","description":"1-based page number; 20 results per page.","minimum":1,"default":1}},"additionalProperties":false}`))

type flowxtraSearchInput struct {
	Query     string `json:"query,omitempty"`
	Location  string `json:"location,omitempty"`
	Workplace string `json:"workplace,omitempty"`
	Company   string `json:"company,omitempty"`
	Page      int    `json:"page,omitempty"`
}

type flowxtraSearchOutput struct {
	Total    int                  `json:"total"`
	Page     int                  `json:"page"`
	LastPage int                  `json:"last_page"`
	Data     []flowxtraJobSummary `json:"data"`
}

type flowxtraJobSummary struct {
	Title     string `json:"title"`
	Company   string `json:"company"`
	Location  string `json:"location,omitempty" jsonschema:"Company city/state/country; may be empty."`
	Workplace string `json:"workplace" jsonschema:"On-site, Hybrid, or Remote."`
	Salary    string `json:"salary,omitempty" jsonschema:"Advertised salary, e.g. 'EUR 21000/year'; empty when the posting lists none."`
	PostedAt  string `json:"posted_at"`
	JobID     string `json:"job_id" jsonschema:"Public job id; pass to flowxtra_get_job_detail's job_id param."`
	URL       string `json:"url" jsonschema:"Public apply URL for the posting."`
}

type flowxtraDetailInput struct {
	JobID string `json:"job_id" jsonschema:"Public job id (job_id from flowxtra_search_jobs results, e.g. M88PB)."`
}

type flowxtraDetailOutput struct {
	Title           string   `json:"title"`
	Company         string   `json:"company"`
	CompanyWebsite  string   `json:"company_website,omitempty"`
	Location        string   `json:"location,omitempty"`
	Workplace       string   `json:"workplace"`
	Seniority       string   `json:"seniority,omitempty"`
	EmploymentTypes []string `json:"employment_types,omitempty"`
	Salary          string   `json:"salary,omitempty"`
	Description     string   `json:"description" jsonschema:"Full job description as plain text."`
	ApplyURL        string   `json:"apply_url" jsonschema:"The company's own career-page apply URL."`
}

func flowxtraLocation(parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" }), ", ")
}

// flowxtraSalary renders the salary fields as one line, e.g.
// "EUR 21000/year" or "USD 100000-300000/year"; empty when unset.
func flowxtraSalary(currency string, minSalary, maxSalary, salary flowxtra.NilFloat64, rate string) string {
	var amount string
	switch {
	case !salary.Null:
		amount = fmt.Sprintf("%g", salary.Value)
	case !minSalary.Null && !maxSalary.Null:
		amount = fmt.Sprintf("%g-%g", minSalary.Value, maxSalary.Value)
	case !minSalary.Null:
		amount = fmt.Sprintf("%g", minSalary.Value)
	case !maxSalary.Null:
		amount = fmt.Sprintf("up to %g", maxSalary.Value)
	default:
		return ""
	}
	if rate != "" {
		rate = "/" + rate
	}
	return currency + " " + amount + rate
}

func flowxtraOpt[T comparable, O any](val T, mk func(T) O) (o O) {
	var zero T
	if val != zero {
		o = mk(val)
	}
	return
}

// RegisterFlowxtra registers the Flowxtra search and job-detail tools.
func RegisterFlowxtra(s *mcp.Server, c *flowxtra.Client) {
	addReadTool(s, "flowxtra_search_jobs", "Search Flowxtra jobs",
		"Search live jobs across every company hosted on the Flowxtra ATS platform (board-wide, all narrowing server-side).",
		flowxtraSearchInputSchema, func(ctx context.Context, in *flowxtraSearchInput) (*flowxtraSearchOutput, error) {
			params := flowxtra.ListJobsParams{
				PerPage:     flowxtra.NewOptInt(flowxtraPageSize),
				SearchKey:   flowxtraOpt(in.Query, flowxtra.NewOptString),
				Location:    flowxtraOpt(in.Location, flowxtra.NewOptString),
				CompanyName: flowxtraOpt(in.Company, flowxtra.NewOptString),
				Page:        flowxtraOpt(in.Page, flowxtra.NewOptInt),
			}
			// The schema already enum-guards workplace; this guards direct
			// callers and clients that skip schema validation.
			if err := validateOptEnum(in.Workplace, "workplace", func(v flowxtra.ListJobsWorkplace) {
				params.Workplace = flowxtra.NewOptListJobsWorkplace(v)
			}); err != nil {
				return nil, err
			}
			res, err := c.ListJobs(ctx, params)
			if err != nil {
				return nil, err
			}
			return &flowxtraSearchOutput{
				Total:    res.Data.Total,
				Page:     res.Data.CurrentPage,
				LastPage: res.Data.LastPage,
				Data: mapSlice(res.Data.Data, func(j flowxtra.JobSummary) flowxtraJobSummary {
					return flowxtraJobSummary{
						Title:     j.Title,
						Company:   j.NameCompany,
						Location:  flowxtraLocation(j.CityCompany, j.StateCompany, j.CountryCompany),
						Workplace: j.Workplace,
						Salary:    flowxtraSalary(j.Currency, j.MinSalary, j.MaxSalary, j.Salary, j.RateSalary),
						PostedAt:  j.DateShare.Format("2006-01-02"),
						JobID:     j.HasID,
						URL:       j.UrlJobApplay,
					}
				}),
			}, nil
		})
	addReadTool(s, "flowxtra_get_job_detail", "Get Flowxtra job details",
		"Get the full description and company profile for a Flowxtra job by its job_id.", nil,
		func(ctx context.Context, in *flowxtraDetailInput) (*flowxtraDetailOutput, error) {
			if in.JobID == "" {
				return nil, fmt.Errorf("job_id is required (take it from a flowxtra_search_jobs result)")
			}
			res, err := c.GetJobDetail(ctx, flowxtra.GetJobDetailParams{HasId: in.JobID})
			if err != nil {
				return nil, err
			}
			envelope, ok := res.(*flowxtra.JobDetailEnvelope)
			if !ok {
				return nil, fmt.Errorf("job %q not found (it may have expired)", in.JobID)
			}
			job := envelope.Data
			state, country := "", ""
			if office, ok := job.CompanyOffice.Get(); ok {
				if v, ok := office.State.Get(); ok {
					state = v.Name
				}
				if v, ok := office.Country.Get(); ok {
					country = v.Name
				}
			}
			return &flowxtraDetailOutput{
				Title:           job.Title,
				Company:         job.Company.Name,
				CompanyWebsite:  job.Company.Website.Or(""),
				Location:        flowxtraLocation(state, country),
				Workplace:       job.Workplace,
				Seniority:       job.Seniority.Or(""),
				EmploymentTypes: mapSlice(job.JobTypeJob, func(et flowxtra.EmploymentType) string { return et.Name }),
				Salary:          flowxtraSalary(job.Currency, job.MinSalary, job.MaxSalary, job.Salary, job.RateSalary),
				Description:     htmlToText(job.Description),
				ApplyURL:        job.UrlJobApplay,
			}, nil
		})
}
