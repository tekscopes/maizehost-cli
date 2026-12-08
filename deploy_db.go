package main

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/tekscopes/maizehost-cli/internal/api"
	"github.com/tekscopes/maizehost-cli/internal/manifest"
)

// databases: in maizehost.yaml (8 Dec 2026). deploy creates each database that's missing, first of all, after
// printing its price; --yes confirms (CI). An existing database is never changed or deleted by deploy.

// databaseOutput is one database in deploy --json.
type databaseOutput struct {
	Name       string  `json:"name"`
	Created    bool    `json:"created"`
	Status     *string `json:"status"`
	Host       *string `json:"host"`
	PaymentURL *string `json:"paymentUrl,omitempty"`
}

// databasePlan is what deploy does about each database in the file: the missing ones (to create, with their price)
// and the ones already there.
type databasePlan struct {
	missing  []manifest.Database
	monthly  float64
	priced   bool
	existing map[string]dbInfo
}

// planDatabases reads the workspace's databases and prices each missing one, printing the price. Nothing changes.
func (a *app) planDatabases(ctx context.Context, c *api.Client, specs []manifest.Database, region string) (*databasePlan, error) {
	raw, _, err := c.Do(ctx, http.MethodGet, "/databases", nil, nil, "")
	if err != nil {
		return nil, noDatabasesYet(err)
	}
	list, err := readAnswer[struct {
		Databases []dbInfo `json:"databases"`
	}](raw)
	if err != nil {
		return nil, err
	}
	have := map[string]dbInfo{}
	for _, d := range list.Databases {
		have[d.Name] = d
	}
	p := &databasePlan{existing: map[string]dbInfo{}, priced: true}
	for _, spec := range specs {
		if d, ok := have[spec.Name]; ok {
			p.existing[spec.Name] = d
			if (str(d.PlanCode) != "" && str(d.PlanCode) != spec.Plan) || (d.DiskGb != nil && *d.DiskGb != spec.Disk) {
				a.progress("Database %s is already there (%s, %s GB): deploy doesn't change it. Use maizehost db resize %s.",
					spec.Name, or(str(d.PlanCode), "-"), or(num(d.DiskGb), "-"), spec.Name)
			}
			continue
		}
		if spec.Region == "" {
			spec.Region = region
		}
		q, err := a.quote(ctx, c, quoteQuery(spec.Plan, spec.Disk, spec.Engine, ""))
		if err != nil {
			return nil, &applyError{slug: spec.Name, err: err, database: true}
		}
		a.printQuote("Database "+specWords(spec)+" (to create)", q)
		if q.MonthlyUsd.ok {
			p.monthly += q.MonthlyUsd.v
		} else {
			p.priced = false
		}
		p.missing = append(p.missing, spec)
	}
	return p, nil
}

// confirmDatabases refuses to go on without --yes when there's a database to create.
func (p *databasePlan) confirm(yes bool) error {
	if len(p.missing) == 0 || yes {
		return nil
	}
	names := make([]string, len(p.missing))
	for i, s := range p.missing {
		names[i] = s.Name
	}
	price := ""
	if p.priced {
		price = fmt.Sprintf(" (%s a month in all)", money{v: p.monthly, ok: true}.usd())
	}
	return usageErr("deploy would create the %s %s%s. Nothing was changed. Run again with --yes to create %s, or create %s with maizehost db create.",
		plural(len(names), "database", "databases"), strings.Join(names, ", "), price, plural(len(names), "it", "them"), plural(len(names), "it", "them"))
}

// applyDatabases creates the missing databases, in the file's order, and answers every database in the file.
func (a *app) applyDatabases(ctx context.Context, c *api.Client, specs []manifest.Database, p *databasePlan) ([]databaseOutput, error) {
	out := []databaseOutput{}
	missing := map[string]manifest.Database{}
	for _, s := range p.missing {
		missing[s.Name] = s
	}
	var made []string
	for _, spec := range specs {
		if d, ok := p.existing[spec.Name]; ok {
			out = append(out, databaseOutput{Name: spec.Name, Status: d.Status, Host: d.Host})
			if !a.g.json {
				a.ok("Database %s is there · %s", spec.Name, dbStatusWords(str(d.Status)))
			}
			continue
		}
		s, ok := missing[spec.Name]
		if !ok {
			continue
		}
		d, _, err := a.createDatabase(ctx, c, s)
		if err != nil {
			return out, &applyError{slug: spec.Name, applied: made, err: err, database: true}
		}
		made = append(made, spec.Name)
		out = append(out, databaseOutput{Name: or(d.Name, spec.Name), Created: true, Status: d.Status, Host: d.Host, PaymentURL: d.PaymentURL})
		if !a.g.json {
			// deploy never prints the password: it often runs where output is kept (CI logs).
			a.printCreated(d, spec.Name, false)
			fmt.Fprintf(a.stdout, "  Its admin password isn't shown here. Get one with maizehost db reset-password %s --yes on your own computer.\n", spec.Name)
		}
	}
	return out, nil
}

// printDatabasePlan prints what deploy would do about a database (for --dry-run).
func (a *app) printDatabasePlan(spec manifest.Database) {
	line := "Database " + specWords(spec) + " (created if missing"
	if spec.AllowedIPs == nil || len(spec.AllowedIPs) == 0 {
		line += "; any address may connect"
	} else {
		line += "; allowed: " + strings.Join(spec.AllowedIPs, ", ")
	}
	fmt.Fprintln(a.stdout, line+")")
}
