package openingsmcp

import (
	"cmp"
	"context"

	"github.com/amikai/openings-mcp/internal/provider/meta"
	"github.com/jaytaylor/html2text"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	// Search has no upstream pagination (see [meta.SearchRequest]) — the MCP
	// tool caps the returned page itself so an unfiltered query can't dump all
	// matches (hundreds of jobs, tens of thousands of tokens) into one response.
	// The upper bound lives in metaSearchInputRawSchema's "limit" property.
	metaDefaultLimit    = 20
	metaSearchToolName  = "meta_search_jobs"
	metaDetailToolName  = "meta_get_job_detail"
	metaFiltersToolName = "meta_get_search_filters"
)

var metaSearchInputSchema = mustSchema([]byte(`{"type":"object","properties":{"keyword":{"type":"string","description":"Free-text keyword query matched server-side.","minLength":1},"teams":{"type":"array","items":{"type":"string"},"description":"Team display names, options from meta_get_search_filters."},"sub_teams":{"type":"array","items":{"type":"string"},"description":"Sub-team display names. Not enumerated by any filter endpoint; take values from search results' sub_teams."},"offices":{"type":"array","items":{"type":"string"},"description":"Office display names or IDs, options from meta_get_search_filters; both forms match."},"technologies":{"type":"array","items":{"type":"string"},"description":"Product filter, options from meta_get_search_filters."},"roles":{"type":"array","items":{"type":"string"},"description":"Employment types, options from meta_get_search_filters."},"is_remote_only":{"type":"boolean","description":"Only remote-eligible roles.","default":false},"is_leadership":{"type":"boolean","description":"Only leadership roles.","default":false},"sort_by_new":{"type":"boolean","description":"Order by posting date instead of relevance.","default":false},"limit":{"type":"integer","description":"Max results to return. Search is unpaginated upstream — total shows the full match count, so narrow with filters or page through with offset.","minimum":1,"maximum":100,"default":20},"offset":{"type":"integer","description":"Zero-based index into the full match list, for paging past the first limit results.","minimum":0}},"additionalProperties":false}`))

type metaSearchInput struct {
	Keyword      string   `json:"keyword,omitempty"`
	Teams        []string `json:"teams,omitempty"`
	SubTeams     []string `json:"sub_teams,omitempty"`
	Offices      []string `json:"offices,omitempty"`
	Technologies []string `json:"technologies,omitempty"`
	Roles        []string `json:"roles,omitempty"`
	IsRemoteOnly bool     `json:"is_remote_only,omitempty"`
	IsLeadership bool     `json:"is_leadership,omitempty"`
	SortByNew    bool     `json:"sort_by_new,omitempty"`
	Limit        int      `json:"limit,omitempty"`
	Offset       int      `json:"offset,omitempty"`
}

type metaFiltersOutput struct {
	Teams        []string       `json:"teams"`
	Technologies []string       `json:"technologies"`
	Roles        []string       `json:"roles"`
	Offices      []metaLocation `json:"offices" jsonschema:"id and display_name both match."`
}

type metaLocation struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
	State       string `json:"state,omitempty"`
	Country     string `json:"country,omitempty"`
	IsRemote    bool   `json:"is_remote,omitempty"`
}

type metaSearchOutput struct {
	Data  []metaJobSummary `json:"data"`
	Total int              `json:"total" jsonschema:"Total matches across all pages. Data carries at most limit of them starting at offset."`
}

type metaJobSummary struct {
	JobID     string   `json:"job_id" jsonschema:"Numeric requisition ID; pass to meta_get_job_detail."`
	URL       string   `json:"url" jsonschema:"Public metacareers.com posting URL."`
	Title     string   `json:"title"`
	Locations []string `json:"locations,omitempty"`
	Teams     []string `json:"teams,omitempty"`
	SubTeams  []string `json:"sub_teams,omitempty"`
	Featured  bool     `json:"featured,omitempty" jsonschema:"Listed in the site's small curated Featured Jobs rail, which is unrelated to this search's filters."`
}

type metaDetailInput struct {
	JobID string `json:"job_id" jsonschema:"Numeric requisition ID from meta_search_jobs, e.g. 1063741453022215."`
}

type metaCompensation struct {
	CountryCode string `json:"country_code"`
	Minimum     string `json:"minimum,omitempty" jsonschema:"e.g. $201,000/year."`
	Maximum     string `json:"maximum,omitempty"`
	HasBonus    bool   `json:"has_bonus,omitempty"`
	HasEquity   bool   `json:"has_equity,omitempty"`
}

type metaDetailOutput struct {
	JobID                   string             `json:"job_id"`
	URL                     string             `json:"url" jsonschema:"Public metacareers.com posting URL."`
	Title                   string             `json:"title"`
	Locations               []string           `json:"locations,omitempty"`
	Teams                   []string           `json:"teams,omitempty"`
	SubTeams                []string           `json:"sub_teams,omitempty"`
	Description             string             `json:"description,omitempty"`
	Responsibilities        []string           `json:"responsibilities,omitempty"`
	MinimumQualifications   []string           `json:"minimum_qualifications,omitempty"`
	PreferredQualifications []string           `json:"preferred_qualifications,omitempty"`
	Compensation            []metaCompensation `json:"compensation,omitempty" jsonschema:"Public pay ranges per country, where disclosure applies."`
}

// RegisterMeta registers the Meta Careers search and job-detail tools.
func RegisterMeta(server *mcp.Server, client *meta.Client) {
	addReadTool(server, metaSearchToolName, "Search Meta Careers jobs", "Search jobs on the Meta careers site.", metaSearchInputSchema,
		func(ctx context.Context, input *metaSearchInput) (*metaSearchOutput, error) {
			// The site's Technology filter submits under the divisions key.
			res, err := client.SearchJobs(ctx, meta.SearchRequest{
				Q:            input.Keyword,
				Teams:        input.Teams,
				SubTeams:     input.SubTeams,
				Offices:      input.Offices,
				Divisions:    input.Technologies,
				Roles:        input.Roles,
				IsRemoteOnly: input.IsRemoteOnly,
				IsLeadership: input.IsLeadership,
				SortByNew:    input.SortByNew,
			})
			if err != nil {
				return nil, err
			}
			featured := make(map[string]bool, len(res.FeaturedJobs))
			for _, job := range res.FeaturedJobs {
				featured[job.ID] = true
			}
			jobs := res.AllJobs[min(input.Offset, len(res.AllJobs)):]
			jobs = jobs[:min(cmp.Or(input.Limit, metaDefaultLimit), len(jobs))]
			return &metaSearchOutput{
				Total: len(res.AllJobs),
				Data: mapSlice(jobs, func(job meta.Job) metaJobSummary {
					return metaJobSummary{
						JobID:     job.ID,
						URL:       meta.JobURL(job.ID),
						Title:     job.Title,
						Locations: job.Locations,
						Teams:     job.Teams,
						SubTeams:  job.SubTeams,
						Featured:  featured[job.ID],
					}
				}),
			}, nil
		})
	addReadTool(server,
		metaFiltersToolName,
		"List Meta Careers search filters",
		"Get Meta Careers' current search filter values. Call before filtered meta_search_jobs queries.",
		nil,
		func(ctx context.Context, _ *struct{}) (*metaFiltersOutput, error) {
			filters, err := client.SearchFilters(ctx)
			if err != nil {
				return nil, err
			}
			return &metaFiltersOutput{
				Teams:        filters.Teams,
				Technologies: filters.Technologies,
				Roles:        filters.Roles,
				Offices: mapSlice(filters.Locations, func(l meta.Location) metaLocation {
					return metaLocation{
						ID:          l.ID,
						DisplayName: l.DisplayName,
						State:       l.State,
						Country:     l.Country,
						IsRemote:    l.IsRemote,
					}
				}),
			}, nil
		})
	addReadTool(server, metaDetailToolName, "Get Meta job details", "Get the full job description and requirements for a Meta job by job ID.", nil,
		func(ctx context.Context, input *metaDetailInput) (*metaDetailOutput, error) {
			detail, err := client.JobDetail(ctx, input.JobID)
			if err != nil {
				return nil, err
			}
			description, err := html2text.FromString(detail.DescriptionHTML, html2text.Options{})
			if err != nil {
				return nil, err
			}
			return &metaDetailOutput{
				JobID:                   detail.ID,
				URL:                     meta.JobURL(detail.ID),
				Title:                   detail.Title,
				Locations:               detail.Locations,
				Teams:                   detail.Departments,
				SubTeams:                detail.InternalDepartments,
				Description:             description,
				Responsibilities:        detail.Responsibilities,
				MinimumQualifications:   detail.MinimumQualifications,
				PreferredQualifications: detail.PreferredQualifications,
				Compensation: mapSlice(detail.PublicCompensation, func(c meta.Compensation) metaCompensation {
					return metaCompensation{
						CountryCode: c.CountryCode,
						Minimum:     c.Minimum,
						Maximum:     c.Maximum,
						HasBonus:    c.HasBonus,
						HasEquity:   c.HasEquity,
					}
				}),
			}, nil
		})
}
