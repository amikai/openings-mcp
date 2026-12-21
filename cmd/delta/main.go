// Command delta is a debug CLI for Delta Electronics' global recruitment
// portal (https://rws.deltaww.com).
package main

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/peterbourgon/ff/v4"

	"github.com/amikai/openings-mcp/internal/cli"
	"github.com/amikai/openings-mcp/internal/provider/delta"
)

func main() { os.Exit(run()) }

func run() int {
	root, _, timeout, format := cli.NewRoot("delta", "delta [FLAGS] <search|detail|areas> [FLAGS]")

	withClient := func(cmd string, fn func(context.Context, *delta.Client) error) func(context.Context, []string) error {
		return func(ctx context.Context, args []string) error {
			if err := cli.NoArgs(cmd, args); err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(ctx, *timeout)
			defer cancel()
			client, err := delta.NewClient("https://rws.deltaww.com")
			if err != nil {
				return err
			}
			return fn(ctx, client)
		}
	}

	cli.Sub(root, "search",
		"delta search [--area CODE] [--keyword TEXT] [--lang LANG] [--format text|json]",
		"search open job vacancies (server-side filters)",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			area := fs.StringLong("area", "", "area code filter (e.g. A, B, C, or A;B); see the 'areas' subcommand")
			keyword := fs.StringLong("keyword", "", "job title keyword filter (case-insensitive substring)")
			lang := fs.StringLong("lang", "en-US", "language tag (e.g. en-US, zh-TW, zh-CN)")
			return withClient("search", func(ctx context.Context, client *delta.Client) error {
				jobs, err := client.SearchJobList(ctx, delta.SearchJobListParams{
					AreaID:     *area,
					AddJobName: *keyword,
					Lang:       *lang,
				})
				if err != nil {
					return err
				}
				out := make([]jobSummaryJSON, len(jobs))
				for i, j := range jobs {
					out[i] = jobSummaryJSON{
						EmpAddID:     j.EmpAddID,
						JobCode:      j.JobCode,
						JobName:      j.JobName,
						AreaName:     j.AreaName.Or(""),
						JobPlaceName: j.JobPlaceName.Or(""),
						Education:    j.Education.Or(""),
						Experience:   j.Experience.Or(""),
						NeedNum:      j.NeedNum.Or(0),
						ModifyDate:   j.ModifyDate.Or(""),
					}
				}
				if *format == "json" {
					return cli.PrintJSON(map[string]any{"total": len(out), "jobs": out})
				}
				fmt.Printf("Delta Electronics Jobs Report\nFound %d jobs\n\n", len(out))
				for i, s := range out {
					fmt.Printf("%d. %s\n", i+1, s.JobName)
					loc := s.AreaName
					if s.AreaName != "" && s.JobPlaceName != "" && s.AreaName != s.JobPlaceName {
						loc = fmt.Sprintf("%s (%s)", s.AreaName, s.JobPlaceName)
					} else if loc == "" {
						loc = s.JobPlaceName
					}
					printFields("Location", loc, "Education", s.Education, "Experience", s.Experience)
					if s.NeedNum > 0 {
						fmt.Printf("Headcount: %d\n", s.NeedNum)
					}
					printFields("Updated", s.ModifyDate, "Job Code", s.JobCode, "ID", s.EmpAddID)
					fmt.Println()
				}
				return nil
			})
		})

	cli.Sub(root, "detail",
		"delta detail --id ID [--lang LANG] [--format text|json]",
		"fetch full job details by EmpAddID",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			id := fs.StringLong("id", "", "EmpAddID from a search result (e.g. C20260814001)")
			lang := fs.StringLong("lang", "en-US", "language tag (e.g. en-US, zh-TW, zh-CN)")
			return withClient("detail", func(ctx context.Context, client *delta.Client) error {
				if *id == "" {
					return errors.New("--id is required (take it from a search result's EmpAddID)")
				}
				res, err := client.GetJobDetails(ctx, delta.GetJobDetailsParams{EmpAddID: *id, Lang: *lang})
				if err != nil {
					return err
				}
				if len(res.JobDetails) == 0 {
					return fmt.Errorf("job vacancy with ID %q not found", *id)
				}
				if *format == "json" {
					return cli.PrintJSON(res)
				}
				d := res.JobDetails[0]
				printFields("Job Title", d.JobName, "Requisition ID", d.EmpAddID, "Job Code", d.JobCode,
					"Area", d.AreaName.Or(""), "Workplace", d.JobPlace.Or(""), "Education", d.Education.Or(""),
					"Experience", d.JobExperience.Or(""), "Language Ability", d.LanguageAbility.Or(""))
				if v, ok := d.NeedNum.Get(); ok && v > 0 {
					fmt.Printf("Headcount: %d\n", v)
				}
				printFields("Posting Date", d.BeginDate.Or(""))
				for _, sec := range [][2]string{{"Responsibilities", d.JobResponsibility.Or("")}, {"Skills", d.JobSkill.Or("")}} {
					if sec[1] != "" {
						fmt.Printf("\n%s:\n%s\n", sec[0], sec[1])
					}
				}
				if len(res.RelatedJob) > 0 {
					fmt.Printf("\nRelated Jobs (%d):\n", len(res.RelatedJob))
					for _, r := range res.RelatedJob {
						fmt.Printf("- %s (ID: %s)\n", r.JobName, r.EmpAddID)
					}
				}
				return nil
			})
		})

	cli.Sub(root, "areas",
		"delta areas [--lang LANG] [--format text|json]",
		"list available area codes and their display names",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			lang := fs.StringLong("lang", "en-US", "language tag (e.g. en-US, zh-TW, zh-CN)")
			return withClient("areas", func(ctx context.Context, client *delta.Client) error {
				areas, err := client.GetAreaList(ctx, delta.GetAreaListParams{Lang: *lang})
				if err != nil {
					return err
				}
				if *format == "json" {
					return cli.PrintJSON(areas)
				}
				fmt.Printf("%-8s %s\n%-8s %s\n", "CODE", "NAME", "----", "----")
				for _, a := range areas {
					fmt.Printf("%-8s %s\n", a.Value, a.Text)
				}
				return nil
			})
		})

	return cli.Run(root, "search, detail, or areas")
}

type jobSummaryJSON struct {
	EmpAddID     string `json:"empAddId"`
	JobCode      string `json:"jobCode"`
	JobName      string `json:"jobName"`
	AreaName     string `json:"areaName,omitempty"`
	JobPlaceName string `json:"jobPlaceName,omitempty"`
	Education    string `json:"education,omitempty"`
	Experience   string `json:"experience,omitempty"`
	NeedNum      int    `json:"needNum,omitempty"`
	ModifyDate   string `json:"modifyDate,omitempty"`
}

func printFields(pairs ...string) {
	for i := 0; i+1 < len(pairs); i += 2 {
		if pairs[i+1] != "" {
			fmt.Printf("%s: %s\n", pairs[i], pairs[i+1])
		}
	}
}
