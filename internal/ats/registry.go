package ats

import (
	"cmp"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// registryEntry binds one resolved company to the adapter that serves it.
type registryEntry struct {
	adapter Adapter
	slug    string
	name    string
}

// suggestEntry precomputes normalized forms of one roster entry's slug and
// display name so missed lookups don't re-normalize 41k+ rows.
type suggestEntry struct {
	slug       string
	name       string
	normSlug   string
	normName   string
	opaqueSlug bool
}

// minReverseSubstringRunes blocks 1–3 character roster slugs ("ab", "as",
// "ey", "is", "qa", "arm", "ing") from matching as embedded substrings inside
// longer typo queries like "databrcks" and crowding out 1-edit matches.
const minReverseSubstringRunes = 4

// Registry is the read-only union of every adapter's roster, built once at
// startup. It owns name resolution; adapters never see unresolved input.
//
// The same normalized slug or display name can belong to entries from
// different adapters — ATS-local identifiers were never a shared
// namespace. bySlug and byName therefore map to every entry sharing a key,
// and [Registry.Resolve] disambiguates when more than one survives.
type Registry struct {
	adapters []Adapter                  // registration order; polled for careers-URL input
	bySlug   map[string][]registryEntry // key: normalize(slug)
	byName   map[string][]registryEntry // key: normalize(display name)
	entries  []suggestEntry             // one entry per roster row, for suggestions
	// entryCount is the number of roster rows across every adapter — the
	// figure the miss error advertises. It is not len(bySlug) or
	// len(byName): those count distinct normalized keys, which undercounts
	// once cross-adapter collisions share a key.
	entryCount int
}

// careersHostPatternsByAdapter maps each known adapter name to the
// careers-page URL shape it recognizes, so the "unrecognized careers URL"
// error only advertises hosts the registry actually has an adapter for.
var careersHostPatternsByAdapter = map[string]string{
	"workday":         "<tenant>.<wd*>.myworkdayjobs.com/<site>",
	"adp_myjobs":      "myjobs.adp.com/<slug>",
	"avature":         "<tenant>.avature.net/<portal> (custom-domain portals via roster only)",
	"bamboohr":        "<company>.bamboohr.com/careers",
	"greenhouse":      "job-boards.greenhouse.io/<board>",
	"hrmos":           "hrmos.co/pages/<slug>",
	"lever":           "jobs.lever.co/<org>",
	"ashby":           "jobs.ashbyhq.com/<org>",
	"teamtailor":      "<company>[.na|.au].teamtailor.com/jobs",
	"recruitee":       "<company>.recruitee.com",
	"herp":            "herp.careers/careers/companies/<company> (also herp.careers/v1/<company>)",
	"engage":          "en-gage.net/<company>",
	"eightfold":       "<tenant>.eightfold.ai/careers (roster tenants only)",
	"successfactors":  "jobs.<company>.com/search (roster tenants only)",
	"smartrecruiters": "jobs.smartrecruiters.com/<company>",
	"workable":        "apply.workable.com/<company>",
	"rippling":        "ats.rippling.com/<board>/jobs",
	"icims":           "careers-<slug>.icims.com/jobs/search",
	"oracle":          "<fusion>.oraclecloud.com/hcmUI/CandidateExperience/<lang>/sites/<site>/jobs",
	"join":            "join.com/companies/<company> (roster companies only)",
	"mokahr":          "app.mokahr.com/<social-recruitment|campus[_-]apply|campus[_-]recruitment>/<org>/<siteId>",
	"ultipro":         "recruiting<N>.ultipro.com/<companyCode>/JobBoard/<boardId>",
	"dayforce":        "jobs.dayforcehcm.com/[<culture>/]<namespace>/<jobBoardCode>",
}

// CompanyCandidate is one human-readable choice in a [CompanyResolution].
// CareersURL is empty when the owning adapter has no public URL for this
// entry; Provider is carried for logs and debug tooling and is never
// rendered in MCP-facing text.
type CompanyCandidate struct {
	Name       string
	CareersURL string
	Provider   string
}

// CompanyResolution is the successful result of resolving a company input.
// It may contain one exact match or multiple choices that the caller must
// disambiguate with the user.
type CompanyResolution struct {
	entries []registryEntry
}

// IsAmbiguous reports whether the input matched more than one company.
func (r CompanyResolution) IsAmbiguous() bool {
	return len(r.entries) > 1
}

// Single returns the adapter and provider-local slug when exactly one company
// matched.
func (r CompanyResolution) Single() (Adapter, string, bool) {
	if len(r.entries) != 1 {
		return nil, "", false
	}
	entry := r.entries[0]
	return entry.adapter, entry.slug, true
}

// Candidates returns the human-readable choices in registration order.
func (r CompanyResolution) Candidates() []CompanyCandidate {
	candidates := make([]CompanyCandidate, 0, len(r.entries))
	for _, entry := range r.entries {
		candidate := CompanyCandidate{
			Name:     entry.name,
			Provider: entry.adapter.Name(),
		}
		if url, ok := entry.adapter.CareersURL(entry.slug); ok {
			candidate.CareersURL = url
		}
		candidates = append(candidates, candidate)
	}
	return candidates
}

// Select returns the adapter and provider-local slug for a candidate index.
func (r CompanyResolution) Select(index int) (Adapter, string, bool) {
	if index < 0 || index >= len(r.entries) {
		return nil, "", false
	}
	entry := r.entries[index]
	return entry.adapter, entry.slug, true
}

// NewRegistry unions the adapters' rosters. Cross-adapter slug and name
// collisions are expected — ATS-local identifiers are only unique within
// their own ATS — so they are indexed for [Registry.Resolve] to
// disambiguate at lookup time, not rejected here.
//
// A collision within one adapter's own roster stays a fatal curation bug:
// two rows sharing a slug would render the same careers URL, so a retry
// could never disambiguate them, and two rows sharing a name in a roster
// this repo owns outright has no upstream cause.
//
// An entry whose adapter cannot render a careers URL for it (CareersURL
// returns ok=false) is required to have a normalized name that collides
// with no other entry's normalized name or slug: that name is the only
// retry a caller can offer for it, so the name must resolve uniquely.
func NewRegistry(adapters ...Adapter) (*Registry, error) {
	r := &Registry{
		adapters: adapters,
		bySlug:   make(map[string][]registryEntry),
		byName:   make(map[string][]registryEntry),
	}
	var allEntries []registryEntry
	for _, a := range adapters {
		localSlugs := make(map[string]string) // normalized -> original slug, this adapter's roster only
		localNames := make(map[string]string) // normalized -> original name, this adapter's roster only
		for _, c := range a.Roster() {
			e := registryEntry{adapter: a, slug: c.Slug, name: c.Name}

			slugKey := normalize(c.Slug)
			if prev, ok := localSlugs[slugKey]; ok {
				return nil, fmt.Errorf("ats: company slug %q from %s collides with %q in the same roster", c.Slug, a.Name(), prev)
			}
			localSlugs[slugKey] = c.Slug

			nameKey := normalize(c.Name)
			if prev, ok := localNames[nameKey]; ok {
				return nil, fmt.Errorf("ats: company name %q from %s collides with %q in the same roster", c.Name, a.Name(), prev)
			}
			localNames[nameKey] = c.Name

			r.bySlug[slugKey] = append(r.bySlug[slugKey], e)
			r.byName[nameKey] = append(r.byName[nameKey], e)
			allEntries = append(allEntries, e)
			r.entries = append(r.entries, suggestEntry{
				slug:       c.Slug,
				name:       c.Name,
				normSlug:   slugKey,
				normName:   nameKey,
				opaqueSlug: isOpaqueSlug(c.Slug),
			})
			r.entryCount++
		}
	}

	for _, e := range allEntries {
		if _, ok := e.adapter.CareersURL(e.slug); ok {
			continue
		}
		nameKey := normalize(e.name)
		for _, other := range r.byName[nameKey] {
			if other != e {
				return nil, fmt.Errorf("ats: company %q from %s has no careers URL and its name collides with %q from %s; its name-only retry could not resolve uniquely",
					e.name, e.adapter.Name(), other.name, other.adapter.Name())
			}
		}
		for _, other := range r.bySlug[nameKey] {
			if other != e {
				return nil, fmt.Errorf("ats: company %q from %s has no careers URL and its name collides with slug %q from %s; its name-only retry could not resolve uniquely",
					e.name, e.adapter.Name(), other.slug, other.adapter.Name())
			}
		}
	}

	return r, nil
}

// isOpaqueSlug reports whether a roster slug is a URL, host, or multi-segment
// path identifier (e.g. Oracle "host/CX_1", Avature "https://...", MokaHR
// "org/siteId", Dayforce "ns/board", Teamtailor "career.teamtailor.com")
// rather than a human-readable company token.
func isOpaqueSlug(slug string) bool {
	return strings.ContainsAny(slug, "/.")
}

// Lookup performs an exact O(1) resolution by careers URL, roster slug, or
// display name without computing fuzzy suggestions on a miss.
func (r *Registry) Lookup(company string) (CompanyResolution, bool) {
	key := normalize(company)
	if key == "" {
		return CompanyResolution{}, false
	}
	res, _ := r.lookupNormalized(company, key)
	return res, len(res.entries) > 0
}

func (r *Registry) lookupNormalized(company, key string) (res CompanyResolution, urlShaped bool) {
	if u, ok := parseCareersInput(company); ok {
		urlShaped = true
		for _, a := range r.adapters {
			if slug, ok := a.ParseCareersURL(u); ok {
				return CompanyResolution{
					entries: []registryEntry{{adapter: a, slug: slug}},
				}, true
			}
		}
	}
	candidates := r.candidates(key)
	if len(candidates) == 0 {
		return CompanyResolution{}, urlShaped
	}
	return CompanyResolution{entries: candidates}, urlShaped
}

// Resolve maps a user-supplied company string to a [CompanyResolution]. The
// input can be a roster slug, a display name, or a careers URL. A selected
// slug is not always a roster key: a careers URL for a company outside the
// roster resolves to whatever slug the owning adapter minted via
// [Adapter.ParseCareersURL] (Workday mints the canonical careers URL).
//
// A careers URL is authoritative and answers immediately. Anything else —
// including a URL shape no adapter recognizes — falls through to the
// roster union of slug and name hits. One or more hits are a successful
// resolution; callers decide how to handle multiple choices. Zero returns
// a teaching error with either the closest roster names/slugs or the supported
// careers-page hosts when the input was URL-shaped.
func (r *Registry) Resolve(company string) (CompanyResolution, error) {
	key := normalize(company)
	if key == "" {
		return CompanyResolution{}, errors.New("company is required")
	}

	res, urlShaped := r.lookupNormalized(company, key)
	if len(res.entries) > 0 {
		return res, nil
	}
	if urlShaped {
		return CompanyResolution{}, fmt.Errorf("unrecognized careers URL %q; supported careers-page hosts: %s", company, strings.Join(r.careersHostPatterns(), ", "))
	}
	return CompanyResolution{}, fmt.Errorf("unknown company %q; closest matches: %s. %d companies are supported — pass one of the suggested names or slugs",
		company, strings.Join(r.suggest(key, 3), ", "), r.entryCount)
}

// candidates returns the deduplicated union of bySlug[key] and byName[key],
// with identity (adapter, slug) — an entry whose slug and name both
// normalize to key (common when the two already match, e.g. "bunq") must
// collapse to one candidate rather than becoming ambiguous with itself.
func (r *Registry) candidates(key string) []registryEntry {
	slugHits, nameHits := r.bySlug[key], r.byName[key]
	if len(slugHits) == 0 && len(nameHits) == 0 {
		return nil
	}
	seen := make(map[registryEntry]bool, len(slugHits)+len(nameHits))
	out := make([]registryEntry, 0, len(slugHits)+len(nameHits))
	for _, e := range slugHits {
		if !seen[e] {
			seen[e] = true
			out = append(out, e)
		}
	}
	for _, e := range nameHits {
		if !seen[e] {
			seen[e] = true
			out = append(out, e)
		}
	}
	return out
}

// careersHostPatterns lists the careers-page URL shapes for r's registered
// adapters, in registration order.
func (r *Registry) careersHostPatterns() []string {
	patterns := make([]string, 0, len(r.adapters))
	for _, a := range r.adapters {
		if p, ok := careersHostPatternsByAdapter[a.Name()]; ok {
			patterns = append(patterns, p)
		}
	}
	return patterns
}

// NormalizeKey folds case and strips everything except Unicode letters and
// digits, matching the registry's slug and display-name lookup key.
func NormalizeKey(s string) string {
	return normalize(s)
}

// normalize folds case and strips everything but letters and digits, so
// "Workday, Inc." and "workday inc" collide on purpose.
func normalize(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

type scoredSuggestion struct {
	label   string
	normKey string
	dist    int
	diff    int
}

func compareScoredSuggestions(a, b scoredSuggestion) int {
	return cmp.Or(
		cmp.Compare(a.dist, b.dist),
		cmp.Compare(a.diff, b.diff),
		strings.Compare(a.label, b.label),
	)
}

type levenshteinScratch struct {
	runes []rune
	prev  []int
	curr  []int
}

// suggest ranks roster companies for a missed lookup against normalized
// slugs and display names while maintaining only a top-n buffer deduplicated
// by normalized label:
//   - prefix hits (dist 0) and forward substrings (dist 1) rank first;
//   - 1-edit typos (dist 1) beat shorter reverse-substring matches (dist 2);
//   - reverse substrings require >= 4 runes so 1–3 char slugs ("ab", "is")
//     cannot hijack unrelated typo queries;
//   - opaque URL/host/path slugs (containing '/' or '.') score via display
//     name so boilerplate host substrings never leak raw endpoints into suggestions.
func (r *Registry) suggest(key string, n int) []string {
	if n <= 0 || len(r.entries) == 0 {
		return nil
	}
	keyRunes := []rune(key)
	var scratch levenshteinScratch
	top := make([]scoredSuggestion, 0, n)

	for _, e := range r.entries {
		cutoff := -1
		if len(top) == n {
			cutoff = top[n-1].dist
		}

		var cand scoredSuggestion
		if e.opaqueSlug && e.normName != "" {
			nDist, nDiff := scoreSuggestionCandidate(key, keyRunes, e.normName, cutoff, &scratch)
			cand = scoredSuggestion{label: e.name, normKey: e.normName, dist: nDist, diff: nDiff}
		} else {
			sDist, sDiff := scoreSuggestionCandidate(key, keyRunes, e.normSlug, cutoff, &scratch)
			label, normKey, dist, diff := e.slug, e.normSlug, sDist, sDiff
			if e.normName != "" && e.normName != e.normSlug {
				nDist, nDiff := scoreSuggestionCandidate(key, keyRunes, e.normName, cutoff, &scratch)
				if cmp.Or(cmp.Compare(nDist, sDist), cmp.Compare(nDiff, sDiff)) < 0 {
					dist, diff = nDist, nDiff
					if sDist > 2 {
						label, normKey = e.name, e.normName
					}
				}
			}
			cand = scoredSuggestion{label: label, normKey: normKey, dist: dist, diff: diff}
		}

		top = insertTopSuggestion(top, cand, n)
	}

	out := make([]string, 0, len(top))
	for _, item := range top {
		out = append(out, item.label)
	}
	return out
}

func insertTopSuggestion(top []scoredSuggestion, cand scoredSuggestion, n int) []scoredSuggestion {
	for i := range top {
		if top[i].normKey != cand.normKey {
			continue
		}
		if compareScoredSuggestions(cand, top[i]) < 0 {
			top[i] = cand
			for j := i; j > 0 && compareScoredSuggestions(top[j], top[j-1]) < 0; j-- {
				top[j], top[j-1] = top[j-1], top[j]
			}
		}
		return top
	}

	if len(top) == n {
		if compareScoredSuggestions(cand, top[n-1]) >= 0 {
			return top
		}
		top[n-1] = cand
	} else {
		top = append(top, cand)
	}
	for j := len(top) - 1; j > 0 && compareScoredSuggestions(top[j], top[j-1]) < 0; j-- {
		top[j], top[j-1] = top[j-1], top[j]
	}
	return top
}

func scoreSuggestionCandidate(key string, keyRunes []rune, cand string, cutoff int, scratch *levenshteinScratch) (dist, diff int) {
	if cand == "" {
		return len(keyRunes) + 100, len(keyRunes) + 100
	}
	candLen := utf8.RuneCountInString(cand)
	diff = candLen - len(keyRunes)
	if diff < 0 {
		diff = -diff
	}
	switch {
	case strings.HasPrefix(cand, key):
		return 0, diff
	case strings.Contains(cand, key):
		return 1, diff
	case candLen >= minReverseSubstringRunes && strings.Contains(key, cand):
		return min(diff, 2), diff
	default:
		if cutoff >= 0 && diff > max(cutoff, 2) {
			return diff, diff
		}
		return levenshteinRunes(keyRunes, cand, scratch), diff
	}
}

// levenshtein computes the rune edit distance between a and b.
func levenshtein(a, b string) int {
	var scratch levenshteinScratch
	return levenshteinRunes([]rune(a), b, &scratch)
}

// levenshteinRunes computes the two-row edit distance reusing caller-owned
// rune and row buffers across candidates.
func levenshteinRunes(ar []rune, b string, scratch *levenshteinScratch) int {
	scratch.runes = scratch.runes[:0]
	for _, r := range b {
		scratch.runes = append(scratch.runes, r)
	}
	br := scratch.runes
	need := len(br) + 1
	if cap(scratch.prev) < need {
		scratch.prev = make([]int, need)
		scratch.curr = make([]int, need)
	}
	prev := scratch.prev[:need]
	curr := scratch.curr[:need]
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ar); i++ {
		curr[0] = i
		for j := 1; j <= len(br); j++ {
			cost := 1
			if ar[i-1] == br[j-1] {
				cost = 0
			}
			curr[j] = min(prev[j]+1, curr[j-1]+1, prev[j-1]+cost)
		}
		prev, curr = curr, prev
	}
	return prev[len(br)]
}
