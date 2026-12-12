// Package join provides a client for join.com's public candidate-facing
// job search and detail surfaces. See API.md for the reverse-engineered
// API notes this client is built from.
package join

import (
	"cmp"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/Khan/genqlient/graphql"
	"github.com/PuerkitoBio/goquery"
	"github.com/amikai/openings-mcp/internal/provider/httpx"
	"github.com/amikai/openings-mcp/internal/provider/roster"
)

const graphqlPath = "/candidate-api/graphql"

//go:embed companies.yaml
var companiesYAML []byte

var (
	// ErrNotFound is returned by JobDetail for a nonexistent job or company
	// slug (upstream 404) and by ResolveCompany for a nonexistent slug.
	ErrNotFound = errors.New("join: not found")

	joinHeaders = map[string]string{
		"Accept":     "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8",
		"User-Agent": httpx.BrowserUA,
	}

	// Companies holds every confirmed join.com company, sorted by company name.
	Companies = roster.MustLoad("join", companiesYAML, func(c RosterCompany) string { return c.Name })
	// CompaniesBySlug looks up a confirmed company by slug. Keys are
	// lowercased, so callers must lowercase their input before indexing.
	CompaniesBySlug = roster.Index(Companies, func(c RosterCompany) string { return c.Slug })
)

// RosterCompany is a confirmed organization hosting a public join.com
// career page, drawn from a curated list
// (internal/provider/join/companies.yaml). Every entry was verified
// live: the GraphQL search endpoint returns HTTP 200 with at least one
// job for Slug/CompanyID, or — for a company that happens to have zero
// open jobs right now — the /companies/{slug} page resolves to the same
// CompanyID independently (see cmd/verify-companies).
// CompanyID is the numeric id the GraphQL API takes as
// PublicJobsQueryInput.companyId; there is no way to derive it from Slug
// at request time (see API.md), so it's resolved once here.
type RosterCompany struct {
	Name      string `yaml:"company" json:"company"`
	Slug      string `yaml:"slug" json:"slug"`
	CompanyID int    `yaml:"company_id" json:"company_id"`
}

// CareersURL returns the company's human-facing career page, e.g.
// https://join.com/companies/routinelabs.
func (c RosterCompany) CareersURL() string {
	return "https://join.com/companies/" + c.Slug
}

// Job is one row from a company's job dump (search). It carries no
// description: publicJobs never populates descriptionHtml regardless of
// requested fields (see API.md) — fetch [Client.JobDetail] with IdParam
// for the full posting.
type Job struct {
	// IdParam is the value [Client.JobDetail] takes to fetch this job's
	// full posting. Not the same as the job's numeric database id — see
	// API.md's "Job identity" section.
	IdParam        string
	Title          string
	Status         string
	WorkplaceType  string // e.g. ONSITE, HYBRID, REMOTE; empty when unset upstream.
	RemoteType     string
	CreatedAt      time.Time
	UpdatedAt      time.Time
	City           string
	Country        string
	Category       string
	EmploymentType string
}

// JobsResponse is one page of a company's job dump.
type JobsResponse struct {
	Jobs      []Job
	Page      int
	PageCount int
	PageSize  int
	RowCount  int
}

// JobDetail is a full posting, scraped from the SSR job detail page's
// embedded __NEXT_DATA__ (see parse.go). Fields beyond Job mirror what the
// detail page alone carries.
type JobDetail struct {
	ID             int
	IdParam        string
	Title          string
	CompanyID      int
	WorkplaceType  string
	RemoteType     string
	Status         string
	CreatedAt      time.Time
	UpdatedAt      time.Time
	City           string
	Country        string
	Category       string
	EmploymentType string
	// Description is the full posting body in Markdown, assembled from
	// intro/tasks/requirements/benefits/outro (legacy jobs) or the single
	// description field (unifiedDescription jobs) — see API.md.
	Description string
}

// Company is a resolved company identity, scraped from the SSR
// /companies/{slug} page's embedded __NEXT_DATA__. There is no public
// GraphQL field to resolve a slug to its numeric id (see API.md), so this
// is the only way to learn a company's id from its slug.
type Company struct {
	ID   int
	Name string
	Slug string
}

// Client talks to join.com's public candidate-facing surfaces: the
// unauthenticated GraphQL search endpoint and the SSR HTML pages scraped
// for job/company detail (see API.md).
type Client struct {
	baseURL    string
	httpClient *http.Client
	gql        graphql.Client
}

// NewClient builds a Client against baseURL (e.g. "https://join.com").
// When httpClient is nil, http.DefaultClient is used.
func NewClient(baseURL string, httpClient *http.Client) *Client {
	hc := cmp.Or(httpClient, http.DefaultClient)
	return &Client{
		baseURL:    baseURL,
		httpClient: hc,
		gql:        graphql.NewClient(baseURL+graphqlPath, hc),
	}
}

// Jobs returns every job in companyID's board, looping pages until
// pageInfo.pageCount is exhausted. There is no server-side keyword search
// (see API.md); callers filter the returned dump themselves.
func (c *Client) Jobs(ctx context.Context, companyID int) ([]Job, error) {
	var all []Job
	for page := 1; ; page++ {
		// The page size is generous enough to cover a curated company's whole
		// board in one call for the common case; Jobs still loops on
		// pageInfo.pageCount rather than assuming a single call always
		// suffices (see API.md's Pagination note — no per-request cap was
		// observed, but nothing guarantees one doesn't exist).
		wire, err := GetCompanyJobs(ctx, c.gql, companyID, page, 100)
		if err != nil {
			return nil, fmt.Errorf("join: list jobs for company %d: %w", companyID, err)
		}
		for _, j := range wire.PublicJobs.Items {
			// City/Country/Category/EmploymentType are nullable upstream (e.g. a
			// fully remote job may carry no city); a null one decodes as its Go
			// zero value, so an empty field here means "not set upstream," not a
			// parse failure.
			all = append(all, Job{
				IdParam:        j.IdParam,
				Title:          j.Title,
				Status:         j.Status,
				WorkplaceType:  j.WorkplaceType,
				RemoteType:     j.RemoteType,
				CreatedAt:      parseJoinTime(j.CreatedAt),
				UpdatedAt:      parseJoinTime(j.UpdatedAt),
				City:           j.City.CityName,
				Country:        j.Country.Name,
				Category:       j.Category.Name,
				EmploymentType: j.EmploymentType.Name,
			})
		}
		if page >= wire.PublicJobs.PageInfo.PageCount {
			return all, nil
		}
	}
}

// JobDetail fetches the full posting at /companies/{slug}/{idParam}. slug
// and idParam must come from the same roster entry / [Client.Jobs] result
// pair Search used — see API.md's "Job identity" section for why idParam,
// not the job's numeric id, is the value to pass here.
func (c *Client) JobDetail(ctx context.Context, slug, idParam string) (*JobDetail, error) {
	if idParam == "" {
		return nil, errors.New("join: empty job idParam")
	}
	env, err := c.fetchNextData(ctx, c.baseURL+"/companies/"+slug+"/"+idParam)
	if err != nil {
		return nil, fmt.Errorf("join: job detail %q for %q: %w", idParam, slug, err)
	}
	j := env.Props.PageProps.InitialState.Job
	if j == nil {
		return nil, fmt.Errorf("join: job detail %q for %q: page has no job in its initial state", idParam, slug)
	}
	d := &JobDetail{
		ID:            j.ID,
		IdParam:       j.IdParam,
		Title:         j.Title,
		CompanyID:     j.CompanyID,
		WorkplaceType: j.WorkplaceType,
		RemoteType:    j.RemoteType,
		Status:        j.Status,
		CreatedAt:     parseJoinTime(j.CreatedAt),
		UpdatedAt:     parseJoinTime(j.UpdatedAt),
		Description:   buildDescription(j),
	}
	if j.City != nil {
		d.City = j.City.CityName
		d.Country = j.City.CountryName
	}
	if j.Country != nil {
		d.Country = j.Country.Name
	}
	if j.Category != nil {
		d.Category = j.Category.Name
	}
	if j.EmploymentType != nil {
		d.EmploymentType = j.EmploymentType.Name
	}
	return d, nil
}

// ResolveCompany scrapes /companies/{slug} for the company's numeric id and
// canonical name. There is no GraphQL field for this lookup (see API.md);
// roster curation is the intended caller, not the request-time adapter path.
func (c *Client) ResolveCompany(ctx context.Context, slug string) (*Company, error) {
	env, err := c.fetchNextData(ctx, c.baseURL+"/companies/"+slug)
	if err != nil {
		return nil, fmt.Errorf("join: resolve company %q: %w", slug, err)
	}
	co := env.Props.PageProps.InitialState.Company
	if co == nil {
		return nil, fmt.Errorf("join: resolve company %q: page has no company in its initial state", slug)
	}
	return &Company{
		ID:   co.ID,
		Name: co.Name,
		Slug: co.Domain,
	}, nil
}

type nextDataJob struct {
	ID        int
	CompanyID int
	IdParam   string
	Title     string

	Intro        string
	Tasks        string
	Requirements string
	Benefits     string
	Outro        string
	Description  string

	WorkplaceType string
	RemoteType    string
	Status        string
	CreatedAt     string
	UpdatedAt     string

	UnifiedDescription bool

	City           *struct{ CityName, CountryName string }
	Country        *struct{ Name string }
	Category       *struct{ Name string }
	EmploymentType *struct{ Name string }
}

// nextDataEnvelope is the shape of the job-ad-app's __NEXT_DATA__ script
// tag: Next.js's own server-rendered state, not a purpose-built API
// response. Only the fields this package reads are declared.
type nextDataEnvelope struct {
	Props struct {
		PageProps struct {
			InitialState struct {
				Job     *nextDataJob
				Company *struct {
					ID           int
					Name, Domain string
				}
			}
		}
	}
}

func (c *Client) fetchNextData(ctx context.Context, rawURL string) (*nextDataEnvelope, error) {
	doc, err := httpx.GetHTML(ctx, c.httpClient, rawURL, joinHeaders)
	var se *httpx.StatusError
	if errors.As(err, &se) {
		if se.Code == http.StatusNotFound {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("HTTP %d", se.Code)
	}
	if err != nil {
		return nil, err
	}
	return extractNextData(doc)
}

// extractNextData pulls the Next.js __NEXT_DATA__ JSON blob out of an SSR
// page. Every page this package fetches (job detail, company) embeds one;
// its absence means the response isn't a job-ad-app page at all (a CDN
// error page, a redirect landing somewhere unexpected, ...).
func extractNextData(doc *goquery.Document) (*nextDataEnvelope, error) {
	sel := doc.Find("script#__NEXT_DATA__")
	if sel.Length() == 0 {
		return nil, errors.New("__NEXT_DATA__ script not found: not a recognized join.com page")
	}
	var env nextDataEnvelope
	if err := json.Unmarshal([]byte(sel.Text()), &env); err != nil {
		return nil, fmt.Errorf("parse __NEXT_DATA__: %w", err)
	}
	return &env, nil
}

// buildDescription assembles a job's full body as Markdown. unifiedDescription
// jobs carry the whole body in one field; legacy jobs split it across
// intro/tasks/requirements/benefits/outro, rendered in that order with
// section headings — mirroring the job-ad-app's own render logic (see
// API.md's Key Behaviors). Benefits and outro are omitted entirely when
// empty, matching the app's `!!e.benefits` / `!!e.outro` guards.
func buildDescription(j *nextDataJob) string {
	if j.UnifiedDescription {
		return strings.TrimSpace(j.Description)
	}
	var parts []string
	for _, s := range [][2]string{
		{"", j.Intro},
		{"## Tasks\n\n", j.Tasks},
		{"## Skills\n\n", j.Requirements},
		{"## Benefits\n\n", j.Benefits},
		{"", j.Outro},
	} {
		if s[1] != "" {
			parts = append(parts, s[0]+s[1])
		}
	}
	return strings.Join(parts, "\n\n")
}

// parseJoinTime parses JOIN's RFC 3339 timestamps. An unparsable or empty
// value yields the zero time rather than an error — a malformed date on one
// field shouldn't fail an otherwise-usable job.
func parseJoinTime(s string) time.Time {
	t, _ := time.Parse(time.RFC3339, s)
	return t
}
