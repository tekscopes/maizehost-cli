package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/tekscopes/maizehost-cli/internal/api"
)

const domainsUsage = `Usage: maizehost domains list
       maizehost domains add <domain> --api <slug>
       maizehost domains add <domain> --function <name>
       maizehost domains show <domain>
       maizehost domains remove <domain> --yes

Serve one of your APIs, or an HTTP function, on a domain you own, such as api.example.com. add prints the one DNS
record to add at your DNS host: the domain as a CNAME to MaizeHost. We check every 5 minutes; once the domain
points at us we make its certificate and it's ACTIVE (usually within an hour). The certificate renews by itself.
show prints the record again and where the domain is up to.

  --api       the API's slug: the domain serves the API's production address
  --function  an HTTP function's name: the domain serves the function (the whole path is the function's)
  --yes       confirms remove

A bare domain (example.com) can't have a CNAME at most DNS hosts: use their ALIAS, ANAME or CNAME-flattening
record instead, or a subdomain.
On these commands --api https://… is still the API address, as everywhere else.`

// domainRecord is one DNS record to add.
type domainRecord struct {
	Type    string `json:"type"`
	Name    string `json:"name"`
	Value   string `json:"value"`
	Purpose string `json:"purpose"`
}

// domainInfo is a domain as /v1/domains answers it.
type domainInfo struct {
	Domain      string         `json:"domain"`
	Status      *string        `json:"status"`
	URL         *string        `json:"url"`
	API         *string        `json:"api"`
	Function    *string        `json:"function"`
	Records     []domainRecord `json:"records"`
	Note        *string        `json:"note"`
	Error       *string        `json:"error"`
	Problem     *string        `json:"problem"`
	CreatedAt   *string        `json:"createdAt"`
	ActivatedAt *string        `json:"activatedAt"`
	CheckedAt   *string        `json:"checkedAt"`
	ExpiresAt   *string        `json:"certificateExpiresAt"`
}

// serves is "API shop" or "function hook".
func (d domainInfo) serves() string {
	switch {
	case str(d.API) != "":
		return "API " + str(d.API)
	case str(d.Function) != "":
		return "function " + str(d.Function)
	}
	return "-"
}

type domainsFlags struct {
	api, function string
	yes           bool
}

// domainsFlagSet is the global flags, except that --api is read here: a slug (domains add) or, when it starts with
// http:// or https://, the API address as everywhere else.
func (a *app) domainsFlagSet(o *domainsFlags) *flag.FlagSet {
	fs := flag.NewFlagSet("domains", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.BoolVar(&a.g.json, "json", a.g.json, "machine output")
	fs.BoolVar(&a.g.noColor, "no-color", a.g.noColor, "no colours")
	fs.StringVar(&a.g.token, "token", a.g.token, "access token")
	fs.StringVar(&o.api, "api", "", "")
	fs.StringVar(&o.function, "function", "", "")
	fs.BoolVar(&o.yes, "yes", false, "")
	fs.BoolVar(&o.yes, "y", false, "")
	return fs
}

func (a *app) cmdDomains(ctx context.Context, args []string) error {
	var o domainsFlags
	fs := a.domainsFlagSet(&o)
	pos, err := a.parse(fs, args)
	if err != nil {
		return err
	}
	if v := strings.TrimSpace(o.api); strings.HasPrefix(v, "https://") || strings.HasPrefix(v, "http://") {
		a.g.api, o.api = v, ""
	}
	given := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { given[f.Name] = true })
	if o.api == "" {
		delete(given, "api") // the API address, not a slug
	}
	takes := func(cmd string, names ...string) error {
		for n := range given {
			if globalFlags[n] && n != "api" || contains(names, n) {
				continue
			}
			return usageErr("maizehost domains %s doesn't take -%s. See maizehost domains --help.", cmd, n)
		}
		return nil
	}
	if len(pos) == 0 {
		return usageErr("say what to do: maizehost domains list, add, show or remove. See maizehost domains --help.")
	}
	switch pos[0] {
	case "list", "ls":
		if err := takes("list"); err != nil {
			return err
		}
		if len(pos) > 1 {
			return usageErr("maizehost domains list takes no arguments (got %q).", pos[1])
		}
		return a.domainsList(ctx)
	case "add":
		domain, err := oneDomain("add", pos[1:])
		if err == nil {
			err = takes("add", "api", "function")
		}
		if err != nil {
			return err
		}
		return a.domainsAdd(ctx, domain, o)
	case "show", "get":
		domain, err := oneDomain("show", pos[1:])
		if err == nil {
			err = takes("show")
		}
		if err != nil {
			return err
		}
		return a.domainsShow(ctx, domain)
	case "remove", "rm", "delete":
		domain, err := oneDomain("remove", pos[1:])
		if err == nil {
			err = takes("remove", "yes", "y")
		}
		if err != nil {
			return err
		}
		return a.domainsRemove(ctx, domain, o.yes)
	default:
		return usageErr("unknown domains command %q: use list, add, show or remove", pos[0])
	}
}

func oneDomain(cmd string, pos []string) (string, error) {
	if len(pos) != 1 || strings.TrimSpace(pos[0]) == "" {
		return "", usageErr("give the domain: maizehost domains %s <domain>, e.g. api.example.com", cmd)
	}
	return strings.ToLower(strings.TrimSuffix(strings.TrimSpace(pos[0]), ".")), nil
}

func (a *app) domainsList(ctx context.Context) error {
	c, err := a.client()
	if err != nil {
		return err
	}
	raw, _, err := c.Do(ctx, http.MethodGet, "/domains", nil, nil, "")
	if err != nil {
		return err
	}
	if a.g.json {
		a.printRaw(raw)
		return nil
	}
	var list struct {
		Domains []domainInfo `json:"domains"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return failedErr("internal", "The API's answer couldn't be read.")
	}
	if len(list.Domains) == 0 {
		fmt.Fprintln(a.stdout, "No domains yet. Add one with maizehost domains add <domain> --api <slug>.")
		return nil
	}
	t := a.table()
	fmt.Fprintln(t, "DOMAIN\tSTATUS\tSERVES\tURL")
	for _, d := range list.Domains {
		fmt.Fprintf(t, "%s\t%s\t%s\t%s\n", d.Domain, or(str(d.Status), "-"), d.serves(), or(str(d.URL), "-"))
	}
	return t.Flush()
}

func (a *app) domainsAdd(ctx context.Context, domain string, o domainsFlags) error {
	slug, function := strings.TrimSpace(o.api), strings.TrimSpace(o.function)
	if (slug == "") == (function == "") {
		return usageErr("say what %s serves: --api <slug> or --function <name>, one of them.", domain)
	}
	body := map[string]any{"domain": domain}
	if slug != "" {
		body["api"] = slug
	} else {
		body["function"] = function
	}
	c, err := a.client()
	if err != nil {
		return err
	}
	raw, _, err := c.JSON(ctx, http.MethodPost, "/domains", body)
	if err != nil {
		return err
	}
	if a.g.json {
		a.printRaw(raw)
		return nil
	}
	var d domainInfo
	if err := json.Unmarshal(raw, &d); err != nil {
		return failedErr("internal", "The API's answer couldn't be read. Check it with maizehost domains show %s.", domain)
	}
	a.ok("Added %s (%s) · %s", or(d.Domain, domain), d.serves(), statusWords(str(d.Status)))
	fmt.Fprintln(a.stdout)
	return a.printRecords(d)
}

func (a *app) domainsShow(ctx context.Context, domain string) error {
	c, err := a.client()
	if err != nil {
		return err
	}
	raw, _, err := c.Do(ctx, http.MethodGet, api.Path("domains", domain), nil, nil, "")
	if err != nil {
		return err
	}
	if a.g.json {
		a.printRaw(raw)
		return nil
	}
	var d domainInfo
	if err := json.Unmarshal(raw, &d); err != nil {
		return failedErr("internal", "The API's answer couldn't be read.")
	}
	t := a.table()
	row := func(k, v string) {
		if v != "" {
			fmt.Fprintf(t, "%s\t%s\n", k, v)
		}
	}
	row("Domain", or(d.Domain, domain))
	row("Status", statusWords(str(d.Status)))
	row("Serves", d.serves())
	row("URL", str(d.URL))
	row("Added", str(d.CreatedAt))
	row("Active since", str(d.ActivatedAt))
	row("Last checked", or(str(d.CheckedAt), "not yet"))
	row("Certificate until", str(d.ExpiresAt))
	if err := t.Flush(); err != nil {
		return err
	}
	for _, p := range []string{str(d.Error), str(d.Problem)} {
		if p != "" {
			fmt.Fprintln(a.stdout, a.paint(a.colorOut, red, "! ")+p)
		}
	}
	if str(d.Status) == "FAILED" {
		return nil
	}
	fmt.Fprintln(a.stdout)
	return a.printRecords(d)
}

// printRecords prints the DNS record to add, and what to do instead for a bare domain.
func (a *app) printRecords(d domainInfo) error {
	if len(d.Records) > 0 {
		fmt.Fprintln(a.stdout, "Add this DNS record at your DNS host:")
		t := a.table()
		fmt.Fprintln(t, "  TYPE\tNAME\tVALUE\tWHY")
		for _, r := range d.Records {
			fmt.Fprintf(t, "  %s\t%s\t%s\t%s\n", r.Type, r.Name, r.Value, r.Purpose)
		}
		if err := t.Flush(); err != nil {
			return err
		}
	}
	if note := str(d.Note); note != "" {
		fmt.Fprintln(a.stdout, note)
	}
	return nil
}

// statusWords says what a status means.
func statusWords(status string) string {
	switch status {
	case "PENDING_DNS":
		return "PENDING_DNS (waiting for the domain to point at MaizeHost)"
	case "ISSUING":
		return "ISSUING (it does; its certificate is on its way)"
	case "ACTIVE":
		return "ACTIVE"
	case "FAILED":
		return "FAILED"
	case "":
		return "-"
	}
	return status
}

func (a *app) domainsRemove(ctx context.Context, domain string, yes bool) error {
	if !yes {
		return usageErr("This removes %s: it stops serving within a minute. Run again with --yes to confirm.", domain)
	}
	c, err := a.client()
	if err != nil {
		return err
	}
	if _, _, err := c.Do(ctx, http.MethodDelete, api.Path("domains", domain), nil, nil, ""); err != nil {
		return err
	}
	if a.g.json {
		writeJSON(a.stdout, map[string]any{"removed": true, "domain": domain})
		return nil
	}
	a.ok("Removed %s. You can now remove its DNS record at your DNS host.", domain)
	return nil
}
