package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/tekscopes/maizehost-cli/internal/api"
)

const functionsUsage = `Usage: maizehost functions list
       maizehost functions show <name>

list: the workspace's functions as a table. show: one function's settings.`

const rollbackUsage = `Usage: maizehost rollback <name> <version> [--message TEXT]

Makes a kept version live again (see maizehost versions <name>). No new version is made.`

const deleteUsage = `Usage: maizehost delete <name> --yes

Deletes the function with its versions, schedule and API keys. --yes confirms.`

type functionSummary struct {
	Name        string  `json:"name"`
	ID          string  `json:"id"`
	Runtime     *string `json:"runtime"`
	URL         *string `json:"url"`
	Access      *string `json:"access"`
	LiveVersion *int    `json:"liveVersion"`
	Status      *string `json:"status"`
	UpdatedAt   *string `json:"updatedAt"`
}

type functionDetails struct {
	functionSummary
	Handler    *string         `json:"handler"`
	MemoryMb   *int            `json:"memoryMb"`
	TimeoutSec *int            `json:"timeoutSec"`
	Trigger    *string         `json:"trigger"`
	Schedule   json.RawMessage `json:"schedule"`
	Region     *string         `json:"region"`
	RegionName *string         `json:"regionName"`
	EnvKeys    []string        `json:"envKeys"`
	// The secrets' names (never their values) and the processor (x86 or arm).
	Secrets      []string `json:"secrets"`
	Architecture *string  `json:"architecture"`
	// The network it has joined; nil when it's in none.
	Network *functionNetwork `json:"network"`
}

// functionNetwork is a function's network as the API shows it.
type functionNetwork struct {
	Name       *string  `json:"name"`
	Subnets    []string `json:"subnets"`
	SubnetType *string  `json:"subnetType"`
	Internet   *string  `json:"internet"`
	Warning    *string  `json:"warning"`
}

// networkText is "main (private subnets; internet via gateway)" or the like.
func networkText(n *functionNetwork) string {
	if n == nil {
		return ""
	}
	where := fmt.Sprintf("%d %s", len(n.Subnets), plural(len(n.Subnets), "subnet", "subnets"))
	if t := str(n.SubnetType); t == "private" || t == "public" {
		where = t + " subnets"
	}
	internet := "no internet"
	if str(n.Internet) == "via gateway" {
		internet = "internet via gateway"
	}
	return fmt.Sprintf("%s (%s; %s)", or(str(n.Name), "a network"), where, internet)
}

type versionRow struct {
	Number     int     `json:"number"`
	Live       bool    `json:"live"`
	Source     *string `json:"source"`
	Message    *string `json:"message"`
	Commit     *string `json:"commit"`
	CreatedAt  *string `json:"createdAt"`
	DeployedBy *struct {
		Name *string `json:"name"`
	} `json:"deployedBy"`
	Architecture *string `json:"architecture"`
}

func str(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func num(p *int) string {
	if p == nil {
		return ""
	}
	return strconv.Itoa(*p)
}

func or(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

func (a *app) table() *tabwriter.Writer {
	return tabwriter.NewWriter(a.stdout, 0, 0, 2, ' ', 0)
}

func (a *app) cmdFunctions(ctx context.Context, args []string) error {
	fs := a.flags("functions")
	pos, err := a.parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) == 0 {
		return usageErr("say what to do: maizehost functions list, or maizehost functions show <name>")
	}
	switch pos[0] {
	case "list", "ls":
		if err := noArgs("functions list", pos[1:]); err != nil {
			return err
		}
		return a.functionsList(ctx)
	case "show", "get":
		name, err := oneName("functions show", pos[1:])
		if err != nil {
			return err
		}
		return a.functionsShow(ctx, name)
	default:
		return usageErr("unknown functions command %q: use list or show", pos[0])
	}
}

func (a *app) functionsList(ctx context.Context) error {
	c, err := a.client()
	if err != nil {
		return err
	}
	raw, _, err := c.Do(ctx, http.MethodGet, "/functions", nil, nil, "")
	if err != nil {
		return err
	}
	if a.g.json {
		a.printRaw(raw)
		return nil
	}
	var list struct {
		Functions []functionSummary `json:"functions"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return failedErr("internal", "The API's answer couldn't be read.")
	}
	if len(list.Functions) == 0 {
		fmt.Fprintln(a.stdout, "No functions yet. Deploy one with maizehost deploy.")
		return nil
	}
	sort.SliceStable(list.Functions, func(i, j int) bool { return list.Functions[i].Name < list.Functions[j].Name })
	t := a.table()
	fmt.Fprintln(t, "NAME\tRUNTIME\tACCESS\tLIVE\tSTATUS\tURL")
	for _, f := range list.Functions {
		live := ""
		if f.LiveVersion != nil {
			live = "v" + strconv.Itoa(*f.LiveVersion)
		}
		fmt.Fprintf(t, "%s\t%s\t%s\t%s\t%s\t%s\n", f.Name, or(str(f.Runtime), "-"), or(str(f.Access), "-"), or(live, "-"),
			or(str(f.Status), "-"), or(str(f.URL), "-"))
	}
	return t.Flush()
}

func (a *app) functionsShow(ctx context.Context, name string) error {
	c, err := a.client()
	if err != nil {
		return err
	}
	raw, _, err := c.Do(ctx, http.MethodGet, api.Path("functions", name), nil, nil, "")
	if err != nil {
		return err
	}
	if a.g.json {
		a.printRaw(raw)
		return nil
	}
	var f functionDetails
	if err := json.Unmarshal(raw, &f); err != nil {
		return failedErr("internal", "The API's answer couldn't be read.")
	}
	t := a.table()
	row := func(k, v string) {
		if v != "" {
			fmt.Fprintf(t, "%s\t%s\n", k, v)
		}
	}
	row("Name", f.Name)
	row("Id", f.ID)
	row("Runtime", str(f.Runtime))
	row("Handler", str(f.Handler))
	if f.MemoryMb != nil {
		row("Memory", num(f.MemoryMb)+" MB")
	}
	if f.TimeoutSec != nil {
		row("Timeout", num(f.TimeoutSec)+" s")
	}
	row("Architecture", str(f.Architecture))
	row("Trigger", str(f.Trigger))
	row("Access", str(f.Access))
	row("Schedule", scheduleText(f.Schedule))
	region := str(f.Region)
	if n := str(f.RegionName); n != "" {
		region = n // the name people know; the code is an internal id
	}
	row("Region", region)
	row("Network", networkText(f.Network))
	if f.Network != nil {
		row("", str(f.Network.Warning))
	}
	if f.LiveVersion != nil {
		row("Live version", num(f.LiveVersion))
	}
	row("Status", str(f.Status))
	row("URL", str(f.URL))
	if f.EnvKeys != nil {
		row("Settings", or(strings.Join(f.EnvKeys, ", "), "none"))
	}
	if f.Secrets != nil {
		row("Secrets", or(strings.Join(f.Secrets, ", "), "none"))
	}
	row("Updated", str(f.UpdatedAt))
	return t.Flush()
}

// scheduleText is the schedule's description when the API gives one, else its JSON.
func scheduleText(raw json.RawMessage) string {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return ""
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) == nil {
		for _, k := range []string{"description", "summary", "text"} {
			if d, ok := m[k].(string); ok && d != "" {
				return d
			}
		}
	}
	return s
}

func (a *app) cmdVersions(ctx context.Context, args []string) error {
	fs := a.flags("versions")
	pos, err := a.parse(fs, args)
	if err != nil {
		return err
	}
	name, err := oneName("versions", pos)
	if err != nil {
		return err
	}
	c, err := a.client()
	if err != nil {
		return err
	}
	raw, _, err := c.Do(ctx, http.MethodGet, api.Path("functions", name, "versions"), nil, nil, "")
	if err != nil {
		return err
	}
	if a.g.json {
		a.printRaw(raw)
		return nil
	}
	var list struct {
		Versions []versionRow `json:"versions"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return failedErr("internal", "The API's answer couldn't be read.")
	}
	if len(list.Versions) == 0 {
		fmt.Fprintf(a.stdout, "%s has no kept versions yet.\n", name)
		return nil
	}
	t := a.table()
	fmt.Fprintln(t, "VERSION\tLIVE\tARCH\tSOURCE\tCOMMIT\tDEPLOYED\tBY\tMESSAGE")
	for _, v := range list.Versions {
		live := ""
		if v.Live {
			live = "live"
		}
		commit := str(v.Commit)
		if len(commit) > 12 {
			commit = commit[:12]
		}
		by := ""
		if v.DeployedBy != nil {
			by = str(v.DeployedBy.Name)
		}
		fmt.Fprintf(t, "%d\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", v.Number, or(live, "-"), or(str(v.Architecture), "-"), or(str(v.Source), "-"), or(commit, "-"),
			or(str(v.CreatedAt), "-"), or(by, "-"), truncate(str(v.Message), 60))
	}
	return t.Flush()
}

func (a *app) cmdRollback(ctx context.Context, args []string) error {
	fs := a.flags("rollback")
	var message string
	fs.StringVar(&message, "m", "", "")
	fs.StringVar(&message, "message", "", "")
	pos, err := a.parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 2 {
		return usageErr("give the function and the version: maizehost rollback <name> <version>")
	}
	name := pos[0]
	v, err := strconv.Atoi(strings.TrimPrefix(strings.TrimPrefix(pos[1], "v"), "V"))
	if err != nil || v <= 0 {
		return usageErr("the version is a number, e.g. maizehost rollback %s 12", name)
	}
	if len([]rune(message)) > maxMessage {
		return usageErr("--message can be at most %d characters.", maxMessage)
	}
	c, err := a.client()
	if err != nil {
		return err
	}
	body := map[string]any{"version": v}
	if message != "" {
		body["message"] = message
	}
	raw, _, err := c.JSON(ctx, http.MethodPost, api.Path("functions", name, "rollback"), body)
	if err != nil {
		return err
	}
	if a.g.json {
		a.printRaw(raw)
		return nil
	}
	var ans struct {
		Version *int `json:"version"`
	}
	_ = json.Unmarshal(raw, &ans)
	if ans.Version == nil {
		ans.Version = &v
	}
	a.ok("%s version %d is live", name, *ans.Version)
	return nil
}

func (a *app) cmdDelete(ctx context.Context, args []string) error {
	fs := a.flags("delete")
	var yes bool
	fs.BoolVar(&yes, "yes", false, "")
	fs.BoolVar(&yes, "y", false, "")
	pos, err := a.parse(fs, args)
	if err != nil {
		return err
	}
	name, err := oneName("delete", pos)
	if err != nil {
		return err
	}
	if !yes {
		return usageErr("This deletes %s with its versions, schedule and API keys. Run again with --yes to confirm.", name)
	}
	c, err := a.client()
	if err != nil {
		return err
	}
	if _, _, err := c.Do(ctx, http.MethodDelete, api.Path("functions", name), nil, nil, ""); err != nil {
		return err
	}
	if a.g.json {
		writeJSON(a.stdout, map[string]any{"deleted": true, "function": name})
		return nil
	}
	a.ok("Deleted %s", name)
	return nil
}
