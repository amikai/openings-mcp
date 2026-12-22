package openingsmcp

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"text/tabwriter"

	"github.com/amikai/openings-mcp/internal/ats"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The unified company tools front internal/ats: one company parameter, ATS
// invisible. Search input needs a hand-written schema because filters is
// an open map whose keys are tenant-specific and only known at runtime via
// get_filters_by_company.
var companySearchInputRawSchema = []byte(`{
	"type": "object",
	"properties": {
		"company": {
			"type": "string",
			"description": "Company name or slug, e.g. 'nvidia', or a recognized public careers-page URL. Other careers URLs are unsupported; some career systems accept URLs only for companies in the curated roster. If the company is ambiguous, retry with one of the careers URLs listed in the error.",
			"minLength": 1
		},
		"query": {
			"type": "string",
			"description": "Free-text keywords: role titles, skills, or technologies. Never put locations or employment types here."
		},
		"location": {
			"type": "string",
			"description": "Location as fuzzy text, e.g. 'Tel Aviv' or 'Taiwan'; 'remote' matches remote-friendly jobs. Omit to search everywhere."
		},
		"filters": {
			"type": "object",
			"description": "Optional precise filters. Keys and values are company-specific; discover them with get_filters_by_company. Multiple values for one key are OR'd; different keys are AND'd.",
			"additionalProperties": {
				"type": "array",
				"minItems": 1,
				"uniqueItems": true,
				"items": {
					"type": "string",
					"minLength": 1
				}
			}
		},
		"page": {
			"type": "integer",
			"description": "1-based page number; each page returns at most 20 jobs.",
			"minimum": 1,
			"default": 1
		}
	},
	"required": ["company"],
	"additionalProperties": false
}`)

var companySearchInputSchema = mustSchema(companySearchInputRawSchema)

type companySearchInput struct {
	Company  string              `json:"company"`
	Query    string              `json:"query,omitempty"`
	Location string              `json:"location,omitempty"`
	Filters  map[string][]string `json:"filters,omitempty"`
	Page     int                 `json:"page,omitempty"`
}

type companyJobSummary struct {
	JobID    string `json:"job_id" jsonschema:"Opaque job identifier; pass to get_job_detail_by_company's job_id param."`
	Title    string `json:"title"`
	Location string `json:"location,omitempty"`
	PostedAt string `json:"posted_at,omitempty"`
	URL      string `json:"url,omitempty" jsonschema:"Public job posting URL."`
}

type companySearchOutput struct {
	Data       []companyJobSummary `json:"data"`
	TotalCount int                 `json:"total_count"`
	Page       int                 `json:"page"`
	TotalPages int                 `json:"total_pages"`
}

func companySearch(
	ctx context.Context,
	adapter ats.Adapter,
	slug string,
	in *companySearchInput,
) (*companySearchOutput, error) {
	res, err := adapter.Search(ctx, slug, ats.SearchParams{
		Query:    in.Query,
		Location: in.Location,
		Filters:  in.Filters,
		Page:     in.Page,
	})
	if err != nil {
		return nil, err
	}
	out := &companySearchOutput{
		Data:       make([]companyJobSummary, 0, len(res.Jobs)),
		TotalCount: res.TotalCount,
		Page:       res.Page,
		TotalPages: res.TotalPages,
	}
	for _, j := range res.Jobs {
		out.Data = append(out.Data, companyJobSummary{
			JobID:    j.JobID,
			Title:    j.Title,
			Location: j.Location,
			PostedAt: j.PostedAt,
			URL:      j.URL,
		})
	}
	return out, nil
}

type companyFiltersInput struct {
	Company string `json:"company" jsonschema:"Company name or slug, or a recognized public careers-page URL. Other careers URLs are unsupported; some career systems accept URLs only for companies in the curated roster. If the company is ambiguous, retry with one of the careers URLs listed in the error."`
}

type companyFiltersOutput struct {
	Filters map[string][]string `json:"filters" jsonschema:"Filter dimension to its currently valid values. Pass any subset to search_jobs_by_company's filters param."`
}

func companyFilters(
	ctx context.Context,
	adapter ats.Adapter,
	slug string,
) (*companyFiltersOutput, error) {
	fs, err := adapter.Filters(ctx, slug)
	if err != nil {
		return nil, err
	}
	return &companyFiltersOutput{Filters: fs}, nil
}

// AmbiguousCompanyError reports that a company input matched more than one
// roster entry. The caller must retry with the careers URL of the intended
// candidate, or with its display name when that candidate has no public URL.
//
// It lives at the MCP boundary rather than in internal/ats because several
// candidates are a successful [ats.CompanyResolution]: whether that needs an
// error depends on what the client can do with the choices. A client able to
// ask its user would consume the same resolution and never build this.
type AmbiguousCompanyError struct {
	Input      string
	Candidates []ats.CompanyCandidate
	// Hint is tool-specific guidance rendered after the candidate list.
	Hint string
}

func (e *AmbiguousCompanyError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "ambiguous company %q: %d companies match. Retry with the careers URL of the one you want:\n",
		e.Input, len(e.Candidates))
	tw := tabwriter.NewWriter(&b, 0, 0, 3, ' ', 0)
	for _, c := range e.Candidates {
		if c.CareersURL != "" {
			fmt.Fprintf(tw, "  %s\t%s\n", c.Name, c.CareersURL)
		} else {
			fmt.Fprintf(tw, "  %s\t(no public careers URL; retry with company=%q)\n", c.Name, c.Name)
		}
	}
	tw.Flush()
	if e.Hint != "" {
		b.WriteString(e.Hint)
	}
	return strings.TrimRight(b.String(), "\n")
}

type companyToolKind int

const (
	companyToolSearch companyToolKind = iota
	companyToolFilters
	companyToolDetail
)

type firstPartySite struct {
	name        string
	careersURL  string
	searchTool  string
	filtersTool string
	detailTool  string
}

var (
	firstPartyAmazon = firstPartySite{
		name:       "Amazon",
		careersURL: "https://www.amazon.jobs",
		searchTool: "amazon_search_jobs",
		detailTool: "amazon_get_job_detail",
	}
	firstPartyApple = firstPartySite{
		name:        "Apple",
		careersURL:  "https://jobs.apple.com",
		searchTool:  "apple_search_jobs",
		filtersTool: "apple_get_search_filters",
		detailTool:  "apple_get_job_detail",
	}
	firstPartyGoogle = firstPartySite{
		name:       "Google",
		careersURL: "https://www.google.com/about/careers/applications/jobs",
		searchTool: "google_search_jobs",
		detailTool: "google_get_job_detail",
	}
	firstPartyMeta = firstPartySite{
		name:        "Meta",
		careersURL:  "https://www.metacareers.com",
		searchTool:  "meta_search_jobs",
		filtersTool: "meta_get_search_filters",
		detailTool:  "meta_get_job_detail",
	}
	firstPartyTSMC = firstPartySite{
		name:       "TSMC",
		careersURL: "https://careers.tsmc.com",
		searchTool: "tsmc_search_jobs",
		detailTool: "tsmc_get_job_detail",
	}

	firstPartyByNormalizedName = map[string]firstPartySite{
		"amazon":                                firstPartyAmazon,
		"amazoncom":                             firstPartyAmazon,
		"amazoninc":                             firstPartyAmazon,
		"amazoncominc":                          firstPartyAmazon,
		"amazonjobs":                            firstPartyAmazon,
		"apple":                                 firstPartyApple,
		"applecom":                              firstPartyApple,
		"appleinc":                              firstPartyApple,
		"applecomputer":                         firstPartyApple,
		"applecareers":                          firstPartyApple,
		"google":                                firstPartyGoogle,
		"googlecom":                             firstPartyGoogle,
		"googleinc":                             firstPartyGoogle,
		"googlellc":                             firstPartyGoogle,
		"googlecareers":                         firstPartyGoogle,
		"meta":                                  firstPartyMeta,
		"metacom":                               firstPartyMeta,
		"metaplatforms":                         firstPartyMeta,
		"metaplatformsinc":                      firstPartyMeta,
		"metacareers":                           firstPartyMeta,
		"tsmc":                                  firstPartyTSMC,
		"tsmccom":                               firstPartyTSMC,
		"tsmccareers":                           firstPartyTSMC,
		"taiwansemiconductor":                   firstPartyTSMC,
		"taiwansemiconductormanufacturing":      firstPartyTSMC,
		"taiwansemiconductormanufacturingco":    firstPartyTSMC,
		"taiwansemiconductormanufacturingcoltd": firstPartyTSMC,
		"taiwansemiconductormanufacturingcompany": firstPartyTSMC,
		"台積電":      firstPartyTSMC,
		"台灣積體電路":   firstPartyTSMC,
		"台灣積體電路製造": firstPartyTSMC,
		"台灣積體電路製造股份有限公司": firstPartyTSMC,
	}
)

func hasPathSegment(path, segment string) bool {
	for part := range strings.SplitSeq(path, "/") {
		if part == segment {
			return true
		}
	}
	return false
}

func matchFirstPartyURL(u *url.URL) (firstPartySite, bool) {
	host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	path := strings.ToLower(u.Path)
	switch {
	case host == "amazon.jobs" || strings.HasSuffix(host, ".amazon.jobs"):
		return firstPartyAmazon, true
	case host == "jobs.apple.com" || (host == "apple.com" && (hasPathSegment(path, "careers") || hasPathSegment(path, "jobs"))):
		return firstPartyApple, true
	case host == "careers.google.com" || (host == "google.com" && strings.Contains(path, "/about/careers")):
		return firstPartyGoogle, true
	case host == "metacareers.com" || strings.HasSuffix(host, ".metacareers.com") ||
		host == "facebookcareers.com" || strings.HasSuffix(host, ".facebookcareers.com"):
		return firstPartyMeta, true
	case host == "careers.tsmc.com" || (host == "tsmc.com" && hasPathSegment(path, "careers")):
		return firstPartyTSMC, true
	default:
		return firstPartySite{}, false
	}
}

// parseBareFirstPartyHost handles schemeless bare domains without a trailing
// slash (e.g. "jobs.apple.com", "careers.google.com", "metacareers.com",
// "careers.tsmc.com") that ats.ParseCareersInput leaves as plain names so
// dotted company names like "Cake.me" are not misclassified as URLs.
func parseBareFirstPartyHost(raw string) (firstPartySite, bool) {
	s := strings.TrimSpace(raw)
	if strings.Contains(s, "://") || strings.Contains(s, "/") || !strings.Contains(s, ".") || strings.ContainsAny(s, " \t\r\n") {
		return firstPartySite{}, false
	}
	u, err := url.Parse("https://" + s)
	if err != nil || u.Hostname() == "" {
		return firstPartySite{}, false
	}
	return matchFirstPartyURL(u)
}

// firstPartyTeachingError intercepts names and official careers URLs of the
// five employers that have dedicated first-party tools in openings-mcp, so
// callers are routed to those first-party tools instead of silently hitting an
// unrelated or secondary ATS board in the roster. Explicit ATS URLs (e.g.
// https://tsmc.avature.net/careers) pass through untouched.
func firstPartyTeachingError(reg *ats.Registry, input string, kind companyToolKind) error {
	if u, ok := ats.ParseCareersInput(input); ok {
		site, matched := matchFirstPartyURL(u)
		if !matched {
			return nil
		}
		return formatFirstPartyError(site, kind, nil)
	}
	if site, matched := parseBareFirstPartyHost(input); matched {
		return formatFirstPartyError(site, kind, nil)
	}

	site, ok := firstPartyByNormalizedName[ats.NormalizeKey(input)]
	if !ok {
		return nil
	}

	var atsURLs []string
	if reg != nil {
		if resolution, ok := reg.Lookup(input); ok {
			for _, c := range resolution.Candidates() {
				if c.CareersURL != "" {
					atsURLs = append(atsURLs, c.CareersURL)
				}
			}
		}
	}
	return formatFirstPartyError(site, kind, atsURLs)
}

func formatFirstPartyError(site firstPartySite, kind companyToolKind, atsURLs []string) error {
	var msg string
	switch kind {
	case companyToolSearch:
		msg = fmt.Sprintf("%s has dedicated first-party tools (%s): call %s (and %s for full postings) instead of search_jobs_by_company.",
			site.name, site.careersURL, site.searchTool, site.detailTool)
	case companyToolFilters:
		if site.filtersTool != "" {
			msg = fmt.Sprintf("%s has dedicated first-party tools (%s): call %s before %s instead of get_filters_by_company.",
				site.name, site.careersURL, site.filtersTool, site.searchTool)
		} else {
			msg = fmt.Sprintf("%s has dedicated first-party tools (%s): pass structured filter parameters directly to %s instead of get_filters_by_company.",
				site.name, site.careersURL, site.searchTool)
		}
	case companyToolDetail:
		msg = fmt.Sprintf("%s has dedicated first-party tools (%s): call %s with a job identifier from %s instead of get_job_detail_by_company.",
			site.name, site.careersURL, site.detailTool, site.searchTool)
	default:
		msg = fmt.Sprintf("%s has dedicated first-party tools (%s): call %s instead of the unified company tools.",
			site.name, site.careersURL, site.searchTool)
	}
	if len(atsURLs) > 0 {
		msg += fmt.Sprintf(" If you specifically meant the separate ATS board in the roster instead, retry with its careers URL: %s",
			strings.Join(atsURLs, ", "))
	}
	return errors.New(msg)
}

// resolveCompany narrows a company input to the single adapter and
// provider-local slug the tools need. An input matching several roster
// entries yields an [*AmbiguousCompanyError] carrying the same
// human-readable candidates the user would otherwise pick from; hint adds
// tool-specific guidance to it.
func resolveCompany(reg *ats.Registry, input string, kind companyToolKind, hint string) (ats.Adapter, string, error) {
	if err := firstPartyTeachingError(reg, input, kind); err != nil {
		return nil, "", err
	}
	resolution, err := reg.Resolve(input)
	if err != nil {
		return nil, "", err
	}
	if adapter, slug, ok := resolution.Single(); ok {
		return adapter, slug, nil
	}
	if !resolution.IsAmbiguous() {
		return nil, "", errors.New("company resolution returned no candidates")
	}
	return nil, "", &AmbiguousCompanyError{
		Input:      input,
		Candidates: resolution.Candidates(),
		Hint:       hint,
	}
}

type companyDetailInput struct {
	Company string `json:"company" jsonschema:"Company name or slug, or a recognized public careers-page URL. Other careers URLs are unsupported; some career systems accept URLs only for companies in the curated roster. If the company is ambiguous, retry with one of the careers URLs listed in the error."`
	JobID   string `json:"job_id" jsonschema:"job_id from search_jobs_by_company results."`
}

type companyDetailOutput struct {
	JobID       string `json:"job_id"`
	Title       string `json:"title"`
	Company     string `json:"company,omitempty"`
	Location    string `json:"location,omitempty"`
	PostedAt    string `json:"posted_at,omitempty"`
	URL         string `json:"url,omitempty" jsonschema:"Public job posting URL."`
	Description string `json:"description,omitempty" jsonschema:"Full job description as plain text."`
}

func companyDetail(
	ctx context.Context,
	adapter ats.Adapter,
	slug string,
	in *companyDetailInput,
) (*companyDetailOutput, error) {
	d, err := adapter.Detail(ctx, slug, in.JobID)
	if err != nil {
		return nil, err
	}
	return &companyDetailOutput{
		JobID:       d.JobID,
		Title:       d.Title,
		Company:     d.Company,
		Location:    d.Location,
		PostedAt:    d.PostedAt,
		URL:         d.URL,
		Description: d.Description,
	}, nil
}

// RegisterCompany registers the unified company-parameterized job tools.
func RegisterCompany(s *mcp.Server, reg *ats.Registry) {
	mcp.AddTool(s, &mcp.Tool{
		Name:        "search_jobs_by_company",
		Description: "Search official job postings for a specific company.",
		Annotations: &mcp.ToolAnnotations{Title: "Search jobs by company", ReadOnlyHint: true},
		InputSchema: companySearchInputSchema,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in *companySearchInput) (*mcp.CallToolResult, *companySearchOutput, error) {
		adapter, slug, err := resolveCompany(reg, in.Company, companyToolSearch, "")
		if err != nil {
			return nil, nil, err
		}
		out, err := companySearch(ctx, adapter, slug, in)
		if err != nil {
			return nil, nil, err
		}
		return nil, out, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "get_filters_by_company",
		Description: "Get company-specific filters when a job search needs narrowing beyond query and location.",
		Annotations: &mcp.ToolAnnotations{Title: "Get company job filters", ReadOnlyHint: true},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in *companyFiltersInput) (*mcp.CallToolResult, *companyFiltersOutput, error) {
		adapter, slug, err := resolveCompany(reg, in.Company, companyToolFilters, "")
		if err != nil {
			return nil, nil, err
		}
		out, err := companyFilters(ctx, adapter, slug)
		if err != nil {
			return nil, nil, err
		}
		return nil, out, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "get_job_detail_by_company",
		Description: "Get one job's full description (plain text) by company plus the job_id from search_jobs_by_company.",
		Annotations: &mcp.ToolAnnotations{Title: "Get company job detail", ReadOnlyHint: true},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in *companyDetailInput) (*mcp.CallToolResult, *companyDetailOutput, error) {
		const hint = "Use the same company value that produced this job_id."
		adapter, slug, err := resolveCompany(reg, in.Company, companyToolDetail, hint)
		if err != nil {
			return nil, nil, err
		}
		out, err := companyDetail(ctx, adapter, slug, in)
		if err != nil {
			return nil, nil, err
		}
		return nil, out, nil
	})
}
