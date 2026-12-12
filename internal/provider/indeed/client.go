// Package indeed provides a client for Indeed's country-scoped job APIs.
package indeed

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/Khan/genqlient/graphql"
)

const (
	// DefaultCountryName is used when a caller doesn't specify one.
	DefaultCountryName = "taiwan"

	// Job type filter keys (the "attributes" composite filter's keyword keys),
	// ported from python-jobspy's job_type_key_mapping.
	JobTypeFullTime   = "CF3CP"
	JobTypePartTime   = "75GKK"
	JobTypeContract   = "NJXCK"
	JobTypeInternship = "VDTG7"

	// remoteAttributeKey is the composite filter's keyword key for "Remote"
	// (jobspy's is_remote branch), applied alongside JobType* when Remote is set.
	remoteAttributeKey = "DSQF7"

	// mobileAppKey is baked into the official Indeed mobile app's binary, not a
	// per-caller secret: it identifies "a request from the Indeed app," the same
	// way a Google Maps or Firebase client key does, and is recoverable by
	// anyone who decompiles the app or inspects its traffic — which is how
	// python-jobspy's constant.py (and this client) got it. See API.md's
	// Key Behaviors for why this is not a value to invent or rotate yourself.
	mobileAppKey = "161092c2017b5bbab13edb12461a62d5a833871e7cad6d9d475304573de67ac8"

	userAgent = "Mozilla/5.0 (iPhone; CPU iPhone OS 16_6_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Mobile/15E148 Indeed App 193.1"
	appInfo   = "appv=193.1; appid=com.indeed.jobsearch; osv=16.6.1; os=ios; dtype=phone"
)

// JobTypeIDs maps a human label to its JobsRequest.JobType value.
var JobTypeIDs = map[string]string{
	"Full-time":  JobTypeFullTime,
	"Part-time":  JobTypePartTime,
	"Contract":   JobTypeContract,
	"Internship": JobTypeInternship,
}

// employmentTypeAttrKeys is the subset of Indeed attribute keys that mean
// employment type. The attributes array also carries skills, benefits,
// credentials, and other metadata; those must not land in JobTypes. Beyond the
// JobType* search keys, the extra keys were observed live on the attributes
// array (not used as search filters, only for result parsing).
var employmentTypeAttrKeys = map[string]bool{
	JobTypeFullTime:   true,
	JobTypePartTime:   true,
	JobTypeContract:   true,
	JobTypeInternship: true,
	"5QWDV":           true, // permanent
	"4HKF7":           true, // temporary
	"9SYVT":           true, // seasonal
	"ZG59D":           true, // freelance
	"CPAHG":           true, // apprenticeship
	"UXQZ8":           true, // volunteer
}

// countryCodes is ported from python-jobspy's Country enum (jobspy/model.py),
// keyed by lowercase common name and trimmed to the indeed-co API code. Only
// countries that map to a real Indeed site. Entries accepted by python-jobspy
// but rejected live with BAD_USER_INPUT ("does not correspond to a valid
// Indeed site") are omitted: Bangladesh, Bulgaria, Croatia, Cyprus, Estonia,
// Latvia, Lithuania, Malta, Slovakia, Slovenia.
var countryCodes = map[string]string{
	"argentina":            "AR",
	"australia":            "AU",
	"austria":              "AT",
	"bahrain":              "BH",
	"belgium":              "BE",
	"brazil":               "BR",
	"canada":               "CA",
	"chile":                "CL",
	"china":                "CN",
	"colombia":             "CO",
	"costa rica":           "CR",
	"czech republic":       "CZ",
	"czechia":              "CZ",
	"denmark":              "DK",
	"ecuador":              "EC",
	"egypt":                "EG",
	"finland":              "FI",
	"france":               "FR",
	"germany":              "DE",
	"greece":               "GR",
	"hong kong":            "HK",
	"hungary":              "HU",
	"india":                "IN",
	"indonesia":            "ID",
	"ireland":              "IE",
	"israel":               "IL",
	"italy":                "IT",
	"japan":                "JP",
	"kuwait":               "KW",
	"luxembourg":           "LU",
	"malaysia":             "MY",
	"mexico":               "MX",
	"morocco":              "MA",
	"netherlands":          "NL",
	"new zealand":          "NZ",
	"nigeria":              "NG",
	"norway":               "NO",
	"oman":                 "OM",
	"pakistan":             "PK",
	"panama":               "PA",
	"peru":                 "PE",
	"philippines":          "PH",
	"poland":               "PL",
	"portugal":             "PT",
	"qatar":                "QA",
	"romania":              "RO",
	"saudi arabia":         "SA",
	"singapore":            "SG",
	"south africa":         "ZA",
	"south korea":          "KR",
	"spain":                "ES",
	"sweden":               "SE",
	"switzerland":          "CH",
	"taiwan":               "TW",
	"thailand":             "TH",
	"turkey":               "TR",
	"türkiye":              "TR",
	"ukraine":              "UA",
	"united arab emirates": "AE",
	"uk":                   "GB",
	"united kingdom":       "GB",
	"usa":                  "US",
	"us":                   "US",
	"united states":        "US",
	"uruguay":              "UY",
	"venezuela":            "VE",
	"vietnam":              "VN",
}

// domainOverrides lists the countries whose site subdomain is not simply the
// lowercase API code. Domain is NOT the country's full name: it's Indeed's own
// subdomain code, e.g. Taiwan's is "tw" (tw.indeed.com), Malaysia's is
// "malaysia" (malaysia.indeed.com), and the US's is "www" (www.indeed.com) —
// each taken verbatim from jobspy's Country.indeed_domain_value.
var domainOverrides = map[string]string{
	"MY": "malaysia",
	"GB": "uk",
	"US": "www",
}

// Country carries the two values Indeed derives from a country selection:
// Domain is the subdomain of the country-specific Indeed website (used to
// build public job_url links, e.g. "tw" -> tw.indeed.com), and APICode is
// the value the indeed-co request header must carry for that country's
// catalogue. The two must travel together — see API.md's Key
// Behaviors on what happens when indeed-co doesn't match the search
// location.
type Country struct {
	Domain  string
	APICode string
}

// JobsRequest is a search query against Indeed's jobSearch GraphQL field.
type JobsRequest struct {
	Keywords string
	// Location is free-text, e.g. "Taipei". Must correspond to Country —
	// see API.md's Key Behaviors on what a mismatch does.
	Location string
	// RadiusMiles is the search radius around Location. nil defaults to 25
	// (python-jobspy's default); 0 is exact-location (Indeed accepts it).
	// A plain int cannot distinguish "omitted" from "zero".
	RadiusMiles *int
	// Country selects the indeed-co catalogue and the job_url domain via
	// CountryByName; empty defaults to DefaultCountryName for search only.
	// JobDetail requires an explicit country — jobData is country-scoped.
	Country string
	// Cursor pages through results: pass the previous
	// [JobsResponse.NextCursor]. Empty starts from the first page.
	Cursor string
	// Limit caps results per call, max 100 (the reference implementation's
	// jobs_per_page); defaults to 25 when 0.
	Limit int
	// HoursOld, JobType/Remote, and EasyApply are mutually exclusive filters
	// in the reference query shape (see API.md); when more than one is
	// set, HoursOld wins, then EasyApply, then JobType/Remote — the same
	// precedence as python-jobspy's _build_filters.
	HoursOld  int
	JobType   string // one of JobType* above
	Remote    bool
	EasyApply bool
}

// Compensation mirrors Indeed's compensation.{baseSalary,estimated} shape;
// nil when the posting doesn't disclose one (the common case). Amounts are
// float64 because Indeed returns fractional hourly ranges (e.g. 22.5–27.5).
type Compensation struct {
	MinAmount float64
	MaxAmount float64
	Currency  string
	// Interval is the raw unitOfWork value (YEAR, MONTH, WEEK, DAY, HOUR),
	// uppercased; left as Indeed sends it rather than remapped, since
	// callers needing python-jobspy's YEARLY/MONTHLY/... labels can map it
	// themselves.
	Interval string
}

// Job is a jobSearch result: a lean summary, no full description.
type Job struct {
	Key        string // Indeed's opaque job key; pass to [Client.JobDetail].
	Title      string
	Company    string
	CompanyURL string
	Location   string
	// Country is the country name used for the search that produced this
	// row (DefaultCountryName when the caller omitted it). Pass it back
	// to [Client.JobDetail] — jobData is country-scoped and an omitted/wrong
	// country yields a false empty result.
	Country string
	// JobURL is the Indeed-hosted posting page, built from the search
	// request's Country domain.
	JobURL string
	// PostedDate is YYYY-MM-DD, derived from datePublished (epoch millis).
	PostedDate string
	// JobTypes are employment-type labels only (e.g. "Full-time",
	// "Permanent"), filtered from Indeed's broader attributes array which
	// also carries skills, benefits, and other metadata.
	JobTypes     []string
	Compensation *Compensation
}

// JobsResponse is one page of jobSearch results.
type JobsResponse struct {
	Jobs []Job
	// NextCursor feeds [JobsRequest.Cursor] for the next page; empty means no
	// more results.
	NextCursor string
}

// Location is jobData's structured location, used only by JobDetail —
// Job (search) stays a flat formatted string by design (see its doc
// comment): a lean summary for up to 100 rows shouldn't carry per-row
// structured fields it never asked for.
type Location struct {
	Country     string // countryName, e.g. "台灣"
	CountryCode string // e.g. "TW"
	State       string // admin1Code, Indeed's own region code, e.g. "TPE"
	City        string
	// PostalCode and StreetAddress are usually empty: Indeed rarely
	// discloses either.
	PostalCode    string
	StreetAddress string
	// Formatted is Indeed's own human-readable rendering (formatted.long).
	Formatted string
}

// JobDetail is a jobData result: every field the query requests, not just
// a subset. jobData is already an Indeed-specific type — unlike
// python-jobspy's cross-site JobPost, nothing here needs to fit a shared
// schema, so there's no reason to leave data on the table.
type JobDetail struct {
	Key          string
	Title        string
	Company      string
	CompanyURL   string
	Location     Location
	JobURL       string
	PostedDate   string
	Description  string // HTML, as Indeed sends it.
	JobTypes     []string
	Compensation *Compensation

	// Source is the listing's source name: usually the employer's own name
	// for a direct-post job, but a third-party board's name when Indeed
	// aggregated the posting from elsewhere.
	Source string
	// DateIndexed is dateOnIndeed, YYYY-MM-DD: when Indeed indexed/last
	// refreshed this posting, distinct from PostedDate (datePublished, the
	// employer's original post date) — DateIndexed can be later for
	// reposted or refreshed listings.
	DateIndexed string

	CompanyWebsite     string
	CompanyIndustry    string
	CompanyEmployees   string
	CompanyRevenue     string
	CompanyDescription string
	CompanyLogo        string
	// CompanyAddresses lists the employer's disclosed office addresses,
	// when available (rare).
	CompanyAddresses []string
	// CompanyCEO and CompanyCEOPhoto come from the employer's dossier, when
	// Indeed has one on file.
	CompanyCEO      string
	CompanyCEOPhoto string
	// CompanyBannerImage is the employer's profile banner (headerImageUrl),
	// distinct from CompanyLogo (the square logo).
	CompanyBannerImage string

	// ApplyURL is recruit.viewJobUrl: the external ATS URL a poster
	// configured for direct apply, if any. Empty for Indeed-native apply
	// flows.
	ApplyURL string
	// DetailedSalary and WorkSchedule are free-text fields a poster can set
	// beyond the structured Compensation (e.g. a shift pattern); both are
	// usually empty.
	DetailedSalary string
	WorkSchedule   string
}

type countryCtxKey struct{}

// Client talks to Indeed's mobile GraphQL endpoint via genqlient.
type Client struct {
	gql graphql.Client
}

type rtFunc func(*http.Request) (*http.Response, error)

func (f rtFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// CountryByName looks up a Country by its common English name, matching the
// aliases python-jobspy's Country enum accepts (e.g. "US", "USA", and
// "United States" all resolve to the same entry). Matching is
// case-insensitive; an unknown name reports ok=false.
func CountryByName(name string) (Country, bool) {
	code, ok := countryCodes[strings.ToLower(strings.TrimSpace(name))]
	if !ok {
		return Country{}, false
	}
	return Country{Domain: cmp.Or(domainOverrides[code], strings.ToLower(code)), APICode: code}, true
}

// NewClient builds a Client against apiURL (the GraphQL endpoint). When
// httpClient is nil, http.DefaultClient is used. Every request carries the
// static mobile-app headers; per-call indeed-co is taken from context set
// inside Jobs / JobDetail.
func NewClient(apiURL string, httpClient *http.Client) *Client {
	// Copy so we don't mutate the caller's client (httptest's, shared pools, etc.).
	hc := *cmp.Or(httpClient, http.DefaultClient)
	base := cmp.Or(hc.Transport, http.DefaultTransport)
	// Inject the static mobile-app headers and the per-request indeed-co
	// country code stashed on the context.
	hc.Transport = rtFunc(func(req *http.Request) (*http.Response, error) {
		req = req.Clone(req.Context())
		for k, v := range map[string]string{
			"content-type":    "application/json",
			"accept":          "application/json",
			"indeed-locale":   "en-US",
			"user-agent":      userAgent,
			"indeed-app-info": appInfo,
			"indeed-api-key":  mobileAppKey,
		} {
			req.Header.Set(k, v)
		}
		if co, ok := req.Context().Value(countryCtxKey{}).(string); ok && co != "" {
			req.Header.Set("indeed-co", co)
		}
		return base.RoundTrip(req)
	})
	return &Client{gql: graphql.NewClient(apiURL, &hc)}
}

// resolveCountry looks up name via CountryByName. When defaultIfEmpty is
// true (search), an empty name becomes DefaultCountryName; when false
// (detail), empty is an error — jobData is country-scoped and silently
// defaulting to Taiwan produces false not-found for non-TW keys.
func resolveCountry(name string, defaultIfEmpty bool) (Country, string, error) {
	if name == "" {
		if !defaultIfEmpty {
			return Country{}, "", errors.New("country is required")
		}
		name = DefaultCountryName
	}
	c, ok := CountryByName(name)
	if !ok {
		return Country{}, "", fmt.Errorf("unknown country %q", name)
	}
	return c, name, nil
}

// Jobs returns summaries whose [Job.Key] and [Job.Country] values identify
// postings for [Client.JobDetail].
func (c *Client) Jobs(ctx context.Context, r *JobsRequest) (*JobsResponse, error) {
	country, countryName, err := resolveCountry(r.Country, true)
	if err != nil {
		return nil, err
	}
	var location *JobSearchLocationInput
	if r.Location != "" {
		radius := 25 // nil → default 25; explicit 0 is exact-location (Indeed accepts it).
		if r.RadiusMiles != nil {
			radius = *r.RadiusMiles
		}
		location = &JobSearchLocationInput{
			Where:      r.Location,
			Radius:     radius,
			RadiusUnit: RadiusUnitMiles,
		}
	}
	wire, err := GetJobSearch(
		context.WithValue(ctx, countryCtxKey{}, country.APICode), c.gql,
		r.Keywords, location, cmp.Or(r.Limit, 25), JobSearchSortOrderRelevance, r.Cursor, searchFilters(r),
	)
	if err != nil {
		return nil, fmt.Errorf("search jobs: %w", err)
	}
	if wire.JobSearch == nil {
		return &JobsResponse{}, nil
	}
	// Country-specific Indeed website base, used for job/company links
	// (distinct from the GraphQL API host, which is the same apis.indeed.com
	// regardless of country).
	base := "https://" + country.Domain + ".indeed.com"
	jobs := make([]Job, 0, len(wire.JobSearch.Results))
	for _, res := range wire.JobSearch.Results {
		jobs = append(jobs, jobFromSearch(res.Job, base, countryName))
	}
	resp := &JobsResponse{Jobs: jobs}
	if wire.JobSearch.PageInfo.NextCursor != nil {
		resp.NextCursor = *wire.JobSearch.PageInfo.NextCursor
	}
	return resp, nil
}

// searchFilters builds the jobSearch filters list. The live API takes
// filters: [JobSearchFilterInput!]! — always a list (empty when none).
// Precedence matches python-jobspy's _build_filters and API.md:
// HoursOld, then EasyApply, then JobType/Remote.
func searchFilters(r *JobsRequest) []JobSearchFilterInput {
	switch {
	case r.HoursOld > 0:
		return []JobSearchFilterInput{{
			Date: &DateFilterInput{Field: "dateOnIndeed", Start: fmt.Sprintf("%dh", r.HoursOld)},
		}}
	case r.EasyApply:
		return []JobSearchFilterInput{{
			Keyword: &KeywordFilterInput{Field: "indeedApplyScope", Keys: []string{"DESKTOP"}},
		}}
	case r.JobType != "" || r.Remote:
		keys := make([]string, 0, 2)
		if r.JobType != "" {
			keys = append(keys, r.JobType)
		}
		if r.Remote {
			keys = append(keys, remoteAttributeKey)
		}
		return []JobSearchFilterInput{{
			Composite: &CompositeFilterInput{Filters: []JobSearchFilterInput{{
				Keyword: &KeywordFilterInput{Field: "attributes", Keys: keys},
			}}},
		}}
	default:
		// Non-null list arg: send [] not null.
		return []JobSearchFilterInput{}
	}
}

// JobDetail looks up a posting using [Job.Key] and [Job.Country] from the
// same [Client.Jobs] result. country is required because jobData is
// country-scoped: a US key with indeed-co TW returns an empty list.
// A key with no matching job (removed, expired, or never valid) returns
// (nil, nil) rather than an error — see API.md's Key Behaviors on
// jobData's empty-list-not-404 shape.
func (c *Client) JobDetail(ctx context.Context, country, jobKey string) (*JobDetail, error) {
	if jobKey == "" {
		return nil, errors.New("empty job key")
	}
	resolved, _, err := resolveCountry(country, false)
	if err != nil {
		return nil, err
	}
	wire, err := GetJobDetail(context.WithValue(ctx, countryCtxKey{}, resolved.APICode), c.gql, []string{jobKey})
	if err != nil {
		return nil, fmt.Errorf("job detail %q: %w", jobKey, err)
	}
	if wire.JobData == nil || len(wire.JobData.Results) == 0 {
		return nil, nil
	}
	detail := jobDetailFromDetail(wire.JobData.Results[0].Job, "https://"+resolved.Domain+".indeed.com")
	return &detail, nil
}

// compFrom builds a Compensation from the unit/currency and a genqlient
// RangeType interface value. Concrete types: Range (min+max), AtLeast (min),
// AtMost (max), Exactly (value→both).
func compFrom(unit, cur string, r any) *Compensation {
	var minV, maxV float64
	switch v := r.(type) {
	// Order matters: Range implements both GetMin and GetMax; check that
	// before the one-sided interfaces so Range is not misread as AtLeast.
	case interface {
		GetMin() float64
		GetMax() float64
	}:
		minV, maxV = v.GetMin(), v.GetMax()
	case interface{ GetValue() float64 }:
		minV = v.GetValue()
		maxV = minV
	case interface{ GetMin() float64 }:
		minV = v.GetMin()
	case interface{ GetMax() float64 }:
		maxV = v.GetMax()
	}
	// Still expose a Compensation when only unit/currency is set and min/max
	// are zero — callers treat zero amounts as "not disclosed".
	if minV == 0 && maxV == 0 && unit == "" && cur == "" {
		return nil
	}
	return &Compensation{
		MinAmount: minV,
		MaxAmount: maxV,
		Currency:  cur,
		Interval:  strings.ToUpper(unit),
	}
}

func dateFromEpochMillis(ms int64) string {
	if ms == 0 {
		return ""
	}
	return time.UnixMilli(ms).UTC().Format("2006-01-02")
}

func prefURL(base, suffix string) string {
	if suffix == "" {
		return ""
	}
	return base + suffix
}

// jobTypesFromAttributes keeps only employment-type attribute labels.
// Indeed's attributes array mixes employment types with skills, benefits,
// credentials, etc.; dumping every label into JobTypes mislabels the posting.
func jobTypesFromAttributes(attrs []struct{ Key, Label string }) []string {
	var out []string
	for _, a := range attrs {
		if employmentTypeAttrKeys[a.Key] {
			out = append(out, a.Label)
		}
	}
	return out
}

func jobFromSearch(j GetJobSearchJobSearchJobSearchConnectionResultsJobSearchResultJob, siteBase, country string) Job {
	company, companyURL := "", ""
	if j.Employer != nil {
		company, companyURL = j.Employer.Name, prefURL(siteBase, j.Employer.RelativeCompanyPageUrl)
	}
	attrs := make([]struct{ Key, Label string }, len(j.Attributes))
	for i, a := range j.Attributes {
		attrs[i] = struct{ Key, Label string }{a.Key, a.Label}
	}
	var comp *Compensation
	if j.Compensation.BaseSalary != nil {
		comp = compFrom(j.Compensation.BaseSalary.UnitOfWork, j.Compensation.CurrencyCode, j.Compensation.BaseSalary.Range)
	} else if e := j.Compensation.Estimated; e != nil && e.BaseSalary != nil {
		comp = compFrom(e.BaseSalary.UnitOfWork, e.CurrencyCode, e.BaseSalary.Range)
	}
	return Job{
		Key:          j.Key,
		Title:        j.Title,
		Company:      company,
		CompanyURL:   companyURL,
		Location:     j.Location.Formatted.Long,
		Country:      country,
		JobURL:       prefURL(siteBase+"/viewjob?jk=", j.Key),
		PostedDate:   dateFromEpochMillis(j.DatePublished),
		JobTypes:     jobTypesFromAttributes(attrs),
		Compensation: comp,
	}
}

func jobDetailFromDetail(j GetJobDetailJobDataJobDataConnectionResultsJobDataResultJob, siteBase string) JobDetail {
	detail := JobDetail{
		Key:         j.Key,
		Title:       j.Title,
		JobURL:      prefURL(siteBase+"/viewjob?jk=", j.Key),
		PostedDate:  dateFromEpochMillis(j.DatePublished),
		DateIndexed: dateFromEpochMillis(j.DateOnIndeed),
		Location: Location{
			Country:       j.Location.CountryName,
			CountryCode:   j.Location.CountryCode,
			State:         j.Location.Admin1Code,
			City:          j.Location.City,
			PostalCode:    j.Location.PostalCode,
			StreetAddress: j.Location.StreetAddress,
			Formatted:     j.Location.Formatted.Long,
		},
	}
	if j.Description != nil {
		detail.Description = j.Description.Html
	}
	if j.Source != nil {
		detail.Source = j.Source.Name
	}
	attrs := make([]struct{ Key, Label string }, len(j.Attributes))
	for i, a := range j.Attributes {
		attrs[i] = struct{ Key, Label string }{a.Key, a.Label}
	}
	detail.JobTypes = jobTypesFromAttributes(attrs)
	if j.Compensation.BaseSalary != nil {
		detail.Compensation = compFrom(j.Compensation.BaseSalary.UnitOfWork, j.Compensation.CurrencyCode, j.Compensation.BaseSalary.Range)
	} else if e := j.Compensation.Estimated; e != nil && e.BaseSalary != nil {
		detail.Compensation = compFrom(e.BaseSalary.UnitOfWork, e.CurrencyCode, e.BaseSalary.Range)
	}
	if j.Employer != nil {
		detail.Company = j.Employer.Name
		detail.CompanyURL = prefURL(siteBase, j.Employer.RelativeCompanyPageUrl)
		if d := j.Employer.Dossier; d != nil {
			if ed := d.EmployerDetails; ed != nil {
				detail.CompanyIndustry = ed.Industry
				detail.CompanyEmployees = ed.EmployeesLocalizedLabel
				detail.CompanyRevenue = ed.RevenueLocalizedLabel
				detail.CompanyDescription = ed.BriefDescription
				detail.CompanyAddresses = ed.Addresses
				detail.CompanyCEO = ed.CeoName
				detail.CompanyCEOPhoto = ed.CeoPhotoUrl
			}
			if d.Images != nil {
				detail.CompanyLogo = d.Images.SquareLogoUrl
				detail.CompanyBannerImage = d.Images.HeaderImageUrl
			}
			if d.Links != nil {
				detail.CompanyWebsite = d.Links.CorporateWebsite
			}
		}
	}
	if j.Recruit != nil {
		detail.ApplyURL = j.Recruit.ViewJobUrl
		detail.DetailedSalary = j.Recruit.DetailedSalary
		detail.WorkSchedule = j.Recruit.WorkSchedule
	}
	return detail
}
