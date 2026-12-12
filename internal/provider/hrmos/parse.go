package hrmos

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

var (
	// pgCountPattern extracts the true total from p.pg-count's
	// "全 N 件中 M 件 を表示しています" text (fact 3).
	pgCountPattern = regexp.MustCompile(`全\s*(\d+)\s*件中`)
	// jobIDFromHrefPattern captures the trailing job id segment of a cassette
	// or detail-page href: https://hrmos.co/pages/{slug}/jobs/{id}.
	jobIDFromHrefPattern = regexp.MustCompile(`/pages/[^/]+/jobs/([^/?#]+)$`)
	// postalCodePattern matches a Japanese postal code as it appears at the head
	// of a pg-descriptions 勤務地 entry, e.g. "106-0041 東京都港区...".
	postalCodePattern    = regexp.MustCompile(`(\d{3}-\d{4})`)
	whitespaceRunPattern = regexp.MustCompile(`[ \t]*\n[ \t]*`)
	blankLinePattern     = regexp.MustCompile(`\n{3,}`)
)

// parseJobsHTML parses one jobs-listing page. A past-the-end page (fact 14)
// has zero cassettes and no p.pg-count, which is not an error: Total comes
// back 0 and the caller relies on MaxPage / the empty-jobs guard to stop
// paging, not on this function erroring.
func parseJobsHTML(doc *goquery.Document) (*JobsResponse, error) {
	resp := &JobsResponse{MaxPage: 1}
	if countText := doc.Find("p.pg-count").First().Text(); countText != "" {
		m := pgCountPattern.FindStringSubmatch(countText)
		if m == nil {
			return nil, fmt.Errorf("unrecognized search response: pg-count text %q has no total", strings.TrimSpace(countText))
		}
		resp.Total, _ = strconv.Atoi(m[1])
	}
	for _, li := range doc.Find("li.pg-list-cassette").EachIter() {
		job, err := parseJobCassette(li)
		if err != nil {
			return nil, err
		}
		resp.Jobs = append(resp.Jobs, job)
	}
	// One FacetGroup per <tr> that carries a <th> label (the search-button row
	// has none; fact 4). A tenant may define none: nav.sg-job-filters is absent
	// entirely (verified on the hrmos tenant). The "ALL" data-attribute values
	// are HRMOS's "すべて" (show all) pseudo-option, which is UI chrome, not a
	// real facet value.
	for _, tr := range doc.Find("nav.sg-job-filters table tr").EachIter() {
		if th := tr.Find("th").First(); th.Length() > 0 {
			group := FacetGroup{Label: strings.TrimSpace(th.Text())}
			for _, a := range tr.Find("a.jsc-jobType-trigger, a.jsc-jobCategory-trigger").EachIter() {
				if a.AttrOr("data-job-type", "") != "ALL" && a.AttrOr("data-job-category", "") != "ALL" {
					group.Options = append(group.Options, strings.TrimSpace(a.Text()))
				}
			}
			resp.Facets = append(resp.Facets, group)
		}
	}
	// The highest page number nav.pg-pagenation advertises, or 1 when the nav is
	// absent (a single-page dump). The nav is still present and still lists the
	// real page range on a past-the-end page (fact 14), which is what makes it
	// the reliable stop condition for AllJobs.
	for _, li := range doc.Find("nav.pg-pagenation li").EachIter() {
		if n, err := strconv.Atoi(strings.TrimSpace(li.Text())); err == nil && n > resp.MaxPage {
			resp.MaxPage = n
		}
	}
	return resp, nil
}

// parseJobCassette extracts one li.pg-list-cassette. An empty job ID or an
// href that doesn't match the /pages/{slug}/jobs/{id} shape is a
// selector-drift bug, not a row to silently skip.
func parseJobCassette(li *goquery.Selection) (Job, error) {
	href, ok := li.Find("a").First().Attr("href")
	if !ok {
		return Job{}, errors.New("job cassette has no link")
	}
	m := jobIDFromHrefPattern.FindStringSubmatch(href)
	if m == nil || m[1] == "" {
		return Job{}, fmt.Errorf("job cassette href %q does not match /pages/{slug}/jobs/{id}", href)
	}
	job := Job{
		ID:          m[1],
		URL:         href,
		Title:       strings.TrimSpace(li.Find("h2").First().Text()),
		Description: strings.TrimSpace(li.Find("span.pg-list-cassette-body").First().Text()),
	}
	for _, chip := range li.Find("ul.sg-tags > li").EachIter() {
		text := strings.TrimSpace(chip.Text())
		job.Chips = append(job.Chips, text)
		if chip.HasClass("sg-tag-location") {
			job.Location = text
		}
	}
	return job, nil
}

// jobPostingLD mirrors the detail page's schema.org JobPosting JSON-LD.
// Verified key set (fact 15): @context @type baseSalary datePosted
// description employmentType hiringOrganization identifier jobLocation
// title validThrough — notably no "url" key, unlike Mynavi's schema.
type jobPostingLD struct {
	Type               string `json:"@type"`
	Title              string `json:"title"`
	Description        string `json:"description"`
	EmploymentType     string `json:"employmentType"`
	DatePosted         string `json:"datePosted"`
	ValidThrough       string `json:"validThrough"`
	HiringOrganization struct {
		Name   string `json:"name"`
		SameAs string `json:"sameAs"`
	} `json:"hiringOrganization"`
	JobLocation oneOrMany[struct {
		Address struct {
			PostalCode string `json:"postalCode"`
			Region     string `json:"addressRegion"`
			Locality   string `json:"addressLocality"`
			Street     string `json:"streetAddress"`
		} `json:"address"`
	}] `json:"jobLocation"`
	BaseSalary *struct {
		Currency string `json:"currency"`
		Value    struct {
			MinValue flexString `json:"minValue"`
			MaxValue flexString `json:"maxValue"`
			UnitText string     `json:"unitText"`
		} `json:"value"`
	} `json:"baseSalary"`
}

// oneOrMany accepts both a bare JSON object and an array of them.
type oneOrMany[T any] []T

func (o *oneOrMany[T]) UnmarshalJSON(data []byte) error {
	if data = bytes.TrimSpace(data); len(data) > 0 && data[0] == '[' {
		return json.Unmarshal(data, (*[]T)(o))
	}
	var one T
	if err := json.Unmarshal(data, &one); err != nil {
		return err
	}
	*o = []T{one}
	return nil
}

// flexString accepts both a JSON string and a bare number.
type flexString string

func (f *flexString) UnmarshalJSON(data []byte) error {
	if data = bytes.TrimSpace(data); len(data) > 0 && data[0] == '"' {
		return json.Unmarshal(data, (*string)(f))
	}
	*f = flexString(data)
	return nil
}

// parseJobDetailHTML extracts a posting's JSON-LD plus both pg-descriptions
// tables. rawURL is the request URL, since the JSON-LD carries no "url" key.
//
// New-graduate (新卒) postings render the same page WITHOUT the JSON-LD block,
// so the fields it would supply are read from the surrounding markup instead.
func parseJobDetailHTML(doc *goquery.Document, id, rawURL string) (*JobDetailResponse, error) {
	var posting *jobPostingLD
	for _, script := range doc.Find(`script[type="application/ld+json"]`).EachIter() {
		var ld jobPostingLD
		if json.Unmarshal([]byte(script.Text()), &ld) == nil && ld.Type == "JobPosting" {
			posting = &ld
			break
		}
	}

	detail := &JobDetailResponse{ID: id, URL: rawURL}
	tables := doc.Find("section.pg-descriptions")
	if tables.Length() > 0 {
		detail.SalaryNote = strings.TrimSpace(tables.Eq(0).Find("dl dt").First().Text())
		detail.JobInfo = parseDescriptionTable(tables.Eq(0))
	}
	if tables.Length() > 1 {
		detail.CompanyInfo = parseDescriptionTable(tables.Eq(1))
	}

	if posting != nil {
		detail.Title, detail.EmploymentType = posting.Title, posting.EmploymentType
		detail.Company, detail.CompanyURL = posting.HiringOrganization.Name, posting.HiringOrganization.SameAs
		detail.DatePosted, detail.ValidThrough = posting.DatePosted, posting.ValidThrough
		detail.Description = htmlToText(posting.Description)
		for _, p := range posting.JobLocation {
			a := p.Address
			detail.Locations = append(detail.Locations, Location{a.PostalCode, a.Region, a.Locality, a.Street})
		}
		if s := posting.BaseSalary; s != nil {
			detail.SalaryCurrency, detail.SalaryUnit = s.Currency, s.Value.UnitText
			detail.SalaryMin, detail.SalaryMax = string(s.Value.MinValue), string(s.Value.MaxValue)
		}
	} else {
		// Supply the fields the JSON-LD would have carried. This runs after the
		// pg-descriptions tables are parsed, since the employer's 会社名 row is
		// the authoritative company name on these pages.
		//
		// The last breadcrumb is the posting title, not the employer; the first
		// is the employer's own site link. Prefer the 会社情報 table's 会社名 row,
		// which states the legal name outright.
		firstCrumb := doc.Find("header.sg-breadcrumbs li").First()
		detail.Title = strings.TrimSpace(doc.Find("h1.sg-corporate-name").First().Text())
		detail.Company = cmp.Or(lookupKV(detail.CompanyInfo, "会社名"), strings.TrimSpace(firstCrumb.Text()))
		detail.CompanyURL = firstCrumb.Find("a").First().AttrOr("href", "")
		detail.EmploymentType = lookupKV(detail.JobInfo, "雇用形態")
		if body, err := doc.Find(".pg-markdown").First().Html(); err == nil {
			detail.Description = htmlToText(body)
		}
		// The 勤務地 row's <li>s hold "{postal code} {address}" as one run of
		// text (with an &nbsp; after the postal code). Only the postal code is
		// separable; the rest stays whole, which hrmosDetailLocation renders the
		// same way it renders the JSON-LD's region+locality+street.
		for _, li := range doc.Find("th:contains('勤務地')").Parent().Find("td li").EachIter() {
			// Each entry ends with a "地図で確認" Google Maps link; that is UI
			// chrome, not part of the address.
			entry := li.Clone()
			entry.Find("a.pg-descriptions-location").Remove()
			text := strings.Join(strings.Fields(entry.Text()), " ")
			if text == "" {
				continue
			}
			var loc Location
			if m := postalCodePattern.FindStringSubmatch(text); m != nil {
				loc.PostalCode = m[1]
				text = strings.Join(strings.Fields(strings.Replace(text, m[0], "", 1)), " ")
			}
			loc.Street = text
			detail.Locations = append(detail.Locations, loc)
		}
		if detail.Title == "" && detail.Description == "" {
			return nil, errors.New("no JobPosting JSON-LD and no readable posting markup on page")
		}
	}
	// #jsi-published-date-start carries the same instant as the JSON-LD's
	// datePosted and is present on both page variants, so it is the one source
	// that also covers postings rendered without the JSON-LD.
	if detail.DatePosted == "" {
		detail.DatePosted = doc.Find("#jsi-published-date-start").First().AttrOr("value", "")
	}
	return detail, nil
}

// lookupKV returns the value of the first pair with the given key.
func lookupKV(pairs []KV, key string) string {
	for _, kv := range pairs {
		if kv.Key == key {
			return kv.Value
		}
	}
	return ""
}

// parseDescriptionTable flattens one pg-descriptions <table>'s rows to
// ordered key/value pairs, th text -> flattened td text. Whitespace around
// each line is trimmed without discarding the newlines that pre-formatted
// content (<pre> blocks) relies on for structure.
func parseDescriptionTable(section *goquery.Selection) []KV {
	var kvs []KV
	for _, row := range section.Find("table tr").EachIter() {
		if key := strings.TrimSpace(row.Find("th").First().Text()); key != "" {
			value := strings.TrimSpace(row.Find("td").First().Text())
			kvs = append(kvs, KV{key, strings.TrimSpace(whitespaceRunPattern.ReplaceAllString(value, "\n"))})
		}
	}
	return kvs
}

// htmlToText flattens an HTML-valued JSON-LD field to plain text: block
// elements and <br> become newlines, entities are decoded, runs of blank
// lines collapse.
func htmlToText(s string) string {
	if s == "" {
		return ""
	}
	nodes, err := html.ParseFragment(strings.NewReader(s), &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body})
	if err != nil {
		return s
	}
	var sb strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			sb.WriteString(n.Data)
			return
		}
		isEl := n.Type == html.ElementNode
		if isEl {
			switch n.Data {
			case "h1", "h2", "h3", "h4", "h5", "p", "li":
				sb.WriteByte('\n')
			case "br":
				sb.WriteByte('\n')
				return
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
		if isEl && (n.Data == "p" || (len(n.Data) == 2 && n.Data[0] == 'h' && n.Data[1] >= '1' && n.Data[1] <= '5')) {
			sb.WriteByte('\n')
		}
	}
	for _, n := range nodes {
		walk(n)
	}
	return strings.TrimSpace(blankLinePattern.ReplaceAllString(sb.String(), "\n\n"))
}
