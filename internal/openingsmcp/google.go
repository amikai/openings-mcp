package openingsmcp

import (
	"errors"

	"github.com/amikai/openings-mcp/internal/provider/google"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// googleSearchInputSchema is hand-written JSON kept aligned with
// openapi.yaml's searchJobs parameters. The spec marks every query parameter
// optional; keyword and location are required here so searches stay scoped.
var googleSearchInputSchema = mustSchema([]byte(`{"type":"object","properties":{"keyword":{"type":"string","description":"Free-text search query matched against job title and description.","minLength":1},"location":{"type":"string","description":"Location filter; a city, region, or country name (e.g. \"Taiwan\", \"New York, NY, USA\").","minLength":1},"has_remote":{"type":"boolean","description":"When true, restricts results to jobs marked Remote eligible."},"target_level":{"type":"string","description":"Experience level filter.","enum":["EARLY","MID","ADVANCED","INTERN_AND_APPRENTICE","DIRECTOR_PLUS"]},"skills":{"type":"string","description":"Free-text skills and qualifications filter."},"degree":{"type":"string","description":"Minimum education level filter.","enum":["PURSUING_DEGREE","ASSOCIATE","BACHELORS","MASTERS","PHD"]},"employment_type":{"type":"string","description":"Job type filter.","enum":["FULL_TIME","PART_TIME","TEMPORARY","INTERN"]},"company":{"type":"string","description":"Organization (sub-company) filter.","enum":["DeepMind","GFiber","Google","Verily Life Sciences","Waymo","Wing","YouTube"]},"sort_by":{"type":"string","description":"Sort order. Defaults to relevance; date sorts newest first.","enum":["relevance","date"],"default":"relevance"},"page":{"type":"integer","description":"1-based page number; 20 results per page.","minimum":1,"default":1}},"required":["keyword","location"],"additionalProperties":false}`))

type googleSearchInput struct {
	Keyword        string `json:"keyword"`
	Location       string `json:"location"`
	HasRemote      bool   `json:"has_remote,omitempty"`
	TargetLevel    string `json:"target_level,omitempty"`
	Skills         string `json:"skills,omitempty"`
	Degree         string `json:"degree,omitempty"`
	EmploymentType string `json:"employment_type,omitempty"`
	Company        string `json:"company,omitempty"`
	SortBy         string `json:"sort_by,omitempty"`
	Page           int    `json:"page,omitempty"`
}

type googleSearchOutput struct {
	Data []googleJobSummary `json:"data"`
}

type googleJobSummary struct {
	ID                    string   `json:"id" jsonschema:"Job ID; pass to google_get_job_detail."`
	URL                   string   `json:"url,omitempty" jsonschema:"Public Google Careers job posting URL."`
	Title                 string   `json:"title"`
	Company               string   `json:"company,omitempty"`
	Location              string   `json:"location,omitempty"`
	Remote                bool     `json:"remote,omitempty" jsonschema:"True when the job is marked Remote eligible."`
	ExperienceLevel       string   `json:"experience_level,omitempty" jsonschema:"Experience level badge (e.g. Early, Mid, Advanced)."`
	MinimumQualifications []string `json:"minimum_qualifications,omitempty" jsonschema:"Minimum qualifications summary from the search results card."`
}

type googleDetailInput struct {
	JobID string `json:"job_id" jsonschema:"Google job ID (id from search results, e.g. 106863362666570438)."`
}

type googleDetailOutput struct {
	ID               string `json:"id"`
	URL              string `json:"url,omitempty" jsonschema:"Public Google Careers job posting URL."`
	Title            string `json:"title"`
	Company          string `json:"company,omitempty"`
	Location         string `json:"location,omitempty"`
	Remote           bool   `json:"remote,omitempty" jsonschema:"True when the job is marked Remote eligible."`
	About            string `json:"about,omitempty" jsonschema:"About-the-job section as plain text."`
	Qualifications   string `json:"qualifications,omitempty" jsonschema:"Minimum and preferred qualifications as plain text."`
	Responsibilities string `json:"responsibilities,omitempty" jsonschema:"Job responsibilities as plain text."`
}

// googleTargetLevels, googleDegrees, googleEmploymentTypes, googleCompanies,
// and googleSortBys mirror the enum values in googleSearchInputSchema.
// The google provider's client is hand-written (no ogen-generated types), so
// unlike job104/cake there's no generated Validate() to call; the site
// itself silently ignores unrecognized values instead of erroring, so
// openingsmcp validates against these sets to fail fast like the other providers.
var (
	googleTargetLevels = map[string]bool{
		"EARLY":                 true,
		"MID":                   true,
		"ADVANCED":              true,
		"INTERN_AND_APPRENTICE": true,
		"DIRECTOR_PLUS":         true,
	}
	googleDegrees = map[string]bool{
		"PURSUING_DEGREE": true,
		"ASSOCIATE":       true,
		"BACHELORS":       true,
		"MASTERS":         true,
		"PHD":             true,
	}
	googleEmploymentTypes = map[string]bool{
		"FULL_TIME": true,
		"PART_TIME": true,
		"TEMPORARY": true,
		"INTERN":    true,
	}
	googleCompanies = map[string]bool{
		"DeepMind":             true,
		"GFiber":               true,
		"Google":               true,
		"Verily Life Sciences": true,
		"Waymo":                true,
		"Wing":                 true,
		"YouTube":              true,
	}
	googleSortBys = map[string]bool{"relevance": true, "date": true}
)

const googleJobURLPrefix = "https://www.google.com/about/careers/applications/jobs/results/"

func googleMCPToHTTPRequest(in *googleSearchInput) (*google.JobsRequest, error) {
	// The schema already marks keyword and location required; this guards
	// direct callers and clients that skip schema validation.
	if in.Keyword == "" {
		return nil, errors.New("keyword is required")
	}
	if in.Location == "" {
		return nil, errors.New("location is required")
	}
	req := &google.JobsRequest{
		Query:     in.Keyword,
		Locations: []string{in.Location},
		HasRemote: in.HasRemote,
		Skills:    in.Skills,
		Page:      in.Page,
	}
	if err := firstErr(
		lookupAssign(googleTargetLevels, in.TargetLevel, "target_level", func(bool) { req.TargetLevels = []string{in.TargetLevel} }),
		lookupAssign(googleDegrees, in.Degree, "degree", func(bool) { req.Degrees = []string{in.Degree} }),
		lookupAssign(googleEmploymentTypes, in.EmploymentType, "employment_type", func(bool) { req.EmploymentType = []string{in.EmploymentType} }),
		lookupAssign(googleCompanies, in.Company, "company", func(bool) { req.Companies = []string{in.Company} }),
		lookupAssign(googleSortBys, in.SortBy, "sort_by", func(bool) { req.SortBy = in.SortBy }),
	); err != nil {
		return nil, err
	}
	return req, nil
}

func googleHTTPToMCPResponse(resp *google.JobsResponse) *googleSearchOutput {
	return &googleSearchOutput{Data: mapSlice(resp.Jobs, func(j google.Job) googleJobSummary {
		return googleJobSummary{
			ID:                    j.ID,
			URL:                   urlIf(googleJobURLPrefix, j.ID),
			Title:                 j.Title,
			Company:               j.Company,
			Location:              j.Location,
			Remote:                j.Remote,
			ExperienceLevel:       j.ExperienceLevel,
			MinimumQualifications: j.MinimumQualifications,
		}
	})}
}

func googleHTTPToMCPDetail(detail *google.JobDetailResponse) *googleDetailOutput {
	return &googleDetailOutput{
		ID:               detail.ID,
		URL:              urlIf(googleJobURLPrefix, detail.ID),
		Title:            detail.Title,
		Company:          detail.Company,
		Location:         detail.Location,
		Remote:           detail.Remote,
		About:            detail.About,
		Qualifications:   detail.Qualifications,
		Responsibilities: detail.Responsibilities,
	}
}

// RegisterGoogle registers the Google Careers search and job-detail tools.
func RegisterGoogle(s *mcp.Server, c *google.Client) {
	addMappedReadTool(s, "google_search_jobs", "Search Google Careers jobs",
		"Search jobs on the Google Careers site.", googleSearchInputSchema,
		googleMCPToHTTPRequest, c.Jobs, googleHTTPToMCPResponse)
	addMappedReadTool(s, "google_get_job_detail", "Get Google Careers job details",
		"Get the full job description and requirements for a Google Careers job by job ID.", nil,
		func(in *googleDetailInput) (string, error) { return in.JobID, nil }, c.JobDetail, googleHTTPToMCPDetail)
}
