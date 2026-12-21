package google

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/PuerkitoBio/goquery"
	"golang.org/x/net/html"
)

var (
	dsDataPattern    = regexp.MustCompile(`(?s)data:(\[.*?\]), sideChannel`)
	experienceLevels = map[int]string{
		1: "Early",
		2: "Mid",
		3: "Advanced",
		4: "Intern and Apprentice",
		5: "Director+",
	}
)

// parseJobsHTML parses job cards from search results HTML. It first attempts
// to extract the embedded AF_initDataCallback (key: 'ds:1') JSON payload,
// falling back to DOM parsing if the script block is not present.
//
// When no cards parse, the "N jobs matched" counter (span.SWhIm) distinguishes
// a genuine zero-result page from a bot challenge or redesigned page: the
// latter must error, not read as an empty search.
func parseJobsHTML(doc *goquery.Document) ([]Job, error) {
	if data := extractDSRaw(doc, "ds:1"); len(data) > 0 {
		var records []json.RawMessage
		if json.Unmarshal(data[0], &records) == nil {
			var jobs []Job
			for _, raw := range records {
				var rec []json.RawMessage
				if json.Unmarshal(raw, &rec) != nil || dsString(rec, 0) == "" {
					continue
				}
				loc := dsLocations(rec, 9)
				var minQuals []string
				if h := dsHTMLField(rec, 19); h != "" {
					if d, err := goquery.NewDocumentFromReader(strings.NewReader(h)); err == nil {
						minQuals = bulletTexts(d.Selection)
					}
				}
				jobs = append(jobs, Job{
					ID:                    dsString(rec, 0),
					Title:                 dsString(rec, 1),
					Company:               cmp.Or(dsString(rec, 7), "Google"),
					Location:              loc,
					Remote:                dsInt(rec, 16) == 1 || strings.Contains(loc, "Remote"),
					ExperienceLevel:       experienceLevels[dsInt(rec, 20)],
					MinimumQualifications: minQuals,
				})
			}
			if len(jobs) > 0 {
				return jobs, nil
			}
		}
	}
	var jobs []Job
	for _, li := range doc.Find("li.lLd3Je").EachIter() {
		_, id, _ := strings.Cut(li.AttrOr("ssk", ""), ":")
		title := strings.TrimSpace(li.Find("h3.QJPWVe").First().Text())
		if id == "" || title == "" {
			continue
		}
		company, remote := parseBadges(li)
		jobs = append(jobs, Job{
			ID:                    id,
			Title:                 title,
			Company:               company,
			Remote:                remote,
			Location:              strings.TrimSpace(li.Find("span.r0wTof").First().Text()),
			ExperienceLevel:       strings.TrimSpace(li.Find("span.wVSTAb").First().Text()),
			MinimumQualifications: bulletTexts(li.Find("div.Xsxa1e").First()),
		})
	}
	// Distinguish a genuine zero-result page (has span.SWhIm counter) from a bot challenge or redesign.
	if len(jobs) == 0 && doc.Find("span.SWhIm").Length() == 0 {
		return nil, errors.New("unrecognized search page: no job cards and no results counter")
	}
	return jobs, nil
}

func parseBadges(sel *goquery.Selection) (company string, remote bool) {
	// Company badge comes first; remote jobs add a second "Remote eligible" badge with the same class.
	for _, s := range sel.Find("span.RP7SMd").EachIter() {
		if t := strings.TrimSpace(s.ChildrenFiltered("span").First().Text()); t == "Remote eligible" {
			remote = true
		} else if company == "" {
			company = t
		}
	}
	return company, remote
}

// bulletTexts collects the whitespace-normalized text of every <li> under sel.
func bulletTexts(sel *goquery.Selection) []string {
	var bullets []string
	for _, li := range sel.Find("li").EachIter() {
		bullets = append(bullets, strings.Join(strings.Fields(li.Text()), " "))
	}
	return bullets
}

// parseJobDetailHTML parses a single job detail page. It first attempts to
// extract the embedded AF_initDataCallback (key: 'ds:0') payload, falling
// back to DOM parsing if absent.
func parseJobDetailHTML(doc *goquery.Document, id string) (*JobDetailResponse, bool) {
	if data := extractDSRaw(doc, "ds:0"); len(data) > 0 {
		var rec []json.RawMessage
		if json.Unmarshal(data[0], &rec) == nil && len(rec) > 0 {
			recID, title := dsString(rec, 0), dsString(rec, 1)
			if title != "" && (recID == "" || id == "" || recID == id) {
				loc := dsLocations(rec, 9)
				section := func(idx int, prefix string) string {
					if h := dsHTMLField(rec, idx); h != "" {
						if d, err := html.Parse(strings.NewReader("<div>" + h + "</div>")); err == nil {
							return prefix + nodeChildrenText(d)
						}
					}
					return ""
				}
				return &JobDetailResponse{
					ID:               cmp.Or(recID, id),
					Title:            title,
					Company:          cmp.Or(dsString(rec, 7), "Google"),
					Location:         loc,
					Remote:           dsInt(rec, 16) == 1 || strings.Contains(loc, "Remote"),
					About:            section(10, "About the job\n\n"),
					Qualifications:   section(4, ""),
					Responsibilities: section(3, "Responsibilities\n\n\n"),
				}, true
			}
		}
	}
	// Scoped to <main> to exclude sidebar content.
	main := doc.Find("main").First()
	company, remote := parseBadges(main)
	selText := func(sel *goquery.Selection) string {
		if sel.Length() == 0 {
			return ""
		}
		return nodeChildrenText(sel.Nodes[0])
	}
	detail := JobDetailResponse{
		ID:               id,
		Title:            strings.TrimSuffix(strings.TrimSpace(doc.Find("title").First().Text()), " — Google Careers"),
		Company:          company,
		Location:         strings.TrimSpace(main.Find("span.r0wTof").First().Text()),
		Remote:           remote,
		About:            selText(main.Find("div.aG5W3").First()),
		Responsibilities: selText(main.Find("div.BDNOWe").First()),
	}
	for _, h3 := range main.Find("h3").EachIter() {
		if strings.HasPrefix(strings.TrimSpace(h3.Text()), "Minimum qualifications") {
			detail.Qualifications = parseQualifications(h3.Nodes[0])
			break
		}
	}
	return &detail, detail.Title != ""
}

func nodeChildrenText(n *html.Node) string {
	var sb strings.Builder
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		appendNodeText(&sb, c)
	}
	return strings.TrimSpace(strings.ReplaceAll(sb.String(), "\r", ""))
}

// parseQualifications collects the "Minimum qualifications" heading and, if
// immediately followed by a "Preferred qualifications" heading, that too;
// this sibling-order logic isn't expressible as a CSS selector.
func parseQualifications(h3 *html.Node) string {
	var sb strings.Builder
	appendNodeText(&sb, h3)
	for sib := h3.NextSibling; sib != nil; sib = sib.NextSibling {
		if sib.Type == html.ElementNode {
			if sib.Data == "div" || (sib.Data == "h3" && !strings.HasPrefix(nodeChildrenText(sib), "Preferred qualifications")) {
				break
			}
			if sib.Data == "br" {
				continue
			}
		}
		appendNodeText(&sb, sib)
	}
	return strings.TrimSpace(sb.String())
}

func appendNodeText(sb *strings.Builder, n *html.Node) {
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
			if !strings.HasSuffix(sb.String(), "\n") {
				sb.WriteByte('\n')
			}
			return
		}
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		appendNodeText(sb, c)
	}
	if isEl && (n.Data == "p" || (len(n.Data) == 2 && n.Data[0] == 'h' && n.Data[1] >= '1' && n.Data[1] <= '5')) {
		sb.WriteByte('\n')
	}
}

// extractDSRaw pulls the top-level JSON array of the AF_initDataCallback for key.
func extractDSRaw(doc *goquery.Document, key string) []json.RawMessage {
	t1 := fmt.Sprintf("key: '%s'", key)
	t2 := fmt.Sprintf(`key: "%s"`, key)
	var data []json.RawMessage
	doc.Find("script").EachWithBreak(func(_ int, s *goquery.Selection) bool {
		if t := s.Text(); strings.Contains(t, t1) || strings.Contains(t, t2) {
			if m := dsDataPattern.FindStringSubmatch(t); m != nil {
				_ = json.Unmarshal([]byte(m[1]), &data)
			}
			return false
		}
		return true
	})
	return data
}

func dsString(rec []json.RawMessage, i int) string {
	var s string
	if i < len(rec) {
		_ = json.Unmarshal(rec[i], &s)
	}
	return s
}

func dsInt(rec []json.RawMessage, i int) int {
	if i >= len(rec) {
		return 0
	}
	var val int
	if json.Unmarshal(rec[i], &val) == nil {
		return val
	}
	var b bool
	if json.Unmarshal(rec[i], &b) == nil && b {
		return 1
	}
	var s string
	if json.Unmarshal(rec[i], &s) == nil {
		_, _ = fmt.Sscanf(s, "%d", &val)
	}
	return val
}

func dsHTMLField(rec []json.RawMessage, i int) string {
	var pair []json.RawMessage
	if i < len(rec) && json.Unmarshal(rec[i], &pair) == nil {
		return dsString(pair, 1)
	}
	return ""
}

func dsLocations(rec []json.RawMessage, i int) string {
	var locs [][]json.RawMessage
	if i >= len(rec) || json.Unmarshal(rec[i], &locs) != nil {
		return ""
	}
	var names []string
	for _, loc := range locs {
		if name := dsString(loc, 0); name != "" {
			names = append(names, name)
		}
	}
	return strings.Join(names, "; ")
}
