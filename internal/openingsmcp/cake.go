package openingsmcp

import (
	"context"
	"errors"
	"fmt"

	"github.com/amikai/openings-mcp/internal/provider/cake"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// cakeSearchInputSchema is hand-written JSON kept aligned with
// openapi.yaml's JobSearchRequest/JobSearchFilters: a flat property list
// instead of the query/sort_by/filters nesting. Enum values are the API's
// own slugs, which the converter casts back to the generated types.
var cakeSearchInputSchema = mustSchema([]byte(`{"type":"object","properties":{"keyword":{"type":"string","description":"Free-text keyword search.","minLength":1},"location":{"type":"string","description":"Location name as shown on Cake.me, localized English or Chinese, e.g. \"Taiwan\", \"台灣\", \"Taipei City, Taiwan\".","minLength":1},"job_type":{"type":"string","description":"Employment type.","enum":["full_time","part_time","internship","contract","freelance","temporary","volunteer"]},` + enumArrayProp("seniority", "Seniority levels, OR'd together.", "internship_level", "entry_level", "associate", "mid_senior_level", "director", "executive") + `,"remote":{"type":"string","description":"Remote-work policy. Omit to include all.","enum":["no_remote_work","partial_remote_work","optional_remote_work","full_remote_work"]},"sort":{"type":"string","description":"Result order. Defaults to popularity.","enum":["popularity","latest"],"default":"popularity"},"page":{"type":"integer","description":"1-based page number.","minimum":1,"default":1}},"required":["keyword","location"],"additionalProperties":false}`))

type cakeSearchInput struct {
	Keyword   string   `json:"keyword"`
	Location  string   `json:"location"`
	JobType   string   `json:"job_type,omitempty"`
	Seniority []string `json:"seniority,omitempty"`
	Remote    string   `json:"remote,omitempty"`
	Sort      string   `json:"sort,omitempty"`
	Page      int      `json:"page,omitempty"`
}

// cakeSearchOutput mirrors cake.JobSearchResponse for the LLM: identical
// fields and JSON names.
type cakeSearchOutput struct {
	TotalEntries int              `json:"total_entries"`
	TotalPages   int              `json:"total_pages"`
	PerPage      int              `json:"per_page"`
	CurrentPage  int              `json:"current_page"`
	Data         []cakeJobSummary `json:"data"`
}

type cakeDetailInput struct {
	Path string `json:"path" jsonschema:"Cake.me job path (path from search results)."`
}

// cakeDetailOutput mirrors cake.JobDetail for the LLM: identical fields and
// JSON names.
type cakeDetailOutput struct {
	ID           int    `json:"id"`
	Path         string `json:"path"`
	URL          string `json:"url" jsonschema:"Public Cake.me job posting URL."`
	PagePath     string `json:"page_path" jsonschema:"Company page slug; the public job page is https://www.cake.me/companies/{page_path}/jobs/{path}."`
	Title        string `json:"title"`
	Description  string `json:"description" jsonschema:"Full job description as plain text/markdown."`
	Requirements string `json:"requirements" jsonschema:"Job requirements as plain text/markdown; may be empty."`
}

type cakeJobSummary struct {
	Path        string `json:"path" jsonschema:"Job path; pass to cake_get_job_detail."`
	URL         string `json:"url" jsonschema:"Public Cake.me job posting URL."`
	Title       string `json:"title"`
	Description string `json:"description" jsonschema:"Plain-text preview; cake_get_job_detail returns the full description."`
}

func cakeMCPToHTTPRequest(in *cakeSearchInput) (*cake.JobSearchRequest, error) {
	// The schema already marks keyword and location required; this guards
	// direct callers and clients that skip schema validation.
	if in.Keyword == "" {
		return nil, errors.New("keyword is required")
	}
	if in.Location == "" {
		return nil, errors.New("location is required")
	}
	// The Cake API rejects requests without sort_by, so default to
	// popularity when sort is omitted.
	req := cake.JobSearchRequest{
		Query:   in.Keyword,
		SortBy:  cake.JobSearchRequestSortByPopularity,
		Filters: cake.JobSearchFilters{Locations: []string{in.Location}},
	}
	if err := firstErr(
		validateOptEnum(in.Sort, "sort", func(v cake.JobSearchRequestSortBy) { req.SortBy = v }),
		validateOptEnum(in.JobType, "job_type", func(v cake.JobSearchFiltersJobTypesItem) {
			req.Filters.JobTypes = []cake.JobSearchFiltersJobTypesItem{v}
		}),
		func() error {
			var err error
			req.Filters.SeniorityLevels, err = validateEnums[cake.JobSearchFiltersSeniorityLevelsItem](in.Seniority, "seniority")
			return err
		}(),
		validateOptEnum(in.Remote, "remote", func(v cake.JobSearchFiltersRemoteItem) { req.Filters.Remote = []cake.JobSearchFiltersRemoteItem{v} }),
	); err != nil {
		return nil, err
	}
	if in.Page > 0 {
		req.Page = cake.NewOptInt(in.Page)
	}
	return &req, nil
}

func cakeJobURL(pagePath, path string) string {
	if pagePath == "" || path == "" {
		return ""
	}
	return fmt.Sprintf("https://www.cake.me/companies/%s/jobs/%s", pagePath, path)
}

func cakeHTTPToMCPResponse(resp *cake.JobSearchResponse) *cakeSearchOutput {
	return &cakeSearchOutput{
		TotalEntries: resp.TotalEntries.Value,
		TotalPages:   resp.TotalPages.Value,
		PerPage:      resp.PerPage.Value,
		CurrentPage:  resp.CurrentPage.Value,
		Data: mapSlice(resp.Data, func(j cake.JobSearchItem) cakeJobSummary {
			var pagePath string
			if page, ok := j.Page.Get(); ok {
				pagePath = page.Path.Value
			}
			return cakeJobSummary{
				Path:        j.Path,
				URL:         cakeJobURL(pagePath, j.Path),
				Title:       j.Title.Value,
				Description: j.Description.Value,
			}
		}),
	}
}

func cakeHTTPToMCPDetail(detail *cake.JobDetail) *cakeDetailOutput {
	return &cakeDetailOutput{
		ID:           detail.ID.Value,
		Path:         detail.Path.Value,
		URL:          cakeJobURL(detail.PagePath.Value, detail.Path.Value),
		PagePath:     detail.PagePath.Value,
		Title:        detail.Title.Value,
		Description:  htmlToText(detail.Description.Value),
		Requirements: htmlToText(detail.Requirements.Value),
	}
}

func cakeWrapErr(err error) error {
	if ue, ok := errors.AsType[*cake.ErrorResponseStatusCode](err); ok {
		return fmt.Errorf("upstream error: %d", ue.StatusCode)
	}
	return err
}

// RegisterCake registers the Cake.me search and job-detail tools.
func RegisterCake(s *mcp.Server, c *cake.Client) {
	addMappedReadTool(s, "cake_search_jobs", "Search Cake.me jobs",
		"Search jobs on Cake.me (formerly CakeResume), a Taiwan-focused job board.", cakeSearchInputSchema,
		cakeMCPToHTTPRequest, func(ctx context.Context, req *cake.JobSearchRequest) (*cake.JobSearchResponse, error) {
			res, err := c.SearchJobs(ctx, req)
			return res, cakeWrapErr(err)
		}, cakeHTTPToMCPResponse)
	addMappedReadTool(s, "cake_get_job_detail", "Get Cake.me job details",
		"Get the full job description and requirements for a Cake.me job path (path from search results).", nil,
		func(in *cakeDetailInput) (cake.GetJobDetailParams, error) {
			return cake.GetJobDetailParams{Path: in.Path}, nil
		},
		func(ctx context.Context, p cake.GetJobDetailParams) (*cake.JobDetail, error) {
			res, err := c.GetJobDetail(ctx, p)
			return res, cakeWrapErr(err)
		}, cakeHTTPToMCPDetail)
}
