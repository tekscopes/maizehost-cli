package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/tekscopes/maizehost-cli/internal/api"
)

const metricsUsage = `Usage: maizehost metrics <name> [--range 24h] [--version N]

Prints a function's runs, errors, throttles and run times over the range: a summary, then a short table (times in UTC).
  --range    1h, 24h, 7d or 30d (default 24h)
  --version  only that version's runs (see maizehost versions <name>)`

// yellow marks a WARN log line (with red for ERROR, in app.go).
const yellow = "33"

// metricsRanges are the ranges the API takes, and how many of its points make one row of the table.
var metricsRanges = map[string]int{"1h": 5, "24h": 24, "7d": 24, "30d": 4}

type metricsSummary struct {
	Invocations int64   `json:"invocations"`
	Errors      int64   `json:"errors"`
	ErrorRate   float64 `json:"errorRate"`
	Throttles   int64   `json:"throttles"`
	DurationP50 float64 `json:"durationP50"`
	DurationP95 float64 `json:"durationP95"`
	DurationMax float64 `json:"durationMax"`
}

type metricsPoint struct {
	At          string  `json:"at"`
	Invocations int64   `json:"invocations"`
	Errors      int64   `json:"errors"`
	Throttles   int64   `json:"throttles"`
	DurationP95 float64 `json:"durationP95"`
}

type metricsAnswer struct {
	Range   string         `json:"range"`
	Version *int           `json:"version"`
	Step    string         `json:"step"`
	Summary metricsSummary `json:"summary"`
	Series  []metricsPoint `json:"series"`
}

func (a *app) cmdMetrics(ctx context.Context, args []string) error {
	fs := a.flags("metrics")
	var rangeName string
	var version int
	fs.StringVar(&rangeName, "range", "24h", "")
	fs.IntVar(&version, "version", 0, "")
	pos, err := a.parse(fs, args)
	if err != nil {
		return err
	}
	name, err := oneName("metrics", pos)
	if err != nil {
		return err
	}
	rangeName = strings.ToLower(strings.TrimSpace(rangeName))
	if _, ok := metricsRanges[rangeName]; !ok {
		return usageErr("--range is 1h, 24h, 7d or 30d")
	}
	if version < 0 {
		return usageErr("--version is a version number, e.g. --version 3")
	}
	c, err := a.client()
	if err != nil {
		return err
	}
	q := url.Values{"range": {rangeName}}
	if version > 0 {
		q.Set("version", strconv.Itoa(version))
	}
	raw, _, err := c.Do(ctx, http.MethodGet, api.Path("functions", name, "metrics"), q, nil, "")
	if err != nil {
		return err
	}
	if a.g.json {
		a.printRaw(raw)
		return nil
	}
	var m metricsAnswer
	if err := json.Unmarshal(raw, &m); err != nil {
		return failedErr("internal", "The API's answer couldn't be read.")
	}
	a.printMetrics(name, m)
	return nil
}

func (a *app) printMetrics(name string, m metricsAnswer) {
	title := name + " · last " + m.Range
	if m.Version != nil {
		title += " · version " + strconv.Itoa(*m.Version)
	}
	fmt.Fprintln(a.stdout, a.paint(a.colorOut, bold, title))
	s := m.Summary
	t := a.table()
	fmt.Fprintf(t, "Runs\t%d\n", s.Invocations)
	fmt.Fprintf(t, "Errors\t%d (%s%%)\n", s.Errors, decimal(s.ErrorRate))
	fmt.Fprintf(t, "Throttles\t%d\n", s.Throttles)
	if s.Invocations > 0 {
		fmt.Fprintf(t, "Run time\tp50 %s ms · p95 %s ms · max %s ms\n", decimal(s.DurationP50), decimal(s.DurationP95), decimal(s.DurationMax))
	} else {
		fmt.Fprintf(t, "Run time\t-\n")
	}
	t.Flush()
	if s.Invocations == 0 && s.Throttles == 0 {
		fmt.Fprintln(a.stderr, a.paint(a.colorErr, dim, "No runs in that time."))
		return
	}
	fmt.Fprintln(a.stdout)
	t = a.table()
	fmt.Fprintln(t, "FROM (UTC)\tRUNS\tERRORS\tTHROTTLES\tP95 MS")
	for _, r := range metricsRows(m.Range, m.Series) {
		p95 := "-"
		if r.Invocations > 0 {
			p95 = decimal(r.DurationP95)
		}
		fmt.Fprintf(t, "%s\t%d\t%d\t%d\t%s\n", r.At, r.Invocations, r.Errors, r.Throttles, p95)
	}
	t.Flush()
}

// metricsRows folds the series into a few rows: counts added up, the p95 the highest of the row's points, and the row
// labelled with its first point's time (the hour and minute for a day or less, else the date).
func metricsRows(rangeName string, series []metricsPoint) []metricsPoint {
	size := metricsRanges[rangeName]
	if size <= 0 {
		size = (len(series) + 11) / 12
	}
	if size <= 0 {
		size = 1
	}
	var rows []metricsPoint
	for i := 0; i < len(series); i += size {
		end := i + size
		if end > len(series) {
			end = len(series)
		}
		row := metricsPoint{At: series[i].At}
		if at, err := time.Parse(time.RFC3339, series[i].At); err == nil {
			if rangeName == "1h" || rangeName == "24h" {
				row.At = at.UTC().Format("15:04")
			} else {
				row.At = at.UTC().Format("Jan 02 15:04")
			}
		}
		for _, p := range series[i:end] {
			row.Invocations += p.Invocations
			row.Errors += p.Errors
			row.Throttles += p.Throttles
			if p.DurationP95 > row.DurationP95 {
				row.DurationP95 = p.DurationP95
			}
		}
		rows = append(rows, row)
	}
	return rows
}

// decimal prints v as short as it goes, as the API gave it (two decimal places at most): 12.5, 0.97, 3.
func decimal(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}
