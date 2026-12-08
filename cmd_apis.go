package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/tekscopes/maizehost-cli/internal/api"
	"github.com/tekscopes/maizehost-cli/internal/manifest"
)

const apisUsage = `Usage: maizehost apis list
       maizehost apis show <slug>
       maizehost apis delete <slug> --yes
       maizehost apis keys <slug>
       maizehost apis keys create <slug> --name NAME [--quota-per-day N] [--rate-limit N]
       maizehost apis keys revoke <slug> <keyId>
       maizehost apis usage <slug> [--from DAY] [--to DAY] [--by hour|route|key]

An API puts routes to your functions behind one address, https://<slug>.fn.maizehost.com. Describe it under apis:
in maizehost.yaml and maizehost deploy makes it match the file. These commands read it, delete it, manage its keys
and show its usage.

  --yes             confirms delete
  --name            the key's name, e.g. the app that will use it
  --quota-per-day   calls the key may make a day (UTC)
  --rate-limit      calls a second the key may make
  --from, --to      UTC days (2026-12-05) or hours (2026-12-05T14); default the last 7 days
  --by              group usage by hour (default), route or key

keys create prints the new key once, alone on standard output: keep it somewhere safe. (apis keys list <slug>
lists the keys of an API whose address is create or revoke.)`

// ---------------------------------------------------------------- applying an API (deploy)

// apiOutput is one API in deploy --json.
type apiOutput struct {
	Slug    string     `json:"slug"`
	URL     *string    `json:"url"`
	Created bool       `json:"created"`
	Changes apiChanges `json:"changes"`
}

type apiChanges struct {
	Added    int  `json:"added"`
	Updated  int  `json:"updated"`
	Removed  int  `json:"removed"`
	Settings bool `json:"settings"`
}

// routeBody is a route as PUT /apis/{slug} takes it. Every field is sent, so the route is exactly what the file says.
type routeBody struct {
	Method        string   `json:"method"`
	Path          string   `json:"path"`
	Function      string   `json:"function"`
	Target        any      `json:"target"`
	StagingTarget any      `json:"stagingTarget"`
	Auth          string   `json:"auth"`
	Scopes        []string `json:"scopes"`
	RateLimitRps  *int     `json:"rateLimitRps"`
}

// apiBody is the PUT /apis/{slug} body for an API in the file: a setting the file leaves out isn't sent (the API
// keeps it), one it gives as null is sent as null (cleared); routes, the whole set, always are.
func apiBody(spec manifest.API) map[string]any {
	routes := make([]routeBody, len(spec.Routes))
	for i, r := range spec.Routes {
		scopes := r.Scopes
		if scopes == nil {
			scopes = []string{}
		}
		routes[i] = routeBody{Method: r.Method, Path: r.Path, Function: r.Function, Target: targetValue(r.Target),
			StagingTarget: targetValue(r.Staging), Auth: r.Auth, Scopes: scopes, RateLimitRps: r.RateLimit}
	}
	b := map[string]any{"routes": routes}
	setting(b, "name", spec.Name)
	setting(b, "rateLimitRps", spec.RateLimit)
	setting(b, "cors", spec.CORS)
	setting(b, "ipAllow", spec.IPAllow)
	setting(b, "ipDeny", spec.IPDeny)
	setting(b, "jwt", spec.JWT)
	return b
}

func setting[T any](b map[string]any, key string, s *manifest.Setting[T]) {
	switch {
	case s == nil:
	case s.Value == nil:
		b[key] = nil
	default:
		b[key] = *s.Value
	}
}

// targetValue is "live", a version number, or null for none.
func targetValue(t string) any {
	if t == "" {
		return nil
	}
	if n, err := strconv.Atoi(t); err == nil {
		return n
	}
	return t
}

func (a *app) applyAPI(ctx context.Context, client *api.Client, spec manifest.API) (apiOutput, error) {
	raw, status, err := client.JSON(ctx, http.MethodPut, api.Path("apis", spec.Slug), apiBody(spec))
	if err != nil {
		return apiOutput{}, err
	}
	var ans struct {
		Slug    string     `json:"slug"`
		URL     *string    `json:"url"`
		Created bool       `json:"created"`
		Changes apiChanges `json:"changes"`
	}
	if json.Unmarshal(raw, &ans) != nil {
		return apiOutput{}, failedErr("internal", "The API's answer couldn't be read. Check it with maizehost apis show %s.", spec.Slug)
	}
	if ans.Slug == "" {
		ans.Slug = spec.Slug
	}
	return apiOutput{Slug: ans.Slug, URL: ans.URL, Created: ans.Created || status == http.StatusCreated, Changes: ans.Changes}, nil
}

// printAPI prints "✓ API shop · https://… · 2 routes added, 1 updated", or "✓ API shop unchanged".
func (a *app) printAPI(r apiOutput) {
	c := r.Changes
	if !r.Created && c.Added == 0 && c.Updated == 0 && c.Removed == 0 && !c.Settings {
		a.ok("API %s unchanged", r.Slug)
		return
	}
	var parts []string
	for _, n := range []struct {
		count int
		what  string
	}{{c.Added, "added"}, {c.Updated, "updated"}, {c.Removed, "removed"}} {
		if n.count == 0 {
			continue
		}
		if len(parts) == 0 {
			parts = append(parts, fmt.Sprintf("%d %s %s", n.count, plural(n.count, "route", "routes"), n.what))
		} else {
			parts = append(parts, fmt.Sprintf("%d %s", n.count, n.what))
		}
	}
	if c.Settings {
		parts = append(parts, "settings changed")
	}
	line := "API " + r.Slug
	if r.Created {
		line += " made"
	}
	if r.URL != nil && *r.URL != "" {
		line += " · " + *r.URL
	}
	if len(parts) > 0 {
		line += " · " + strings.Join(parts, ", ")
	}
	a.ok("%s", line)
}

// printPlan prints what deploy would make an API (for --dry-run).
func (a *app) printPlan(spec manifest.API) {
	fmt.Fprintf(a.stdout, "API %s · %d %s (the whole set: routes not listed are removed)\n", spec.Slug, len(spec.Routes), plural(len(spec.Routes), "route", "routes"))
	t := a.table()
	for _, r := range spec.Routes {
		target := r.Target
		if r.Staging != "" {
			target += " (staging " + r.Staging + ")"
		}
		auth := r.Auth
		if len(r.Scopes) > 0 {
			auth += " " + strings.Join(r.Scopes, " ")
		}
		limit := "-"
		if r.RateLimit != nil {
			limit = strconv.Itoa(*r.RateLimit) + "/s"
		}
		fmt.Fprintf(t, "  %s\t%s\t%s\t%s\t%s\t%s\n", r.Method, r.Path, r.Function, target, auth, limit)
	}
	t.Flush()
	var sets, clears, keeps []string
	for _, s := range []struct {
		key        string
		given, set bool
	}{
		{"name", spec.Name != nil, spec.Name != nil && spec.Name.Value != nil},
		{"rateLimit", spec.RateLimit != nil, spec.RateLimit != nil && spec.RateLimit.Value != nil},
		{"cors", spec.CORS != nil, spec.CORS != nil && spec.CORS.Value != nil},
		{"ipAllow", spec.IPAllow != nil, spec.IPAllow != nil && spec.IPAllow.Value != nil},
		{"ipDeny", spec.IPDeny != nil, spec.IPDeny != nil && spec.IPDeny.Value != nil},
		{"jwt", spec.JWT != nil, spec.JWT != nil && spec.JWT.Value != nil},
	} {
		switch {
		case s.set:
			sets = append(sets, s.key)
		case s.given:
			clears = append(clears, s.key)
		default:
			keeps = append(keeps, s.key)
		}
	}
	for _, l := range []struct {
		what string
		keys []string
	}{{"sets", sets}, {"clears", clears}, {"keeps as they are", keeps}} {
		if len(l.keys) > 0 {
			fmt.Fprintf(a.stdout, "  %s: %s\n", l.what, strings.Join(l.keys, ", "))
		}
	}
}

// applyError is an API (or, with queue, a queue) that deploy couldn't apply. The ones before it were applied; the ones
// after it weren't tried. Queues go before the function, so a queue's error stops the function and the APIs too.
type applyError struct {
	slug      string
	applied   []string
	deployed  *functionOutput // the function deployed before it, if any
	err       error
	queue     bool // slug is a queue's name (6 Dec 2026)
	database  bool // slug is a database's name (8 Dec 2026): databases go first, so nothing after it was tried
	container bool // slug is a container's name (8 Dec 2026): containers go after the databases
}

// label is "API", "Queue" or "Database".
func (e *applyError) label() string {
	switch {
	case e.database:
		return "Database"
	case e.container:
		return "Container"
	case e.queue:
		return "Queue"
	}
	return "API"
}

func (e *applyError) Error() string { return e.label() + " " + e.slug + ": " + e.err.Error() }
func (e *applyError) Unwrap() error { return e.err }

// ---------------------------------------------------------------- maizehost apis

type apiSummary struct {
	Slug       string  `json:"slug"`
	Name       *string `json:"name"`
	Status     *string `json:"status"`
	URL        *string `json:"url"`
	StagingURL *string `json:"stagingUrl"`
	Routes     *int    `json:"routes"`
	UpdatedAt  *string `json:"updatedAt"`
}

type apiRoute struct {
	Method        string   `json:"method"`
	Path          string   `json:"path"`
	Function      *string  `json:"function"`
	Target        any      `json:"target"`
	StagingTarget any      `json:"stagingTarget"`
	Auth          *string  `json:"auth"`
	Scopes        []string `json:"scopes"`
	RateLimitRps  *int     `json:"rateLimitRps"`
	Problem       *string  `json:"problem"`
}

type apiDetails struct {
	Slug         string         `json:"slug"`
	Name         *string        `json:"name"`
	Status       *string        `json:"status"`
	URL          *string        `json:"url"`
	StagingURL   *string        `json:"stagingUrl"`
	CORS         *manifest.CORS `json:"cors"`
	IPAllow      []string       `json:"ipAllow"`
	IPDeny       []string       `json:"ipDeny"`
	JWT          *manifest.JWT  `json:"jwt"`
	RateLimitRps *int           `json:"rateLimitRps"`
	Routes       []apiRoute     `json:"routes"`
	UpdatedAt    *string        `json:"updatedAt"`
}

type apiKey struct {
	KeyID        string  `json:"keyId"`
	Name         *string `json:"name"`
	Prefix       *string `json:"prefix"`
	QuotaPerDay  *int64  `json:"quotaPerDay"`
	RateLimitRps *int    `json:"rateLimitRps"`
	CallsToday   *int64  `json:"callsToday"`
	CreatedAt    *string `json:"createdAt"`
	LastUsedAt   *string `json:"lastUsedAt"`
	Status       *string `json:"status"`
}

type usageCounts struct {
	Calls     int64 `json:"calls"`
	Errors    int64 `json:"errors"`
	Throttled int64 `json:"throttled"`
}

type usageRow struct {
	usageCounts
	Hour    *string `json:"hour"`
	RouteID *string `json:"routeId"`
	Method  *string `json:"method"`
	Path    *string `json:"path"`
	Deleted bool    `json:"deleted"`
	KeyID   *string `json:"keyId"`
	Name    *string `json:"name"`
	Prefix  *string `json:"prefix"`
}

type apisFlags struct {
	name, from, to, by string
	quota, rate        int
	yes                bool
}

// globalFlags are the flags every command takes, whatever the sub-command.
var globalFlags = map[string]bool{"json": true, "no-color": true, "api": true, "token": true}

func (a *app) cmdAPIs(ctx context.Context, args []string) error {
	fs := a.flags("apis")
	var o apisFlags
	fs.StringVar(&o.name, "name", "", "")
	fs.IntVar(&o.quota, "quota-per-day", 0, "")
	fs.IntVar(&o.rate, "rate-limit", 0, "")
	fs.StringVar(&o.from, "from", "", "")
	fs.StringVar(&o.to, "to", "", "")
	fs.StringVar(&o.by, "by", "", "")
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
			return usageErr("maizehost apis %s doesn't take -%s. See maizehost apis --help.", cmd, n)
		}
		return nil
	}
	if len(pos) == 0 {
		return usageErr("say what to do: maizehost apis list, show, delete, keys or usage. See maizehost apis --help.")
	}
	switch pos[0] {
	case "list", "ls":
		if err := takes("list"); err != nil {
			return err
		}
		if len(pos) > 1 {
			return usageErr("maizehost apis list takes no arguments (got %q).", pos[1])
		}
		return a.apisList(ctx)
	case "show", "get":
		slug, err := oneSlug("show", pos[1:])
		if err == nil {
			err = takes("show")
		}
		if err != nil {
			return err
		}
		return a.apisShow(ctx, slug)
	case "delete", "rm":
		slug, err := oneSlug("delete", pos[1:])
		if err == nil {
			err = takes("delete", "yes", "y")
		}
		if err != nil {
			return err
		}
		return a.apisDelete(ctx, slug, o.yes)
	case "keys":
		return a.apisKeys(ctx, pos[1:], o, takes)
	case "usage":
		slug, err := oneSlug("usage", pos[1:])
		if err == nil {
			err = takes("usage", "from", "to", "by")
		}
		if err != nil {
			return err
		}
		return a.apisUsage(ctx, slug, o)
	default:
		return usageErr("unknown apis command %q: use list, show, delete, keys or usage", pos[0])
	}
}

func oneSlug(cmd string, pos []string) (string, error) {
	if len(pos) != 1 || strings.TrimSpace(pos[0]) == "" {
		return "", usageErr("give the API's address (slug): maizehost apis %s <slug>", cmd)
	}
	return strings.TrimSpace(pos[0]), nil
}

func (a *app) apisList(ctx context.Context) error {
	c, err := a.client()
	if err != nil {
		return err
	}
	raw, _, err := c.Do(ctx, http.MethodGet, "/apis", nil, nil, "")
	if err != nil {
		return err
	}
	if a.g.json {
		a.printRaw(raw)
		return nil
	}
	var list struct {
		APIs []apiSummary `json:"apis"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return failedErr("internal", "The API's answer couldn't be read.")
	}
	if len(list.APIs) == 0 {
		fmt.Fprintln(a.stdout, "No APIs yet. Describe one under apis: in maizehost.yaml and run maizehost deploy.")
		return nil
	}
	t := a.table()
	fmt.Fprintln(t, "SLUG\tNAME\tSTATUS\tROUTES\tURL")
	for _, x := range list.APIs {
		fmt.Fprintf(t, "%s\t%s\t%s\t%s\t%s\n", x.Slug, or(str(x.Name), "-"), or(str(x.Status), "-"), or(num(x.Routes), "-"), or(str(x.URL), "-"))
	}
	return t.Flush()
}

func (a *app) apisShow(ctx context.Context, slug string) error {
	c, err := a.client()
	if err != nil {
		return err
	}
	raw, _, err := c.Do(ctx, http.MethodGet, api.Path("apis", slug), nil, nil, "")
	if err != nil {
		return err
	}
	if a.g.json {
		a.printRaw(raw)
		return nil
	}
	var d apiDetails
	if err := json.Unmarshal(raw, &d); err != nil {
		return failedErr("internal", "The API's answer couldn't be read.")
	}
	t := a.table()
	row := func(k, v string) {
		if v != "" {
			fmt.Fprintf(t, "%s\t%s\n", k, v)
		}
	}
	row("Slug", or(d.Slug, slug))
	row("Name", str(d.Name))
	row("Status", str(d.Status))
	row("URL", str(d.URL))
	row("Staging URL", str(d.StagingURL))
	if d.RateLimitRps != nil {
		row("Rate limit", num(d.RateLimitRps)+" calls a second")
	} else {
		row("Rate limit", "the platform's default")
	}
	if d.CORS != nil {
		row("CORS", strings.Join(d.CORS.AllowOrigins, ", "))
	} else {
		row("CORS", "off")
	}
	row("IP allow", or(strings.Join(d.IPAllow, ", "), "any address"))
	row("IP deny", or(strings.Join(d.IPDeny, ", "), "none"))
	if d.JWT != nil {
		row("Sign-in tokens", d.JWT.Issuer+" · audiences "+strings.Join(d.JWT.Audiences, ", "))
	} else {
		row("Sign-in tokens", "off")
	}
	row("Updated", str(d.UpdatedAt))
	if err := t.Flush(); err != nil {
		return err
	}
	fmt.Fprintln(a.stdout)
	if len(d.Routes) == 0 {
		fmt.Fprintln(a.stdout, "No routes.")
		return nil
	}
	t = a.table()
	fmt.Fprintln(t, "METHOD\tPATH\tFUNCTION\tTARGET\tSTAGING\tAUTH\tLIMIT")
	var problems []string
	for _, r := range d.Routes {
		auth := or(str(r.Auth), "none")
		if len(r.Scopes) > 0 {
			auth += " " + strings.Join(r.Scopes, " ")
		}
		limit := "-"
		if r.RateLimitRps != nil {
			limit = num(r.RateLimitRps) + "/s"
		}
		fmt.Fprintf(t, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", r.Method, r.Path, or(str(r.Function), "-"), or(anyText(r.Target), "live"),
			or(anyText(r.StagingTarget), "-"), auth, limit)
		if p := str(r.Problem); p != "" {
			problems = append(problems, r.Method+" "+r.Path+": "+p)
		}
	}
	if err := t.Flush(); err != nil {
		return err
	}
	for _, p := range problems {
		fmt.Fprintln(a.stdout, a.paint(a.colorOut, red, "! ")+p)
	}
	return nil
}

// anyText is a JSON value (text or number) as text; null is "".
func anyText(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	default:
		return fmt.Sprint(x)
	}
}

func (a *app) apisDelete(ctx context.Context, slug string, yes bool) error {
	if !yes {
		return usageErr("This deletes the API %s with its routes and keys, and its address stops answering. Run again with --yes to confirm.", slug)
	}
	c, err := a.client()
	if err != nil {
		return err
	}
	if _, _, err := c.Do(ctx, http.MethodDelete, api.Path("apis", slug), nil, nil, ""); err != nil {
		return err
	}
	if a.g.json {
		writeJSON(a.stdout, map[string]any{"deleted": true, "api": slug})
		return nil
	}
	a.ok("Deleted API %s", slug)
	return nil
}

func (a *app) apisKeys(ctx context.Context, pos []string, o apisFlags, takes func(string, ...string) error) error {
	if len(pos) == 0 {
		return usageErr("give the API's address (slug): maizehost apis keys <slug>")
	}
	switch pos[0] {
	case "create":
		slug, err := oneSlug("keys create", pos[1:])
		if err == nil {
			err = takes("keys create", "name", "quota-per-day", "rate-limit")
		}
		if err != nil {
			return err
		}
		return a.apisKeyCreate(ctx, slug, o)
	case "revoke", "delete":
		if len(pos) != 3 {
			return usageErr("give the API and the key's id: maizehost apis keys revoke <slug> <keyId> (see maizehost apis keys <slug>)")
		}
		if err := takes("keys revoke"); err != nil {
			return err
		}
		return a.apisKeyRevoke(ctx, pos[1], pos[2])
	case "list", "ls":
		pos = pos[1:]
	}
	slug, err := oneSlug("keys", pos)
	if err == nil {
		err = takes("keys")
	}
	if err != nil {
		return err
	}
	c, err := a.client()
	if err != nil {
		return err
	}
	raw, _, err := c.Do(ctx, http.MethodGet, api.Path("apis", slug, "keys"), nil, nil, "")
	if err != nil {
		return err
	}
	if a.g.json {
		a.printRaw(raw)
		return nil
	}
	var list struct {
		Keys []apiKey `json:"keys"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return failedErr("internal", "The API's answer couldn't be read.")
	}
	if len(list.Keys) == 0 {
		fmt.Fprintf(a.stdout, "%s has no keys yet. Make one with maizehost apis keys create %s --name <name>.\n", slug, slug)
		return nil
	}
	t := a.table()
	fmt.Fprintln(t, "ID\tNAME\tPREFIX\tQUOTA/DAY\tTODAY\tRATE\tSTATUS\tLAST USED")
	for _, k := range list.Keys {
		rate := "-"
		if k.RateLimitRps != nil {
			rate = num(k.RateLimitRps) + "/s"
		}
		fmt.Fprintf(t, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", k.KeyID, or(str(k.Name), "-"), or(str(k.Prefix), "-"), or(num64(k.QuotaPerDay), "-"),
			or(num64(k.CallsToday), "0"), rate, or(str(k.Status), "-"), or(str(k.LastUsedAt), "never"))
	}
	return t.Flush()
}

func num64(p *int64) string {
	if p == nil {
		return ""
	}
	return strconv.FormatInt(*p, 10)
}

func (a *app) apisKeyCreate(ctx context.Context, slug string, o apisFlags) error {
	name := strings.TrimSpace(o.name)
	if name == "" {
		return usageErr("give the key a name: maizehost apis keys create %s --name <name>", slug)
	}
	if len([]rune(name)) > 100 {
		return usageErr("--name can be at most 100 characters.")
	}
	body := map[string]any{"name": name}
	if o.quota != 0 {
		if o.quota < 0 {
			return usageErr("--quota-per-day is a number of calls a day, at least 1.")
		}
		body["quotaPerDay"] = o.quota
	}
	if o.rate != 0 {
		if o.rate < 0 {
			return usageErr("--rate-limit is a number of calls a second, at least 1.")
		}
		body["rateLimitRps"] = o.rate
	}
	c, err := a.client()
	if err != nil {
		return err
	}
	raw, _, err := c.Once().JSON(ctx, http.MethodPost, api.Path("apis", slug, "keys"), body)
	if err != nil {
		return err
	}
	if a.g.json {
		a.printRaw(raw) // the one time the key is printed: on stdout only
		return nil
	}
	var made struct {
		KeyID string `json:"keyId"`
		Name  string `json:"name"`
		Key   string `json:"key"`
	}
	if json.Unmarshal(raw, &made) != nil || made.Key == "" {
		return failedErr("internal", "The API's answer couldn't be read. See the keys with maizehost apis keys %s.", slug)
	}
	// The note goes to stderr and the key alone to stdout, so KEY=$(maizehost apis keys create …) holds just the key.
	fmt.Fprintln(a.stderr, a.paint(a.colorErr, green, "✓ ")+fmt.Sprintf("Key %s (%s) made for %s. It's shown only this once: keep it somewhere safe.",
		or(made.Name, name), made.KeyID, slug))
	fmt.Fprintln(a.stdout, made.Key)
	return nil
}

func (a *app) apisKeyRevoke(ctx context.Context, slug, keyID string) error {
	c, err := a.client()
	if err != nil {
		return err
	}
	if _, _, err := c.Do(ctx, http.MethodDelete, api.Path("apis", slug, "keys", keyID), nil, nil, ""); err != nil {
		return err
	}
	if a.g.json {
		writeJSON(a.stdout, map[string]any{"revoked": true, "api": slug, "keyId": keyID})
		return nil
	}
	a.ok("Revoked key %s of %s", keyID, slug)
	return nil
}

func (a *app) apisUsage(ctx context.Context, slug string, o apisFlags) error {
	by := strings.ToLower(strings.TrimSpace(o.by))
	switch by {
	case "", "hour", "route", "key":
	default:
		return usageErr("--by is hour, route or key (got %q).", o.by)
	}
	q := url.Values{}
	for k, v := range map[string]string{"from": o.from, "to": o.to, "by": by} {
		if v = strings.TrimSpace(v); v != "" {
			q.Set(k, v)
		}
	}
	c, err := a.client()
	if err != nil {
		return err
	}
	raw, _, err := c.Do(ctx, http.MethodGet, api.Path("apis", slug, "usage"), q, nil, "")
	if err != nil {
		return err
	}
	if a.g.json {
		a.printRaw(raw)
		return nil
	}
	var u struct {
		From   string      `json:"from"`
		To     string      `json:"to"`
		By     string      `json:"by"`
		Totals usageCounts `json:"totals"`
		Rows   []usageRow  `json:"rows"`
	}
	if err := json.Unmarshal(raw, &u); err != nil {
		return failedErr("internal", "The API's answer couldn't be read.")
	}
	by = or(u.By, or(by, "hour"))
	fmt.Fprintf(a.stdout, "%s · %s to %s (UTC) · by %s\n", slug, u.From, u.To, by)
	t := a.table()
	fmt.Fprintf(t, "%s\tCALLS\tERRORS\tTHROTTLED\n", strings.ToUpper(by))
	for _, r := range u.Rows {
		var what string
		switch by {
		case "route":
			what = strings.TrimSpace(str(r.Method) + " " + str(r.Path))
			if what == "" {
				what = "(no route)"
			}
			if r.Deleted {
				what += " (deleted)"
			}
		case "key":
			what = str(r.Name)
			if p := str(r.Prefix); p != "" {
				what = strings.TrimSpace(what + " (" + p + "…)")
			}
			if what == "" {
				what = or(str(r.KeyID), "(no key)")
			}
		default:
			what = str(r.Hour)
		}
		fmt.Fprintf(t, "%s\t%d\t%d\t%d\n", what, r.Calls, r.Errors, r.Throttled)
	}
	fmt.Fprintf(t, "TOTAL\t%d\t%d\t%d\n", u.Totals.Calls, u.Totals.Errors, u.Totals.Throttled)
	return t.Flush()
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
