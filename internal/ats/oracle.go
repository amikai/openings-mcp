package ats

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/amikai/openings-mcp/internal/provider/oracle"
)

// oracleCareersPathRE matches Candidate Experience paths and captures
// language + public site name. Fixed segments are case-insensitive; the
// site may sit under an optional path prefix.
//
// Examples (URL path):
//   - /hcmUI/CandidateExperience/en/sites/Mayo-US/job/386920
//   - /hcmUI/CandidateExperience/en-US/sites/Acme/jobs
//   - /hcmUI/CandidateExperience/en/sites/Acme/job/123
var oracleCareersPathRE = regexp.MustCompile(
	`(?i)(?:^|/)hcmUI/CandidateExperience/(?P<language>[^/]+)/sites/(?P<site>[^/]+)(?:/|$)`,
)

// OracleAdapter serves Oracle Recruiting Cloud Candidate Experience sites.
// Curated companies use host/site_number roster slugs. Careers URLs outside
// the roster remain usable as self-describing slugs; the adapter discovers
// their internal site number from the public careers page before each call.
type OracleAdapter struct {
	metaAdapter
	hc           *http.Client
	baseURL      func(oracle.Company) string
	discoverSite func(context.Context, string, *http.Client) (oracle.Site, error)
}

func NewOracleAdapter(hc *http.Client) *OracleAdapter {
	return &OracleAdapter{
		metaAdapter: newRosterMeta("oracle", oracle.Companies, oracle.CompaniesByKey,
			oracleCompanySlug,
			func(c oracle.Company) string { return c.Name },
			oracle.Company.CareersURL, false,
			// ParseCareersURL recognizes Oracle Candidate Experience job-search and
			// posting URLs. Curated sites fold back to their roster slug; uncurated sites
			// get a canonical careers URL carrying the host, language, and public site.
			func(u *url.URL) (string, bool) {
				host, site, canonical, ok := parseOracleCareersURL(u)
				if !ok {
					return "", false
				}
				if company, ok := oracleCompanyByCareersSite(host, site); ok {
					return oracleCompanySlug(company), true
				}
				return canonical, true
			}),
		hc:           hc,
		baseURL:      oracle.Company.APIBaseURL,
		discoverSite: oracle.DiscoverSite,
	}
}

func (a *OracleAdapter) Search(ctx context.Context, slug string, p SearchParams) (*SearchResult, error) {
	_, client, err := a.client(ctx, slug)
	if err != nil {
		return nil, err
	}
	page, offset, err := checkPageOffset("oracle", p.Page)
	if err != nil {
		return nil, err
	}
	filters := make(map[oracle.Facet][]string)
	location := strings.TrimSpace(p.Location)
	if location != "" || len(p.Filters) > 0 {
		res, err := client.Search(ctx, oracle.SearchRequest{Limit: 1, Facets: oracle.AllFacets()})
		if err != nil {
			return nil, fmt.Errorf("oracle: facets %q: %w", slug, err)
		}
		filters, err = resolveOracleFilters(res.Facets, location, p.Filters)
		if err != nil {
			return nil, err
		}
	}
	res, err := client.Search(ctx, oracle.SearchRequest{
		Keyword: strings.TrimSpace(p.Query),
		Limit:   pageSize,
		Offset:  offset,
		Filters: filters,
	})
	if err != nil {
		return nil, fmt.Errorf("oracle: search %q: %w", slug, err)
	}
	var jobs []JobSummary
	for _, job := range res.Jobs {
		if job.ID != "" {
			jobs = append(jobs, JobSummary{
				JobID:    job.ID,
				Title:    job.Title,
				Location: oracleLocation(job.PrimaryLocation, job.SecondaryLocations),
				PostedAt: isoDate(job.PostedAt),
				URL:      job.URL,
			})
		}
	}
	return &SearchResult{
		Jobs:       jobs,
		TotalCount: res.Total,
		Page:       page,
		TotalPages: totalPages(res.Total),
	}, nil
}

func (a *OracleAdapter) Filters(ctx context.Context, slug string) (FilterSet, error) {
	_, client, err := a.client(ctx, slug)
	if err != nil {
		return nil, err
	}
	res, err := client.Search(ctx, oracle.SearchRequest{Limit: 1, Facets: oracle.AllFacets()})
	if err != nil {
		return nil, fmt.Errorf("oracle: facets %q: %w", slug, err)
	}
	return mapToFilterSet(res.Facets,
		func(f oracle.Facet) string { return string(f) },
		func(o oracle.FacetOption) string { return strings.TrimSpace(o.Name) }), nil
}

func (a *OracleAdapter) Detail(ctx context.Context, slug, jobID string) (*JobDetail, error) {
	name, client, err := a.client(ctx, slug)
	if err != nil {
		return nil, err
	}
	job, err := client.Detail(ctx, jobID)
	if errors.Is(err, oracle.ErrJobNotFound) {
		return nil, errJobNotFound("oracle", slug, jobID)
	}
	if err != nil {
		return nil, fmt.Errorf("oracle: fetch job %q for %q: %w", jobID, slug, err)
	}
	return &JobDetail{
		JobID:       cmp.Or(job.ID, jobID),
		Title:       job.Title,
		Company:     name,
		Location:    oracleLocation(job.PrimaryLocation, job.SecondaryLocations),
		PostedAt:    isoDate(job.PostedAt),
		URL:         job.URL,
		Description: oracleDescription(job),
	}, nil
}

func oracleDescription(job *oracle.Job) string {
	var descParts []string
	for _, s := range [][2]string{
		{"", job.DescriptionHTML},
		{"Responsibilities", job.ResponsibilitiesHTML},
		{"Qualifications", job.QualificationsHTML},
		{"About the organization", job.CorporateDescriptionHTML},
	} {
		if content := strings.TrimSpace(htmlToText(strings.TrimSpace(s[1]))); content != "" {
			if s[0] != "" {
				content = s[0] + "\n" + content
			}
			descParts = append(descParts, content)
		}
	}
	return strings.Join(descParts, "\n\n")
}

func (a *OracleAdapter) client(ctx context.Context, slug string) (string, *oracle.SiteClient, error) {
	siteFor := func(c oracle.Company) oracle.Site {
		return oracle.Site{
			CareersURL: c.CareersURL(),
			APIBaseURL: a.baseURL(c),
			Site:       c.Site,
			SiteNumber: c.SiteNumber,
			Language:   "en",
		}
	}
	var name string
	var site oracle.Site
	if c, ok := oracle.CompaniesByKey[slug]; ok {
		name = c.Name
		site = siteFor(c)
	} else {
		u, ok := parseCareersInput(slug)
		if !ok {
			return "", nil, fmt.Errorf("oracle: unknown company %q; pass a roster slug or an Oracle Candidate Experience careers URL", slug)
		}
		host, publicSite, canonical, ok := parseOracleCareersURL(u)
		if !ok {
			return "", nil, fmt.Errorf("oracle: invalid careers URL %q; pass an *.oraclecloud.com Candidate Experience URL", slug)
		}
		if c, ok := oracleCompanyByCareersSite(host, publicSite); ok {
			name = c.Name
			site = siteFor(c)
		} else {
			var err error
			site, err = a.discoverSite(ctx, canonical, a.hc)
			if err != nil {
				return "", nil, fmt.Errorf("oracle: discover careers site %q: %w", canonical, err)
			}
			name = site.Site
		}
	}
	client, err := oracle.NewSiteClient(site, a.hc)
	if err != nil {
		return "", nil, fmt.Errorf("oracle: create client for %q: %w", slug, err)
	}
	return name, client, nil
}

func resolveOracleFilters(
	facets map[oracle.Facet][]oracle.FacetOption,
	location string,
	filters FilterSet,
) (map[oracle.Facet][]string, error) {
	resolved := make(map[oracle.Facet][]string, len(filters)+1)
	valid := make(map[string]bool)
	for _, facet := range oracle.AllFacets() {
		valid[string(facet)] = true
	}
	for key, values := range filters {
		facet, err := oracle.ParseFacet(key)
		if err != nil {
			return nil, errUnknownFilterKey(key, valid)
		}
		var opts []oracle.FacetOption
		for _, o := range facets[facet] {
			if strings.TrimSpace(o.ID) != "" {
				opts = append(opts, o)
			}
		}
		ids, err := resolveFilterItems(string(facet), values, opts,
			func(o oracle.FacetOption) string { return strings.TrimSpace(o.Name) },
			func(o oracle.FacetOption, in string) bool {
				return strings.EqualFold(strings.TrimSpace(o.Name), strings.TrimSpace(in))
			},
			func(o oracle.FacetOption) string { return strings.TrimSpace(o.ID) },
			false)
		if err != nil {
			return nil, err
		}
		resolved[facet] = ids
	}
	if location == "" {
		return resolved, nil
	}
	locationFacet := oracle.FacetLocation
	if strings.EqualFold(location, "remote") {
		locationFacet = oracle.FacetWorkplaceType
	}
	if _, exists := resolved[locationFacet]; exists {
		return nil, fmt.Errorf(
			"location %q uses the %q facet, which is also set in filters; pass the criteria only once",
			location, locationFacet,
		)
	}
	needle := strings.ToLower(strings.TrimSpace(location))
	var ids []string
	for _, o := range facets[locationFacet] {
		id := strings.TrimSpace(o.ID)
		nameMatches := strings.Contains(strings.ToLower(strings.TrimSpace(o.Name)), needle)
		remoteMatches := needle == "remote" && strings.EqualFold(id, "ORA_REMOTE")
		if id != "" && (nameMatches || remoteMatches) && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil, fmt.Errorf("no Oracle %s matching %q; list the company's filters to see available values", locationFacet, location)
	}
	resolved[locationFacet] = ids
	return resolved, nil
}

func oracleCompanySlug(c oracle.Company) string { return strings.ToLower(c.Host) + "/" + c.SiteNumber }

func oracleCompanyByCareersSite(host, site string) (oracle.Company, bool) {
	for _, company := range oracle.Companies {
		if strings.EqualFold(company.Host, host) && strings.EqualFold(company.Site, site) {
			return company, true
		}
	}
	return oracle.Company{}, false
}

func parseOracleCareersURL(u *url.URL) (host, site, canonical string, ok bool) {
	host = strings.ToLower(u.Hostname())
	if !strings.HasSuffix(host, ".oraclecloud.com") || !strings.Contains(host, ".fa.") ||
		u.Port() != "" || u.User != nil {
		return "", "", "", false
	}
	m := oracleCareersPathRE.FindStringSubmatch(u.Path)
	if m == nil {
		return "", "", "", false
	}
	language := strings.TrimSpace(namedGroup(oracleCareersPathRE, m, "language"))
	site = strings.TrimSpace(namedGroup(oracleCareersPathRE, m, "site"))
	if language == "" || site == "" {
		return "", "", "", false
	}
	canonical = (&url.URL{
		Scheme: "https",
		Host:   host,
		Path:   fmt.Sprintf("/hcmUI/CandidateExperience/%s/sites/%s/jobs", language, site),
	}).String()
	return host, site, canonical, true
}

func oracleLocation(primary string, secondary []string) string {
	locations := appendDistinct(nil, primary)
	for _, loc := range secondary {
		locations = appendDistinct(locations, loc)
	}
	return strings.Join(locations, "; ")
}
