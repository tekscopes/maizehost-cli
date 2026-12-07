package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/tekscopes/maizehost-cli/internal/api"
)

const invokeUsage = `Usage: maizehost invoke <name> [--data '{"name":"Ada"}' | --data-file payload.json]

Runs the live version once with the payload (JSON; none is {}) and prints the answer's body, then its log tail.
--data-file - reads the payload from standard input.`

const logsUsage = `Usage: maizehost logs <name> [--since 15m] [--limit N] [--request-id ID] [-f]

  --since       a time (2026-12-05T10:00:00Z) or a span back from now: 30s, 15m, 1h, 2d (default 15m, or 24h
                with --request-id)
  --limit       lines per request, 1 to 1000
  --request-id  only the lines of that run (its id is shown beside each line that names one)
  -f            keep following new lines (every 2 seconds) until Ctrl-C`

// maxLogPages bounds a logs read without -f.
const maxLogPages = 50

func (a *app) cmdInvoke(ctx context.Context, args []string) error {
	fs := a.flags("invoke")
	var data, dataFile string
	fs.StringVar(&data, "data", "", "")
	fs.StringVar(&data, "d", "", "")
	fs.StringVar(&dataFile, "data-file", "", "")
	pos, err := a.parse(fs, args)
	if err != nil {
		return err
	}
	name, err := oneName("invoke", pos)
	if err != nil {
		return err
	}
	if data != "" && dataFile != "" {
		return usageErr("give --data or --data-file, not both")
	}
	payload := []byte(data)
	if dataFile != "" {
		if dataFile == "-" {
			payload, err = io.ReadAll(a.stdin)
		} else {
			payload, err = os.ReadFile(dataFile)
		}
		if err != nil {
			return configErr("Couldn't read %s.", dataFile)
		}
	}
	if strings.TrimSpace(string(payload)) == "" {
		payload = []byte("{}")
	}
	if !json.Valid(payload) {
		return usageErr(`the payload must be JSON, e.g. --data '{"name":"Ada"}'`)
	}
	c, err := a.client()
	if err != nil {
		return err
	}
	raw, _, err := c.Do(ctx, http.MethodPost, api.Path("functions", name, "invoke"), nil, payload, "application/json")
	if err != nil {
		return err
	}
	if a.g.json {
		a.printRaw(raw)
		return nil
	}
	var run struct {
		StatusCode int      `json:"statusCode"`
		Body       *string  `json:"body"`
		LogTail    *string  `json:"logTail"`
		DurationMs *float64 `json:"durationMs"`
	}
	if err := json.Unmarshal(raw, &run); err != nil {
		return failedErr("internal", "The API's answer couldn't be read.")
	}
	if run.Body != nil {
		fmt.Fprintln(a.stdout, *run.Body)
	}
	status := fmt.Sprintf("status %d", run.StatusCode)
	if run.DurationMs != nil {
		status += fmt.Sprintf(" · %s ms", strconv.FormatFloat(*run.DurationMs, 'f', -1, 64))
	}
	fmt.Fprintln(a.stderr, a.paint(a.colorErr, dim, status))
	if run.LogTail != nil && strings.TrimSpace(*run.LogTail) != "" {
		for _, l := range strings.Split(strings.TrimRight(*run.LogTail, "\n"), "\n") {
			fmt.Fprintln(a.stderr, a.paint(a.colorErr, dim, l))
		}
	}
	return nil
}

type logLine struct {
	At        string `json:"at"`
	RequestID string `json:"requestId,omitempty"`
	Level     string `json:"level,omitempty"`
	Message   string `json:"message"`
}

type logPage struct {
	Lines []logLine `json:"lines"`
	Next  *string   `json:"next"`
}

func (a *app) cmdLogs(ctx context.Context, args []string) error {
	fs := a.flags("logs")
	var since, requestID string
	var limit int
	var follow bool
	fs.StringVar(&since, "since", "", "")
	fs.StringVar(&requestID, "request-id", "", "")
	fs.IntVar(&limit, "limit", 0, "")
	fs.BoolVar(&follow, "f", false, "")
	fs.BoolVar(&follow, "follow", false, "")
	pos, err := a.parse(fs, args)
	if err != nil {
		return err
	}
	name, err := oneName("logs", pos)
	if err != nil {
		return err
	}
	if limit < 0 || limit > 1000 {
		return usageErr("--limit is 1 to 1000")
	}
	c, err := a.client()
	if err != nil {
		return err
	}
	fetch := func(since, next string) (*logPage, error) {
		q := url.Values{}
		if next != "" {
			q.Set("next", next)
		} else if since != "" {
			q.Set("since", since)
		}
		if limit > 0 {
			q.Set("limit", strconv.Itoa(limit))
		}
		if requestID = strings.TrimSpace(requestID); requestID != "" {
			q.Set("requestId", requestID)
		}
		raw, _, err := c.Do(ctx, http.MethodGet, api.Path("functions", name, "logs"), q, nil, "")
		if err != nil {
			return nil, err
		}
		var p logPage
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, failedErr("internal", "The API's answer couldn't be read.")
		}
		return &p, nil
	}

	if !follow {
		var all []logLine
		next := ""
		var lastNext *string
		for page := 0; page < maxLogPages; page++ {
			p, err := fetch(since, next)
			if err != nil {
				return err
			}
			all = append(all, p.Lines...)
			lastNext = p.Next
			if p.Next == nil || *p.Next == "" {
				break
			}
			next = *p.Next
		}
		if a.g.json {
			if all == nil {
				all = []logLine{}
			}
			writeJSON(a.stdout, map[string]any{"lines": all, "next": lastNext})
			return nil
		}
		if len(all) == 0 {
			fmt.Fprintln(a.stderr, a.paint(a.colorErr, dim, "No log lines in that time."))
		}
		for _, l := range all {
			a.printLogLine(l)
		}
		return nil
	}
	err = a.followLogs(ctx, since, fetch)
	if errors.Is(err, context.Canceled) || ctx.Err() != nil {
		return nil // Ctrl-C ends a follow
	}
	return err
}

// followLogs reads pages with next while there are more, then polls from the last line's time, skipping the lines
// already printed at exactly that time.
func (a *app) followLogs(ctx context.Context, since string, fetch func(since, next string) (*logPage, error)) error {
	var lastAt time.Time
	lastAtText := ""
	seenAtLast := map[string]int{} // message → times printed at lastAt
	next := ""
	for {
		from := since
		if next == "" && lastAtText != "" {
			from = lastAtText
		}
		p, err := fetch(from, next)
		if err != nil {
			var netErr *api.NetworkError
			if errors.As(err, &netErr) && netErr.Canceled {
				return context.Canceled
			}
			return err
		}
		skip := map[string]int{}
		if next == "" {
			for k, v := range seenAtLast {
				skip[k] = v
			}
		}
		for _, l := range p.Lines {
			at, perr := time.Parse(time.RFC3339Nano, l.At)
			if perr == nil && !lastAt.IsZero() {
				if at.Before(lastAt) {
					continue
				}
				if at.Equal(lastAt) && skip[l.Message] > 0 {
					skip[l.Message]--
					continue
				}
			}
			a.printLogLine(l)
			if perr == nil {
				if !at.Equal(lastAt) {
					lastAt, lastAtText = at, l.At
					seenAtLast = map[string]int{}
				}
				seenAtLast[l.Message]++
			}
		}
		if p.Next != nil && *p.Next != "" {
			next = *p.Next
			if len(p.Lines) > 0 {
				continue // more right away
			}
		} else {
			next = ""
		}
		if err := a.sleep(ctx, a.pollEvery); err != nil {
			return err
		}
	}
}

func (a *app) printLogLine(l logLine) {
	if a.g.json {
		writeJSON(a.stdout, l)
		return
	}
	line := a.paint(a.colorOut, dim, l.At)
	if l.Level != "" {
		color := dim
		switch l.Level {
		case "ERROR":
			color = red
		case "WARN":
			color = yellow
		}
		line += " " + a.paint(a.colorOut, color, fmt.Sprintf("%-5s", l.Level))
	}
	if l.RequestID != "" {
		line += " " + a.paint(a.colorOut, dim, l.RequestID)
	}
	fmt.Fprintln(a.stdout, line+" "+l.Message)
}
