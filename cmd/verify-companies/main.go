// Command verify-companies verifies every curated companies.yaml entry by
// running a real search through the unified internal/ats adapters — the
// same code path the MCP server serves — and reports each entry's total
// job count. Each successful search is followed by one Detail probe on a
// sampled job, so detail-template divergence surfaces here rather than at
// release smoke testing. See
// docs/superpowers/specs/2026-07-12-verify-companies-cmd-design.md.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"text/tabwriter"
	"time"

	"github.com/peterbourgon/ff/v4"
	"github.com/peterbourgon/ff/v4/ffhelp"

	"github.com/amikai/openings-mcp/internal/ats"
	"github.com/amikai/openings-mcp/internal/provider/eightfold"
	"github.com/amikai/openings-mcp/internal/provider/mokahr"
)

// Result statuses. ERROR covers every failed search — a stale identifier
// (upstream 404) and a transient failure (timeout, 5xx) alike.
// DETAIL_ERROR means the search succeeded but the follow-up Detail probe
// on a sampled job failed — usually a detail-template divergence the
// search path never exercises. Detail carries the error message either way.
const statusOK, statusError, statusDetailError = "OK", "ERROR", "DETAIL_ERROR"

type check struct {
	adapter       ats.Adapter
	company, slug string
}

// result is one classified check: OK and DETAIL_ERROR carry the company's
// total job count; ERROR and DETAIL_ERROR carry the error message in
// Detail.
type result struct {
	Provider string `json:"provider"`
	Company  string `json:"company"`
	Slug     string `json:"slug"`
	Status   string `json:"status"`
	Jobs     int    `json:"jobs"`
	Detail   string `json:"detail,omitempty"`
}

var adapterBuilders = map[string]func(*http.Client) (ats.Adapter, error){
	"adp_myjobs": func(hc *http.Client) (ats.Adapter, error) { return ats.NewADPMyJobsAdapter(hc, nil), nil },
	"ashby": func(hc *http.Client) (ats.Adapter, error) {
		return ats.NewAshbyAdapter("https://api.ashbyhq.com", hc, nil)
	},
	"avature":  func(hc *http.Client) (ats.Adapter, error) { return ats.NewAvatureAdapter(hc), nil },
	"bamboohr": func(hc *http.Client) (ats.Adapter, error) { return ats.NewBambooHRAdapter(hc, nil), nil },
	"dayforce": func(hc *http.Client) (ats.Adapter, error) {
		return ats.NewDayforceAdapter("https://jobs.dayforcehcm.com", hc)
	},
	// Eightfold's edge 403s Go's default User-Agent instead of
	// returning JSON, so it gets its own client rather than hc.
	"eightfold": func(*http.Client) (ats.Adapter, error) {
		return ats.NewEightfoldAdapter(&http.Client{Transport: eightfold.BrowserTransport{}}), nil
	},
	"engage": func(hc *http.Client) (ats.Adapter, error) { return ats.NewEngageAdapter(hc, nil), nil },
	"greenhouse": func(hc *http.Client) (ats.Adapter, error) {
		return ats.NewGreenhouseAdapter("https://boards-api.greenhouse.io/v1", hc, nil)
	},
	"herp": func(hc *http.Client) (ats.Adapter, error) { return ats.NewHerpAdapter(hc, nil), nil },
	"hrmos": func(hc *http.Client) (ats.Adapter, error) {
		return ats.NewHrmosAdapter("https://hrmos.co", hc, nil), nil
	},
	"icims": func(hc *http.Client) (ats.Adapter, error) { return ats.NewICIMSAdapter(hc), nil },
	"join": func(hc *http.Client) (ats.Adapter, error) {
		return ats.NewJoinAdapter("https://join.com", hc, nil), nil
	},
	"lever": func(hc *http.Client) (ats.Adapter, error) {
		return ats.NewLeverAdapter("https://api.lever.co", hc, nil)
	},
	"mokahr":    func(hc *http.Client) (ats.Adapter, error) { return ats.NewMokaHRAdapter(mokahr.DefaultBaseURL, hc) },
	"oracle":    func(hc *http.Client) (ats.Adapter, error) { return ats.NewOracleAdapter(hc), nil },
	"recruitee": func(hc *http.Client) (ats.Adapter, error) { return ats.NewRecruiteeAdapter(hc, nil), nil },
	"rippling": func(hc *http.Client) (ats.Adapter, error) {
		return ats.NewRipplingAdapter("https://api.rippling.com/platform/api/ats/v1", hc, nil)
	},
	"smartrecruiters": func(hc *http.Client) (ats.Adapter, error) {
		return ats.NewSmartRecruitersAdapter("https://api.smartrecruiters.com", hc)
	},
	"successfactors": func(hc *http.Client) (ats.Adapter, error) { return ats.NewSuccessFactorsAdapter(hc), nil },
	"teamtailor":     func(hc *http.Client) (ats.Adapter, error) { return ats.NewTeamtailorAdapter(hc, nil), nil },
	"ultipro":        func(hc *http.Client) (ats.Adapter, error) { return ats.NewUltiProAdapter(hc), nil },
	"workable": func(hc *http.Client) (ats.Adapter, error) {
		return ats.NewWorkableAdapter("https://apply.workable.com", hc)
	},
	"workday": func(hc *http.Client) (ats.Adapter, error) { return ats.NewWorkdayAdapter(hc), nil },
}

// providerOrder fixes the --provider default and the report's grouping order.
var providerOrder = slices.Sorted(maps.Keys(adapterBuilders))

func main() { os.Exit(runMain()) }

func runMain() int {
	fs := ff.NewFlagSet("verify-companies")
	all := strings.Join(providerOrder, ",")
	providers := fs.StringLong("provider", all, "comma-separated subset of "+all)
	timeout := fs.DurationLong("timeout", 300*time.Second, "per-request timeout")
	concurrency := fs.IntLong("concurrency", 8, "number of concurrent checks")
	format := fs.StringEnumLong("format", "output format", "text", "json")

	cmd := &ff.Command{
		Name:  "verify-companies",
		Usage: "verify-companies [--provider LIST] [--timeout D] [--concurrency N] [--format text|json]",
		Flags: fs,
		Exec: func(ctx context.Context, _ []string) error {
			names, err := parseProviders(*providers)
			if err != nil {
				return err
			}
			if *concurrency < 1 {
				return fmt.Errorf("--concurrency must be at least 1, got %d", *concurrency)
			}
			adapters, err := buildAdapters(names)
			if err != nil {
				return err
			}
			var checks []check
			for _, a := range adapters {
				for _, c := range a.Roster() {
					checks = append(checks, check{adapter: a, company: c.Name, slug: c.Slug})
				}
			}
			results := runChecks(ctx, checks, *timeout, *concurrency)
			if err := printResults(*format, results); err != nil {
				return err
			}
			if _, errs, _ := tally(results); errs > 0 {
				return errChecksFailed
			}
			return nil
		},
	}
	if err := cmd.Parse(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, ffhelp.Command(cmd))
		if errors.Is(err, ff.ErrHelp) {
			return 0
		}
		fmt.Fprintln(os.Stderr, "err:", err)
		return 1
	}
	if err := cmd.Run(context.Background()); err != nil {
		if !errors.Is(err, errChecksFailed) {
			fmt.Fprintln(os.Stderr, "err:", err)
		}
		return 1
	}
	return 0
}

var errChecksFailed = errors.New("checks failed")

// parseProviders validates the --provider list and returns it in
// providerOrder so the report grouping is stable regardless of input order.
func parseProviders(list string) ([]string, error) {
	selected := make(map[string]struct{})
	for name := range strings.SplitSeq(list, ",") {
		name = strings.ToLower(strings.TrimSpace(name))
		if _, ok := adapterBuilders[name]; !ok {
			return nil, fmt.Errorf("unknown provider %q (want any of %s)", name, strings.Join(providerOrder, ", "))
		}
		selected[name] = struct{}{}
	}
	return slices.Sorted(maps.Keys(selected)), nil
}

// buildAdapters constructs the selected adapters with the same base URLs
// cmd/openings-mcp/main.go uses.
func buildAdapters(names []string) ([]ats.Adapter, error) {
	hc := &http.Client{}
	adapters := make([]ats.Adapter, 0, len(names))
	for _, name := range names {
		a, err := adapterBuilders[name](hc)
		if err != nil {
			return nil, fmt.Errorf("build %s adapter: %w", name, err)
		}
		adapters = append(adapters, a)
	}
	return adapters, nil
}

// runChecks executes checks through a worker pool of size concurrency and
// returns results in check order. Recruitee's public API rate-limits hard
// around concurrent board fetches (HTTP 429 at the default pool size), so
// recruitee checks share a tighter sub-cap of at most 2 workers without
// raising overall concurrency past the user-requested limit.
func runChecks(ctx context.Context, checks []check, timeout time.Duration, concurrency int) []result {
	results := make([]result, len(checks))
	sem, recruiteeSem := make(chan struct{}, concurrency), make(chan struct{}, min(2, concurrency))
	var wg sync.WaitGroup
	for i, c := range checks {
		wg.Go(func() {
			// Provider-specific caps first so waiters on a tight sub-cap
			// (Recruitee) do not occupy global slots and starve other
			// providers while queued on the Recruitee semaphore.
			if c.adapter.Name() == "recruitee" {
				recruiteeSem <- struct{}{}
				defer func() { <-recruiteeSem }()
			}
			sem <- struct{}{}
			defer func() { <-sem }()
			results[i] = c.do(ctx, timeout)
		})
	}
	wg.Wait()
	return results
}

// do searches page 1 for the entry, follows up with one Detail probe on
// the first job, and classifies the outcome. The probe catches
// detail-template divergence (e.g. issue #196) that the search path never
// exercises; zero-job boards have nothing to probe and stay OK. A nonzero
// total with an empty page 1 (the adapter dropped every summary, e.g.
// Workday entries without externalPath) is DETAIL_ERROR too: the detail
// path cannot be verified. Each of the two requests gets its own timeout.
func (c check) do(ctx context.Context, timeout time.Duration) result {
	r := result{Provider: c.adapter.Name(), Company: c.company, Slug: c.slug}
	sCtx, sCancel := context.WithTimeout(ctx, timeout)
	res, err := c.adapter.Search(sCtx, c.slug, ats.SearchParams{Page: 1})
	sCancel()
	if err != nil {
		r.Status, r.Detail = statusError, err.Error()
		return r
	}
	r.Status, r.Jobs = statusOK, res.TotalCount
	switch {
	case len(res.Jobs) > 0:
		jobID := res.Jobs[0].JobID
		dCtx, dCancel := context.WithTimeout(ctx, timeout)
		_, err := c.adapter.Detail(dCtx, c.slug, jobID)
		dCancel()
		if err != nil {
			r.Status, r.Detail = statusDetailError, fmt.Sprintf("detail %s: %s", jobID, err)
		}
	case res.TotalCount > 0:
		r.Status, r.Detail = statusDetailError, fmt.Sprintf("search reported %d jobs but page 1 carried no probeable job", res.TotalCount)
	}
	return r
}

// Text output writes one line per entry plus a summary. Jobs is shown
// whenever the search succeeded (OK and DETAIL_ERROR); Detail only for
// failures, where it explains which request failed and why.
func printResults(format string, results []result) error {
	ok, errs, zero := tally(results)
	if format == "json" {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(struct {
			Results []result       `json:"results"`
			Summary map[string]int `json:"summary"`
		}{results, map[string]int{"ok": ok, "error": errs, "zero_job": zero}})
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	for _, r := range results {
		jobs, detail := "", r.Detail
		if r.Status != statusError {
			jobs = strconv.Itoa(r.Jobs)
		}
		if r.Status == statusOK {
			detail = ""
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", r.Status, r.Provider, r.Company, r.Slug, jobs, detail)
	}
	w.Flush()
	fmt.Printf("\ntotal %d: ok %d, error %d, zero-job %d\n", len(results), ok, errs, zero)
	return nil
}

// tally counts results per status; zero counts the OK entries whose board
// is live but currently lists no jobs.
func tally(results []result) (ok, errs, zero int) {
	for _, r := range results {
		if r.Status == statusOK {
			ok++
			if r.Jobs == 0 {
				zero++
			}
		} else {
			errs++
		}
	}
	return ok, errs, zero
}
