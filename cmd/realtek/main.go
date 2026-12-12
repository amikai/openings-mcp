// Command realtek is a debug CLI for Realtek's recruitment site
// (https://recruit.realtek.com).
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/peterbourgon/ff/v4"

	"github.com/amikai/openings-mcp/internal/cli"
	"github.com/amikai/openings-mcp/internal/provider/realtek"
)

type jobSummaryJSON struct {
	JobOppId string `json:"jobOppId"`
	Title    string `json:"title"`
	Type     string `json:"type,omitempty"`
	Degree   string `json:"degree,omitempty"`
	Exp      string `json:"exp,omitempty"`
	Location string `json:"location,omitempty"`
}

func main() { os.Exit(run()) }

func run() int {
	root, _, timeout, format := cli.NewRoot("realtek", "realtek [FLAGS] <search|detail|types|locations> [FLAGS]")

	// The search subcommand calls GetFilterList when any filter is set, or the unfiltered
	// GetAllJobList dump otherwise (GetFilterList's own defaults, keyword
	// omitted and xp -1, make it equivalent to the dump, but the dump avoids
	// an unnecessary form-encoded POST). Both unfiltered paths are capped at
	// 200 rows by the server; see openapi.yaml.
	cli.Sub(root, "search",
		"realtek search [--keyword TEXT] [--location NAME] [--type-id ID] [--xp N] [--format text|json]",
		"search open vacancies (server-side filters)",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			keyword := fs.StringLong("keyword", "", "substring keyword match against title/requirement")
			location := fs.StringLong("location", "", "location display name from the 'locations' subcommand (not the id)")
			typeID := fs.StringLong("type-id", "", "job category id from the 'types' subcommand")
			xp := fs.IntLong("xp", -1, "minimum years of experience (N returns Exp >= N; 0 returns only no-experience jobs); -1 means no limit")
			return func(ctx context.Context, args []string) error {
				return withClient(ctx, "search", args, *timeout, func(ctx context.Context, c *realtek.Client) error {
					var res *realtek.JobListResponse
					var err error
					if *keyword == "" && *location == "" && *typeID == "" && *xp == -1 {
						res, err = c.ListJobs(ctx)
					} else {
						res, err = c.FilterJobs(ctx, &realtek.FilterJobsReq{
							Xp:          realtek.NewOptString(strconv.Itoa(*xp)),
							Keyword:     optStr(*keyword),
							JobLocation: optStr(*location),
							JobTypeID:   optStr(*typeID),
						})
					}
					if err != nil {
						return err
					}
					jobs := make([]jobSummaryJSON, len(res.Data))
					for i, j := range res.Data {
						jobs[i] = jobSummaryJSON{
							JobOppId: j.JobOppId,
							Title:    j.JobTitle,
							Type:     j.JobType,
							Degree:   j.Degree,
							Exp:      j.Exp,
							Location: j.Location,
						}
					}
					if *format == "json" {
						return cli.PrintJSON(map[string]any{"total": len(jobs), "jobs": jobs})
					}
					fmt.Printf("Realtek Jobs Report\nFound %d jobs\n\n", len(jobs))
					for i, s := range jobs {
						fmt.Printf("%d. %s\n", i+1, s.Title)
						printKVs("Location", s.Location, "Type", s.Type, "Degree", s.Degree, "Experience", suffixYears(s.Exp), "JobOppId", s.JobOppId)
						fmt.Println()
					}
					return nil
				})
			}
		})

	cli.Sub(root, "detail",
		"realtek detail --job-opp-id ID [--format text|json]",
		"fetch one vacancy's detail by JobOppId",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			jobOppID := fs.StringLong("job-opp-id", "", "JobOppId from a search result (the id used in /Job/JobDetail?jobid= links)")
			return func(ctx context.Context, args []string) error {
				if *jobOppID == "" {
					return errors.New("--job-opp-id is required (take it from a search result's JobOppId)")
				}
				return withClient(ctx, "detail", args, *timeout, func(ctx context.Context, c *realtek.Client) error {
					res, err := c.GetVacancyDetail(ctx, realtek.GetVacancyDetailParams{JobOppId: *jobOppID})
					if err != nil {
						return err
					}
					title, ok := res.Data.JobTitle.Get()
					if !ok {
						return fmt.Errorf("vacancy %q not found", *jobOppID)
					}
					if *format == "json" {
						return cli.PrintJSON(res.Data)
					}
					fmt.Println(title)
					printKVs("Degree", res.Data.Degree.Or(""), "Experience", suffixYears(res.Data.Exp.Or("")), "Location", res.Data.Location.Or(""))
					if req, ok := res.Data.Requirement.Get(); ok && req != "" {
						fmt.Printf("\nRequirement:\n%s\n", req)
					}
					return nil
				})
			}
		})

	cli.Sub(root, "types",
		"realtek types [--format text|json]",
		"list job category ids/names used to populate --type-id",
		func(_ *ff.FlagSet) func(context.Context, []string) error {
			return func(ctx context.Context, args []string) error {
				return withClient(ctx, "types", args, *timeout, func(ctx context.Context, c *realtek.Client) error {
					res, err := c.ListJobTypes(ctx)
					if err != nil {
						return err
					}
					if *format == "json" {
						return cli.PrintJSON(res.Data)
					}
					for _, t := range res.Data {
						fmt.Printf("%s\t%s\n", t.JobTypeId, t.JobType)
					}
					return nil
				})
			}
		})

	cli.Sub(root, "locations",
		"realtek locations [--format text|json]",
		"list location ids/names; --location takes the display name, not the id",
		func(_ *ff.FlagSet) func(context.Context, []string) error {
			return func(ctx context.Context, args []string) error {
				return withClient(ctx, "locations", args, *timeout, func(ctx context.Context, c *realtek.Client) error {
					res, err := c.ListJobLocations(ctx)
					if err != nil {
						return err
					}
					if *format == "json" {
						return cli.PrintJSON(res.Data)
					}
					for _, l := range res.Data {
						fmt.Printf("%s\t%s\n", l.JobLocationId, l.JobLocation)
					}
					return nil
				})
			}
		})

	return cli.Run(root, "search, detail, types, or locations")
}

func withClient(ctx context.Context, cmd string, args []string, timeout time.Duration, fn func(context.Context, *realtek.Client) error) error {
	if err := cli.NoArgs(cmd, args); err != nil {
		return err
	}
	c, err := realtek.NewClient("https://recruit.realtek.com")
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return fn(ctx, c)
}

func optStr(s string) realtek.OptString {
	if s == "" {
		return realtek.OptString{}
	}
	return realtek.NewOptString(s)
}

func suffixYears(exp string) string {
	if exp == "" {
		return ""
	}
	return exp + " years"
}

func printKVs(pairs ...string) {
	for i := 0; i < len(pairs); i += 2 {
		if pairs[i+1] != "" {
			fmt.Printf("%s: %s\n", pairs[i], pairs[i+1])
		}
	}
}
