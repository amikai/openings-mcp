package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/peterbourgon/ff/v4"
	"github.com/peterbourgon/ff/v4/ffhelp"

	"github.com/amikai/openings-mcp/internal/provider/tsmc"
)

// main issues a single JobsRequest built entirely from flags, then fetches
// JobDetail for every job the search returned.
func main() {
	fs := ff.NewFlagSet("tsmc")
	baseURL := fs.StringLong("base-url", "https://careers.tsmc.com", "TSMC careers site base URL")
	timeout := fs.DurationLong("timeout", 60*time.Second, "request timeout")
	keyword := fs.StringLong("keyword", "", "free-text keyword search")
	page := fs.IntLong("page", 1, "1-based page number")
	perPage := fs.IntLong("per-page", 10, "page size")
	location := fs.StringEnumLong("location", usageWithChoices("Location", tsmc.LocationIDs), labels(tsmc.LocationIDs)...)
	category := fs.StringEnumLong("category", usageWithChoices("Job Category", tsmc.CategoryIDs), labels(tsmc.CategoryIDs)...)
	jobType := fs.StringEnumLong("job-type", usageWithChoices("Job Type", tsmc.JobTypeIDs), labels(tsmc.JobTypeIDs)...)
	employmentType := fs.StringEnumLong("employment-type", usageWithChoices("Employment Type", tsmc.EmploymentTypeIDs),
		labels(tsmc.EmploymentTypeIDs)...)

	if err := ff.Parse(fs, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, ffhelp.Flags(fs))
		if errors.Is(err, ff.ErrHelp) {
			return
		}
		fmt.Fprintln(os.Stderr, "err:", err)
		os.Exit(1)
	}

	req := &tsmc.JobsRequest{
		Keyword: *keyword,
		Page:    *page,
		PerPage: *perPage,
	}
	for _, f := range []struct {
		val   string
		table map[string]string
		dst   *[]string
	}{
		{*location, tsmc.LocationIDs, &req.Locations},
		{*category, tsmc.CategoryIDs, &req.Categories},
		{*jobType, tsmc.JobTypeIDs, &req.JobTypes},
		{*employmentType, tsmc.EmploymentTypeIDs, &req.EmploymentTypes},
	} {
		if f.val != "" {
			*f.dst = []string{f.table[f.val]}
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	client := tsmc.NewClient(*baseURL, nil)
	search, err := client.Jobs(ctx, req)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	fmt.Printf("TSMC Jobs Report\nFound %d jobs; showing %d\n\n", search.Total, len(search.Jobs))
	for i, job := range search.Jobs {
		fmt.Printf("%d. [%s] %s\n", i+1, job.ID, job.Title)
		if job.Slug != "" {
			fmt.Printf("URL: %s/zh_TW/careers/JobDetail/%s/%s\n", *baseURL, job.Slug, job.ID)
		}
		for _, kv := range [][2]string{
			{"Location", job.Location},
			{"Career Area", job.CareerArea},
			{"Employment Type", job.EmploymentType},
			{"Posted", job.Posted},
		} {
			if kv[1] != "" {
				fmt.Printf("%s: %s\n", kv[0], kv[1])
			}
		}
		detail, err := client.JobDetail(ctx, job.ID)
		if err != nil {
			fmt.Fprintf(os.Stderr, "job detail %s: %v\n\n", job.ID, err)
			continue
		}
		for _, kv := range [][2]string{{"Responsibilities", detail.Responsibilities}, {"Qualifications", detail.Qualifications}} {
			if kv[1] != "" {
				fmt.Printf("%s:\n%s\n", kv[0], kv[1])
			}
		}
		fmt.Println()
	}
}

// Prefix "" lets StringEnumLong default to unset instead of the first label.
// labels returns the sorted keys of an ids.go lookup table, prefixed with
// "" so an ff.StringEnumLong flag can default to unset (no filter) instead
// of silently falling back to the first real label — ffval.Enum's zero
// Default only survives initialize() if it's itself in the Valid list.
func labels[V any](table map[string]V) []string {
	return append([]string{""}, slices.Sorted(maps.Keys(table))...)
}

// usageWithChoices appends a "one of: ..." list to base. ffhelp never
// introspects an ff.StringEnumLong's valid values on its own, so small
// enough choice sets are spelled out here to make -h self-documenting.
func usageWithChoices[V any](base string, table map[string]V) string {
	// labels(table)[1:] drops the leading "" no-filter sentinel; " | " (not ", ")
	// because some labels (e.g. "USA-Washington, D.C.") contain commas themselves.
	return fmt.Sprintf("%s, one of: %s", base, strings.Join(labels(table)[1:], " | "))
}
