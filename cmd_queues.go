package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/tekscopes/maizehost-cli/internal/api"
	"github.com/tekscopes/maizehost-cli/internal/manifest"
)

const queuesUsage = `Usage: maizehost queues list
       maizehost queues create <name> [--visibility-timeout SEC] [--retention-hours H] [--max-receives N] [--region R]
       maizehost queues show <name>
       maizehost queues delete <name> --yes
       maizehost queues send <name> [--body TEXT | --file FILE] [--delay SEC]
       maizehost queues redrive <name>
       maizehost queues purge <name> --yes

A queue holds messages your code sends until a function handles them. A message that keeps failing (max-receives
tries) moves to the queue's holding queue; fix the function, then redrive moves those messages back. Describe
queues under queues: in maizehost.yaml and maizehost deploy makes them before the function.

  --visibility-timeout  seconds a message being handled is hidden from others (default 30; at least the
                        timeout of each function on the queue)
  --retention-hours     hours an unhandled message is kept (1 to 336, default 96)
  --max-receives        failed tries before a message is held (1 to 50, default 5)
  --region              where to make it (default the workspace's)
  --body TEXT           the message (else --file, else standard input)
  --file FILE           read the message from a file
  --delay SEC           wait this long (0 to 900) before the message can be handled
  --yes                 confirms delete and purge

send, redrive and purge print one line; --json prints the API's answer.`

// ---------------------------------------------------------------- applying a queue (deploy)

// queueOutput is one queue in deploy --json.
type queueOutput struct {
	Name    string `json:"name"`
	Created bool   `json:"created"`
	Changed bool   `json:"changed"`
}

// queueBody is the PUT /queues/{name} body for a queue in the file: a setting the file leaves out isn't sent (a new
// queue gets the default, an existing one keeps its value). region only counts when the queue is made.
func queueBody(spec manifest.Queue, region string) map[string]any {
	b := map[string]any{}
	if spec.VisibilityTimeout != nil {
		b["visibilityTimeoutSec"] = *spec.VisibilityTimeout
	}
	if spec.RetentionHours != nil {
		b["retentionHours"] = *spec.RetentionHours
	}
	if spec.MaxReceives != nil {
		b["maxReceives"] = *spec.MaxReceives
	}
	if region != "" {
		b["region"] = region
	}
	return b
}

func (a *app) applyQueue(ctx context.Context, client *api.Client, spec manifest.Queue, region string) (queueOutput, error) {
	raw, status, err := client.JSON(ctx, http.MethodPut, api.Path("queues", spec.Name), queueBody(spec, region))
	if err != nil {
		return queueOutput{}, err
	}
	var ans queueOutput
	if json.Unmarshal(raw, &ans) != nil {
		return queueOutput{}, failedErr("internal", "The API's answer couldn't be read. Check it with maizehost queues show %s.", spec.Name)
	}
	ans.Name = or(ans.Name, spec.Name)
	ans.Created = ans.Created || status == http.StatusCreated
	return ans, nil
}

// printQueue prints "✓ Queue orders made", "… updated" or "… unchanged".
func (a *app) printQueue(r queueOutput) {
	switch {
	case r.Created:
		a.ok("Queue %s made", r.Name)
	case r.Changed:
		a.ok("Queue %s updated", r.Name)
	default:
		a.ok("Queue %s unchanged", r.Name)
	}
}

// printQueuePlan prints what deploy would make a queue (for --dry-run).
func (a *app) printQueuePlan(spec manifest.Queue) {
	var sets []string
	if spec.VisibilityTimeout != nil {
		sets = append(sets, fmt.Sprintf("visibility timeout %d s", *spec.VisibilityTimeout))
	}
	if spec.RetentionHours != nil {
		sets = append(sets, fmt.Sprintf("kept %d h", *spec.RetentionHours))
	}
	if spec.MaxReceives != nil {
		sets = append(sets, fmt.Sprintf("held after %d %s", *spec.MaxReceives, plural(*spec.MaxReceives, "try", "tries")))
	}
	line := "Queue " + spec.Name
	if len(sets) > 0 {
		line += " · " + strings.Join(sets, ", ")
	}
	if len(sets) < 3 {
		line += " (the rest: as it is, or the defaults when made)"
	}
	fmt.Fprintln(a.stdout, line)
}

// ---------------------------------------------------------------- maizehost queues

type queueSummary struct {
	Name                 string   `json:"name"`
	ID                   *string  `json:"id"`
	Region               *string  `json:"region"`
	RegionName           *string  `json:"regionName"`
	VisibilityTimeoutSec *int     `json:"visibilityTimeoutSec"`
	RetentionHours       *int     `json:"retentionHours"`
	MaxReceives          *int     `json:"maxReceives"`
	Status               *string  `json:"status"`
	Functions            []string `json:"functions"`
	CreatedAt            *string  `json:"createdAt"`
	UpdatedAt            *string  `json:"updatedAt"`
}

type queueDetails struct {
	queueSummary
	Messages     *int64 `json:"messages"`
	InFlight     *int64 `json:"inFlight"`
	Held         *int64 `json:"held"`
	Processed24h *int64 `json:"processed24h"`
	Failed24h    *int64 `json:"failed24h"`
}

type queuesFlags struct {
	visibility, retention, maxReceives, delay int
	region, body, file                        string
	yes                                       bool
}

func (a *app) cmdQueues(ctx context.Context, args []string) error {
	fs := a.flags("queues")
	var o queuesFlags
	fs.IntVar(&o.visibility, "visibility-timeout", -1, "")
	fs.IntVar(&o.retention, "retention-hours", 0, "")
	fs.IntVar(&o.maxReceives, "max-receives", 0, "")
	fs.IntVar(&o.delay, "delay", 0, "")
	fs.StringVar(&o.region, "region", "", "")
	fs.StringVar(&o.body, "body", "", "")
	fs.StringVar(&o.file, "file", "", "")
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
			return usageErr("maizehost queues %s doesn't take -%s. See maizehost queues --help.", cmd, n)
		}
		return nil
	}
	if len(pos) == 0 {
		return usageErr("say what to do: maizehost queues list, create, show, delete, send, redrive or purge. See maizehost queues --help.")
	}
	cmd := pos[0]
	if cmd == "list" || cmd == "ls" {
		if err := takes("list"); err != nil {
			return err
		}
		if len(pos) > 1 {
			return usageErr("maizehost queues list takes no arguments (got %q).", pos[1])
		}
		return a.queuesList(ctx)
	}
	flags := map[string][]string{
		"create": {"visibility-timeout", "retention-hours", "max-receives", "region"}, "show": nil, "get": nil,
		"delete": {"yes", "y"}, "rm": {"yes", "y"}, "send": {"body", "file", "delay"}, "redrive": nil, "purge": {"yes", "y"},
	}
	allowed, known := flags[cmd]
	if !known {
		return usageErr("unknown queues command %q: use list, create, show, delete, send, redrive or purge", cmd)
	}
	if len(pos) != 2 || strings.TrimSpace(pos[1]) == "" {
		return usageErr("give the queue's name: maizehost queues %s <name>", cmd)
	}
	name := strings.TrimSpace(pos[1])
	if err := takes(cmd, allowed...); err != nil {
		return err
	}
	if msg := manifest.CheckQueueName(name); msg != "" {
		return usageErr("A queue's name %s (got %q).", msg, name)
	}
	switch cmd {
	case "create":
		return a.queuesCreate(ctx, name, o, given)
	case "show", "get":
		return a.queuesShow(ctx, name)
	case "delete", "rm":
		if !o.yes {
			return usageErr("This deletes the queue %s with every message in it and its held messages. Run again with --yes to confirm.", name)
		}
		return a.queuesDo(ctx, http.MethodDelete, name, "", nil, "Deleted queue "+name)
	case "send":
		return a.queuesSend(ctx, name, o, given)
	case "redrive":
		return a.queuesRedrive(ctx, name)
	default: // purge
		if !o.yes {
			return usageErr("This deletes every waiting message in %s (held ones stay). It can't be undone. Run again with --yes to confirm.", name)
		}
		return a.queuesDo(ctx, http.MethodPost, name, "purge", nil, "Emptied queue "+name)
	}
}

func (a *app) queuesList(ctx context.Context) error {
	c, err := a.client()
	if err != nil {
		return err
	}
	raw, _, err := c.Do(ctx, http.MethodGet, "/queues", nil, nil, "")
	if err != nil {
		return err
	}
	if a.g.json {
		a.printRaw(raw)
		return nil
	}
	var list struct {
		Queues []queueSummary `json:"queues"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return failedErr("internal", "The API's answer couldn't be read.")
	}
	if len(list.Queues) == 0 {
		fmt.Fprintln(a.stdout, "No queues yet. Make one with maizehost queues create <name>, or under queues: in maizehost.yaml.")
		return nil
	}
	t := a.table()
	fmt.Fprintln(t, "NAME\tVISIBILITY\tKEPT\tTRIES\tFUNCTIONS")
	for _, q := range list.Queues {
		fmt.Fprintf(t, "%s\t%s\t%s\t%s\t%s\n", q.Name, or(num(q.VisibilityTimeoutSec), "-")+" s", or(num(q.RetentionHours), "-")+" h",
			or(num(q.MaxReceives), "-"), or(strings.Join(q.Functions, ", "), "-"))
	}
	return t.Flush()
}

func (a *app) queuesCreate(ctx context.Context, name string, o queuesFlags, given map[string]bool) error {
	body := map[string]any{"name": name}
	if given["visibility-timeout"] {
		if o.visibility < 0 || o.visibility > 43200 {
			return usageErr("--visibility-timeout is 0 to 43200 seconds.")
		}
		body["visibilityTimeoutSec"] = o.visibility
	}
	if given["retention-hours"] {
		if o.retention < 1 || o.retention > 336 {
			return usageErr("--retention-hours is 1 to 336.")
		}
		body["retentionHours"] = o.retention
	}
	if given["max-receives"] {
		if o.maxReceives < 1 || o.maxReceives > 50 {
			return usageErr("--max-receives is 1 to 50.")
		}
		body["maxReceives"] = o.maxReceives
	}
	if r := strings.TrimSpace(o.region); r != "" {
		body["region"] = r
	}
	c, err := a.client()
	if err != nil {
		return err
	}
	raw, _, err := c.JSON(ctx, http.MethodPost, "/queues", body)
	if err != nil {
		return err
	}
	if a.g.json {
		a.printRaw(raw)
		return nil
	}
	a.ok("Queue %s made", name)
	return nil
}

func (a *app) queuesShow(ctx context.Context, name string) error {
	c, err := a.client()
	if err != nil {
		return err
	}
	raw, _, err := c.Do(ctx, http.MethodGet, api.Path("queues", name), nil, nil, "")
	if err != nil {
		return err
	}
	if a.g.json {
		a.printRaw(raw)
		return nil
	}
	var d queueDetails
	if err := json.Unmarshal(raw, &d); err != nil {
		return failedErr("internal", "The API's answer couldn't be read.")
	}
	t := a.table()
	row := func(k, v string) {
		if v != "" {
			fmt.Fprintf(t, "%s\t%s\n", k, v)
		}
	}
	count := func(p *int64) string {
		if p == nil {
			return "unknown just now"
		}
		return strconv.FormatInt(*p, 10)
	}
	row("Name", or(d.Name, name))
	row("Region", or(str(d.RegionName), str(d.Region)))
	row("Visibility timeout", or(num(d.VisibilityTimeoutSec), "-")+" seconds")
	row("Kept for", or(num(d.RetentionHours), "-")+" hours")
	row("Held after", or(num(d.MaxReceives), "-")+" failed tries")
	row("Functions", or(strings.Join(d.Functions, ", "), "none"))
	row("Waiting", count(d.Messages))
	row("Being handled", count(d.InFlight))
	row("Held", count(d.Held))
	row("Last 24 hours", fmt.Sprintf("%s handled, %s failed", count(d.Processed24h), count(d.Failed24h)))
	row("Created", str(d.CreatedAt))
	if err := t.Flush(); err != nil {
		return err
	}
	if d.Held != nil && *d.Held > 0 {
		fmt.Fprintf(a.stdout, "%s%d %s held. Fix the function, then run maizehost queues redrive %s.\n",
			a.paint(a.colorOut, red, "! "), *d.Held, plural(int(*d.Held), "message is", "messages are"), name)
	}
	return nil
}

// messageMax is the largest message: 256 KB.
const messageMax = 256 * 1024

func (a *app) queuesSend(ctx context.Context, name string, o queuesFlags, given map[string]bool) error {
	if given["body"] && given["file"] {
		return usageErr("give --body or --file, not both.")
	}
	if o.delay < 0 || o.delay > 900 {
		return usageErr("--delay is 0 to 900 seconds.")
	}
	var text string
	switch {
	case given["body"]:
		text = o.body
	case given["file"]:
		b, err := os.ReadFile(o.file)
		if err != nil {
			return failedErr("failed", "Couldn't read %s.", o.file)
		}
		text = string(b)
	default:
		b, err := io.ReadAll(io.LimitReader(a.stdin, messageMax+1))
		if err != nil {
			return failedErr("failed", "Couldn't read the message from standard input.")
		}
		text = strings.TrimRight(string(b), "\r\n")
	}
	if text == "" {
		return usageErr("the message is empty: give --body TEXT, --file FILE, or pipe it in.")
	}
	if len(text) > messageMax || !utf8.ValidString(text) {
		return usageErr("a message is text of at most 256 KB.")
	}
	body := map[string]any{"body": text}
	if o.delay > 0 {
		body["delaySec"] = o.delay
	}
	c, err := a.client()
	if err != nil {
		return err
	}
	raw, _, err := c.Once().JSON(ctx, http.MethodPost, api.Path("queues", name, "messages"), body)
	if err != nil {
		return err
	}
	if a.g.json {
		a.printRaw(raw)
		return nil
	}
	var ans struct {
		IDs []string `json:"ids"`
	}
	_ = json.Unmarshal(raw, &ans)
	line := "Sent to " + name
	if len(ans.IDs) == 1 {
		line += " · " + ans.IDs[0]
	}
	a.ok("%s", line)
	return nil
}

func (a *app) queuesRedrive(ctx context.Context, name string) error {
	c, err := a.client()
	if err != nil {
		return err
	}
	raw, _, err := c.JSON(ctx, http.MethodPost, api.Path("queues", name, "redrive"), nil)
	if err != nil {
		return err
	}
	if a.g.json {
		a.printRaw(raw)
		return nil
	}
	var ans struct {
		Held *int64 `json:"held"`
	}
	_ = json.Unmarshal(raw, &ans)
	if ans.Held != nil {
		a.ok("Moving %d held %s back to %s", *ans.Held, plural(int(*ans.Held), "message", "messages"), name)
	} else {
		a.ok("Moving the held messages back to %s", name)
	}
	return nil
}

// queuesDo sends method to /queues/<name>[/<sub>] and prints done (or the API's answer with --json; {"deleted": true}
// for a delete, which answers nothing).
func (a *app) queuesDo(ctx context.Context, method, name, sub string, body any, done string) error {
	c, err := a.client()
	if err != nil {
		return err
	}
	path := api.Path("queues", name)
	if sub != "" {
		path = api.Path("queues", name, sub)
	}
	raw, _, err := c.JSON(ctx, method, path, body)
	if err != nil {
		return err
	}
	if a.g.json {
		if method == http.MethodDelete {
			writeJSON(a.stdout, map[string]any{"deleted": true, "queue": name})
		} else {
			a.printRaw(raw)
		}
		return nil
	}
	a.ok("%s", done)
	return nil
}
