package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"os/exec"
	"strconv"
	"strings"

	"github.com/tekscopes/maizehost-cli/internal/api"
	"github.com/tekscopes/maizehost-cli/internal/manifest"
)

// Managed Redis caches (8 Dec 2026), reached at their own address over TLS on port 6379. Every call goes to
// /v1/caches… with the access token; a cache is named by its name or its id.

const cacheUsage = `Usage: maizehost cache list
       maizehost cache plans
       maizehost cache create <name> --plan PLAN [--version V] [--region R] [--allow IP,…|me|anywhere] [--yes]
       maizehost cache show <cache>
       maizehost cache connect <cache> [--token-stdin] [-- redis-cli flags]
       maizehost cache allow <cache> <ip|range|me> [--remove]
       maizehost cache plan <cache> --plan PLAN [--yes]
       maizehost cache token <cache> --yes
       maizehost cache delete <cache> [--no-final-snapshot] --yes

Managed Redis caches. <cache> is a cache's name or id. Each is reached at its own address on port 6379, always over
TLS, from the addresses you allow.

create and plan print the price first and change nothing without --yes. The first cache in a region also starts
that region's connection gateway, shared by all your caches there, and the price shows it on its own line. create
prints the cache's token (its password) once: copy it then (token makes a new one).

connect runs redis-cli (6 or later) for you, with TLS. Without --token-stdin, redis-cli asks for the token itself.
With it, the first line of standard input is the token and goes to redis-cli for this run only: it's never stored.
Flags after -- go to redis-cli.

  --plan          a plan code (maizehost cache plans)
  --version       Redis's version (default the newest)
  --region        where to create it (default the workspace's)
  --allow         who may connect: IPv4 addresses or ranges, comma-separated, me (this computer's address) or
                  anywhere. create's default is me.
  --remove        allow: take the address off the list instead
  --no-final-snapshot  delete: don't keep a final snapshot (by default one is kept)
  --yes           confirms create, plan, token and delete`

// ---------------------------------------------------------------- answers

type cacheConnection struct {
	Host string `json:"host"`
	Port *int   `json:"port"`
	TLS  *bool  `json:"tls"`
}

// cacheInfo is a cache as /v1/caches answers it (create also answers token, tokenNote and paymentUrl).
type cacheInfo struct {
	CacheID           string            `json:"cacheId"`
	Name              string            `json:"name"`
	Engine            *string           `json:"engine"`
	EngineLabel       *string           `json:"engineLabel"`
	Version           *string           `json:"version"`
	PlanCode          *string           `json:"planCode"`
	Plan              *dbPlan           `json:"plan"`
	Region            *string           `json:"region"`
	RegionName        *string           `json:"regionName"`
	Status            *string           `json:"status"`
	StatusReason      *string           `json:"statusReason"`
	Host              *string           `json:"host"`
	Port              *int              `json:"port"`
	AllowedCidrs      []string          `json:"allowedCidrs"`
	Connection        *cacheConnection  `json:"connection"`
	ConnectionStrings map[string]string `json:"connectionStrings"`
	CreatedAt         *string           `json:"createdAt"`

	Token         *string `json:"token"`
	TokenNote     *string `json:"tokenNote"`
	PaymentURL    *string `json:"paymentUrl"`
	ChargedNowUsd money   `json:"chargedNowUsd"`
	Applied       *bool   `json:"applied"`
}

func (c cacheInfo) engineName() string {
	return strings.TrimSpace(or(str(c.EngineLabel), "Redis") + " " + str(c.Version))
}

func (c cacheInfo) host() string {
	if c.Connection != nil && c.Connection.Host != "" {
		return c.Connection.Host
	}
	return str(c.Host)
}

func (c cacheInfo) port() int {
	if c.Connection != nil && c.Connection.Port != nil {
		return *c.Connection.Port
	}
	if c.Port != nil {
		return *c.Port
	}
	return 6379
}

// planWords is "cache-small (1.4 GB)".
func (c cacheInfo) planWords() string {
	s := str(c.PlanCode)
	if c.Plan != nil && c.Plan.MemoryGb != nil {
		s = strings.TrimSpace(fmt.Sprintf("%s (%s GB)", s, trimFloat(*c.Plan.MemoryGb)))
	}
	return or(s, "-")
}

// redisURL is the rediss:// address apps use, without the token.
func (c cacheInfo) redisURL() string {
	return fmt.Sprintf("rediss://default:<token>@%s:%d", c.host(), c.port())
}

// cacheQuote is GET /v1/cache-quote: monthlyUsd is the plan; frontMonthlyUsd the region's connection gateway, when
// this cache would start it (0 when the workspace has it already).
type cacheQuote struct {
	dbQuote
	PlanName           *string  `json:"planName"`
	MemoryGb           *float64 `json:"memoryGb"`
	FrontMonthlyUsd    money    `json:"frontMonthlyUsd"`
	FrontChargedNowUsd money    `json:"frontChargedNowUsd"`
}

// total is the plan and the gateway a month, as one quote for confirmErr.
func (q cacheQuote) total() dbQuote {
	t := q.dbQuote
	if q.FrontMonthlyUsd.ok && q.MonthlyUsd.ok {
		t.MonthlyUsd = money{v: q.MonthlyUsd.v + q.FrontMonthlyUsd.v, ok: true}
	}
	return t
}

// ---------------------------------------------------------------- flags and routing

type cacheFlags struct {
	plan, version, region, allow           string
	yes, remove, noFinalSnapshot, tokenStd bool
}

// cacheCommands are the cache sub-commands and the flags each takes.
var cacheCommands = map[string][]string{
	"list": nil, "ls": nil, "plans": nil,
	"create":  {"plan", "version", "region", "allow", "yes", "y"},
	"show":    nil,
	"get":     nil,
	"connect": {"token-stdin"},
	"allow":   {"remove"},
	"plan":    {"plan", "yes", "y"},
	"token":   {"yes", "y"},
	"delete":  {"yes", "y", "no-final-snapshot"},
	"rm":      {"yes", "y", "no-final-snapshot"},
}

func (a *app) cmdCache(ctx context.Context, args []string) error {
	fs := a.flags("cache")
	var o cacheFlags
	for name, p := range map[string]*string{"plan": &o.plan, "version": &o.version, "region": &o.region, "allow": &o.allow} {
		fs.StringVar(p, name, "", "")
	}
	for name, p := range map[string]*bool{"yes": &o.yes, "y": &o.yes, "remove": &o.remove, "no-final-snapshot": &o.noFinalSnapshot,
		"token-stdin": &o.tokenStd} {
		fs.BoolVar(p, name, false, "")
	}
	var clientArgs []string
	for i, s := range args {
		if s == "--" {
			clientArgs = append(clientArgs, args[i+1:]...)
			args = args[:i]
			break
		}
	}
	pos, err := a.parse(fs, args)
	if err != nil {
		return err
	}
	given := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { given[f.Name] = true })
	if len(pos) == 0 {
		return usageErr("say what to do: maizehost cache list, plans, create, show, connect, allow, plan, token or delete. See maizehost cache --help.")
	}
	cmd := pos[0]
	allowed, known := cacheCommands[cmd]
	if !known {
		return usageErr("unknown cache command %q. See maizehost cache --help.", cmd)
	}
	for n := range given {
		if !globalFlags[n] && !contains(allowed, n) {
			return usageErr("maizehost cache %s doesn't take --%s. See maizehost cache --help.", cmd, n)
		}
	}
	if len(clientArgs) > 0 && cmd != "connect" {
		return usageErr("only maizehost cache connect takes flags after --.")
	}
	rest := pos[1:]
	switch cmd {
	case "list", "ls", "plans":
		if len(rest) > 0 {
			return usageErr("maizehost cache %s takes no arguments (got %q).", cmd, rest[0])
		}
		if cmd == "plans" {
			return a.cachePlans(ctx)
		}
		return a.cacheList(ctx)
	case "create":
		return a.cacheCreate(ctx, rest, o, given)
	case "allow":
		if len(rest) != 2 {
			return usageErr("give the cache and an address: maizehost cache allow <cache> <ip|range|me>")
		}
		return a.cacheAllow(ctx, rest[0], rest[1], o.remove)
	}
	if len(rest) != 1 || strings.TrimSpace(rest[0]) == "" {
		return usageErr("give the cache's name or id: maizehost cache %s <cache>", cmd)
	}
	name := strings.TrimSpace(rest[0])
	switch cmd {
	case "show", "get":
		return a.cacheShow(ctx, name)
	case "connect":
		return a.cacheConnect(ctx, name, o, clientArgs)
	case "plan":
		return a.cachePlan(ctx, name, o)
	case "token":
		return a.cacheToken(ctx, name, o.yes)
	default: // delete, rm
		return a.cacheDelete(ctx, name, o)
	}
}

// noCachesYet turns the answer from an API without caches into words.
func noCachesYet(err error) error {
	var apiErr *api.Error
	if errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound {
		return failedErr("not_available", "This API doesn't offer caches yet. Use the console, or try again after the next update.")
	}
	return err
}

// ---------------------------------------------------------------- list, plans, show

func (a *app) cacheList(ctx context.Context) error {
	c, err := a.client()
	if err != nil {
		return err
	}
	raw, _, err := c.Do(ctx, http.MethodGet, "/caches", nil, nil, "")
	if err != nil {
		return noCachesYet(err)
	}
	if a.g.json {
		a.printRaw(raw)
		return nil
	}
	list, err := readAnswer[struct {
		Caches []cacheInfo `json:"caches"`
	}](raw)
	if err != nil {
		return err
	}
	if len(list.Caches) == 0 {
		fmt.Fprintln(a.stdout, "No caches yet. Create one with maizehost cache create <name> --plan <plan>.")
		return nil
	}
	t := a.table()
	fmt.Fprintln(t, "NAME\tENGINE\tPLAN\tSTATUS\tHOST\tREGION\tCREATED")
	for _, x := range list.Caches {
		fmt.Fprintf(t, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", x.Name, x.engineName(), or(str(x.PlanCode), "-"), or(str(x.Status), "-"),
			or(x.host(), "-"), or(str(x.RegionName), or(str(x.Region), "-")), or(str(x.CreatedAt), "-"))
	}
	return t.Flush()
}

func (a *app) cachePlans(ctx context.Context) error {
	c, err := a.client()
	if err != nil {
		return err
	}
	raw, _, err := c.Do(ctx, http.MethodGet, "/cache-plans", nil, nil, "")
	if err != nil {
		return noCachesYet(err)
	}
	if a.g.json {
		a.printRaw(raw)
		return nil
	}
	p, err := readAnswer[struct {
		Plans []struct {
			PlanCode        string   `json:"planCode"`
			Name            *string  `json:"name"`
			MemoryGb        *float64 `json:"memoryGb"`
			MonthlyPriceUsd money    `json:"monthlyPriceUsd"`
		} `json:"plans"`
		Versions        []any `json:"versions"`
		MaxPerWorkspace *int  `json:"maxPerWorkspace"`
	}](raw)
	if err != nil {
		return err
	}
	var versions []string
	for _, v := range p.Versions {
		switch x := v.(type) {
		case string:
			versions = append(versions, x)
		case map[string]any:
			if s, ok := x["version"].(string); ok {
				versions = append(versions, s)
			}
		}
	}
	if len(versions) > 0 {
		fmt.Fprintf(a.stdout, "Redis (--version): %s\n\n", strings.Join(versions, ", "))
	}
	t := a.table()
	fmt.Fprintln(t, "PLAN\tMEMORY\tPER MONTH")
	for _, pl := range p.Plans {
		mem := "-"
		if pl.MemoryGb != nil {
			mem = trimFloat(*pl.MemoryGb) + " GB"
		}
		fmt.Fprintf(t, "%s\t%s\t%s\n", pl.PlanCode, mem, pl.MonthlyPriceUsd.usd())
	}
	if err := t.Flush(); err != nil {
		return err
	}
	fmt.Fprintln(a.stdout, "\nThe first cache in a region also starts that region's connection gateway, shared by all your caches there;")
	fmt.Fprintln(a.stdout, "maizehost cache create shows its price.")
	if p.MaxPerWorkspace != nil {
		fmt.Fprintf(a.stdout, "At most %d caches per workspace.\n", *p.MaxPerWorkspace)
	}
	return nil
}

func (a *app) getCache(ctx context.Context, c *api.Client, name string) (cacheInfo, []byte, error) {
	raw, _, err := c.Do(ctx, http.MethodGet, api.Path("caches", name), nil, nil, "")
	if err != nil {
		return cacheInfo{}, nil, err
	}
	x, err := readAnswer[cacheInfo](raw)
	return x, raw, err
}

func (a *app) cacheShow(ctx context.Context, name string) error {
	c, err := a.client()
	if err != nil {
		return err
	}
	x, raw, err := a.getCache(ctx, c, name)
	if err != nil {
		return err
	}
	if a.g.json {
		a.printRaw(raw)
		return nil
	}
	t := a.table()
	row := func(k, v string) {
		if v != "" {
			fmt.Fprintf(t, "%s\t%s\n", k, v)
		}
	}
	row("Name", or(x.Name, name))
	row("ID", x.CacheID)
	row("Engine", x.engineName())
	row("Region", or(str(x.RegionName), str(x.Region)))
	row("Plan", x.planWords())
	row("Status", dbStatusWords(str(x.Status)))
	row("Why", str(x.StatusReason))
	row("Host", x.host())
	if x.host() != "" {
		row("Port", strconv.Itoa(x.port()))
	}
	row("TLS", "required")
	if x.AllowedCidrs != nil {
		row("Allowed IPs", or(strings.Join(x.AllowedCidrs, ", "), "anywhere"))
	}
	row("Created", str(x.CreatedAt))
	if err := t.Flush(); err != nil {
		return err
	}
	if x.host() != "" {
		fmt.Fprintln(a.stdout, "\nConnect: maizehost cache connect "+or(x.Name, name))
		fmt.Fprintln(a.stdout, "    URL: "+or(x.ConnectionStrings["url"], x.redisURL())+"   (rediss, with two s)")
	}
	if x.AllowedCidrs != nil && len(x.AllowedCidrs) == 0 {
		fmt.Fprintln(a.stdout, a.paint(a.colorOut, red, "! ")+"Any address may try to connect. Limit it with maizehost cache allow "+or(x.Name, name)+" me.")
	}
	return nil
}

// ---------------------------------------------------------------- create and plan (priced first)

func (a *app) cacheQuote(ctx context.Context, c *api.Client, q url.Values) (cacheQuote, error) {
	raw, _, err := c.Do(ctx, http.MethodGet, "/cache-quote", q, nil, "")
	if err != nil {
		return cacheQuote{}, noCachesYet(err)
	}
	return readAnswer[cacheQuote](raw)
}

// printCacheQuote prints the price on stdout, with the gateway on its own line (not with --json).
func (a *app) printCacheQuote(what string, q cacheQuote) {
	if a.g.json {
		return
	}
	fmt.Fprintf(a.stdout, "%s · %s a month\n", what, q.MonthlyUsd.usd())
	if q.FrontMonthlyUsd.ok && q.FrontMonthlyUsd.v > 0 {
		fmt.Fprintf(a.stdout, "  Connection gateway (shared by your caches in this region): %s a month\n", q.FrontMonthlyUsd.usd())
		fmt.Fprintf(a.stdout, "  Together: %s a month\n", q.total().MonthlyUsd.usd())
	}
	if q.ChargedNowUsd.ok {
		s := "  Pay now: " + q.ChargedNowUsd.usd()
		if cur := str(q.Currency); cur != "" && cur != "USD" && q.ChargedNow.ok {
			s += fmt.Sprintf(" (%s %.2f)", cur, q.ChargedNow.v)
		}
		if ch := strings.ToUpper(str(q.Change)); ch == "" || ch == "CREATE" {
			s += ", for the rest of this month"
		}
		fmt.Fprintln(a.stdout, s)
	}
	if next := str(q.NextChargeOn); next != "" {
		fmt.Fprintln(a.stdout, "  Next charge on "+next)
	}
	if note := str(q.Note); note != "" {
		fmt.Fprintln(a.stdout, "  "+note)
	}
}

func (a *app) cacheCreate(ctx context.Context, rest []string, o cacheFlags, given map[string]bool) error {
	if len(rest) != 1 {
		return usageErr("give the cache a name: maizehost cache create <name> --plan <plan>")
	}
	name := strings.TrimSpace(rest[0])
	if msg := manifest.CheckDatabaseName(name); msg != "" {
		return usageErr("A cache's name %s (got %q).", msg, name)
	}
	plan := strings.TrimSpace(o.plan)
	if plan == "" {
		return usageErr("give a plan: --plan <code>. See maizehost cache plans.")
	}
	items := []string{"me"}
	if given["allow"] {
		items = strings.Split(o.allow, ",")
		for _, it := range items {
			it = strings.TrimSpace(it)
			if it == "" || strings.EqualFold(it, "anywhere") {
				continue
			}
			if msg := manifest.CheckAllowedIP(it); msg != "" {
				return usageErr("%q %s.", it, msg)
			}
		}
	}
	c, err := a.client()
	if err != nil {
		return err
	}
	q := url.Values{"planCode": {plan}}
	region := strings.TrimSpace(o.region)
	if region != "" {
		q.Set("region", region)
	}
	quote, err := a.cacheQuote(ctx, c, q)
	if err != nil {
		return err
	}
	what := name + ": Redis"
	if v := strings.TrimSpace(o.version); v != "" {
		what += " " + v
	}
	a.printCacheQuote(what+", "+plan, quote)
	if !o.yes {
		return confirmErr(quote.total(), "create it")
	}
	allowed, err := a.allowList(ctx, c, items)
	if err != nil {
		return err
	}
	body := map[string]any{"name": name, "planCode": plan, "allowedCidrs": allowed}
	if v := strings.TrimSpace(o.version); v != "" {
		body["version"] = v
	}
	if region != "" {
		body["region"] = region
	}
	a.progress("Creating cache %s…", name)
	raw, err := a.postCreate(ctx, c, "/caches", body)
	if err != nil {
		return noCachesYet(err)
	}
	if a.g.json {
		a.printRaw(raw)
		return nil
	}
	x, err := readAnswer[cacheInfo](raw)
	if err != nil {
		return failedErr("internal", "The API's answer couldn't be read. Check it with maizehost cache show %s.", name)
	}
	line := "Cache " + or(x.Name, name) + " created · " + dbStatusWords(str(x.Status))
	if h := x.host(); h != "" {
		line += " · " + h
	}
	a.ok("%s", line)
	if pay := str(x.PaymentURL); pay != "" {
		fmt.Fprintln(a.stdout, "Pay to start building it: "+pay)
	}
	if tok := str(x.Token); tok != "" {
		fmt.Fprintln(a.stdout, "Token: "+tok)
		fmt.Fprintln(a.stdout, or(str(x.TokenNote), "Copy this token now. It won't be shown again; you can make a new one later."))
	}
	return nil
}

func (a *app) cachePlan(ctx context.Context, name string, o cacheFlags) error {
	plan := strings.TrimSpace(o.plan)
	if plan == "" {
		return usageErr("give the new plan: maizehost cache plan %s --plan <code>. See maizehost cache plans.", name)
	}
	c, err := a.client()
	if err != nil {
		return err
	}
	x, _, err := a.getCache(ctx, c, name)
	if err != nil {
		return err
	}
	q := url.Values{"planCode": {plan}}
	if x.CacheID != "" {
		q.Set("cacheId", x.CacheID)
	}
	quote, err := a.cacheQuote(ctx, c, q)
	if err != nil {
		return err
	}
	what := fmt.Sprintf("%s: %s → %s", or(x.Name, name), or(str(x.PlanCode), "-"), plan)
	if w := map[string]string{"UP": "bigger", "DOWN": "smaller, applies now", "SAME": "same plan"}[strings.ToUpper(str(quote.Change))]; w != "" {
		what += " (" + w + ")"
	}
	a.printCacheQuote(what, quote)
	if !o.yes {
		return confirmErr(quote.total(), "change it")
	}
	raw, _, err := c.Once().JSON(ctx, http.MethodPut, api.Path("caches", name, "plan"), map[string]any{"planCode": plan})
	if err != nil {
		return err
	}
	if a.g.json {
		a.printRaw(raw)
		return nil
	}
	ans, _ := readAnswer[cacheInfo](raw)
	if pay := str(ans.PaymentURL); pay != "" {
		a.ok("%s: pay to apply the change", or(x.Name, name))
		fmt.Fprintln(a.stdout, "Pay here: "+pay)
		return nil
	}
	a.ok("%s · plan %s · %s", or(x.Name, name), or(str(ans.PlanCode), plan), dbStatusWords(or(str(ans.Status), "MODIFYING")))
	return nil
}

// ---------------------------------------------------------------- allow, token, delete

func (a *app) cacheAllow(ctx context.Context, name, addr string, remove bool) error {
	addr = strings.TrimSpace(addr)
	if msg := manifest.CheckAllowedIP(addr); msg != "" {
		return usageErr("%q %s.", addr, msg)
	}
	c, err := a.client()
	if err != nil {
		return err
	}
	x, _, err := a.getCache(ctx, c, name)
	if err != nil {
		return err
	}
	if strings.EqualFold(addr, "me") {
		if addr, err = a.myIP(ctx, c); err != nil {
			return err
		}
	}
	same := func(s string) bool { return s == addr || s == addr+"/32" || s+"/32" == addr }
	list := []string{}
	found := false
	for _, s := range x.AllowedCidrs {
		if same(s) {
			found = true
			if remove {
				continue
			}
		}
		list = append(list, s)
	}
	shown := or(x.Name, name)
	switch {
	case remove && !found:
		return failedErr("not_found", "%s isn't on %s's allowed list.", addr, shown)
	case !remove && found:
		if a.g.json {
			writeJSON(a.stdout, map[string]any{"cache": shown, "allowedCidrs": list, "changed": false})
			return nil
		}
		a.ok("%s may already connect to %s", addr, shown)
		return nil
	case !remove:
		list = append(list, addr)
	}
	raw, _, err := c.JSON(ctx, http.MethodPut, api.Path("caches", name, "allowed-ips"), map[string]any{"allowedCidrs": list})
	if err != nil {
		return err
	}
	if a.g.json {
		a.printRaw(raw)
		return nil
	}
	switch {
	case remove && len(list) == 0:
		a.ok("Removed %s: the list is empty, so any address may now try to connect to %s", addr, shown)
	case remove:
		a.ok("Removed %s from %s's allowed IPs (within a minute)", addr, shown)
	case len(x.AllowedCidrs) == 0:
		a.ok("Only %s may connect to %s now (it was open to any address), within a minute", addr, shown)
	default:
		a.ok("%s may connect to %s (within a minute)", addr, shown)
	}
	return nil
}

func (a *app) cacheToken(ctx context.Context, name string, yes bool) error {
	if !yes {
		return usageErr("This makes a new token for %s: the old one stops working within about 10 minutes, so apps using it must be updated. Run again with --yes to confirm.", name)
	}
	c, err := a.client()
	if err != nil {
		return err
	}
	raw, _, err := c.Once().JSON(ctx, http.MethodPost, api.Path("caches", name, "token"), nil)
	if err != nil {
		return err
	}
	if a.g.json {
		a.printRaw(raw)
		return nil
	}
	x, err := readAnswer[cacheInfo](raw)
	if err != nil || str(x.Token) == "" {
		return failedErr("internal", "The API didn't give the new token. Try again.")
	}
	a.ok("New token for %s", name)
	fmt.Fprintln(a.stdout, *x.Token)
	fmt.Fprintln(a.stdout, or(str(x.TokenNote), "Copy it now: it won't be shown again. The old one stops working within about 10 minutes."))
	return nil
}

func (a *app) cacheDelete(ctx context.Context, name string, o cacheFlags) error {
	if !o.yes {
		keep := "A final snapshot is kept."
		if o.noFinalSnapshot {
			keep = "No final snapshot is kept: its data is gone for good."
		}
		return usageErr("This deletes the cache %s. %s Run again with --yes to confirm.", name, keep)
	}
	c, err := a.client()
	if err != nil {
		return err
	}
	q := url.Values{"finalSnapshot": {strconv.FormatBool(!o.noFinalSnapshot)}}
	if _, _, err := c.Do(ctx, http.MethodDelete, api.Path("caches", name), q, nil, ""); err != nil {
		return err
	}
	if a.g.json {
		writeJSON(a.stdout, map[string]any{"deleted": true, "cache": name, "finalSnapshot": !o.noFinalSnapshot})
		return nil
	}
	if o.noFinalSnapshot {
		a.ok("Deleting %s (no final snapshot)", name)
	} else {
		a.ok("Deleting %s (a final snapshot is kept)", name)
	}
	return nil
}

// ---------------------------------------------------------------- connect

// redisClientArgs is redis-cli's command line for a cache: TLS with the cache's name for SNI. Without a token,
// redis-cli asks for it (--askpass).
func redisClientArgs(x cacheInfo, withToken bool, extra []string) []string {
	host := x.host()
	args := []string{"--tls", "--sni", host, "-h", host, "-p", strconv.Itoa(x.port())}
	if !withToken {
		args = append(args, "--askpass")
	}
	return append(args, extra...)
}

func (a *app) cacheConnect(ctx context.Context, name string, o cacheFlags, extra []string) error {
	token := ""
	if o.tokenStd {
		t, err := readPasswordLine(a.stdin)
		if err != nil || strings.TrimSpace(t) == "" {
			return usageErr("--token-stdin: the first line of standard input is the cache's token, and it was empty.")
		}
		token = strings.TrimSpace(t)
	}
	c, err := a.client()
	if err != nil {
		return err
	}
	x, _, err := a.getCache(ctx, c, name)
	if err != nil {
		return err
	}
	if x.host() == "" {
		return failedErr("not_ready", "%s has no address yet (%s). Try again when maizehost cache show %s says AVAILABLE.", or(x.Name, name), dbStatusWords(str(x.Status)), name)
	}
	switch str(x.Status) {
	case "AVAILABLE", "MODIFYING", "BACKING_UP", "":
	default:
		a.progress("%s is %s: the connection may be refused.", or(x.Name, name), dbStatusWords(str(x.Status)))
	}
	look := a.lookPath
	if look == nil {
		look = exec.LookPath
	}
	path, err := look("redis-cli")
	if err != nil {
		return failedErr("client_missing", "redis-cli isn't installed. Install the Redis command line tools, version 6 or later "+
			"(macOS: brew install redis; Debian or Ubuntu: sudo apt install redis-tools), then try again. "+
			"Apps connect with %s", x.redisURL())
	}
	var env []string
	if token != "" {
		env = []string{"REDISCLI_AUTH=" + token} // for redis-cli only, for this run: never stored or printed
	}
	a.progress("Connecting to %s with redis-cli…", x.host())
	run := a.runClient
	if run == nil {
		run = a.runClientProcess
	}
	if err := run(ctx, path, redisClientArgs(x, token != "", extra), env); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return failedErr("client", "redis-cli ended with exit code %d.", exit.ExitCode())
		}
		return failedErr("client", "Couldn't run redis-cli: %s", plainError(err))
	}
	return nil
}
