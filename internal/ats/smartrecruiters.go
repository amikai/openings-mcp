package ats

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/amikai/openings-mcp/internal/provider/smartrecruiters"
)

var (
	// smartRecruitersCareersURLRE matches SmartRecruiters career-site URLs and
	// captures the companyIdentifier (first path segment).
	//
	// Examples (hostname + escaped path):
	//   - jobs.smartrecruiters.com/Equinox
	//   - jobs.smartrecruiters.com/Equinox/744000137225639-female-locker-room-associate-houston
	//   - jobs.smartrecruiters.com/SomeUnknownCo
	smartRecruitersCareersURLRE = regexp.MustCompile(`(?i)^jobs\.smartrecruiters\.com/(?P<slug>[^/]+)`)

	// smartRecruitersLocationTypes maps the location_type filter's display
	// values to the API's locationType enum.
	smartRecruitersLocationTypes = []string{"Hybrid", "Onsite", "Remote"}
)

const (
	smartRecruitersCandidatePageSize = 100
	maxSmartRecruitersCandidates     = 2000
)

// SmartRecruitersAdapter serves SmartRecruiters-hosted companies via the
// public Posting API. Structured filters run server-side. Text search uses
// q only to select a bounded candidate set, then applies the unified Query
// and Location semantics locally because SmartRecruiters ORs q terms and
// searches both titles and locations.
type SmartRecruitersAdapter struct {
	metaAdapter
	client *smartrecruiters.Client
}

func NewSmartRecruitersAdapter(baseURL string, hc *http.Client) (*SmartRecruitersAdapter, error) {
	c, err := smartrecruiters.NewClient(baseURL, smartrecruiters.WithClient(hc))
	if err != nil {
		return nil, err
	}
	return &SmartRecruitersAdapter{
		metaAdapter: newRosterMeta("smartrecruiters", smartrecruiters.Companies, smartrecruiters.CompaniesByIdentifier,
			func(c smartrecruiters.RosterCompany) string { return strings.ToLower(c.CompanyIdentifier) },
			func(c smartrecruiters.RosterCompany) string { return c.Name },
			smartrecruiters.RosterCompany.CareersURL, true,
			// ParseCareersURL recognizes jobs.smartrecruiters.com career-site URLs; the
			// first path segment is the companyIdentifier, which alone addresses a
			// company (the API accepts it case-insensitively), so non-roster companies
			// need no special slug form. An unknown identifier cannot be validated —
			// the list endpoint answers HTTP 200 with zero results — so a typo'd URL
			// degrades to an empty search, mirroring the raw API.
			matchURLSlug(smartRecruitersCareersURLRE, true)),
		client: c,
	}, nil
}

func (a *SmartRecruitersAdapter) Search(ctx context.Context, slug string, p SearchParams) (*SearchResult, error) {
	params := smartrecruiters.ListPostingsParams{CompanyIdentifier: slug}
	if err := a.applyFilters(ctx, slug, p.Filters, &params); err != nil {
		return nil, err
	}
	query := strings.TrimSpace(p.Query)
	location := strings.TrimSpace(p.Location)
	if strings.EqualFold(location, "remote") {
		remote := smartrecruiters.ListPostingsLocationTypeItemREMOTE
		if len(params.LocationType) > 0 && !slices.Contains(params.LocationType, remote) {
			return &SearchResult{Page: clampPage(p.Page)}, nil
		}
		params.LocationType = []smartrecruiters.ListPostingsLocationTypeItem{remote}
		location = ""
	}
	// The roster's canonically-cased identifier is used in derived public URLs;
	// non-roster slugs from ParseCareersURL pass through unchanged.
	identifier := cmp.Or(smartrecruiters.CompaniesByIdentifier[slug].CompanyIdentifier, slug)
	// Cheap path when no local text matching is needed: the upstream total and
	// pagination remain exact.
	if query == "" && location == "" {
		page, offset, err := checkPageOffset("smartrecruiters", p.Page)
		if err != nil {
			return nil, err
		}
		params.Limit = smartrecruiters.NewOptInt(pageSize)
		params.Offset = smartrecruiters.NewOptInt(offset)
		rsp, err := a.client.ListPostings(ctx, params)
		if err != nil {
			return nil, fmt.Errorf("smartrecruiters: search %q: %w", slug, err)
		}
		var jobs []JobSummary
		for _, item := range rsp.Content {
			if j, ok := smartRecruitersSummary(identifier, item); ok {
				jobs = append(jobs, j)
			}
		}
		return &SearchResult{
			Jobs:       jobs,
			TotalCount: rsp.TotalFound,
			Page:       page,
			TotalPages: totalPages(rsp.TotalFound),
		}, nil
	}

	// Obtain separate Query and Location candidate pages, keep the smaller set,
	// and apply both constraints locally with searchDump. This preserves AND
	// semantics without dumping boards that can contain tens of thousands of
	// postings.
	listCandidates := func(q string, offset, limit int) (*smartrecruiters.PostingList, error) {
		rp := params
		rp.Q = smartrecruiters.NewOptString(q)
		rp.Offset = smartrecruiters.NewOptInt(offset)
		rp.Limit = smartrecruiters.NewOptInt(limit)
		rsp, err := a.client.ListPostings(ctx, rp)
		if err != nil {
			return nil, fmt.Errorf("smartrecruiters: search %q candidates for %q: %w", slug, q, err)
		}
		return rsp, nil
	}
	seed := cmp.Or(query, location)
	first, err := listCandidates(seed, 0, smartRecruitersCandidatePageSize)
	if err != nil {
		return nil, err
	}
	if query != "" && first.TotalFound > 0 && location != "" && !strings.EqualFold(query, location) {
		locFirst, err := listCandidates(location, 0, smartRecruitersCandidatePageSize)
		if err != nil {
			return nil, err
		}
		if locFirst.TotalFound < first.TotalFound {
			seed = location
			first = locFirst
		}
	}
	if first.TotalFound > maxSmartRecruitersCandidates {
		return nil, fmt.Errorf(
			"smartrecruiters: search is too broad (%d candidates); add a more specific query, location, department, or location_type filter",
			first.TotalFound,
		)
	}
	items := slices.Clone(first.Content)
	for len(items) < first.TotalFound {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("smartrecruiters: collect candidates for %q: %w", slug, err)
		}
		rsp, err := listCandidates(seed, len(items), min(smartRecruitersCandidatePageSize, first.TotalFound-len(items)))
		if err != nil {
			return nil, err
		}
		if len(rsp.Content) == 0 {
			return nil, fmt.Errorf(
				"smartrecruiters: candidate pagination for %q stopped at %d of %d postings",
				slug, len(items), first.TotalFound,
			)
		}
		items = append(items, rsp.Content...)
	}
	var jobs []dumpJob
	for _, it := range items {
		if summary, ok := smartRecruitersSummary(identifier, it); ok {
			released, _ := it.ReleasedDate.Get()
			jobs = append(jobs, dumpJob{
				summary:   summary,
				sortKey:   released,
				locations: summary.Location,
				isRemote:  it.Location.Value.Remote.Or(false),
			})
		}
	}
	return searchDump(jobs, SearchParams{
		Query:    query,
		Location: location,
		Page:     p.Page,
	})
}

func smartRecruitersSummary(identifier string, item smartrecruiters.PostingItem) (JobSummary, bool) {
	id := item.ID.Value
	if id == "" {
		return JobSummary{}, false
	}
	return JobSummary{
		JobID:    id,
		Title:    item.Name.Value,
		Location: item.Location.Value.FullLocation.Value,
		PostedAt: isoDate(item.ReleasedDate.Value),
		// List items carry no postingUrl; slug-less URLs (no title suffix) resolve
		// fine on jobs.smartrecruiters.com.
		URL: "https://jobs.smartrecruiters.com/" + url.PathEscape(identifier) + "/" + url.PathEscape(id),
	}, true
}

// applyFilters maps unified filters onto the list endpoint's query params,
// failing with teaching errors that name the valid alternatives.
func (a *SmartRecruitersAdapter) applyFilters(
	ctx context.Context,
	slug string,
	filters FilterSet,
	params *smartrecruiters.ListPostingsParams,
) error {
	for key, values := range filters {
		switch key {
		case "department":
			catalog, err := a.departmentCatalog(ctx, slug)
			if err != nil {
				return err
			}
			ids := make([]string, 0, len(values))
			seen := make(map[string]bool, len(values))
			for _, v := range values {
				resolved, ok := catalog.idsByLabel[strings.ToLower(strings.TrimSpace(v))]
				if !ok {
					return errFilterValueNotFoundTruncated("department", v, catalog.labels)
				}
				for _, id := range resolved {
					if !seen[id] {
						seen[id] = true
						ids = append(ids, id)
					}
				}
			}
			// Comma-joined ids OR together (verified live against Equinox:
			// 129 + 23 postings filter to 152).
			params.Department = smartrecruiters.NewOptString(strings.Join(ids, ","))
		case "location_type":
			vals, err := resolveEnumFilter(key, values, smartRecruitersLocationTypes)
			if err != nil {
				return err
			}
			params.LocationType = mapSlice(vals, func(s string) smartrecruiters.ListPostingsLocationTypeItem {
				return smartrecruiters.ListPostingsLocationTypeItem(strings.ToUpper(s))
			})
		default:
			return errUnknownFilterKey(key, map[string]bool{"department": true, "location_type": true})
		}
	}
	return nil
}

type smartRecruitersDepartment struct {
	id    string
	label string
}

type smartRecruitersDepartmentCatalog struct {
	idsByLabel map[string][]string
	labels     []string
}

func newSmartRecruitersDepartmentCatalog(deps []smartRecruitersDepartment) smartRecruitersDepartmentCatalog {
	catalog := smartRecruitersDepartmentCatalog{idsByLabel: make(map[string][]string, len(deps))}
	displayByKey := make(map[string]string, len(deps))
	for _, dep := range deps {
		label := strings.TrimSpace(dep.label)
		key := strings.ToLower(label)
		if key == "" || dep.id == "" {
			continue
		}
		if _, ok := displayByKey[key]; !ok {
			displayByKey[key] = label
		}
		catalog.idsByLabel[key] = append(catalog.idsByLabel[key], dep.id)
	}
	for _, label := range displayByKey {
		catalog.labels = append(catalog.labels, label)
	}
	slices.Sort(catalog.labels)
	return catalog
}

func (a *SmartRecruitersAdapter) departmentCatalog(
	ctx context.Context,
	slug string,
) (smartRecruitersDepartmentCatalog, error) {
	rsp, err := a.client.ListDepartments(ctx, smartrecruiters.ListDepartmentsParams{CompanyIdentifier: slug})
	if err != nil {
		return smartRecruitersDepartmentCatalog{}, fmt.Errorf("smartrecruiters: list departments for %q: %w", slug, err)
	}
	deps := make([]smartRecruitersDepartment, 0, len(rsp.Content))
	for _, d := range rsp.Content {
		label := strings.TrimSpace(d.Label.Value)
		if d.Archived.Or(false) || label == "" {
			continue
		}
		// DepartmentId is a string-or-int sum (the API returns both); ids
		// normalize to their decimal string form either way.
		if v, ok := d.ID.Get(); ok {
			if s, ok := v.GetString(); ok && strings.TrimSpace(s) != "" {
				deps = append(deps, smartRecruitersDepartment{id: strings.TrimSpace(s), label: label})
			} else if n, ok := v.GetInt(); ok {
				deps = append(deps, smartRecruitersDepartment{id: strconv.Itoa(n), label: label})
			}
		}
	}
	return newSmartRecruitersDepartmentCatalog(deps), nil
}

func (a *SmartRecruitersAdapter) Filters(ctx context.Context, slug string) (FilterSet, error) {
	catalog, err := a.departmentCatalog(ctx, slug)
	if err != nil {
		return nil, err
	}
	// location_type is a static API enum, not tenant data.
	fs := FilterSet{"location_type": smartRecruitersLocationTypes}
	if len(catalog.labels) > 0 {
		fs["department"] = slices.Clone(catalog.labels)
	}
	return fs, nil
}

func (a *SmartRecruitersAdapter) Detail(ctx context.Context, slug, jobID string) (*JobDetail, error) {
	res, err := a.client.GetPosting(ctx, smartrecruiters.GetPostingParams{CompanyIdentifier: slug, PostingId: jobID})
	if err != nil {
		return nil, fmt.Errorf("smartrecruiters: fetch job %q for %q: %w", jobID, slug, err)
	}
	// The only other GetPostingRes variant is the 404 PostingErrorResponse,
	// for an unknown company or posting id.
	d, ok := res.(*smartrecruiters.Posting)
	if !ok {
		return nil, errJobNotFound("smartrecruiters", slug, jobID)
	}
	c := smartrecruiters.CompaniesByIdentifier[slug]
	identifier := cmp.Or(c.CompanyIdentifier, slug)
	name := cmp.Or(c.Name, slug)
	var descParts []string
	if sections, ok := d.JobAd.Value.Sections.Get(); ok {
		for _, s := range []struct {
			title string
			sec   smartrecruiters.OptJobAdSection
		}{
			{"Company Description", sections.CompanyDescription},
			{"Job Description", sections.JobDescription},
			{"Qualifications", sections.Qualifications},
			{"Additional Information", sections.AdditionalInformation},
		} {
			if sec, ok := s.sec.Get(); ok && sec.Text.Value != "" {
				descParts = append(descParts, cmp.Or(sec.Title.Value, s.title)+":\n"+htmlToText(sec.Text.Value))
			}
		}
	}
	return &JobDetail{
		JobID:    cmp.Or(d.ID.Value, jobID),
		Title:    d.Name.Value,
		Company:  name,
		Location: d.Location.Value.FullLocation.Value,
		PostedAt: isoDate(d.ReleasedDate.Value),
		URL: cmp.Or(
			d.PostingUrl.Value,
			"https://jobs.smartrecruiters.com/"+url.PathEscape(identifier)+"/"+url.PathEscape(jobID),
		),
		Description: strings.Join(descParts, "\n\n"),
	}, nil
}
