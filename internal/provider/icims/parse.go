package icims

import (
	"cmp"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/PuerkitoBio/goquery"
)

var (
	// pageOfPattern matches "Page 1 of 31" inside paging controls.
	pageOfPattern = regexp.MustCompile(`(?i)Page\s+(\d+)\s+of\s+(\d+)`)
	// jobHrefPattern extracts id and slug from /jobs/{id}/{slug}/job links.
	jobHrefPattern = regexp.MustCompile(`(?i)/jobs/(\d+)/([^/?#]+)/job`)
	locValueRE     = regexp.MustCompile(`^[0-9]+-[0-9]+-.+`)
)

// SelectOption is one entry from a portal search-form <select>. Value is the
// encoded token the server expects (e.g. "12781-12827-Austin" for a location,
// "36942" for a category); Label is the visible text.
type SelectOption struct {
	Value string
	Label string
}

// parseSearchHTML extracts job cards, pagination metadata, and search-form
// select options into a SearchResponse.
//
// A page with the search form (or job table chrome) but zero cards is a
// genuine empty result set. A page that looks nothing like the portal is an
// error so bot-challenge / login walls surface clearly.
func parseSearchHTML(doc *goquery.Document) (*SearchResponse, error) {
	var jobs []Job
	seen := make(map[string]struct{})
	for _, card := range doc.Find("li.iCIMS_JobCardItem").EachIter() {
		if job, ok := parseJobCard(card); ok {
			if _, dup := seen[job.ID]; !dup {
				seen[job.ID] = struct{}{}
				jobs = append(jobs, job)
			}
		}
	}
	totalPages := parseTotalPages(doc)
	if len(jobs) == 0 && totalPages == 0 && !looksLikeSearchPage(doc) {
		return nil, errors.New("unrecognized search page: no job cards, no pagination, and no search form")
	}
	return &SearchResponse{
		Jobs: jobs,
		// Single-page boards often omit the "Page X of Y" label.
		TotalPages:    max(totalPages, 1),
		PageSize:      len(jobs),
		Locations:     parseSelectOptions(doc, "select[name='searchLocation'], #jsb_f_location_s"),
		Categories:    parseSelectOptions(doc, "select[name='searchCategory']"),
		PositionTypes: parseSelectOptions(doc, "select[name='searchPositionType']"),
	}, nil
}

// parseSelectOptions reads one search-form <select>'s options. Empty values
// (the "(All)" placeholder) and the synthetic "zipRadius" entry are skipped.
func parseSelectOptions(doc *goquery.Document, selector string) []SelectOption {
	var out []SelectOption
	for _, opt := range doc.Find(selector).First().Find("option").EachIter() {
		if value := strings.TrimSpace(opt.AttrOr("value", "")); value != "" && !strings.EqualFold(value, "zipRadius") {
			out = append(out, SelectOption{
				Value: value,
				Label: cmp.Or(strings.Join(strings.Fields(opt.Text()), " "), value),
			})
		}
	}
	return out
}

// MatchLocationOptions maps free-text user input onto every matching portal
// option value. Exact (case-insensitive) value/label hits win when any exist;
// otherwise every option whose label or value tokens cover every query token
// is returned, in portal order.
//
// Matching is token-based (split on non-alphanumeric), not raw substring, so
// "US" hits "TX Austin US" / "VA Lorton US" but not a value that only embeds
// those letters inside a city name such as "…-Austin".
func MatchLocationOptions(opts []SelectOption, text string) []string {
	if text = strings.TrimSpace(text); text == "" || len(opts) == 0 {
		return nil
	}
	var exact, fuzzy []string
	for _, o := range opts {
		if strings.EqualFold(o.Value, text) || strings.EqualFold(o.Label, text) {
			exact = append(exact, o.Value)
		}
	}
	if len(exact) > 0 {
		return exact
	}
	queryTokens := locationTokens(text)
	if len(queryTokens) == 0 {
		return nil
	}
	for _, o := range opts {
		hay := locationTokens(o.Label + " " + o.Value)
		if !slices.ContainsFunc(queryTokens, func(q string) bool { return !slices.Contains(hay, q) }) {
			fuzzy = append(fuzzy, o.Value)
		}
	}
	return fuzzy
}

// locationTokens lowercases s and splits on any non-letter/non-digit rune
// (spaces, hyphens, commas, …).
func locationTokens(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

// LooksLikeLocationValue reports whether s is already an encoded portal
// option value (digits-digits-name), so Search can skip a resolve probe.
func LooksLikeLocationValue(s string) bool {
	// e.g. "12781-12827-Austin"
	return locValueRE.MatchString(s)
}

func parseJobCard(card *goquery.Selection) (Job, bool) {
	findLink := func(sel string) *goquery.Selection {
		return card.Find(sel).FilterFunction(func(_ int, s *goquery.Selection) bool {
			return jobHrefPattern.MatchString(s.AttrOr("href", ""))
		}).First()
	}
	link := findLink("a.iCIMS_Anchor")
	if link.Length() == 0 {
		// Fallback: any anchor into /jobs/{id}/.../job
		link = findLink("a[href]")
	}
	id, slug := jobIDAndSlugFromHref(link.AttrOr("href", ""))
	title := cmp.Or(strings.TrimSpace(link.Find("h3").First().Text()), strings.TrimSpace(link.Text()))
	if id == "" || title == "" {
		return Job{}, false
	}
	return Job{
		ID:       id,
		Slug:     slug,
		Title:    title,
		Location: cardField(card, "location", false),
		PostedAt: cardField(card, "posted date", true),
	}, true
}

// cardField reads the value span following the sr-only field label whose text
// contains labelSubstr (the "Location" / "Job Locations" label for location,
// "… Posted Date" for the posted date). The next sibling span holds the value.
// With preferTitle (posted date), the span shows relative text ("3 weeks ago")
// but carries the absolute timestamp in its title attribute; prefer the latter.
func cardField(card *goquery.Selection, labelSubstr string, preferTitle bool) string {
	for _, s := range card.Find("span.sr-only.field-label").EachIter() {
		if !strings.Contains(strings.ToLower(strings.TrimSpace(s.Text())), labelSubstr) {
			continue
		}
		next := s.NextFiltered("span")
		if next.Length() == 0 && !preferTitle {
			next = s.Parent().Find("span").Not(".sr-only").First()
		}
		if next.Length() == 0 {
			continue
		}
		if preferTitle {
			if v := cmp.Or(strings.TrimSpace(next.AttrOr("title", "")), strings.Join(strings.Fields(next.Text()), " ")); v != "" {
				return v
			}
		} else if loc := strings.TrimSpace(next.Text()); loc != "" {
			return loc
		}
	}
	return ""
}

func jobIDAndSlugFromHref(href string) (string, string) {
	if m := jobHrefPattern.FindStringSubmatch(href); m != nil {
		return m[1], m[2]
	}
	return "", ""
}

func parseTotalPages(doc *goquery.Document) int {
	// Prefer visible paging batch text, then fall back to scanning full page
	// text once.
	for _, text := range []string{doc.Find(".iCIMS_PagingBatch").First().Text(), doc.Find(".iCIMS_Paging").Text(), doc.Text()} {
		if m := pageOfPattern.FindStringSubmatch(strings.TrimSpace(text)); m != nil {
			if n, err := strconv.Atoi(m[2]); err == nil && n > 0 {
				return n
			}
		}
	}
	return 0
}

func looksLikeSearchPage(doc *goquery.Document) bool {
	return doc.Find("#searchForm, form[name='searchForm'], input[name='searchKeyword'], .iCIMS_JobsTable, .iCIMS_Paging").Length() > 0
}

// parseJobDetailHTML reads the schema.org JobPosting JSON-LD block when
// present, otherwise falls back to the iCIMS portal HTML chrome
// (h1.iCIMS_Header + .iCIMS_Expandable_Text). Some multi-brand portals
// (Oak View Group, Delta World Tire) serve live postings without JSON-LD
// on the iframe detail path; treating those as missing jobs was a false
// negative. Returns ok=false for expired IDs, listing fallbacks, and
// unrecognized templates.
func parseJobDetailHTML(doc *goquery.Document, id string) (*JobDetailResponse, bool) {
	if p := findJobPosting(doc); p != nil {
		title := strings.TrimSpace(asString(p["title"]))
		if title == "" {
			return nil, false
		}
		var employer string
		switch org := p["hiringOrganization"].(type) {
		case string:
			employer = strings.TrimSpace(org)
		case map[string]any:
			employer = strings.TrimSpace(asString(org["name"]))
		}
		return &JobDetailResponse{
			ID:              id,
			Title:           title,
			Employer:        employer,
			Location:        locationFromJSONLD(p["jobLocation"]),
			DescriptionHTML: strings.TrimSpace(asString(p["description"])),
			PostedAtRaw:     strings.TrimSpace(asString(p["datePosted"])),
			EmploymentType:  strings.TrimSpace(asString(p["employmentType"])),
			URL:             strings.TrimSpace(asString(p["url"])),
			Category:        strings.TrimSpace(asString(p["occupationalCategory"])),
		}, true
	}
	// Portal HTML fallback for tenants that do not emit JobPosting JSON-LD.
	// Requires a non-empty h1.iCIMS_Header so listing/search shells that also
	// carry iCIMS_JobsTable are not mistaken for postings (see
	// looksLikeSearchPage).
	title := strings.TrimSpace(doc.Find("h1.iCIMS_Header").First().Text())
	var descParts []string
	for _, s := range doc.Find(".iCIMS_Expandable_Text").EachIter() {
		if h, err := s.Html(); err == nil && strings.TrimSpace(h) != "" {
			descParts = append(descParts, strings.TrimSpace(h))
		}
	}
	if title == "" || len(descParts) == 0 {
		return nil, false
	}
	return &JobDetailResponse{
		ID:              id,
		Title:           title,
		DescriptionHTML: strings.Join(descParts, "\n"),
		Location:        strings.TrimSpace(doc.Find(".header.left span").Last().Text()),
		PostedAtRaw:     strings.TrimSpace(doc.Find(".header.right span[title]").First().AttrOr("title", "")),
	}, true
}

func findJobPosting(doc *goquery.Document) map[string]any {
	for _, s := range doc.Find(`script[type="application/ld+json"]`).EachIter() {
		var data any
		if json.Unmarshal([]byte(strings.TrimSpace(s.Text())), &data) != nil {
			continue
		}
		for _, c := range iterLDDicts(data) {
			switch t := c["@type"].(type) {
			case string:
				if strings.EqualFold(t, "JobPosting") {
					return c
				}
			case []any:
				if slices.ContainsFunc(t, func(i any) bool {
					s, ok := i.(string)
					return ok && strings.EqualFold(s, "JobPosting")
				}) {
					return c
				}
			}
		}
	}
	return nil
}

func iterLDDicts(node any) []map[string]any {
	switch v := node.(type) {
	case map[string]any:
		out := []map[string]any{v}
		if graph, ok := v["@graph"].([]any); ok {
			out = append(out, iterLDDicts(graph)...)
		}
		return out
	case []any:
		var out []map[string]any
		for _, item := range v {
			out = append(out, iterLDDicts(item)...)
		}
		return out
	}
	return nil
}

func asString(v any) string {
	s, _ := v.(string)
	return s
}

// locationFromJSONLD joins every jobLocation entry ("; "-separated, like the
// other multi-location adapters); postings often list several places.
func locationFromJSONLD(v any) string {
	candidates, ok := v.([]any)
	if !ok {
		if m, isMap := v.(map[string]any); isMap {
			candidates = []any{m}
		}
	}
	var places []string
	for _, c := range candidates {
		m, _ := c.(map[string]any)
		addr, _ := m["address"].(map[string]any)
		var parts []string
		for _, key := range []string{"addressLocality", "addressRegion", "addressCountry"} {
			if s := strings.TrimSpace(asString(addr[key])); s != "" && !strings.EqualFold(s, "UNAVAILABLE") {
				parts = append(parts, s)
			}
		}
		if place := strings.Join(parts, ", "); place != "" && !slices.Contains(places, place) {
			places = append(places, place)
		}
	}
	return strings.Join(places, "; ")
}

// isSearchLikeDetailBody reports whether a detail response body is actually
// a listing page (the 410 / expired-job fallback).
func isSearchLikeDetailBody(doc *goquery.Document) bool {
	return doc.Find("li.iCIMS_JobCardItem").Length() > 0 || looksLikeSearchPage(doc)
}
