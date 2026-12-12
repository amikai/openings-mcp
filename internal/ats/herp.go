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
	"time"

	"github.com/amikai/openings-mcp/internal/provider/herp"
)

type herpSalarySpec struct {
	label string
	div   float64
	unit  string
}

// herpCareersURLRE matches HERP Career company pages, and herpHireCareersURLRE
// the HERP Hire career pages on the same host. Both capture the company slug.
//
// Examples (hostname + escaped path):
//   - herp.careers/careers/companies/notainc
//   - herp.careers/careers/companies/notainc/jobs/i3jT6wNu2_Ym
//   - herp.careers/v1/herpinc
var (
	herpCareersURLRE     = regexp.MustCompile(`(?i)^herp\.careers/careers/companies/(?P<slug>[^/]+)`)
	herpHireCareersURLRE = regexp.MustCompile(`(?i)^herp\.careers/v1/(?P<slug>[^/]+)`)

	// herpRemoteLabels maps the upstream remote enum to the label the site shows,
	// the Latin alias that makes location:"remote" work, and the shared
	// workplaceType filter value.
	//
	// Note the missing third mode: a null jobRemoteworkType means the company
	// said nothing, not that the role is on-site, so herp never emits the
	// "On-site" value the other workplaceType adapters can.
	herpRemoteLabels = map[herp.JobJobRemoteworkType]struct {
		ja        string
		en        string
		workplace string
	}{
		herp.JobJobRemoteworkTypeFULLREMOTEWORK:   {"フルリモート", "Remote", "Remote"},
		herp.JobJobRemoteworkTypeHYBRIDREMOTEWORK: {"ハイブリッドリモート", "Hybrid remote", "Hybrid"},
	}

	herpSalarySpecs = map[herp.SalaryPeriod]herpSalarySpec{
		herp.SalaryPeriodANNUAL:  {"年収", 10000, "万円"},
		herp.SalaryPeriodMONTHLY: {"月給", 10000, "万円"},
		herp.SalaryPeriodDAILY:   {"日給", 1, "円"},
		herp.SalaryPeriodHOURLY:  {"時給", 1, "円"},
	}

	// herpPrefectureRomaji maps the JIS prefecture code to its romanized name.
	// The upstream only ships Japanese place names; without these, an
	// English-language location search would silently match nothing.
	herpPrefectureRomaji = map[string]string{
		"01": "Hokkaido", "02": "Aomori", "03": "Iwate", "04": "Miyagi", "05": "Akita", "06": "Yamagata", "07": "Fukushima", "08": "Ibaraki",
		"09": "Tochigi", "10": "Gunma", "11": "Saitama", "12": "Chiba", "13": "Tokyo", "14": "Kanagawa", "15": "Niigata", "16": "Toyama",
		"17": "Ishikawa", "18": "Fukui", "19": "Yamanashi", "20": "Nagano", "21": "Gifu", "22": "Shizuoka", "23": "Aichi", "24": "Mie",
		"25": "Shiga", "26": "Kyoto", "27": "Osaka", "28": "Hyogo", "29": "Nara", "30": "Wakayama", "31": "Tottori", "32": "Shimane",
		"33": "Okayama", "34": "Hiroshima", "35": "Yamaguchi", "36": "Tokushima", "37": "Kagawa", "38": "Ehime", "39": "Kochi", "40": "Fukuoka",
		"41": "Saga", "42": "Nagasaki", "43": "Kumamoto", "44": "Oita", "45": "Miyazaki", "46": "Kagoshima", "47": "Okinawa",
	}
)

// HerpAdapter serves companies listed on HERP Career, the job media that
// republishes the boards of HERP Hire ATS tenants. One request returns a
// company's whole board with full posting text, so all search, filter, and
// detail behavior is implemented over that dump.
type HerpAdapter struct {
	dumpAdapter
	hc      *http.Client
	baseURL string
}

func NewHerpAdapter(hc *http.Client, dumpCache *DumpCache) *HerpAdapter {
	a := &HerpAdapter{hc: hc, baseURL: "https://herp.careers"}
	meta := newRosterMeta("herp", herp.Companies, herp.CompaniesBySlug,
		func(c herp.Company) string { return c.Slug },
		func(c herp.Company) string { return c.Name },
		herp.Company.CareersURL, true,
		// ParseCareersURL recognizes both herp.careers URL shapes. Unlike join, it
		// accepts slugs outside the curated roster: one request settles whether a
		// slug resolves. The HERP Hire form is accepted for convenience even though
		// its tenant set is wider than HERP Career's — a tenant missing from the
		// media surfaces as the not-listed error from Search or Detail.
		func(u *url.URL) (string, bool) {
			for _, re := range []*regexp.Regexp{herpCareersURLRE, herpHireCareersURLRE} {
				if slug, ok := matchCareersSlug(re, u); ok {
					return strings.ToLower(slug), true
				}
			}
			return "", false
		})
	a.dumpAdapter = dumpAdapter{
		metaAdapter: meta,
		dumpCache:   dumpCache,
		normSlug:    strings.ToLower,
		load:        a.fetchDump,
	}
	return a
}

func (a *HerpAdapter) Detail(ctx context.Context, slug, jobID string) (*JobDetail, error) {
	jobs, side, err := a.dump(ctx, slug)
	if err != nil {
		return nil, err
	}
	board, _ := side.(*herp.CompanyBoard)
	if board == nil {
		return nil, fmt.Errorf("herp: internal: missing board for %q", strings.ToLower(slug))
	}
	d, err := detailFromDump(jobs, a.name, slug, jobID, cmp.Or(board.CompanyName, slug), false)
	if err != nil {
		return nil, err
	}
	d.Description = joinNonEmpty("\n\n", d.Description, herpCompanySection(board))
	return d, nil
}

func (a *HerpAdapter) fetchDump(ctx context.Context, slug string) ([]dumpJob, any, error) {
	client, err := herp.NewClient(a.baseURL, herp.WithClient(a.hc))
	if err != nil {
		return nil, nil, fmt.Errorf("herp: create client for %q: %w", slug, err)
	}
	res, err := client.GetCompany(ctx, herp.GetCompanyParams{Slug: slug})
	if err != nil {
		return nil, nil, fmt.Errorf("herp: fetch company %q: %w", slug, err)
	}
	cr, ok := res.(*herp.CompanyResponse)
	if !ok {
		if _, isErr := res.(*herp.ErrorResponse); isErr {
			// The upstream 404 body carries no usable message, so name the one
			// cause that actually matters: HERP Career lists fewer companies
			// than HERP Hire hosts.
			return nil, nil, fmt.Errorf("herp: company %q is not listed on HERP Career (herp.careers/careers)", slug)
		}
		return nil, nil, fmt.Errorf("herp: unexpected response type %T", res)
	}
	board := &cr.Company
	jobs := make([]dumpJob, 0, len(board.Jobs))
	for _, j := range board.Jobs {
		loc := herpLocation(&j)
		posted, _ := parseTimeLayouts(j.JobPublishedAt, time.RFC3339)
		// Pick the surface that can actually take an application, because
		// JobSummary.URL is where the applicant is handed off.
		// companyIsApplicationEnabled governs the HERP Career media pages only: when
		// a company opts out there, its media page renders without an apply action
		// while its HERP Hire career page still accepts applications.
		jobURL := fmt.Sprintf("%s/careers/companies/%s/jobs/%s", a.baseURL, slug, j.ID)
		if !board.CompanyIsApplicationEnabled.Or(true) {
			jobURL = fmt.Sprintf("%s/v1/%s/%s", a.baseURL, slug, j.ID)
		}
		var orgParts []string
		for _, r := range j.JobRoles {
			orgParts = appendDistinct(appendDistinct(orgParts, r.Name), r.ParentJobRoleName)
		}
		jobs = append(jobs, dumpJob{
			summary: JobSummary{
				JobID:    j.ID,
				Title:    j.Name,
				Location: loc.display,
				PostedAt: isoDate(posted),
				URL:      jobURL,
			},
			sortKey:     posted,
			orgUnit:     strings.Join(orgParts, " / "),
			description: herpDescription(&j),
			locations:   loc.search,
			fields:      herpFields(&j, loc),
			isRemote:    loc.isRemote,
		})
	}
	return jobs, board, nil
}

// herpLocationText is one posting's location rendered three ways: what to
// show, what to match against, and whether "remote" should hit it.
type herpLocationText struct {
	display     string
	search      string
	prefectures []string
	cities      []string
	isRemote    bool
}

// herpLocation composes a posting's location. Structured entries win; the
// free-text field is the fallback; the remote label is appended, or stands
// alone when there is nothing else. An absent location stays empty rather
// than being guessed at.
func herpLocation(j *herp.Job) herpLocationText {
	var out herpLocationText
	var parts, aliases []string
	for _, l := range j.JobLocations {
		city := l.CityName.Or("")
		out.prefectures = appendDistinct(out.prefectures, l.PrefName)
		out.cities = appendDistinct(out.cities, city)
		// Japanese address order, so both "東京都" and "中央区" stay
		// substrings of the composed text.
		parts = appendDistinct(parts, l.PrefName+city)
		aliases = appendDistinct(aliases, herpPrefectureRomaji[l.PrefCode])
	}
	if len(parts) == 0 {
		firstLine, _, _ := strings.Cut(strings.TrimSpace(j.Location), "\n")
		parts = appendDistinct(parts, strings.TrimSpace(firstLine))
	}
	// The structured entries drive the concise display, but they routinely
	// drop detail the company did write out: a posting can name 京都市上京区
	// in the free text while its Kyoto entry carries a null city. Index the
	// whole upstream string so cities, stations, and addresses stay findable.
	aliases = appendDistinct(aliases, strings.Join(strings.Fields(j.Location), " "))
	if label, ok := herpRemoteLabels[j.JobRemoteworkType.Or("")]; ok {
		out.isRemote = true
		parts = appendDistinct(parts, label.ja)
		aliases = appendDistinct(aliases, label.en)
	}
	out.display = strings.Join(parts, "; ")
	// search is a superset of display: everything shown stays findable, and
	// the romanized aliases add Latin-script reach on a board whose location
	// text is otherwise Japanese-only.
	out.search = strings.Join(append(parts, aliases...), "; ")
	return out
}

func herpFields(j *herp.Job, loc herpLocationText) map[string][]string {
	fields := make(map[string][]string, 6)
	var roles, categories, employment []string
	for _, r := range j.JobRoles {
		roles = appendDistinct(roles, r.Name)
		categories = appendDistinct(categories, r.ParentJobRoleName)
	}
	for _, e := range j.JobEmploymentTypeIds {
		employment = appendDistinct(employment, string(e))
	}
	setField(fields, "jobRole", roles...)
	setField(fields, "jobCategory", categories...)
	setField(fields, "prefecture", loc.prefectures...)
	setField(fields, "city", loc.cities...)
	setField(fields, "employmentType", employment...)
	// workplaceType is the shared key ashby, lever, and bamboohr already use,
	// with bamboohr's normalized labels rather than this upstream's enum —
	// the same dimension must not answer to two names across adapters.
	if label, ok := herpRemoteLabels[j.JobRemoteworkType.Or("")]; ok {
		setField(fields, "workplaceType", label.workplace)
	}
	return fields
}

// herpDescription renders the posting the way the site lays it out. The
// unified JobDetail has one free-text field, so everything HERP Career
// publishes about the job goes here rather than being dropped.
func herpDescription(j *herp.Job) string {
	var b strings.Builder
	updated := parseDateLayouts(j.UpdatedAt, "", time.RFC3339)
	// Application status is isApplicable alone. companyIsApplicationEnabled says
	// which surface takes applications, not whether the opening is live, and
	// folding it in marked active roles as closed (see jobURL).
	status := ""
	if applicable, ok := j.IsApplicable.Get(); ok {
		status = "停止中"
		if applicable {
			status = "受付中"
		}
	}
	for _, s := range [][2]string{
		{"求人タイトル", j.Title},
		{"仕事概要", j.Summary},
		{"必須スキル", j.RequiredSkills.Or("")},
		{"歓迎スキル", j.PreferredSkills.Or("")},
		{"求める人物像", j.Personality.Or("")},
		{"給与", herpSalary(j)},
		{"勤務地", j.Location},
		{"雇用形態", j.FormOfEmployment},
		{"勤務体系", j.WorkingConditions.Or("")},
		{"試用期間", j.Trial.Or("")},
		{"福利厚生", j.Welfare.Or("")},
		{"最終更新", updated},
		{"応募受付", status},
	} {
		writeTextSection(&b, s[0], s[1])
	}
	return b.String()
}

// herpSalary keeps the company's own wording and adds a normalized line
// derived from the parsed bounds, so a reader never has to parse the
// free-text range.
func herpSalary(j *herp.Job) string {
	s, ok := j.Salary.Get()
	if !ok {
		return ""
	}
	var rangeStr string
	minimum, hasMin := s.Minimum.Get()
	maximum, hasMax := s.Maximum.Get()
	if hasMin || hasMax {
		spec, ok := herpSalarySpecs[s.Period.Or("")]
		if !ok {
			spec = herpSalarySpec{"給与", 10000, "万円"}
		}
		fmtVal := func(v int, keep bool) string {
			if !keep {
				return ""
			}
			return strconv.FormatFloat(float64(v)/spec.div, 'f', -1, 64) + spec.unit
		}
		rangeStr = spec.label + " " + fmtVal(minimum, hasMin) + "〜" + fmtVal(maximum, hasMax)
	}
	return joinNonEmpty("\n", rangeStr, s.Text)
}

// herpCompanySection appends the startup profile HERP Career carries
// alongside the posting — funding, headcount, and who runs the company —
// which is often what decides whether the job is worth pursuing.
func herpCompanySection(board *herp.CompanyBoard) string {
	oku := func(v herp.OptNilFloat64) string {
		if amount, ok := v.Get(); ok {
			return strconv.FormatFloat(amount, 'f', -1, 64) + "億円"
		}
		return ""
	}
	var lines []string
	for _, f := range [][2]string{
		{"企業名", board.CompanyName},
		{"事業概要", board.CompanySynopsis.Or("")},
		{"業界タグ", strings.Join(board.CompanyTags, ", ")},
		{"設立", board.CompanyFoundedIn.Or("")},
		{"本社", board.CompanyHeadquarterLocation.Or("")},
		{"資本金", strings.TrimSpace(board.CompanyShareCapital.Or(""))},
		{"従業員数", herpEmployees(board)},
		{"累計調達額", oku(board.CompanyCumulativeFunding)},
		{"評価額", oku(board.CompanyValuation)},
		{"投資家", strings.Join(board.CompanyInvestors, ", ")},
		{"何を", strings.Join(board.CompanyWhat, " ")},
		{"なぜ", strings.Join(board.CompanyWhy, " ")},
		{"どこで", strings.Join(board.CompanyWhere, " ")},
		{"どうやって", strings.Join(board.CompanyHow, " ")},
		{"経営陣", herpDirectors(board)},
		{"企業サイト", board.CompanyUrl.Or("")},
	} {
		if strings.TrimSpace(f[1]) != "" {
			lines = append(lines, f[0]+": "+f[1])
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return "企業情報\n" + strings.Join(lines, "\n")
}

// herpEmployees reports headcount with its most recent earlier reading, so
// the direction of travel is visible and not just the current number.
func herpEmployees(board *herp.CompanyBoard) string {
	now, ok := board.CompanyNumberOfEmployees.Get()
	if !ok {
		return ""
	}
	out := strconv.Itoa(now) + "名"
	var oldest *herp.EmployeeCountHistory
	for i, h := range board.NumberOfEmployeesHistories {
		if oldest == nil || h.Timestamp < oldest.Timestamp {
			oldest = &board.NumberOfEmployeesHistories[i]
		}
	}
	if oldest == nil {
		return out
	}
	month, _, _ := strings.Cut(oldest.Timestamp, "T")
	return fmt.Sprintf("%s（%s時点 %d名）", out, month, oldest.CompanyNumberOfEmployees)
}

func herpDirectors(board *herp.CompanyBoard) string {
	var names []string
	for _, d := range board.Directors {
		name := d.DirectorName
		// isFounder is a property of one history entry, which often describes
		// a previous company — kaminashi's 原 康紘 founded TRIDENT, not
		// カミナシ. isInside is what ties the entry to this company.
		if slices.ContainsFunc(d.Histories, func(h herp.DirectorHistory) bool { return h.IsFounder && h.IsInside }) {
			name += "（創業者）"
		}
		names = appendDistinct(names, name)
	}
	return strings.Join(names, ", ")
}
