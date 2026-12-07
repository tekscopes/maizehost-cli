package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/tekscopes/maizehost-cli/internal/api"
)

const alertsUsage = `Usage: maizehost alerts list <function>
       maizehost alerts create <function> --metric METRIC --threshold N [--window 5|15|60] [--name TEXT]
                                          [--email ADDRESS ...] [--webhook https://…]
       maizehost alerts delete <function> <alertId> --yes
       maizehost alerts test <function> <alertId>

An alert watches one of a function's metrics, checked every 5 minutes over its window. When the metric reaches the
threshold it fires and we tell you once; when it's back under, we tell you it's resolved.

  --metric      errors (failed runs), error_rate (a percentage of runs), duration_p95 (the 95th percentile run time,
                in ms) or throttles (runs turned away for being over the limit)
  --threshold   the value that fires it: a whole number for errors and throttles, up to 100 for error_rate,
                up to 900000 (ms) for duration_p95
  --window      minutes read: 5, 15 (default) or 60
  --name        what to call it (default: what it watches)
  --email       an address to email; repeat it, or separate addresses with commas (10 at most). The workspace
                owner always gets a notice.
  --webhook     a public https address we POST to, signed with X-Maizehost-Signature
  --yes         confirms delete

create with --webhook prints the webhook's secret once, alone on standard output: keep it to check signatures.
test sends a notice on every channel the alert has, with state TEST.`

// emailList is a repeatable --email flag; each value may hold several addresses separated by commas.
type emailList []string

func (e *emailList) String() string { return strings.Join(*e, ",") }

func (e *emailList) Set(v string) error {
	for _, s := range strings.Split(v, ",") {
		if s = strings.TrimSpace(s); s != "" {
			*e = append(*e, s)
		}
	}
	return nil
}

type alertRow struct {
	AlertID       string   `json:"alertId"`
	Name          *string  `json:"name"`
	Metric        string   `json:"metric"`
	Threshold     *float64 `json:"threshold"`
	WindowMin     *int     `json:"windowMin"`
	Emails        []string `json:"emails"`
	WebhookURL    *string  `json:"webhookUrl"`
	WebhookSecret *string  `json:"webhookSecret"`
	Status        *string  `json:"status"`
	State         *string  `json:"state"`
	LastValue     *float64 `json:"lastValue"`
	LastFiredAt   *string  `json:"lastFiredAt"`
	LastCheckedAt *string  `json:"lastCheckedAt"`
}

type alertsFlags struct {
	metric, name, webhook string
	threshold             float64
	window                int
	emails                emailList
	yes                   bool
}

func (a *app) cmdAlerts(ctx context.Context, args []string) error {
	fs := a.flags("alerts")
	var o alertsFlags
	fs.StringVar(&o.metric, "metric", "", "")
	fs.Float64Var(&o.threshold, "threshold", 0, "")
	fs.IntVar(&o.window, "window", 0, "")
	fs.StringVar(&o.name, "name", "", "")
	fs.Var(&o.emails, "email", "")
	fs.StringVar(&o.webhook, "webhook", "", "")
	fs.BoolVar(&o.yes, "yes", false, "")
	fs.BoolVar(&o.yes, "y", false, "")
	pos, err := a.parse(fs, args)
	if err != nil {
		return err
	}
	given := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { given[f.Name] = true })
	takes := func(cmd string, names ...string) error {
		for n := range given {
			if globalFlags[n] || contains(names, n) {
				continue
			}
			return usageErr("maizehost alerts %s doesn't take -%s. See maizehost alerts --help.", cmd, n)
		}
		return nil
	}
	if len(pos) == 0 {
		return usageErr("say what to do: maizehost alerts list, create, delete or test. See maizehost alerts --help.")
	}
	switch pos[0] {
	case "list", "ls":
		if len(pos) != 2 {
			return usageErr("give the function's name: maizehost alerts list <function>")
		}
		if err := takes("list"); err != nil {
			return err
		}
		return a.alertsList(ctx, pos[1])
	case "create", "add":
		if len(pos) != 2 {
			return usageErr("give the function's name: maizehost alerts create <function> --metric errors --threshold 5")
		}
		if err := takes("create", "metric", "threshold", "window", "name", "email", "webhook"); err != nil {
			return err
		}
		return a.alertsCreate(ctx, pos[1], o, given)
	case "delete", "rm":
		if len(pos) != 3 {
			return usageErr("give the function and the alert's id: maizehost alerts delete <function> <alertId> --yes (see maizehost alerts list <function>)")
		}
		if err := takes("delete", "yes", "y"); err != nil {
			return err
		}
		return a.alertsDelete(ctx, pos[1], pos[2], o.yes)
	case "test":
		if len(pos) != 3 {
			return usageErr("give the function and the alert's id: maizehost alerts test <function> <alertId>")
		}
		if err := takes("test"); err != nil {
			return err
		}
		return a.alertsTest(ctx, pos[1], pos[2])
	default:
		return usageErr("unknown alerts command %q: use list, create, delete or test", pos[0])
	}
}

// amount is a number as people write it: 5, 12.5.
func amount(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

// rule is what an alert watches, e.g. "errors >= 5 in 15 min".
func rule(r alertRow) string {
	s := r.Metric
	if r.Threshold != nil {
		s += " >= " + amount(*r.Threshold)
		switch r.Metric {
		case "error_rate":
			s += "%"
		case "duration_p95":
			s += " ms"
		}
	}
	if r.WindowMin != nil {
		s += " in " + strconv.Itoa(*r.WindowMin) + " min"
	}
	return s
}

func (a *app) alertsList(ctx context.Context, fn string) error {
	c, err := a.client()
	if err != nil {
		return err
	}
	raw, _, err := c.Do(ctx, http.MethodGet, api.Path("functions", fn, "alerts"), nil, nil, "")
	if err != nil {
		return err
	}
	if a.g.json {
		a.printRaw(raw)
		return nil
	}
	var list struct {
		Alerts []alertRow `json:"alerts"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return failedErr("internal", "The API's answer couldn't be read.")
	}
	if len(list.Alerts) == 0 {
		fmt.Fprintf(a.stdout, "%s has no alerts yet. Make one with maizehost alerts create %s --metric errors --threshold 5.\n", fn, fn)
		return nil
	}
	t := a.table()
	fmt.Fprintln(t, "ID\tNAME\tRULE\tSTATE\tSTATUS\tLAST VALUE\tLAST FIRED\tSENDS TO")
	for _, r := range list.Alerts {
		last := "-"
		if r.LastValue != nil {
			last = amount(*r.LastValue)
		}
		var to []string
		if n := len(r.Emails); n > 0 {
			to = append(to, fmt.Sprintf("%d %s", n, plural(n, "email", "emails")))
		}
		if str(r.WebhookURL) != "" {
			to = append(to, "webhook")
		}
		fmt.Fprintf(t, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", r.AlertID, or(str(r.Name), "-"), rule(r), or(str(r.State), "-"),
			or(str(r.Status), "-"), last, or(str(r.LastFiredAt), "never"), or(strings.Join(to, ", "), "owner only"))
	}
	return t.Flush()
}

func (a *app) alertsCreate(ctx context.Context, fn string, o alertsFlags, given map[string]bool) error {
	metric := strings.ToLower(strings.TrimSpace(o.metric))
	switch metric {
	case "errors", "error_rate", "duration_p95", "throttles":
	case "":
		return usageErr("give the metric: --metric errors, error_rate, duration_p95 or throttles")
	default:
		return usageErr("--metric is errors, error_rate, duration_p95 or throttles (got %q).", o.metric)
	}
	if !given["threshold"] {
		return usageErr("give the threshold: --threshold 5")
	}
	if o.threshold <= 0 {
		return usageErr("--threshold must be more than 0.")
	}
	body := map[string]any{"metric": metric, "threshold": o.threshold}
	if given["window"] {
		if o.window != 5 && o.window != 15 && o.window != 60 {
			return usageErr("--window is 5, 15 or 60 (minutes).")
		}
		body["windowMin"] = o.window
	}
	if n := strings.TrimSpace(o.name); n != "" {
		body["name"] = n
	}
	if len(o.emails) > 0 {
		if len(o.emails) > 10 {
			return usageErr("an alert can email 10 addresses at most.")
		}
		body["emails"] = []string(o.emails)
	}
	if w := strings.TrimSpace(o.webhook); w != "" {
		if !strings.HasPrefix(strings.ToLower(w), "https://") {
			return usageErr("--webhook must be an https address, e.g. https://hooks.example.com/alerts.")
		}
		body["webhookUrl"] = w
	}
	c, err := a.client()
	if err != nil {
		return err
	}
	raw, _, err := c.JSON(ctx, http.MethodPost, api.Path("functions", fn, "alerts"), body)
	if err != nil {
		return err
	}
	if a.g.json {
		a.printRaw(raw) // the one time the secret is printed: on stdout only
		return nil
	}
	var made alertRow
	if json.Unmarshal(raw, &made) != nil || made.AlertID == "" {
		return failedErr("internal", "The API's answer couldn't be read. See the alerts with maizehost alerts list %s.", fn)
	}
	line := fmt.Sprintf("Alert %s made on %s: %s", made.AlertID, fn, or(str(made.Name), rule(made)))
	secret := str(made.WebhookSecret)
	if secret == "" {
		a.ok("%s", line)
		return nil
	}
	// The note goes to stderr and the secret alone to stdout, so SECRET=$(maizehost alerts create …) holds just it.
	fmt.Fprintln(a.stderr, a.paint(a.colorErr, green, "✓ ")+line+". The webhook secret is shown only this once: keep it to check signatures.")
	fmt.Fprintln(a.stdout, secret)
	return nil
}

func (a *app) alertsDelete(ctx context.Context, fn, id string, yes bool) error {
	if !yes {
		return usageErr("This deletes the alert %s of %s: it's no longer checked. Run again with --yes to confirm.", id, fn)
	}
	c, err := a.client()
	if err != nil {
		return err
	}
	if _, _, err := c.Do(ctx, http.MethodDelete, api.Path("functions", fn, "alerts", id), nil, nil, ""); err != nil {
		return err
	}
	if a.g.json {
		writeJSON(a.stdout, map[string]any{"deleted": true, "function": fn, "alertId": id})
		return nil
	}
	a.ok("Deleted alert %s of %s", id, fn)
	return nil
}

func (a *app) alertsTest(ctx context.Context, fn, id string) error {
	c, err := a.client()
	if err != nil {
		return err
	}
	raw, _, err := c.Do(ctx, http.MethodPost, api.Path("functions", fn, "alerts", id, "test"), nil, nil, "")
	if err != nil {
		return err
	}
	if a.g.json {
		a.printRaw(raw)
		return nil
	}
	var r struct {
		EmailsSent    int  `json:"emailsSent"`
		OwnerNotified bool `json:"ownerNotified"`
		Webhook       *struct {
			Delivered bool    `json:"delivered"`
			Status    *int    `json:"status"`
			Attempts  int     `json:"attempts"`
			Reason    *string `json:"reason"`
		} `json:"webhook"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return failedErr("internal", "The API's answer couldn't be read.")
	}
	parts := []string{fmt.Sprintf("%d %s", r.EmailsSent, plural(r.EmailsSent, "email", "emails"))}
	if r.OwnerNotified {
		parts = append(parts, "the owner's notice")
	}
	if r.Webhook == nil {
		a.ok("Test sent for alert %s of %s: %s", id, fn, strings.Join(parts, ", "))
		return nil
	}
	if r.Webhook.Delivered {
		parts = append(parts, "the webhook ("+num(r.Webhook.Status)+")")
		a.ok("Test sent for alert %s of %s: %s", id, fn, strings.Join(parts, ", "))
		return nil
	}
	a.ok("Test sent for alert %s of %s: %s", id, fn, strings.Join(parts, ", "))
	return failedErr("webhook_failed", "The webhook didn't take the test: %s", or(str(r.Webhook.Reason), "no answer"))
}
