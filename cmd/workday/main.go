package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/peterbourgon/ff/v4"
	"golang.org/x/sync/errgroup"

	"github.com/amikai/openings-mcp/internal/cli"
	workday "github.com/amikai/openings-mcp/internal/provider/workday"
)

// maxConcurrentDetailFetches caps how many job-detail requests runSearch
// fires at once — fetchJobResult never returns an error, so the only reason
// to bound it is being a considerate caller of someone else's career site
// rather than firing --limit-many requests in a single burst.
const maxConcurrentDetailFetches = 5

func main() {
	root, rootFS, timeout, format := cli.NewRoot("workday", "workday --tenant TENANT [FLAGS] <companies|facets|search> [FLAGS]")
	tenant := rootFS.StringLong("tenant", "", "confirmed Workday tenant slug, e.g. 3m, att (see 'workday companies' for the full list)")

	withClient := func(cmd string, rawFacets *[]string,
		fn func(context.Context, workday.Company, *workday.TenantClient, workday.AppliedFacets) error) func(context.Context, []string) error {
		return func(ctx context.Context, args []string) error {
			if err := cli.NoArgs(cmd, args); err != nil {
				return err
			}
			if *tenant == "" {
				return errors.New("--tenant is required")
			}
			c, ok := workday.CompaniesByTenant[strings.ToLower(*tenant)]
			if !ok {
				return fmt.Errorf("tenant %q not found; run 'workday companies' to see supported tenants", *tenant)
			}
			// --facet turns repeated "--facet name=id" flag values into an
			// AppliedFacets map. Repeating the same name appends to that facet's id
			// list (OR'd within a facet); different names key different facets (AND'd
			// together) — matches AppliedFacets's map[string][]string shape 1:1.
			af := workday.AppliedFacets{}
			for _, f := range *rawFacets {
				name, id, ok := strings.Cut(f, "=")
				if !ok || name == "" || id == "" {
					return fmt.Errorf("invalid --facet %q, want name=id", f)
				}
				af[name] = append(af[name], id)
			}
			client, err := workday.NewTenantClient()
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(ctx, *timeout)
			defer cancel()
			return fn(ctx, c, client, af)
		}
	}

	cli.Sub(root, "companies", "workday companies [--format text|json]",
		"list confirmed Workday tenants (company name and tenant slug)",
		func(_ *ff.FlagSet) func(context.Context, []string) error {
			return func(_ context.Context, args []string) error {
				if err := cli.NoArgs("companies", args); err != nil {
					return err
				}
				return cli.PrintCompanies(*format, workday.Companies, func(c workday.Company) string {
					return fmt.Sprintf("%s (%s)", c.Name, c.Tenant)
				})
			}
		})

	// The facets subcommand discovers a tenant's current facet tree via a search whose only
	// job is to read back JobsResponse.Facets — Limit is 1 because the actual
	// jobPostings aren't used here (see openapi.yaml's note that every /jobs
	// response, filtered or not, carries the full current facet tree).
	cli.Sub(root, "facets", "workday --tenant TENANT facets [--search-text TEXT] [--facet name=id ...] [--format text|json]",
		"discover a tenant's current facet tree (categories, locations, ...)",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			searchText := fs.StringLong("search-text", "", "free-text keyword search to narrow the facet tree")
			facetArgs := fs.StringListLong("facet", "facet filter as name=id, repeatable")
			return withClient("facets", facetArgs, func(ctx context.Context, _ workday.Company, client *workday.TenantClient, af workday.AppliedFacets) error {
				search, err := client.JobsByTenant(ctx, *tenant, &workday.JobsRequest{
					AppliedFacets: af,
					Limit:         1,
					SearchText:    *searchText,
				})
				if err != nil {
					return err
				}
				// Get returns a nil slice when the tenant omitted facets or sent null.
				facets, _ := search.Facets.Get()
				if *format == "json" {
					return cli.PrintJSON(facets)
				}
				for _, node := range facets {
					printFacetNode(node, 0)
				}
				return nil
			})
		})

	// The search subcommand searches jobs, then fetches full detail for every result
	// (a posting with no ExternalPath is listed with a "no detail available"
	// note rather than silently dropped, so "showing N" always matches the
	// page's posting count) — one page per invocation, no auto-pagination.
	cli.Sub(root, "search", "workday --tenant TENANT search [--search-text TEXT] [--limit N] [--offset N] [--facet name=id ...] [--format text|json]",
		"search jobs and fetch full detail for each result",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			searchText := fs.StringLong("search-text", "", "free-text keyword search")
			limit := fs.IntLong("limit", 20, "page size")
			offset := fs.IntLong("offset", 0, "zero-based result offset")
			facetArgs := fs.StringListLong("facet", "facet filter as name=id, repeatable")
			return withClient("search",
				facetArgs,
				func(ctx context.Context, company workday.Company, client *workday.TenantClient, af workday.AppliedFacets) error {
					search, err := client.JobsByTenant(ctx, *tenant, &workday.JobsRequest{
						AppliedFacets: af,
						Limit:         *limit,
						Offset:        *offset,
						SearchText:    *searchText,
					})
					if err != nil {
						return err
					}
					results := make([]jobResultJSON, len(search.JobPostings))
					g, gCtx := errgroup.WithContext(ctx)
					g.SetLimit(maxConcurrentDetailFetches)
					for i, job := range search.JobPostings {
						g.Go(func() error {
							results[i] = fetchJobResult(gCtx, client, *tenant, company.BaseURL(), job)
							return nil
						})
					}
					_ = g.Wait()
					if *format == "json" {
						return cli.PrintJSON(struct {
							Total int             `json:"total"`
							Jobs  []jobResultJSON `json:"jobs"`
						}{search.Total.Value, results})
					}
					fmt.Printf("Workday Jobs Report\nFound %d jobs; showing %d\n\n", search.Total.Value, len(results))
					for i, r := range results {
						fmt.Printf("%d. %s\n", i+1, r.Title)
						for _, kv := range [][2]string{{"Posted", r.PostedOn}, {"URL", r.URL}} {
							if kv[1] != "" {
								fmt.Printf("%s: %s\n", kv[0], kv[1])
							}
						}
						if len(r.Locations) > 0 {
							fmt.Println("Locations:")
							for _, l := range r.Locations {
								fmt.Printf("  - %s\n", l)
							}
						} else if r.Location != "" {
							fmt.Printf("Location: %s\n", r.Location)
						}
						if r.Error != "" {
							fmt.Printf("(job detail unavailable: %s)\n", r.Error)
						} else if r.Description != "" {
							fmt.Printf("Description:\n%s\n", r.Description)
						}
						fmt.Println()
					}
					return nil
				})
		})

	os.Exit(cli.Run(root, "companies, facets, or search"))
}

// printFacetNode recursively prints one facet tree node. A node with a
// facetParameter is a group (printed as "facetParameter (descriptor)",
// descriptor omitted when unset — some top-level groups like
// locationMainGroup have none); a node without one is a leaf, printed as
// "descriptor  id=...  count=...". Grouping keys on facetParameter rather
// than len(Values) so a group whose Values are momentarily empty isn't
// mis-rendered as a leaf.
func printFacetNode(node workday.FacetNode, depth int) {
	indent := strings.Repeat("  ", depth)
	if param, ok := node.FacetParameter.Get(); ok {
		if desc, ok := node.Descriptor.Get(); ok {
			param = fmt.Sprintf("%s (%s)", param, desc)
		}
		fmt.Println(indent + param)
		for _, child := range node.Values {
			printFacetNode(child, depth+1)
		}
		return
	}
	desc, _ := node.Descriptor.Get()
	count, _ := node.Count.Get()
	fmt.Printf("%s%s  id=%s  count=%d\n", indent, desc, node.ID.Value, count)
}

// jobResultJSON is the --format json shape for one search result: the
// search summary merged with its fetched detail (or, if the detail fetch
// failed, a fallback link plus Error instead of Description).
type jobResultJSON struct {
	Title       string   `json:"title"`
	URL         string   `json:"url"`
	Location    string   `json:"location,omitempty"`
	Locations   []string `json:"locations,omitempty"`
	PostedOn    string   `json:"postedOn,omitempty"`
	Description string   `json:"description,omitempty"`
	JobReqId    string   `json:"jobReqId,omitempty"`
	Error       string   `json:"error,omitempty"`
}

// fetchJobResult fetches full detail for one job summary. A detail-fetch
// failure is non-fatal: it falls back to a derived public site URL and the
// summary's aggregate LocationsText, and records the error instead of a
// description, so one bad job doesn't abort the whole search. A summary with no
// ExternalPath (an incomplete/transient Workday posting) can't be fetched at
// all, so it's returned with a "no detail available" note rather than dropped.
func fetchJobResult(ctx context.Context, client *workday.TenantClient, tenant, baseURL string, job workday.JobSummary) jobResultJSON {
	r := jobResultJSON{Title: job.Title.Value, PostedOn: job.PostedOn.Value}
	ext := job.ExternalPath.Value
	if ext == "" {
		r.Error = "listing has no externalPath"
		setLocations(&r, job.LocationsText.Value)
		return r
	}
	r.URL = fallbackURL(baseURL, ext)
	location, titleSlug, ok := workday.JobDetailKeyFromPath(ext)
	if !ok {
		r.Error = fmt.Sprintf("could not split externalPath %q", ext)
		setLocations(&r, job.LocationsText.Value)
		return r
	}
	detail, err := client.JobDetailByTenant(ctx, tenant, location, titleSlug)
	if err != nil {
		r.Error = err.Error()
		setLocations(&r, job.LocationsText.Value)
		return r
	}
	info := detail.JobPostingInfo
	// Overwrite the summary's title/postedOn only when the detail actually
	// carries a value — a detail response that omits postedOn (optional) or
	// returns an empty title must not blank out the good summary value.
	if info.Title.Value != "" {
		r.Title = info.Title.Value
	}
	if info.PostedOn.Set {
		r.PostedOn = info.PostedOn.Value
	}
	r.JobReqId = info.JobReqId.Value
	if info.ExternalUrl.Set {
		r.URL = info.ExternalUrl.Value
	}
	itemized := make([]string, 0, 1+len(info.AdditionalLocations))
	if info.Location.Set {
		itemized = append(itemized, info.Location.Value)
	}
	setLocations(&r, append(itemized, info.AdditionalLocations...)...)
	r.Description = cli.HTMLToText(info.JobDescription.Value)
	return r
}

// setLocations fills both the singular Location (first entry, for quick
// access) and the full Locations array (only when there's more than one, to
// avoid a redundant one-element array alongside the singular field).
func setLocations(r *jobResultJSON, locations ...string) {
	if len(locations) > 0 {
		r.Location = locations[0]
	}
	if len(locations) > 1 {
		r.Locations = locations
	}
}

// fallbackURL builds a best-effort public job link when the detail fetch
// (which carries the authoritative externalUrl) fails. Falls back to
// externalPath alone if the base URL can't be resolved to a public site
// origin either.
func fallbackURL(baseURL, externalPath string) string {
	site, err := workday.PublicSiteURL(baseURL)
	if err != nil {
		return externalPath
	}
	// externalPath usually starts with "/", but JobDetailKeyFromPath treats a
	// missing leading slash as just another malformed shape that lands here —
	// don't let it glue the site segment and location together.
	if !strings.HasPrefix(externalPath, "/") {
		externalPath = "/" + externalPath
	}
	return site + externalPath
}
