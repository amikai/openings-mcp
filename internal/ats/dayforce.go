package ats

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/sync/errgroup"

	"github.com/amikai/openings-mcp/internal/provider/dayforce"
)

var (
	// dayforceCultureRE matches one culture segment, e.g. "en-US".
	dayforceCultureRE = regexp.MustCompile(`(?i)^[a-z]{2}-[a-z]{2}$`)

	// dayforceFilterKeys names every key [DayforceAdapter.Search] accepts via
	// SearchParams.Filters. department, pay_class, and pay_type resolve
	// against the board's posting-attribute catalog; travel_required is a
	// static true/false dimension advertised by [DayforceAdapter.Filters].
	dayforceFilterKeys = map[string]bool{
		"department":      true,
		"pay_class":       true,
		"pay_type":        true,
		"travel_required": true,
	}

	// dayforceBoardURLRE matches the current jobs.dayforcehcm.com board URL
	// shape, with or without a culture segment and with or without a trailing
	// posting id. ns is deliberately unconstrained beyond "no slash", so an
	// unmatched-length path (e.g. the API's own /api/geo/... routes, which are
	// four or more segments deep) fails the trailing `$` anchor rather than
	// needing an explicit exclusion list.
	//
	// Examples (hostname + escaped path):
	//   - jobs.dayforcehcm.com/en-US/pca/CANDIDATEPORTAL
	//   - jobs.dayforcehcm.com/en-US/pca/CANDIDATEPORTAL/jobs/62374
	//   - jobs.dayforcehcm.com/unknown/CANDIDATEPORTAL (locale-less form)
	dayforceBoardURLRE = regexp.MustCompile(
		`(?i)^jobs\.dayforcehcm\.com/(?:(?P<culture>[a-z]{2}-[a-z]{2})/)?(?P<ns>[^/]+)/(?P<xref>[^/]+)(?:/jobs/[^/]+)?/?$`,
	)

	// dayforceLegacyURLRE matches the legacy per-tenant host and the
	// www.mydayforce.com host that redirects to it. The board segment is
	// optional; a bare .../CandidatePortal/{culture}/{ns} addresses the
	// default CANDIDATEPORTAL board.
	//
	// Examples (hostname + escaped path):
	//   - us1234.dayforcehcm.com/CandidatePortal/en-US/pca
	//   - us1234.dayforcehcm.com/CandidatePortal/en-US/mydayforce/Site/alljobs
	//   - www.mydayforce.com/CandidatePortal/en-US/pca
	dayforceLegacyURLRE = regexp.MustCompile(
		`(?i)^(?:us\d+\.dayforcehcm\.com|www\.mydayforce\.com)/CandidatePortal/(?P<culture>[a-z]{2}-[a-z]{2})/(?P<ns>[^/]+?)(?:/Site/(?P<xref>[^/]+))?/?$`,
	)

	// dayforceReservedFirstSegments are jobs.dayforcehcm.com path prefixes that
	// must never be mistaken for a tenant namespace, kept as an explicit
	// defense-in-depth check alongside dayforceBoardURLRE's anchoring (every
	// real route under these prefixes is deeper than the two segments the
	// regex allows, but a future shallow route should still not resolve).
	dayforceReservedFirstSegments = map[string]bool{"api": true, "_next": true, "profile": true}
)

const (
	// dayforceJobsHost is the public candidate portal origin every rendered
	// URL uses, independent of the API base URL the client was constructed
	// with (tests point the client at a mock server but still render the real
	// public host, matching smartrecruiters.RosterCompany.CareersURL).
	dayforceJobsHost = "https://jobs.dayforcehcm.com"
	// dayforcePageSize is the live API's fixed, non-negotiable search page
	// size (verified live — see internal/provider/dayforce openapi.yaml).
	// Search remaps it onto the unified ats.pageSize the way iCIMS does.
	dayforcePageSize = 25
	// dayforceDefaultCulture is the default for locale-less board URLs and slugs.
	dayforceDefaultCulture = "en-US"
	// dayforceDefaultBoardCode is the default job board code most tenants
	// serve, and the fallback when a legacy-host URL omits the board segment.
	dayforceDefaultBoardCode = "CANDIDATEPORTAL"
	// dayforceDefaultDistance is the search radius (miles) applied whenever a
	// location string is supplied, matching the value observed in every live
	// capture that combined locationString with a distance.
	dayforceDefaultDistance = 50
)

// DayforceAdapter serves Dayforce (Ceridian) candidate portal boards.
// Search, its filter catalogs, and job detail are all server-side JSON
// behind a next-auth CSRF pre-flight (see dayforce.BoardClient); only the
// board's public identity page is HTML. Roster slugs are tenant
// namespaces, suffixed with the job board code for a non-default board
// (see dayforce.Company.Slug); ParseCareersURL mints a canonical slug for
// non-roster boards. jobBoardId is resolved lazily via SiteInfo on the
// paths that need it (Filters, Detail, filtered Search).
type DayforceAdapter struct {
	metaAdapter
	client   *dayforce.BoardClient
	boardIDs sync.Map // ns/xref/culture → jobBoardId
}

// NewDayforceAdapter creates a Dayforce ATS adapter. baseURL is the
// candidate portal API origin (production: dayforceJobsHost); tests point
// it at a mock server.
func NewDayforceAdapter(baseURL string, hc *http.Client) (*DayforceAdapter, error) {
	client, err := dayforce.NewBoardClient(baseURL, hc)
	if err != nil {
		return nil, fmt.Errorf("create dayforce board client: %w", err)
	}
	return &DayforceAdapter{
		metaAdapter: newRosterMeta("dayforce", dayforce.Companies, dayforce.CompaniesBySlug,
			func(c dayforce.Company) string { return strings.ToLower(c.Slug()) },
			func(c dayforce.Company) string { return c.Name },
			dayforceBoardURL, true, parseDayforceURLToSlug),
		client: client,
	}, nil
}

// parseDayforceURLToSlug implements ParseCareersURL. It accepts current
// jobs.dayforcehcm.com board or job URLs and legacy <region>.dayforcehcm.com
// CandidatePortal URLs.
//
// Search has two entry points that cannot share one slug shape. A curated
// row keeps namespace, board, and culture in YAML, so its Search key is the
// short [dayforce.Company.Slug] (usually just the namespace). A careers URL
// for a board that is not in the roster has nowhere else to put those three
// fields, so this method mints "ns/board" and appends "/culture" only when
// culture is not en-US — [DayforceAdapter.resolveSlug] splits that form back
// apart. Roster matching is the namespace+board fields, not slug strings: a
// hit returns Company.Slug() (e.g. "pca"); "pca" and "pca/candidateportal"
// are never compared to each other.
//
// Examples:
//   - https://jobs.dayforcehcm.com/en-US/pca/CANDIDATEPORTAL/jobs/62374
//     returns ("pca", true)
//   - https://jobs.dayforcehcm.com/en-US/pca/ENGINEERING
//     returns ("pca/engineering", true)
//   - https://jobs.dayforcehcm.com/fr-CA/unknown/CANDIDATEPORTAL
//     returns ("unknown/candidateportal/fr-CA", true)
//   - https://us1234.dayforcehcm.com/CandidatePortal/en-US/mydayforce/Site/alljobs
//     returns ("mydayforce/alljobs", true)
//
// Non-Dayforce, API, asset, and incomplete board URLs return ("", false).
func parseDayforceURLToSlug(u *url.URL) (string, bool) {
	subject := strings.ToLower(u.Hostname()) + u.EscapedPath()
	var ns, xref, culture string
	if m := dayforceBoardURLRE.FindStringSubmatch(subject); m != nil {
		ns = namedGroup(dayforceBoardURLRE, m, "ns")
		xref = namedGroup(dayforceBoardURLRE, m, "xref")
		culture = namedGroup(dayforceBoardURLRE, m, "culture")
		// A two-segment path is ambiguous: the optional culture group
		// backtracks into ns, so /en-US/pca parses as ns "en-US". A
		// culture-shaped namespace is far less likely than a truncated board
		// URL, so reject rather than mint a slug that can only 404.
		truncated := culture == "" && dayforceCultureRE.MatchString(ns)
		if dayforceReservedFirstSegments[strings.ToLower(ns)] || truncated || ns == "" || xref == "" {
			return "", false
		}
	} else if m := dayforceLegacyURLRE.FindStringSubmatch(subject); m != nil {
		ns = namedGroup(dayforceLegacyURLRE, m, "ns")
		xref = cmp.Or(namedGroup(dayforceLegacyURLRE, m, "xref"), dayforceDefaultBoardCode)
		culture = namedGroup(dayforceLegacyURLRE, m, "culture")
		if ns == "" {
			return "", false
		}
	} else {
		return "", false
	}
	if d, err := url.PathUnescape(ns); err == nil {
		ns = d
	}
	if d, err := url.PathUnescape(xref); err == nil {
		xref = d
	}
	culture = canonicalDayforceCulture(culture)
	for _, c := range dayforce.Companies {
		if strings.EqualFold(c.Namespace, ns) && strings.EqualFold(c.JobBoardCode, xref) {
			return strings.ToLower(c.Slug()), true
		}
	}
	slug := strings.ToLower(ns) + "/" + strings.ToLower(xref)
	if culture != "" && culture != dayforceDefaultCulture {
		slug += "/" + culture
	}
	return slug, true
}

func canonicalDayforceCulture(culture string) string {
	if !dayforceCultureRE.MatchString(culture) {
		return ""
	}
	parts := strings.SplitN(culture, "-", 2)
	return strings.ToLower(parts[0]) + "-" + strings.ToUpper(parts[1])
}

func dayforceBoardURL(c dayforce.Company) string {
	return fmt.Sprintf("%s/%s/%s/%s", dayforceJobsHost, c.Culture(), c.Namespace, c.JobBoardCode)
}

// resolveSlug maps a slug to its board and display name. A roster slug
// (from [dayforce.Company.Slug]) hits CompaniesBySlug and uses that YAML
// row. Anything else that contains "/" is the form
// [DayforceAdapter.ParseCareersURL] mints for an unlisted URL — split into
// namespace, board, and optional culture; there is no second YAML lookup.
// Non-roster rows leave JobBoardID unset; [DayforceAdapter.jobBoardID]
// fills it from a memoized SiteInfo on the paths that need it.
func (a *DayforceAdapter) resolveSlug(slug string) (string, dayforce.Company, error) {
	if c, ok := dayforce.CompaniesBySlug[strings.ToLower(slug)]; ok {
		return c.Name, c, nil
	}
	parts := strings.Split(slug, "/")
	culture := dayforceDefaultCulture
	if len(parts) == 3 {
		culture = canonicalDayforceCulture(parts[2])
	}
	if len(parts) < 2 || len(parts) > 3 || parts[0] == "" || parts[1] == "" || culture == "" {
		return "", dayforce.Company{}, fmt.Errorf(
			"dayforce: unknown company %q; pass a roster slug or a jobs.dayforcehcm.com board URL", slug,
		)
	}
	return parts[0], dayforce.Company{
		Name:         parts[0],
		Namespace:    parts[0],
		JobBoardCode: parts[1],
		CultureCode:  culture,
	}, nil
}

// jobBoardID returns board.JobBoardID, filling it from a memoized SiteInfo
// fetch for non-roster boards whose public URL never carries the id.
func (a *DayforceAdapter) jobBoardID(ctx context.Context, board *dayforce.Company) (int, error) {
	if board.JobBoardID > 0 {
		return board.JobBoardID, nil
	}
	key := board.Namespace + "/" + board.JobBoardCode + "/" + board.Culture()
	if v, ok := a.boardIDs.Load(key); ok {
		board.JobBoardID = v.(int)
		return board.JobBoardID, nil
	}
	info, err := a.client.SiteInfo(ctx, board.Namespace, board.JobBoardCode, board.Culture())
	if err != nil {
		return 0, fmt.Errorf("dayforce: resolve board %s/%s: %w", board.Namespace, board.JobBoardCode, err)
	}
	a.boardIDs.Store(key, info.JobBoardId)
	board.JobBoardID = info.JobBoardId
	return info.JobBoardId, nil
}

func (a *DayforceAdapter) Search(ctx context.Context, slug string, p SearchParams) (*SearchResult, error) {
	_, board, err := a.resolveSlug(slug)
	if err != nil {
		return nil, err
	}
	page, start, err := checkPageOffset("dayforce", p.Page)
	if err != nil {
		return nil, err
	}
	req := dayforce.SearchRequest{
		ClientNamespace: board.Namespace,
		JobBoardCode:    board.JobBoardCode,
		CultureCode:     board.Culture(),
	}
	if p.Query != "" {
		req.SearchText = dayforce.NewOptString(p.Query)
	}
	location := strings.TrimSpace(p.Location)
	remoteOnly := strings.EqualFold(location, "remote")
	if location != "" && !remoteOnly {
		req.LocationString = dayforce.NewOptString(location)
		req.Distance = dayforce.NewOptFloat64(dayforceDefaultDistance)
		// distanceUnit 0 is miles — the value the portal's own search body
		// sends alongside distance (see the plan doc's captured payload).
		req.DistanceUnit = dayforce.NewOptInt(0)
	}
	if err := a.applySearchFilters(ctx, &board, &req, p.Filters); err != nil {
		return nil, err
	}
	searchPage := func(paginationStart int) (*dayforce.SearchResponse, error) {
		req.PaginationStart = dayforce.NewOptInt(paginationStart)
		res, err := a.client.Search(ctx, req)
		if err != nil {
			return nil, fmt.Errorf("dayforce: search %q: %w", slug, err)
		}
		return res, nil
	}
	// A non-roster board's culture is assumed, and an unsupported culture
	// returns 200/maxCount 0 rather than an error — so a board that reports
	// no jobs at all is the one place worth paying for SiteInfo, which 404s
	// on a culture the board does not serve. A page merely past the end of a
	// non-empty board needs no probe.
	ensureBoard := func(maxCount int) error {
		if maxCount == 0 && board.JobBoardID == 0 {
			_, err := a.jobBoardID(ctx, &board)
			return err
		}
		return nil
	}
	// searchRemote walks upstream pages and keeps hasVirtualLocation rows.
	// Dayforce has no virtual-work search field; sending locationString
	// "remote" geocodes to a 50-mile radius and returns zero jobs.
	if remoteOnly {
		res, err := searchPage(0)
		if err != nil {
			return nil, err
		}
		if err := ensureBoard(res.MaxCount); err != nil {
			return nil, err
		}
		var matched []dayforce.SearchPosting
		for offset := 0; res.MaxCount > 0; offset += dayforcePageSize {
			for _, p := range res.JobPostings {
				if p.HasVirtualLocation {
					matched = append(matched, p)
				}
			}
			if offset+dayforcePageSize >= res.MaxCount {
				break
			}
			if res, err = searchPage(offset + dayforcePageSize); err != nil {
				return nil, err
			}
		}
		if start >= len(matched) {
			return &SearchResult{
				Jobs:       []JobSummary{},
				TotalCount: len(matched),
				Page:       page,
				TotalPages: totalPages(len(matched)),
			}, nil
		}
		end := min(start+pageSize, len(matched))
		return &SearchResult{
			Jobs:       dayforceSummaries(matched[start:end], board),
			TotalCount: len(matched),
			Page:       page,
			TotalPages: totalPages(len(matched)),
		}, nil
	}
	correctPr, offsetInPage := start/dayforcePageSize, start%dayforcePageSize
	first, err := searchPage(correctPr * dayforcePageSize)
	if err != nil {
		return nil, err
	}
	if start >= first.MaxCount {
		if err := ensureBoard(first.MaxCount); err != nil {
			return nil, err
		}
		return &SearchResult{
			Jobs:       []JobSummary{},
			TotalCount: first.MaxCount,
			Page:       page,
			TotalPages: totalPages(first.MaxCount),
		}, nil
	}
	selected, err := stitchOffsetPages(
		first.JobPostings, offsetInPage, correctPr, dayforcePageSize, first.MaxCount,
		func(pg int) ([]dayforce.SearchPosting, error) {
			more, err := searchPage(pg * dayforcePageSize)
			if err != nil {
				return nil, err
			}
			return more.JobPostings, nil
		},
	)
	if err != nil {
		return nil, err
	}
	return &SearchResult{
		Jobs:       dayforceSummaries(selected, board),
		TotalCount: first.MaxCount,
		Page:       page,
		TotalPages: totalPages(first.MaxCount),
	}, nil
}

// applySearchFilters resolves the unified filter set onto req's typed
// fields. department/pay_class/pay_type each take exactly one value —
// Dayforce's search body has one int slot per dimension, with no way to OR
// several ids in one request — so more than one value for a key is a
// teaching error rather than a silently-dropped dimension.
func (a *DayforceAdapter) applySearchFilters(
	ctx context.Context,
	board *dayforce.Company,
	req *dayforce.SearchRequest,
	filters FilterSet,
) error {
	attrMap := map[string]struct {
		fetch func(context.Context, string, int, string) (*dayforce.PostingAttributeList, error)
		dst   *dayforce.OptInt
	}{
		"department": {a.client.Departments, &req.DepartmentId},
		"pay_class":  {a.client.PayClasses, &req.PayClass},
		"pay_type":   {a.client.PayTypes, &req.PayType},
	}
	for key, values := range filters {
		if len(values) != 1 {
			return fmt.Errorf("dayforce: filter %q takes exactly one value, got %d", key, len(values))
		}
		value := values[0]
		if spec, ok := attrMap[key]; ok {
			if _, err := a.jobBoardID(ctx, board); err != nil {
				return err
			}
			list, err := spec.fetch(ctx, board.Namespace, board.JobBoardID, board.Culture())
			if err != nil {
				return fmt.Errorf("dayforce: fetch %s attributes: %w", key, err)
			}
			idInput, convErr := strconv.Atoi(value)
			ids, err := resolveFilterItems(key, values, list.PostingAttributesAttributesList,
				func(attr dayforce.PostingAttribute) string { return attr.AttributeValue },
				func(attr dayforce.PostingAttribute, _ string) bool {
					return convErr == nil && attr.AttributeId == idInput
				},
				func(attr dayforce.PostingAttribute) int { return attr.AttributeId }, true)
			if err != nil {
				return err
			}
			*spec.dst = dayforce.NewOptInt(ids[0])
			continue
		}
		if key == "travel_required" {
			b, err := strconv.ParseBool(value)
			if err != nil {
				return fmt.Errorf(`filter value %q not found for %q; available: "true", "false"`, value, key)
			}
			req.TravelRequired = dayforce.NewOptBool(b)
			continue
		}
		return errUnknownFilterKey(key, dayforceFilterKeys)
	}
	return nil
}

func dayforceSummaries(postings []dayforce.SearchPosting, board dayforce.Company) []JobSummary {
	boardURL := dayforceBoardURL(board)
	return mapSlice(postings, func(p dayforce.SearchPosting) JobSummary {
		return JobSummary{
			JobID: strconv.Itoa(p.JobPostingId),
			Title: p.JobTitle,
			Location: dayforceLocation(p.PostingLocations, func(l dayforce.SearchPostingLocation) string {
				return l.FormattedAddress
			}, p.HasVirtualLocation),
			PostedAt: isoDate(p.PostingStartTimestampUTC),
			URL:      fmt.Sprintf("%s/jobs/%d", boardURL, p.JobPostingId),
		}
	})
}

func dayforceLocation[T any](locations []T, addr func(T) string, hasVirtual bool) string {
	var addrs []string
	for _, l := range locations {
		if a := addr(l); a != "" {
			addrs = append(addrs, a)
		}
	}
	base := strings.Join(addrs, "; ")
	if !hasVirtual {
		return base
	}
	return joinNonEmpty(" · ", "Remote", base)
}

func (a *DayforceAdapter) Filters(ctx context.Context, slug string) (FilterSet, error) {
	_, board, err := a.resolveSlug(slug)
	if err != nil {
		return nil, err
	}
	if _, err := a.jobBoardID(ctx, &board); err != nil {
		return nil, err
	}
	var departments, payClasses, payTypes *dayforce.PostingAttributeList
	g, gCtx := errgroup.WithContext(ctx)
	for _, call := range []struct {
		dst   **dayforce.PostingAttributeList
		fetch func(context.Context, string, int, string) (*dayforce.PostingAttributeList, error)
	}{
		{&departments, a.client.Departments},
		{&payClasses, a.client.PayClasses},
		{&payTypes, a.client.PayTypes},
	} {
		g.Go(func() error {
			res, err := call.fetch(gCtx, board.Namespace, board.JobBoardID, board.Culture())
			*call.dst = res
			return err
		})
	}
	if err := g.Wait(); err != nil {
		return nil, fmt.Errorf("dayforce: filters %q: %w", slug, err)
	}
	attrLabels := func(l *dayforce.PostingAttributeList) []string {
		return mapSlice(l.PostingAttributesAttributesList, func(a dayforce.PostingAttribute) string {
			return a.AttributeValue
		})
	}
	return FilterSet{
		"department":      attrLabels(departments),
		"pay_class":       attrLabels(payClasses),
		"pay_type":        attrLabels(payTypes),
		"travel_required": []string{"true", "false"},
	}, nil
}

func (a *DayforceAdapter) Detail(ctx context.Context, slug, jobID string) (*JobDetail, error) {
	name, board, err := a.resolveSlug(slug)
	if err != nil {
		return nil, err
	}
	id, convErr := strconv.Atoi(jobID)
	if convErr != nil {
		return nil, fmt.Errorf("dayforce: job id %q must be numeric; pass a job_id exactly as returned by the job search", jobID)
	}
	if _, err := a.jobBoardID(ctx, &board); err != nil {
		return nil, err
	}
	d, err := a.client.Job(ctx, board.Namespace, board.Culture(), board.JobBoardID, id)
	if err != nil {
		if errors.Is(err, dayforce.ErrJobNotFound) {
			return nil, errJobNotFound("dayforce", slug, jobID)
		}
		return nil, fmt.Errorf("dayforce: fetch job %q for %q: %w", jobID, slug, err)
	}
	return &JobDetail{
		JobID:   strconv.Itoa(d.JobPostingId),
		Title:   d.JobTitle,
		Company: name,
		Location: dayforceLocation(d.PostingLocations, func(l dayforce.DetailPostingLocation) string {
			return l.FormattedAddress
		}, d.HasVirtualLocation),
		PostedAt: isoDate(d.PostingStartTimestampUTC),
		URL:      fmt.Sprintf("%s/jobs/%d", dayforceBoardURL(board), d.JobPostingId),
		Description: joinNonEmpty("\n\n",
			htmlToText(d.JobPostingContent.JobDescriptionHeader.Or("")),
			htmlToText(d.JobPostingContent.JobDescription.Or("")),
			htmlToText(d.JobPostingContent.JobDescriptionFooter.Or(""))),
	}, nil
}
