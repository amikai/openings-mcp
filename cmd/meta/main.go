// Command meta provides a small diagnostic CLI for the Meta Careers
// GraphQL surface.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/peterbourgon/ff/v4"

	"github.com/amikai/openings-mcp/internal/cli"
	"github.com/amikai/openings-mcp/internal/provider/meta"
)

func main() { os.Exit(run()) }

func run() int {
	root, rootFS, timeout, format := cli.NewRoot("meta", "meta [FLAGS] <search|detail|filters> [FLAGS]")
	baseURL := rootFS.StringLong("base-url", "https://www.metacareers.com", "Meta Careers base URL")

	cli.Sub(root, "search",
		"meta search [--q TEXT] [--team NAME] [--office NAME] [--role NAME] [--remote-only] ...",
		"search metacareers.com listings (all matches, no pagination)",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			q := fs.StringLong("q", "", "free-text keyword query")
			teams := fs.StringSetLong("team", `team display name, e.g. "Software Engineering" or "AR/VR" (repeatable)`)
			subTeams := fs.StringSetLong("sub-team", `sub-team display name, e.g. "Design" (repeatable)`)
			offices := fs.StringSetLong("office", `office display name or ID, e.g. "Singapore" or "menlo-park" (repeatable)`)
			roles := fs.StringSetLong("role", `employment type: "Full time employment", "Internship", or "Short term employment" (repeatable)`)
			divisions := fs.StringSetLong("division", `technology filter, e.g. "Facebook", "Instagram", "Meta Quest" (repeatable; the site's Technology filter submits under the divisions key)`)
			leadershipLevels := fs.StringSetLong("leadership-level", "leadership level filter (repeatable)")
			isLeadership := fs.BoolLong("leadership", "only leadership roles")
			remoteOnly := fs.BoolLong("remote-only", "only remote-eligible roles")
			sortByNew := fs.BoolLong("sort-by-new", "order results by posting date instead of relevance")
			return func(ctx context.Context, args []string) error {
				return withClient(ctx, "search", args, *baseURL, *timeout, func(ctx context.Context, c *meta.Client) error {
					resp, err := c.SearchJobs(ctx, meta.SearchRequest{
						Q:                *q,
						Teams:            *teams,
						SubTeams:         *subTeams,
						Offices:          *offices,
						Divisions:        *divisions,
						Roles:            *roles,
						LeadershipLevels: *leadershipLevels,
						IsLeadership:     *isLeadership,
						IsRemoteOnly:     *remoteOnly,
						SortByNew:        *sortByNew,
					})
					if err != nil {
						return fmt.Errorf("search meta jobs: %w", err)
					}
					if *format == "json" {
						return cli.PrintJSON(resp)
					}
					fmt.Printf("jobs=%d featured=%d (site-wide, unrelated to filters)\n\n", len(resp.AllJobs), len(resp.FeaturedJobs))
					for i, job := range resp.AllJobs {
						fmt.Printf("%d. [%s] %s\n", i+1, job.ID, job.Title)
						printJoined("   teams", job.Teams)
						printJoined("   sub-teams", job.SubTeams)
						printJoined("   locations", job.Locations)
						fmt.Printf("   url: %s\n\n", meta.JobURL(job.ID))
					}
					return nil
				})
			}
		})

	cli.Sub(root, "detail", "meta detail --job-id ID", "fetch one Meta job posting", func(fs *ff.FlagSet) func(context.Context, []string) error {
		jobID := fs.StringLong("job-id", "", "requisition ID returned by search (required)")
		return func(ctx context.Context, args []string) error {
			if strings.TrimSpace(*jobID) == "" {
				return errors.New("--job-id is required")
			}
			return withClient(ctx, "detail", args, *baseURL, *timeout, func(ctx context.Context, c *meta.Client) error {
				d, err := c.JobDetail(ctx, *jobID)
				if err != nil {
					return fmt.Errorf("get meta job detail: %w", err)
				}
				if *format == "json" {
					return cli.PrintJSON(d)
				}
				fmt.Printf("[%s] %s\n", d.ID, d.Title)
				printJoined("teams", d.Departments)
				printJoined("sub-teams", d.InternalDepartments)
				printJoined("locations", d.Locations)
				for _, comp := range d.PublicCompensation {
					fmt.Printf("compensation (%s): %s - %s bonus=%t equity=%t\n", comp.CountryCode, comp.Minimum, comp.Maximum, comp.HasBonus, comp.HasEquity)
				}
				fmt.Printf("url: %s\n", meta.JobURL(d.ID))
				if strings.TrimSpace(d.DescriptionHTML) != "" {
					fmt.Printf("\nDescription (HTML)\n%s\n", d.DescriptionHTML)
				}
				printList("Responsibilities", d.Responsibilities)
				printList("Minimum qualifications", d.MinimumQualifications)
				printList("Preferred qualifications", d.PreferredQualifications)
				return nil
			})
		}
	})

	cli.Sub(root, "filters",
		"meta filters",
		"list the current search filter values (teams, technologies, roles, offices)",
		func(_ *ff.FlagSet) func(context.Context, []string) error {
			return func(ctx context.Context, args []string) error {
				return withClient(ctx, "filters", args, *baseURL, *timeout, func(ctx context.Context, c *meta.Client) error {
					filters, err := c.SearchFilters(ctx)
					if err != nil {
						return fmt.Errorf("get meta search filters: %w", err)
					}
					if *format == "json" {
						return cli.PrintJSON(filters)
					}
					printList("Teams (--team)", filters.Teams)
					printList("Technologies (--division)", filters.Technologies)
					printList("Roles (--role)", filters.Roles)
					fmt.Printf("\nOffices (--office; display name or ID)\n")
					for _, loc := range filters.Locations {
						remote := ""
						if loc.IsRemote {
							remote = " (remote)"
						}
						fmt.Printf("- %s [%s]%s\n", loc.DisplayName, loc.ID, remote)
					}
					return nil
				})
			}
		})

	return cli.Run(root, "search, detail, or filters")
}

func withClient(ctx context.Context, cmd string, args []string, baseURL string, timeout time.Duration,
	fn func(context.Context, *meta.Client) error) error {
	if err := cli.NoArgs(cmd, args); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return fn(ctx, meta.NewClient(baseURL, nil))
}

func printJoined(label string, items []string) {
	if len(items) > 0 {
		fmt.Printf("%s: %s\n", label, strings.Join(items, "; "))
	}
}

func printList(heading string, items []string) {
	if len(items) > 0 {
		fmt.Printf("\n%s\n", heading)
		for _, item := range items {
			fmt.Printf("- %s\n", item)
		}
	}
}
