// Command foxconn is a debug CLI for Hon Hai / Foxconn's Taiwan careers API
// (https://recruit.foxconn.com/isite-web-tw/main/jobsearch).
package main

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/peterbourgon/ff/v4"

	"github.com/amikai/openings-mcp/internal/cli"
	"github.com/amikai/openings-mcp/internal/provider/foxconn"
)

func main() {
	root, _, timeout, format := cli.NewRoot("foxconn", "foxconn [FLAGS] <search|detail|codes> [FLAGS]")
	withClient := func(ctx context.Context, cmd string, args []string, fn func(context.Context, *foxconn.Client) error) error {
		if err := cli.NoArgs(cmd, args); err != nil {
			return err
		}
		c, err := foxconn.NewClient("https://recruit.foxconn.com")
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(ctx, *timeout)
		defer cancel()
		return fn(ctx, c)
	}

	// The search subcommand maps every flag onto the API's real server-side filters. The
	// list endpoint has no pagination — it returns the full matching set in one
	// response — so an unfiltered call returns the entire ~953-job board.
	cli.Sub(root, "search", "foxconn search [--workplace CODE] [--talent-zone CODE] [--keyword TEXT] [--format text|json]",
		"search job vacancies (server-side filters; no pagination)",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			workplace := fs.StringLong("workplace", "", "workplaceCode location filter (e.g. TA, CH, VM); see 'codes'")
			talentZone := fs.StringLong("talent-zone", "", "talentZoneCode recruitment-track filter (e.g. MA, TALENTS, INTERN); see 'codes'")
			keyword := fs.StringLong("keyword", "", "case-insensitive free-text search across title and body")
			return func(ctx context.Context, args []string) error {
				return withClient(ctx, "search", args, func(ctx context.Context, c *foxconn.Client) error {
					var params foxconn.ListJobVacanciesParams
					for dst, val := range map[*foxconn.OptString]string{
						&params.WorkplaceCode:  *workplace,
						&params.TalentZoneCode: *talentZone,
						&params.Keywords:       *keyword,
					} {
						if val != "" {
							*dst = foxconn.NewOptString(val)
						}
					}
					jobs, err := c.ListJobVacancies(ctx, params)
					if err != nil {
						return err
					}
					out := make([]jobSummaryJSON, len(jobs))
					for i, j := range jobs {
						out[i] = jobSummaryJSON{j.ID, j.JobNo, j.JobName, formatLoc(j.LocName, j.LocDesc), j.JobTypeName.Or("")}
					}
					if *format == "json" {
						return cli.PrintJSON(map[string]any{"total": len(out), "jobs": out})
					}
					fmt.Printf("Foxconn (Hon Hai) Jobs Report\nFound %d jobs\n\n", len(out))
					for i, s := range out {
						fmt.Printf("%d. %s\n", i+1, s.Title)
						printOpt("Location", s.Location, "Track", s.JobType, "Job No", s.JobNo, "ID", s.ID)
						fmt.Println()
					}
					return nil
				})
			}
		})

	// The detail subcommand fetches one vacancy in full. Unlike the list endpoint, the
	// detail endpoint 404s for an unknown id (an RFC 7807 problem+json body,
	// decoded here as *foxconn.ProblemDetails).
	//
	// JSON mode encodes the generated JobVacancy as-is — detail is for seeing the whole record.
	cli.Sub(root, "detail", "foxconn detail --id ID [--format text|json]", "fetch one vacancy's full detail by its opaque id",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			id := fs.StringLong("id", "", "opaque job id from a search result (not the job_no)")
			return func(ctx context.Context, args []string) error {
				return withClient(ctx, "detail", args, func(ctx context.Context, c *foxconn.Client) error {
					if *id == "" {
						return errors.New("--id is required (take it from a search result's ID, not the job_no)")
					}
					res, err := c.GetJobVacancy(ctx, foxconn.GetJobVacancyParams{ID: *id})
					if err != nil {
						return err
					}
					switch d := res.(type) {
					case *foxconn.JobVacancy:
						if *format == "json" {
							return cli.PrintJSON(d)
						}
						fmt.Printf("%s\nJob No: %s\nLocation: %s\n", d.JobName, d.JobNo, formatLoc(d.LocName, d.LocDesc))
						printOpt("Education", d.EduLevelNameAndDesc.Or(""), "Compensation", d.TreatDesc.Or(""), "Expected start", d.ExpectDate.Or(""))
						for _, sec := range []struct {
							label string
							val   foxconn.OptNilString
						}{
							// desc_1..desc_8 are free-text sections with no field-level label from
							// the API; print each that is present, in order.
							{"Description 1", d.Desc1}, {"Description 2", d.Desc2}, {"Requirements", d.Desc3}, {"Responsibilities", d.Desc4},
							{"Description 5", d.Desc5}, {"Description 6", d.Desc6}, {"Description 7", d.Desc7}, {"Description 8", d.Desc8},
						} {
							if v, ok := sec.val.Get(); ok && v != "" {
								fmt.Printf("\n%s:\n%s\n", sec.label, v)
							}
						}
						return nil
					case *foxconn.ProblemDetails:
						return fmt.Errorf("vacancy %q not found", *id)
					default:
						return fmt.Errorf("unexpected response type %T", res)
					}
				})
			}
		})

	// The codes subcommand fetches the workplace and talent-zone filter enums from the two
	// Labels reference endpoints. They were once hand-transcribed into the
	// binary; reading them live keeps this CLI and the MCP tools quoting one set
	// of codes — the board's own — rather than two that can disagree.
	cli.Sub(root, "codes", "foxconn codes [--format text|json]", "list the valid --workplace and --talent-zone filter codes",
		func(_ *ff.FlagSet) func(context.Context, []string) error {
			return func(ctx context.Context, args []string) error {
				return withClient(ctx, "codes", args, func(ctx context.Context, c *foxconn.Client) error {
					workplaces, err := c.ListWorkplaceCodes(ctx)
					if err != nil {
						return err
					}
					talentZones, err := c.ListTalentZoneCodes(ctx)
					if err != nil {
						return err
					}
					if *format == "json" {
						return cli.PrintJSON(map[string]any{"workplaceCodes": workplaces, "talentZoneCodes": talentZones})
					}
					fmt.Println("Workplace codes (--workplace):")
					for _, w := range workplaces {
						fmt.Printf("  %-12s %s\n", w.Code, w.Name)
					}
					fmt.Println("\nTalent-zone codes (--talent-zone):")
					for _, t := range talentZones {
						fmt.Printf("  %-12s %s\n", t.Code, t.Name)
					}
					return nil
				})
			}
		})

	os.Exit(cli.Run(root, "search, detail, or codes"))
}

type jobSummaryJSON struct {
	ID       string `json:"id"`
	JobNo    string `json:"jobNo"`
	Title    string `json:"title"`
	Location string `json:"location,omitempty"`
	JobType  string `json:"jobType,omitempty"`
}

// loc_desc is a more specific place (e.g. 鄭州) when present.
func formatLoc(loc string, desc foxconn.OptNilString) string {
	if d, ok := desc.Get(); ok && d != "" {
		return fmt.Sprintf("%s (%s)", loc, d)
	}
	return loc
}

func printOpt(kvs ...string) {
	for i := 0; i < len(kvs); i += 2 {
		if kvs[i+1] != "" {
			fmt.Printf("%s: %s\n", kvs[i], kvs[i+1])
		}
	}
}
