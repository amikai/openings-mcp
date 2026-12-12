package ats

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/amikai/openings-mcp/internal/provider/workable"
)

// workableCareersURLRE matches Workable-hosted careers URLs and captures the
// account subdomain (first path segment).
//
// Examples (hostname + escaped path):
//   - apply.workable.com/blueground
//   - apply.workable.com/blueground/j/B02DA69C8F
//   - apply.workable.com/some-unknown-co/
var workableCareersURLRE = regexp.MustCompile(`(?i)^apply\.workable\.com/(?P<slug>[^/]+)`)

const (
	// workableUpstreamPageSize is the API's fixed page size; there is no
	// limit field, so one unified page costs pageSize/workableUpstreamPageSize
	// cursor requests.
	workableUpstreamPageSize = 10
	// maxWorkableCandidates bounds the local-AND candidate walk to
	// maxWorkableCandidates/workableUpstreamPageSize upstream requests.
	maxWorkableCandidates = 200
	// workableDetailConcurrency caps concurrent detail fetches when Search
	// enriches descriptions for residual query matching.
	workableDetailConcurrency = 8
)

// WorkableAdapter serves Workable-hosted companies via the public job board
// API behind apply.workable.com. Structured filters and locations run
// server-side. Text search uses query only to select a bounded candidate set,
// then applies the unified Query semantics locally, because Workable ORs
// query terms and matches location text too. List rows carry no JD text, so
// residual filtering fans out to the detail endpoint to keep body-only
// keyword matches.
type WorkableAdapter struct {
	metaAdapter
	client *workable.Client
}

func NewWorkableAdapter(baseURL string, hc *http.Client) (*WorkableAdapter, error) {
	c, err := workable.NewClient(baseURL, workable.WithClient(hc))
	if err != nil {
		return nil, err
	}
	return &WorkableAdapter{
		metaAdapter: newRosterMeta("workable", workable.Companies, workable.CompaniesByAccount,
			func(c workable.RosterCompany) string { return strings.ToLower(c.Account) },
			func(c workable.RosterCompany) string { return c.Name },
			workable.RosterCompany.CareersURL, true,
			func(u *url.URL) (string, bool) {
				// Recognizes apply.workable.com careers URLs; the first path
				// segment is the account subdomain, which alone addresses a company, so
				// non-roster companies need no special slug form. "api" is the API prefix on
				// the same host, not an account.
				if slug, ok := matchCareersSlug(workableCareersURLRE, u); ok && !strings.EqualFold(slug, "api") {
					return strings.ToLower(slug), true
				}
				return "", false
			}),
		client: c,
	}, nil
}

func (a *WorkableAdapter) Search(ctx context.Context, slug string, p SearchParams) (*SearchResult, error) {
	req := workable.SearchRequest{}
	query := strings.TrimSpace(p.Query)
	location := strings.TrimSpace(p.Location)
	if strings.EqualFold(location, "remote") {
		req.Remote = []string{"true"}
		location = ""
	}
	if len(p.Filters) > 0 || location != "" {
		facets, err := a.facets(ctx, slug)
		if err != nil {
			return nil, err
		}
		if err := applyWorkableFilters(facets, p.Filters, &req); err != nil {
			return nil, err
		}
		if location != "" {
			req.Location = matchWorkableFacetLocations(facets.Locations, location)
			if len(req.Location) == 0 {
				// The facets list every location with published jobs, so no
				// match means no jobs there — same empty page a structured
				// filter would produce.
				return &SearchResult{Page: clampPage(p.Page)}, nil
			}
		}
	}
	// Performs one search request, mapping the text/plain 404 an unknown
	// account produces to a teaching error.
	searchJobs := func(r workable.SearchRequest) (*workable.SearchResponse, error) {
		res, err := a.client.SearchJobs(ctx, &r, workable.SearchJobsParams{Account: slug})
		if err != nil {
			return nil, fmt.Errorf("workable: search %q: %w", slug, err)
		}
		if rsp, ok := res.(*workable.SearchResponse); ok {
			return rsp, nil
		}
		return nil, fmt.Errorf("workable: company %q not found (no such account on apply.workable.com)", slug)
	}
	// Cheap path when no local text matching is needed: the upstream total and
	// pagination remain exact. Pagination is cursor-only, so reaching unified
	// page N walks the cursor from the start; the walk stops early when the board
	// runs out of pages.
	if query == "" {
		const perUnified = pageSize / workableUpstreamPageSize
		page := clampPage(p.Page)
		if page-1 > math.MaxInt/perUnified {
			return nil, fmt.Errorf("workable: page %d is too large; retry with a smaller page", page)
		}
		skip := (page - 1) * perUnified
		total := 0
		var jobs []JobSummary
		for i := range skip + perUnified {
			rsp, err := searchJobs(req)
			if err != nil {
				return nil, err
			}
			total = rsp.Total
			if i >= skip {
				for _, j := range rsp.Results {
					jobs = append(jobs, workableSummary(slug, j))
				}
			}
			token, ok := rsp.NextPage.Get()
			if !ok {
				break
			}
			req.Token = workable.NewOptString(token)
		}
		return &SearchResult{
			Jobs:       jobs,
			TotalCount: total,
			Page:       page,
			TotalPages: totalPages(total),
		}, nil
	}
	// Send query upstream only to select a bounded candidate set (a superset of
	// the AND matches, since every AND match also OR-matches), collect every
	// cursor page, enrich each candidate's description from detail (Workable's
	// full-text index covers bodies, but list rows do not), and apply the unified
	// Query semantics locally with searchDump. Structured filters and locations
	// stay on the request, so the candidate set is already narrowed server-side.
	req.Query = workable.NewOptString(query)
	var items []workable.JobSummary
	for {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("workable: collect candidates for %q: %w", slug, err)
		}
		rsp, err := searchJobs(req)
		if err != nil {
			return nil, err
		}
		if rsp.Total > maxWorkableCandidates {
			return nil, fmt.Errorf(
				"workable: search is too broad (%d candidates); add a more specific query, location, or filter",
				rsp.Total,
			)
		}
		items = append(items, rsp.Results...)
		token, ok := rsp.NextPage.Get()
		// The total also terminates the walk, so a cursor that stops
		// advancing cannot loop forever.
		if !ok || len(items) >= rsp.Total {
			break
		}
		req.Token = workable.NewOptString(token)
	}
	jobs := mapSlice(items, func(j workable.JobSummary) dumpJob {
		summary := workableSummary(slug, j)
		published, _ := time.Parse(time.RFC3339, j.Published.Value)
		return dumpJob{
			summary:   summary,
			sortKey:   published,
			orgUnit:   strings.Join(j.Department, " "),
			locations: summary.Location,
			isRemote:  j.Remote.Or(false) || j.Workplace.Value == workable.JobSummaryWorkplaceRemote,
		}
	})
	// List rows omit JD text. Without detail enrichment, residual AND
	// filtering would drop body-only upstream hits (e.g. query=engineer
	// matching a Maintenance Technician whose body mentions "engineering").
	err := enrichDumpDescriptions(ctx, jobs, workableDetailConcurrency, func(gCtx context.Context, id string) (string, error) {
		res, err := a.client.GetJob(gCtx, workable.GetJobParams{Account: slug, Shortcode: id})
		if err != nil {
			return "", fmt.Errorf("workable: fetch job %q for %q: %w", id, slug, err)
		}
		switch d := res.(type) {
		case *workable.JobDetail:
			return workableDescription(d), nil
		// Removed between search and detail; leave description empty.
		case *workable.NotFound:
			return "", nil
		default:
			return "", fmt.Errorf("workable: unexpected detail response type %T for job %q", res, id)
		}
	})
	if err != nil {
		return nil, err
	}
	// Location went upstream as structured filters (or remote), so only
	// Query runs locally.
	return searchDump(jobs, SearchParams{Query: query, Page: p.Page})
}

func (a *WorkableAdapter) facets(ctx context.Context, slug string) (*workable.FiltersResponse, error) {
	res, err := a.client.ListJobFilters(ctx, workable.ListJobFiltersParams{Account: slug})
	if err != nil {
		return nil, fmt.Errorf("workable: list facets for %q: %w", slug, err)
	}
	if facets, ok := res.(*workable.FiltersResponse); ok {
		return facets, nil
	}
	return nil, fmt.Errorf("workable: company %q not found (no such account on apply.workable.com)", slug)
}

// applyWorkableFilters maps unified filters onto the search body, failing
// with teaching errors that name the valid alternatives. Everything
// validates against the account's facets, whose values Filters() reports.
func applyWorkableFilters(facets *workable.FiltersResponse, filters FilterSet, req *workable.SearchRequest) error {
	for key, values := range filters {
		switch key {
		case "department":
			seen := make(map[int]bool)
			for _, v := range values {
				i := slices.IndexFunc(facets.Departments, func(d workable.FacetDepartment) bool {
					return strings.EqualFold(strings.TrimSpace(v), d.Name)
				})
				if i < 0 {
					names := mapSlice(facets.Departments, func(d workable.FacetDepartment) string { return d.Name })
					slices.Sort(names)
					return errFilterValueNotFound("department", v, names)
				}
				// The facet's filter set covers the department and its descendants;
				// the bare id alone misses jobs filed under child departments.
				resolved := facets.Departments[i].Filter
				if len(resolved) == 0 {
					resolved = []int{facets.Departments[i].ID}
				}
				for _, id := range resolved {
					if !seen[id] {
						seen[id] = true
						req.Department = append(req.Department, id)
					}
				}
			}
		case "workplace":
			vals, err := resolveEnumFilter(key, values, facets.Workplaces)
			if err != nil {
				return err
			}
			req.Workplace = mapSlice(vals, func(s string) workable.SearchRequestWorkplaceItem {
				return workable.SearchRequestWorkplaceItem(s)
			})
		case "worktype":
			vals, err := resolveEnumFilter(key, values, facets.Worktypes)
			if err != nil {
				return err
			}
			req.Worktype = vals
		default:
			return errUnknownFilterKey(key, map[string]bool{"department": true, "workplace": true, "worktype": true})
		}
	}
	return nil
}

// matchWorkableFacetLocations selects every facet location entry matching
// the fuzzy location text — each word must appear in the entry's combined
// text — and converts the matches to the search body's structured location
// filters (multiple entries OR together).
func matchWorkableFacetLocations(entries []workable.FacetLocation, location string) []workable.LocationFilter {
	words := strings.Fields(strings.ToLower(strings.ReplaceAll(location, ",", " ")))
	// Facet fields are OptNilString (API may send null); the search body
	// uses OptString, so only forward present non-null values.
	optStr := func(v workable.OptNilString) workable.OptString {
		if s, ok := v.Get(); ok {
			return workable.NewOptString(s)
		}
		return workable.OptString{}
	}
	var out []workable.LocationFilter
	for _, e := range entries {
		blob := strings.ToLower(strings.Join([]string{
			e.Display.Or(""),
			e.Country.Or(""),
			e.CountryCode.Or(""),
			e.Region.Or(""),
			e.City.Or(""),
		}, " "))
		if !containsAllWords(blob, words) {
			continue
		}
		lf := workable.LocationFilter{
			Country: optStr(e.Country),
			Region:  optStr(e.Region),
			City:    optStr(e.City),
		}
		// A display-only entry has nothing the search body can match on.
		if lf.Country.Set || lf.Region.Set || lf.City.Set {
			out = append(out, lf)
		}
	}
	return out
}

func workableSummary(account string, j workable.JobSummary) JobSummary {
	return JobSummary{
		JobID:    j.Shortcode,
		Title:    j.Title,
		Location: workableJobLocation(j.Location, j.Locations),
		PostedAt: parseDateLayouts(j.Published.Or(""), j.Published.Value, time.RFC3339),
		URL:      workableJobURL(account, j.Shortcode),
	}
}

// workableJobLocation joins the primary location with every distinct visible
// secondary entry. Workable's singular `location` is only the primary site;
// multi-site postings put additional cities in `locations[]` (including a
// duplicate of the primary). Hidden secondaries are skipped.
func workableJobLocation(primary workable.OptLocation, secondaries []workable.Location) string {
	var parts []string
	seenKeys := make(map[string]bool)
	seenText := make(map[string]bool)
	add := func(l workable.Location) {
		text := strings.TrimSpace(cmp.Or(
			l.Display.Or(""),
			joinNonEmpty(", ", l.City.Or(""), l.Region.Or(""), l.Country.Or("")),
		))
		key := strings.ToLower(strings.Join([]string{l.Country.Or(""), l.Region.Or(""), l.City.Or("")}, "\x00"))
		if text == "" || seenText[strings.ToLower(text)] ||
			(key != "\x00\x00" && seenKeys[key]) {
			return
		}
		if key != "\x00\x00" {
			seenKeys[key] = true
		}
		seenText[strings.ToLower(text)] = true
		parts = append(parts, text)
	}
	if v, ok := primary.Get(); ok {
		add(v)
	}
	for _, l := range secondaries {
		if !l.Hidden.Or(false) {
			add(l)
		}
	}
	return strings.Join(parts, "; ")
}

// workableJobURL derives the public posting page; no API response field
// carries it.
func workableJobURL(account, shortcode string) string {
	return "https://apply.workable.com/" + url.PathEscape(account) + "/j/" + url.PathEscape(shortcode) + "/"
}

func (a *WorkableAdapter) Filters(ctx context.Context, slug string) (FilterSet, error) {
	facets, err := a.facets(ctx, slug)
	if err != nil {
		return nil, err
	}
	fs := FilterSet{}
	if len(facets.Departments) > 0 {
		names := mapSlice(facets.Departments, func(d workable.FacetDepartment) string { return d.Name })
		slices.Sort(names)
		fs["department"] = names
	}
	if len(facets.Workplaces) > 0 {
		fs["workplace"] = slices.Sorted(slices.Values(facets.Workplaces))
	}
	if len(facets.Worktypes) > 0 {
		fs["worktype"] = slices.Sorted(slices.Values(facets.Worktypes))
	}
	return fs, nil
}

func (a *WorkableAdapter) Detail(ctx context.Context, slug, jobID string) (*JobDetail, error) {
	res, err := a.client.GetJob(ctx, workable.GetJobParams{Account: slug, Shortcode: jobID})
	if err != nil {
		return nil, fmt.Errorf("workable: fetch job %q for %q: %w", jobID, slug, err)
	}
	// The only other GetJobRes variant is the text/plain 404, for an
	// unknown account or shortcode.
	d, ok := res.(*workable.JobDetail)
	if !ok {
		return nil, errJobNotFound("workable", slug, jobID)
	}
	account := slug
	name := slug
	if c, ok := workable.CompaniesByAccount[slug]; ok {
		account = c.Account
		name = c.Name
	}
	return &JobDetail{
		JobID:       cmp.Or(d.Shortcode, jobID),
		Title:       d.Title,
		Company:     name,
		Location:    workableJobLocation(d.Location, d.Locations),
		PostedAt:    parseDateLayouts(d.Published.Or(""), d.Published.Value, time.RFC3339),
		URL:         workableJobURL(account, cmp.Or(d.Shortcode, jobID)),
		Description: workableDescription(d),
	}, nil
}

// workableDescription joins the posting's non-empty HTML body fields as
// titled plain-text blocks. Workable splits the body across three fields;
// many postings keep everything in description and leave the rest empty.
func workableDescription(d *workable.JobDetail) string {
	var parts []string
	for _, s := range [][2]string{
		{"Description", d.Description.Value},
		{"Requirements", d.Requirements.Value},
		{"Benefits", d.Benefits.Value},
	} {
		if s[1] != "" {
			parts = append(parts, s[0]+":\n"+htmlToText(s[1]))
		}
	}
	return strings.Join(parts, "\n\n")
}
