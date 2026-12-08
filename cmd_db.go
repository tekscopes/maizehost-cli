package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/tekscopes/maizehost-cli/internal/api"
	"github.com/tekscopes/maizehost-cli/internal/manifest"
)

// Managed databases (8 Dec 2026): PostgreSQL and MySQL, reached at <name>-<4>.db.maizehost.com over TLS. Every call
// goes to /v1/databases… with the access token; a database is named by its name or its id.

const dbUsage = `Usage: maizehost db list
       maizehost db plans
       maizehost db create <name> --engine postgres|mysql --plan PLAN [--version V] [--disk GB] [--auto-grow]
                           [--max-disk GB] [--region R] [--allow IP,…|me|anywhere] [--yes]
       maizehost db show <db>
       maizehost db connect <db> [--user U] [--database D] [--password-stdin] [-- client flags]
       maizehost db snapshot <db> [--name NAME]
       maizehost db snapshots [<db>]
       maizehost db restore <snapshot-id> --name NAME [--plan PLAN] [--disk GB] [--yes]
       maizehost db restore --from <db> [--at TIME] --name NAME [--plan PLAN] [--disk GB] [--yes]
       maizehost db resize <db> [--plan PLAN] [--disk GB] [--auto-grow|--no-auto-grow] [--max-disk GB] [--yes]
       maizehost db allow <db> <ip|range|me> [--remove]
       maizehost db reset-password <db> --yes
       maizehost db delete <db> --yes [--no-final-snapshot]
       maizehost db users list|create|password|delete <db> …   (see below)
       maizehost db query <db> "<sql>" [--database D] [--write]

Managed PostgreSQL and MySQL databases. <db> is a database's name or id. Each is reached at its own address, such
as shop-x7k2.db.maizehost.com, always over SSL, from the addresses you allow.

create, restore and resize print the price first and change nothing without --yes. create prints the admin
password once: copy it then (reset-password makes a new one). A database is set up in up to 15 minutes; show says
where it's up to.

connect runs psql (PostgreSQL 14 or later) or mysql (8.1 or later) for you, with SSL required. Without
--password-stdin, the client asks for the password itself. With it, the first line of standard input is the
password and goes to the client for this run only: it's never stored. Flags after -- go to the client.

  --engine        postgres or mysql
  --plan          a plan code (maizehost db plans)
  --version       the engine's version, e.g. 17 or 8.4 (default the newest)
  --disk          the disk in GB (20 or more; create's default 20). resize grows it only, by 10% or more.
  --auto-grow     let the disk grow by itself when nearly full, up to --max-disk (twice the disk by default)
  --region        where to create it (default the workspace's)
  --allow         who may connect: IPv4 addresses or ranges, comma-separated, me (this computer's address) or
                  anywhere. create's default is me.
  --name          create: the database's name; restore: the new database's name; snapshot: the snapshot's label
  --from, --at    restore from a database as it was at a time (RFC 3339, e.g. 2026-12-08T09:30:00Z; default the
                  latest), into a new database
  --remove        allow: take the address off the list instead
  --no-final-snapshot  delete: don't keep a final snapshot (by default one is kept, to restore from later)
  --yes           confirms create, restore, resize, reset-password and delete

Users (as the admin's tools allow):
  maizehost db users list <db>
  maizehost db users create <db> <username> [--role read-write|read-only] [--databases a,b]
  maizehost db users password <db> <username> --yes
  maizehost db users delete <db> <username> --yes

query runs one statement as the admin and prints the rows (at most 1,000; 30 seconds at most). It's read-only
unless you add --write.`

// ---------------------------------------------------------------- answers

// money is a price as the API gives it: a number, or a number in text.
type money struct {
	v  float64
	ok bool
}

func (m *money) UnmarshalJSON(b []byte) error {
	s := strings.Trim(strings.TrimSpace(string(b)), `"`)
	if s == "" || s == "null" {
		return nil
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return nil // a price we can't read is left out, never a failure
	}
	m.v, m.ok = f, true
	return nil
}

func (m money) usd() string {
	if !m.ok {
		return "-"
	}
	return fmt.Sprintf("$%.2f", m.v)
}

type dbPlan struct {
	Name     *string  `json:"name"`
	VCPU     *float64 `json:"vcpu"`
	MemoryGb *float64 `json:"memoryGb"`
}

type dbConnection struct {
	Host     string `json:"host"`
	Port     *int   `json:"port"`
	Database string `json:"database"`
	Username string `json:"username"`
	SSLMode  string `json:"sslmode"`
}

// dbInfo is a database as /v1/databases answers it (create also answers password, passwordNote and paymentUrl).
type dbInfo struct {
	DatabaseID          string            `json:"databaseId"`
	Name                string            `json:"name"`
	Engine              *string           `json:"engine"`
	EngineLabel         *string           `json:"engineLabel"`
	Version             *string           `json:"version"`
	Region              *string           `json:"region"`
	PlanCode            *string           `json:"planCode"`
	Plan                *dbPlan           `json:"plan"`
	DiskGb              *int              `json:"diskGb"`
	AutoGrow            *bool             `json:"autoGrow"`
	MaxDiskGb           *int              `json:"maxDiskGb"`
	Status              *string           `json:"status"`
	StatusReason        *string           `json:"statusReason"`
	Host                *string           `json:"host"`
	Port                *int              `json:"port"`
	AllowedCidrs        []string          `json:"allowedCidrs"`
	BackupRetentionDays *int              `json:"backupRetentionDays"`
	DeletionProtection  *bool             `json:"deletionProtection"`
	RestoredFrom        *string           `json:"restoredFrom"`
	Connection          *dbConnection     `json:"connection"`
	ConnectionStrings   map[string]string `json:"connectionStrings"`
	CreatedAt           *string           `json:"createdAt"`

	Password      *string `json:"password"`
	PasswordNote  *string `json:"passwordNote"`
	PaymentURL    *string `json:"paymentUrl"`
	ChargedNowUsd money   `json:"chargedNowUsd"`
	Applied       *bool   `json:"applied"`
}

// engineName is "PostgreSQL 17".
func (d dbInfo) engineName() string {
	name := str(d.EngineLabel)
	if name == "" {
		switch strings.ToUpper(str(d.Engine)) {
		case "POSTGRES":
			name = "PostgreSQL"
		case "MYSQL":
			name = "MySQL"
		default:
			name = str(d.Engine)
		}
	}
	return strings.TrimSpace(name + " " + str(d.Version))
}

func (d dbInfo) isMySQL() bool { return strings.EqualFold(str(d.Engine), "MYSQL") }

// planWords is "db-small (2 vCPU, 4 GB)".
func (d dbInfo) planWords() string {
	s := str(d.PlanCode)
	if d.Plan != nil && d.Plan.VCPU != nil && d.Plan.MemoryGb != nil {
		s = strings.TrimSpace(fmt.Sprintf("%s (%s vCPU, %s GB)", s, trimFloat(*d.Plan.VCPU), trimFloat(*d.Plan.MemoryGb)))
	}
	return or(s, "-")
}

func trimFloat(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

// dbQuote is GET /v1/database-quote.
type dbQuote struct {
	MonthlyUsd     money   `json:"monthlyUsd"`
	PlanMonthlyUsd money   `json:"planMonthlyUsd"`
	DiskMonthlyUsd money   `json:"diskMonthlyUsd"`
	Monthly        money   `json:"monthly"`
	Currency       *string `json:"currency"`
	MonthlyTax     money   `json:"monthlyTax"`
	ChargedNowUsd  money   `json:"chargedNowUsd"`
	ChargedNow     money   `json:"chargedNow"`
	NextChargeOn   *string `json:"nextChargeOn"`
	Note           *string `json:"note"`
	Change         *string `json:"change"`
}

type dbSnapshot struct {
	SnapshotID string  `json:"snapshotId"`
	Name       *string `json:"name"`
	Kind       *string `json:"kind"`
	Status     *string `json:"status"`
	SizeGb     *int    `json:"sizeGb"`
	Database   *string `json:"database"`
	CreatedAt  *string `json:"createdAt"`
}

// dbStatusWords says what a database's status means, as the console does.
func dbStatusWords(status string) string {
	switch status {
	case "AWAITING_PAYMENT":
		return "AWAITING_PAYMENT (waiting for payment)"
	case "PROVISIONING":
		return "PROVISIONING (setting up, up to 15 minutes)"
	case "MODIFYING":
		return "MODIFYING (applying changes)"
	case "BACKING_UP":
		return "BACKING_UP (still usable)"
	case "RESTORING":
		return "RESTORING"
	case "PAUSED":
		return "PAUSED (unpaid invoice: connections are refused)"
	case "":
		return "-"
	}
	return status
}

// ---------------------------------------------------------------- flags and routing

type dbFlags struct {
	engine, version, plan, region, allow, name, from, at, user, database, role, databases, file string
	disk, maxDisk                                                                               int
	autoGrow, noAutoGrow, yes, noFinalSnapshot, passwordStdin, remove, write                    bool
}

// dbCommands are the db sub-commands and the flags each takes.
var dbCommands = map[string][]string{
	"list": nil, "ls": nil, "plans": nil,
	"create":         {"engine", "version", "plan", "disk", "auto-grow", "max-disk", "region", "allow", "name", "yes", "y"},
	"show":           nil,
	"get":            nil,
	"connect":        {"user", "database", "password-stdin"},
	"snapshot":       {"name"},
	"snapshots":      nil,
	"restore":        {"name", "from", "at", "plan", "disk", "yes", "y"},
	"resize":         {"plan", "disk", "auto-grow", "no-auto-grow", "max-disk", "yes", "y"},
	"allow":          {"remove"},
	"reset-password": {"yes", "y"},
	"delete":         {"yes", "y", "no-final-snapshot"},
	"rm":             {"yes", "y", "no-final-snapshot"},
	"users":          {"role", "databases", "yes", "y"},
	"query":          {"database", "write", "file"},
}

func (a *app) cmdDB(ctx context.Context, args []string) error {
	fs := a.flags("db")
	var o dbFlags
	for name, p := range map[string]*string{"engine": &o.engine, "version": &o.version, "plan": &o.plan, "region": &o.region,
		"allow": &o.allow, "name": &o.name, "from": &o.from, "at": &o.at, "user": &o.user, "database": &o.database,
		"role": &o.role, "databases": &o.databases, "file": &o.file} {
		fs.StringVar(p, name, "", "")
	}
	fs.IntVar(&o.disk, "disk", 0, "")
	fs.IntVar(&o.maxDisk, "max-disk", 0, "")
	for name, p := range map[string]*bool{"auto-grow": &o.autoGrow, "no-auto-grow": &o.noAutoGrow, "yes": &o.yes, "y": &o.yes,
		"no-final-snapshot": &o.noFinalSnapshot, "password-stdin": &o.passwordStdin, "remove": &o.remove, "write": &o.write} {
		fs.BoolVar(p, name, false, "")
	}
	// connect passes what follows -- to the client: keep it apart from our own positional arguments.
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
		return usageErr("say what to do: maizehost db list, plans, create, show, connect, snapshot, snapshots, restore, resize, allow, reset-password, delete, users or query. See maizehost db --help.")
	}
	cmd := pos[0]
	allowed, known := dbCommands[cmd]
	if !known {
		return usageErr("unknown db command %q. See maizehost db --help.", cmd)
	}
	for n := range given {
		if !globalFlags[n] && !contains(allowed, n) {
			return usageErr("maizehost db %s doesn't take --%s. See maizehost db --help.", cmd, n)
		}
	}
	if len(clientArgs) > 0 && cmd != "connect" {
		return usageErr("only maizehost db connect takes flags after --.")
	}
	rest := pos[1:]
	switch cmd {
	case "list", "ls", "plans":
		if len(rest) > 0 {
			return usageErr("maizehost db %s takes no arguments (got %q).", cmd, rest[0])
		}
		if cmd == "plans" {
			return a.dbPlans(ctx)
		}
		return a.dbList(ctx)
	case "create":
		return a.dbCreate(ctx, rest, o, given)
	case "snapshots":
		if len(rest) > 1 {
			return usageErr("give at most one database: maizehost db snapshots [<db>]")
		}
		db := ""
		if len(rest) == 1 {
			db = rest[0]
		}
		return a.dbSnapshots(ctx, db)
	case "restore":
		return a.dbRestore(ctx, rest, o, given)
	case "users":
		return a.dbUsers(ctx, rest, o, given)
	case "query":
		return a.dbQuery(ctx, rest, o, given)
	case "allow":
		if len(rest) != 2 {
			return usageErr("give the database and an address: maizehost db allow <db> <ip|range|me>")
		}
		return a.dbAllow(ctx, rest[0], rest[1], o.remove)
	}
	db, err := oneDB(cmd, rest)
	if err != nil {
		return err
	}
	switch cmd {
	case "show", "get":
		return a.dbShow(ctx, db)
	case "connect":
		return a.dbConnect(ctx, db, o, clientArgs)
	case "snapshot":
		return a.dbSnapshot(ctx, db, o.name)
	case "resize":
		return a.dbResize(ctx, db, o, given)
	case "reset-password":
		return a.dbResetPassword(ctx, db, o.yes)
	default: // delete, rm
		return a.dbDelete(ctx, db, o)
	}
}

func oneDB(cmd string, pos []string) (string, error) {
	if len(pos) != 1 || strings.TrimSpace(pos[0]) == "" {
		return "", usageErr("give the database's name or id: maizehost db %s <db>", cmd)
	}
	return strings.TrimSpace(pos[0]), nil
}

// noDatabasesYet turns the answer to GET /databases from an API without databases into words.
func noDatabasesYet(err error) error {
	var apiErr *api.Error
	if errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound {
		return failedErr("not_available", "This API doesn't offer databases yet. Use the console, or try again after the next update.")
	}
	return err
}

func readAnswer[T any](raw []byte) (T, error) {
	var v T
	if err := json.Unmarshal(raw, &v); err != nil {
		return v, failedErr("internal", "The API's answer couldn't be read.")
	}
	return v, nil
}

// ---------------------------------------------------------------- list, plans, show

func (a *app) dbList(ctx context.Context) error {
	c, err := a.client()
	if err != nil {
		return err
	}
	raw, _, err := c.Do(ctx, http.MethodGet, "/databases", nil, nil, "")
	if err != nil {
		return noDatabasesYet(err)
	}
	if a.g.json {
		a.printRaw(raw)
		return nil
	}
	list, err := readAnswer[struct {
		Databases []dbInfo `json:"databases"`
	}](raw)
	if err != nil {
		return err
	}
	if len(list.Databases) == 0 {
		fmt.Fprintln(a.stdout, "No databases yet. Create one with maizehost db create <name> --engine postgres --plan <plan>.")
		return nil
	}
	t := a.table()
	fmt.Fprintln(t, "NAME\tENGINE\tPLAN\tDISK\tSTATUS\tHOST\tCREATED")
	for _, d := range list.Databases {
		fmt.Fprintf(t, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", d.Name, or(d.engineName(), "-"), or(str(d.PlanCode), "-"),
			or(num(d.DiskGb), "-")+" GB", or(str(d.Status), "-"), or(str(d.Host), "-"), or(str(d.CreatedAt), "-"))
	}
	return t.Flush()
}

func (a *app) dbPlans(ctx context.Context) error {
	c, err := a.client()
	if err != nil {
		return err
	}
	raw, _, err := c.Do(ctx, http.MethodGet, "/database-plans", nil, nil, "")
	if err != nil {
		return noDatabasesYet(err)
	}
	if a.g.json {
		a.printRaw(raw)
		return nil
	}
	p, err := readAnswer[struct {
		Engines []struct {
			Engine   string   `json:"engine"`
			Name     string   `json:"name"`
			Versions []string `json:"versions"`
		} `json:"engines"`
		Plans []struct {
			PlanCode        string   `json:"planCode"`
			Name            *string  `json:"name"`
			VCPU            *float64 `json:"vcpu"`
			Burstable       *bool    `json:"burstable"`
			MemoryGb        *float64 `json:"memoryGb"`
			MonthlyPriceUsd money    `json:"monthlyPriceUsd"`
		} `json:"plans"`
		DiskMinGb         *int    `json:"diskMinGb"`
		DiskMaxGb         *int    `json:"diskMaxGb"`
		DiskPricePerGbUsd money   `json:"diskPricePerGbUsd"`
		BackupFreeNote    *string `json:"backupFreeNote"`
	}](raw)
	if err != nil {
		return err
	}
	for _, e := range p.Engines {
		fmt.Fprintf(a.stdout, "%s (--engine %s): %s\n", e.Name, manifest.DatabaseEngine(e.Engine), strings.Join(e.Versions, ", "))
	}
	if len(p.Engines) > 0 {
		fmt.Fprintln(a.stdout)
	}
	t := a.table()
	fmt.Fprintln(t, "PLAN\tVCPU\tMEMORY\tPER MONTH\t")
	for _, pl := range p.Plans {
		note := ""
		if pl.Burstable != nil && *pl.Burstable {
			note = "burstable CPU, for development and small apps"
		}
		vcpu, mem := "-", "-"
		if pl.VCPU != nil {
			vcpu = trimFloat(*pl.VCPU)
		}
		if pl.MemoryGb != nil {
			mem = trimFloat(*pl.MemoryGb) + " GB"
		}
		fmt.Fprintf(t, "%s\t%s\t%s\t%s\t%s\n", pl.PlanCode, vcpu, mem, pl.MonthlyPriceUsd.usd(), note)
	}
	if err := t.Flush(); err != nil {
		return err
	}
	if p.DiskPricePerGbUsd.ok {
		fmt.Fprintf(a.stdout, "\nDisk: %s to %s GB, %s per GB a month.\n", or(num(p.DiskMinGb), "20"), or(num(p.DiskMaxGb), "-"), p.DiskPricePerGbUsd.usd())
	}
	if note := str(p.BackupFreeNote); note != "" {
		fmt.Fprintln(a.stdout, note)
	}
	return nil
}

// getDB reads one database by name or id.
func (a *app) getDB(ctx context.Context, c *api.Client, db string) (dbInfo, []byte, error) {
	raw, _, err := c.Do(ctx, http.MethodGet, api.Path("databases", db), nil, nil, "")
	if err != nil {
		return dbInfo{}, nil, err
	}
	d, err := readAnswer[dbInfo](raw)
	return d, raw, err
}

func (a *app) dbShow(ctx context.Context, db string) error {
	c, err := a.client()
	if err != nil {
		return err
	}
	d, raw, err := a.getDB(ctx, c, db)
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
	row("Name", or(d.Name, db))
	row("ID", d.DatabaseID)
	row("Engine", d.engineName())
	row("Region", str(d.Region))
	row("Plan", d.planWords())
	disk := num(d.DiskGb)
	if disk != "" {
		disk += " GB"
		if d.AutoGrow != nil && *d.AutoGrow {
			disk += ", grows by itself"
			if d.MaxDiskGb != nil {
				disk += " up to " + num(d.MaxDiskGb) + " GB"
			}
		}
	}
	row("Disk", disk)
	row("Status", dbStatusWords(str(d.Status)))
	row("Why", str(d.StatusReason))
	if cn := d.Connection; cn != nil {
		row("Host", cn.Host)
		row("Port", num(cn.Port))
		row("Database", cn.Database)
		row("User", cn.Username)
	} else {
		row("Host", str(d.Host))
		row("Port", num(d.Port))
	}
	row("SSL", "required")
	if d.AllowedCidrs != nil {
		row("Allowed IPs", or(strings.Join(d.AllowedCidrs, ", "), "anywhere"))
	}
	if d.BackupRetentionDays != nil {
		row("Backups", "daily, kept "+num(d.BackupRetentionDays)+" days")
	}
	if d.DeletionProtection != nil {
		row("Deletion protection", map[bool]string{true: "on", false: "off"}[*d.DeletionProtection])
	}
	row("Restored from", str(d.RestoredFrom))
	row("Created", str(d.CreatedAt))
	if err := t.Flush(); err != nil {
		return err
	}
	if cli := d.ConnectionStrings["cli"]; cli != "" {
		fmt.Fprintln(a.stdout, "\nConnect: "+cli)
		fmt.Fprintln(a.stdout, "     or: maizehost db connect "+or(d.Name, db))
	}
	if d.AllowedCidrs != nil && len(d.AllowedCidrs) == 0 {
		fmt.Fprintln(a.stdout, a.paint(a.colorOut, red, "! ")+"Any address may try to connect. Limit it with maizehost db allow "+or(d.Name, db)+" me.")
	}
	return nil
}

// ---------------------------------------------------------------- create, restore, resize (priced first)

// quote reads GET /database-quote.
func (a *app) quote(ctx context.Context, c *api.Client, q url.Values) (dbQuote, error) {
	raw, _, err := c.Do(ctx, http.MethodGet, "/database-quote", q, nil, "")
	if err != nil {
		return dbQuote{}, noDatabasesYet(err)
	}
	return readAnswer[dbQuote](raw)
}

// printQuote prints the price on stdout (not with --json, where the confirmation's refusal carries it).
func (a *app) printQuote(what string, q dbQuote) {
	if a.g.json {
		return
	}
	line := fmt.Sprintf("%s · %s a month", what, q.MonthlyUsd.usd())
	if q.PlanMonthlyUsd.ok && q.DiskMonthlyUsd.ok {
		line += fmt.Sprintf(" (plan %s + disk %s)", q.PlanMonthlyUsd.usd(), q.DiskMonthlyUsd.usd())
	}
	fmt.Fprintln(a.stdout, line)
	if cur := str(q.Currency); cur != "" && cur != "USD" && q.Monthly.ok {
		s := fmt.Sprintf("  %s %.2f a month", cur, q.Monthly.v)
		if q.MonthlyTax.ok && q.MonthlyTax.v > 0 {
			s += fmt.Sprintf(" + %s %.2f VAT", cur, q.MonthlyTax.v)
		}
		fmt.Fprintln(a.stdout, s)
	}
	if q.ChargedNowUsd.ok {
		s := "  Pay now: " + q.ChargedNowUsd.usd()
		if cur := str(q.Currency); cur != "" && cur != "USD" && q.ChargedNow.ok {
			s += fmt.Sprintf(" (%s %.2f)", cur, q.ChargedNow.v)
		}
		if str(q.Change) == "" {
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

// confirmErr refuses a priced change without --yes, saying what it costs.
func confirmErr(q dbQuote, action string) error {
	price := ""
	if q.MonthlyUsd.ok {
		price = " (" + q.MonthlyUsd.usd() + " a month"
		if q.ChargedNowUsd.ok {
			price += ", " + q.ChargedNowUsd.usd() + " now"
		}
		price += ")"
	}
	return usageErr("Nothing was changed%s. Run again with --yes to %s.", price, action)
}

// myIP is this computer's public address, as the API sees it.
func (a *app) myIP(ctx context.Context, c *api.Client) (string, error) {
	raw, _, err := c.Do(ctx, http.MethodGet, "/my-ip", nil, nil, "")
	if err != nil {
		return "", noDatabasesYet(err)
	}
	var ans struct {
		IP string `json:"ip"`
	}
	if json.Unmarshal(raw, &ans) != nil || net.ParseIP(strings.TrimSpace(ans.IP)) == nil {
		return "", failedErr("internal", "The API didn't say what this computer's address is. Give the address instead of me.")
	}
	return strings.TrimSpace(ans.IP), nil
}

// allowList turns --allow (or allowedIps:) into the list to send: "me" becomes this computer's address, "anywhere"
// an empty list. nil when there's nothing to send.
func (a *app) allowList(ctx context.Context, c *api.Client, items []string) ([]string, error) {
	out := []string{}
	for _, it := range items {
		it = strings.TrimSpace(it)
		switch {
		case it == "":
		case strings.EqualFold(it, "anywhere"):
			if len(items) > 1 {
				return nil, usageErr("anywhere can't be given with other addresses.")
			}
			return []string{}, nil
		case strings.EqualFold(it, "me"):
			ip, err := a.myIP(ctx, c)
			if err != nil {
				return nil, err
			}
			out = append(out, ip)
		default:
			if msg := manifest.CheckAllowedIP(it); msg != "" {
				return nil, usageErr("%q %s.", it, msg)
			}
			out = append(out, it)
		}
	}
	return out, nil
}

// setupRetries is how often create tries again while the workspace's cloud is being set up (every 15 s: 10 minutes).
const setupRetries = 40

// postCreate sends a create (or a restore), trying again while the API answers 202 (the workspace's cloud is being
// set up: nothing was made). Each try sends its own Idempotency-Key, the same on a retry after a lost answer.
func (a *app) postCreate(ctx context.Context, c *api.Client, path string, body any) ([]byte, error) {
	for try := 0; ; try++ {
		raw, status, err := c.Once().JSON(ctx, http.MethodPost, path, body)
		if err != nil {
			return nil, err
		}
		if status != http.StatusAccepted {
			return raw, nil
		}
		if try == setupRetries {
			return nil, failedErr("setting_up", "Your cloud is still being set up. Try again in a few minutes.")
		}
		if try == 0 {
			a.progress("Setting up your cloud… (this can take a few minutes the first time)")
		}
		if err := a.sleep(ctx, 15*time.Second); err != nil {
			return nil, err
		}
	}
}

func (a *app) dbCreate(ctx context.Context, rest []string, o dbFlags, given map[string]bool) error {
	name := strings.TrimSpace(o.name)
	switch {
	case len(rest) > 1:
		return usageErr("give one name: maizehost db create <name> --engine postgres --plan <plan>")
	case len(rest) == 1 && name != "" && name != rest[0]:
		return usageErr("give the name once: maizehost db create <name> or --name <name>")
	case len(rest) == 1:
		name = rest[0]
	}
	if name == "" {
		return usageErr("give the database a name: maizehost db create <name> --engine postgres --plan <plan>")
	}
	if msg := manifest.CheckDatabaseName(name); msg != "" {
		return usageErr("A database's name %s (got %q).", msg, name)
	}
	engine := manifest.DatabaseEngine(o.engine)
	if engine == "" {
		return usageErr("--engine is postgres or mysql.")
	}
	if strings.TrimSpace(o.plan) == "" {
		return usageErr("give a plan: --plan <code>. See maizehost db plans.")
	}
	disk := manifest.DiskMin
	if given["disk"] {
		if o.disk < manifest.DiskMin || o.disk > manifest.DiskMax {
			return usageErr("--disk is %d to %d GB.", manifest.DiskMin, manifest.DiskMax)
		}
		disk = o.disk
	}
	if given["max-disk"] && o.maxDisk < disk {
		return usageErr("--max-disk can't be less than the disk (%d GB).", disk)
	}
	spec := manifest.Database{Name: name, Engine: engine, Version: strings.TrimSpace(o.version), Plan: strings.TrimSpace(o.plan),
		Disk: disk, Region: strings.TrimSpace(o.region), AllowedIPs: []string{"me"}}
	if given["auto-grow"] {
		spec.AutoGrow = &o.autoGrow
	}
	if given["max-disk"] {
		spec.MaxDisk = &o.maxDisk
	}
	if given["allow"] {
		spec.AllowedIPs = strings.Split(o.allow, ",")
	}
	c, err := a.client()
	if err != nil {
		return err
	}
	q, err := a.quote(ctx, c, quoteQuery(spec.Plan, spec.Disk, spec.Engine, ""))
	if err != nil {
		return err
	}
	a.printQuote(specWords(spec), q)
	if !o.yes {
		return confirmErr(q, "create it")
	}
	d, raw, err := a.createDatabase(ctx, c, spec)
	if err != nil {
		return err
	}
	if a.g.json {
		a.printRaw(raw)
		return nil
	}
	a.printCreated(d, name, true)
	return nil
}

// quoteQuery is the quote's query for a plan, a disk and an engine, and the database a change is for.
func quoteQuery(plan string, disk int, engine, databaseID string) url.Values {
	q := url.Values{}
	if plan != "" {
		q.Set("planCode", plan)
	}
	if disk > 0 {
		q.Set("diskGb", strconv.Itoa(disk))
	}
	if engine != "" {
		q.Set("engine", apiEngine(engine))
	}
	if databaseID != "" {
		q.Set("databaseId", databaseID)
	}
	return q
}

// apiEngine is POSTGRES or MYSQL.
func apiEngine(engine string) string {
	if manifest.DatabaseEngine(engine) == "mysql" {
		return "MYSQL"
	}
	return "POSTGRES"
}

// specWords is "shop: PostgreSQL 17, db-small, 20 GB".
func specWords(s manifest.Database) string {
	engine := map[string]string{"postgres": "PostgreSQL", "mysql": "MySQL"}[s.Engine]
	if s.Version != "" {
		engine += " " + s.Version
	}
	return fmt.Sprintf("%s: %s, %s, %d GB", s.Name, engine, s.Plan, s.Disk)
}

// createBody is POST /databases's body for a database; allowed is the resolved list (nil: left out, anywhere).
func createBody(s manifest.Database, allowed []string) map[string]any {
	b := map[string]any{"name": s.Name, "engine": apiEngine(s.Engine), "planCode": s.Plan, "diskGb": s.Disk}
	if s.Version != "" {
		b["version"] = s.Version
	}
	if s.AutoGrow != nil {
		b["autoGrow"] = *s.AutoGrow
	}
	if s.MaxDisk != nil {
		b["maxDiskGb"] = *s.MaxDisk
	}
	if s.Region != "" {
		b["region"] = s.Region
	}
	if allowed != nil {
		b["allowedCidrs"] = allowed
	}
	return b
}

// createDatabase resolves the allowed addresses and creates the database.
func (a *app) createDatabase(ctx context.Context, c *api.Client, s manifest.Database) (dbInfo, []byte, error) {
	var allowed []string
	if s.AllowedIPs != nil {
		var err error
		if allowed, err = a.allowList(ctx, c, s.AllowedIPs); err != nil {
			return dbInfo{}, nil, err
		}
	}
	a.progress("Creating database %s…", s.Name)
	raw, err := a.postCreate(ctx, c, "/databases", createBody(s, allowed))
	if err != nil {
		return dbInfo{}, nil, err
	}
	d, err := readAnswer[dbInfo](raw)
	if err != nil {
		return dbInfo{}, nil, failedErr("internal", "The API's answer couldn't be read. Check it with maizehost db show %s.", s.Name)
	}
	return d, raw, nil
}

// printCreated prints a new database: where it's up to, its address, the payment link, and the password (once).
func (a *app) printCreated(d dbInfo, name string, withPassword bool) {
	line := "Database " + or(d.Name, name) + " created · " + dbStatusWords(str(d.Status))
	if host := str(d.Host); host != "" {
		line += " · " + host
	}
	a.ok("%s", line)
	if pay := str(d.PaymentURL); pay != "" {
		fmt.Fprintln(a.stdout, "Pay to start building it: "+pay)
	}
	if withPassword && str(d.Password) != "" {
		user := ""
		if d.Connection != nil && d.Connection.Username != "" {
			user = " for " + d.Connection.Username
		}
		fmt.Fprintf(a.stdout, "Password%s: %s\n", user, *d.Password)
		fmt.Fprintln(a.stdout, or(str(d.PasswordNote), "Copy this password now. It won't be shown again; you can reset it later."))
	}
}

func (a *app) dbRestore(ctx context.Context, rest []string, o dbFlags, given map[string]bool) error {
	from := strings.TrimSpace(o.from)
	switch {
	case from == "" && len(rest) != 1:
		return usageErr("give the snapshot's id (maizehost db snapshots <db> lists them), or --from <db>: maizehost db restore <snapshot-id> --name <new-name>")
	case from != "" && len(rest) > 0:
		return usageErr("give a snapshot or --from <db>, not both.")
	case from == "" && given["at"]:
		return usageErr("--at goes with --from <db>.")
	}
	name := strings.TrimSpace(o.name)
	if name == "" {
		return usageErr("give the new database a name: --name <name>. A restore always makes a new database.")
	}
	if msg := manifest.CheckDatabaseName(name); msg != "" {
		return usageErr("A database's name %s (got %q).", msg, name)
	}
	at := strings.TrimSpace(o.at)
	if at != "" {
		if _, err := time.Parse(time.RFC3339, at); err != nil {
			return usageErr("--at is a time like 2026-12-08T09:30:00Z.")
		}
	}
	if given["disk"] && (o.disk < manifest.DiskMin || o.disk > manifest.DiskMax) {
		return usageErr("--disk is %d to %d GB.", manifest.DiskMin, manifest.DiskMax)
	}
	c, err := a.client()
	if err != nil {
		return err
	}
	body := map[string]any{"name": name}
	plan, disk, engine := strings.TrimSpace(o.plan), o.disk, ""
	what := name + ": from the snapshot " + strings.Join(rest, "")
	if from != "" {
		src, _, err := a.getDB(ctx, c, from)
		if err != nil {
			return err
		}
		body["fromDatabaseId"] = or(src.DatabaseID, from)
		if at != "" {
			body["pointInTime"] = at
		}
		plan, engine = or(plan, str(src.PlanCode)), str(src.Engine)
		if disk == 0 && src.DiskGb != nil {
			disk = *src.DiskGb
		}
		what = name + ": " + or(src.Name, from) + " as it was " + or(at, "at the latest time")
	} else {
		body["fromSnapshotId"] = rest[0]
	}
	if given["plan"] {
		body["planCode"] = plan
	}
	if given["disk"] {
		body["diskGb"] = o.disk
	}
	var q dbQuote
	if plan != "" && disk > 0 {
		if q, err = a.quote(ctx, c, quoteQuery(plan, disk, engine, "")); err != nil {
			return err
		}
		a.printQuote(fmt.Sprintf("%s, %s, %d GB (a new database)", what, plan, disk), q)
	} else if !a.g.json {
		fmt.Fprintln(a.stdout, what+": a new database, billed as new, at the source's plan and disk.")
	}
	if !o.yes {
		return confirmErr(q, "restore it")
	}
	a.progress("Restoring into %s…", name)
	raw, err := a.postCreate(ctx, c, "/database-restores", body)
	if err != nil {
		return err
	}
	if a.g.json {
		a.printRaw(raw)
		return nil
	}
	d, _ := readAnswer[dbInfo](raw)
	a.printCreated(d, name, false)
	fmt.Fprintln(a.stdout, "It has the same admin user and password as the one it came from.")
	return nil
}

func (a *app) dbResize(ctx context.Context, db string, o dbFlags, given map[string]bool) error {
	if !given["plan"] && !given["disk"] && !given["auto-grow"] && !given["no-auto-grow"] && !given["max-disk"] {
		return usageErr("say what to change: --plan, --disk, --auto-grow, --no-auto-grow or --max-disk.")
	}
	if given["auto-grow"] && given["no-auto-grow"] {
		return usageErr("give --auto-grow or --no-auto-grow, not both.")
	}
	if given["disk"] && (o.disk < manifest.DiskMin || o.disk > manifest.DiskMax) {
		return usageErr("--disk is %d to %d GB.", manifest.DiskMin, manifest.DiskMax)
	}
	c, err := a.client()
	if err != nil {
		return err
	}
	d, _, err := a.getDB(ctx, c, db)
	if err != nil {
		return err
	}
	plan, disk := or(strings.TrimSpace(o.plan), str(d.PlanCode)), o.disk
	if !given["disk"] && d.DiskGb != nil {
		disk = *d.DiskGb
	}
	if given["disk"] && d.DiskGb != nil && o.disk < *d.DiskGb {
		return usageErr("A disk only grows: %s has %d GB.", or(d.Name, db), *d.DiskGb)
	}
	q, err := a.quote(ctx, c, quoteQuery(plan, disk, str(d.Engine), d.DatabaseID))
	if err != nil {
		return err
	}
	change := strings.ToUpper(str(q.Change))
	what := fmt.Sprintf("%s: %s, %d GB", or(d.Name, db), plan, disk)
	if change != "" {
		what += " (" + map[string]string{"UP": "bigger", "DOWN": "smaller, from next month", "SAME": "same price"}[change] + ")"
	}
	a.printQuote(strings.Replace(what, " ()", "", 1), q)
	if given["plan"] && plan != str(d.PlanCode) && !a.g.json {
		fmt.Fprintln(a.stdout, "  Changing the plan restarts the database (a minute or two of downtime).")
	}
	if !o.yes {
		return confirmErr(q, "change it")
	}
	body := map[string]any{}
	if given["plan"] {
		body["planCode"] = plan
	}
	if given["disk"] {
		body["diskGb"] = o.disk
	}
	if given["auto-grow"] || given["no-auto-grow"] {
		body["autoGrow"] = o.autoGrow && !o.noAutoGrow
	}
	if given["max-disk"] {
		body["maxDiskGb"] = o.maxDisk
	}
	raw, _, err := c.Once().JSON(ctx, http.MethodPut, api.Path("databases", db, "size"), body)
	if err != nil {
		return err
	}
	if a.g.json {
		a.printRaw(raw)
		return nil
	}
	ans, _ := readAnswer[dbInfo](raw)
	if pay := str(ans.PaymentURL); pay != "" {
		a.ok("%s: pay to apply the change", or(d.Name, db))
		fmt.Fprintln(a.stdout, "Pay here: "+pay)
		return nil
	}
	a.ok("%s · %s", or(d.Name, db), dbStatusWords(or(str(ans.Status), "MODIFYING")))
	return nil
}

// ---------------------------------------------------------------- snapshots

func (a *app) dbSnapshot(ctx context.Context, db, name string) error {
	c, err := a.client()
	if err != nil {
		return err
	}
	body := map[string]any{}
	if name = strings.TrimSpace(name); name != "" {
		if len(name) > 100 {
			return usageErr("--name can be at most 100 characters.")
		}
		body["name"] = name
	}
	raw, _, err := c.Once().JSON(ctx, http.MethodPost, api.Path("databases", db, "snapshots"), body)
	if err != nil {
		return err
	}
	if a.g.json {
		a.printRaw(raw)
		return nil
	}
	s, _ := readAnswer[dbSnapshot](raw)
	a.ok("Taking a snapshot of %s · %s", db, or(s.SnapshotID, "-"))
	return nil
}

func (a *app) dbSnapshots(ctx context.Context, db string) error {
	c, err := a.client()
	if err != nil {
		return err
	}
	path := "/database-snapshots" // every snapshot, with the final ones of deleted databases
	if db != "" {
		path = api.Path("databases", db, "snapshots")
	}
	raw, _, err := c.Do(ctx, http.MethodGet, path, nil, nil, "")
	if err != nil {
		if db == "" {
			return noDatabasesYet(err)
		}
		return err
	}
	if a.g.json {
		a.printRaw(raw)
		return nil
	}
	list, err := readAnswer[struct {
		Snapshots []dbSnapshot `json:"snapshots"`
	}](raw)
	if err != nil {
		return err
	}
	if len(list.Snapshots) == 0 {
		fmt.Fprintln(a.stdout, "No snapshots yet. Take one with maizehost db snapshot <db>. (Daily backups are kept as well.)")
		return nil
	}
	t := a.table()
	if db == "" {
		fmt.Fprintln(t, "SNAPSHOT\tDATABASE\tNAME\tKIND\tSTATUS\tSIZE\tCREATED")
	} else {
		fmt.Fprintln(t, "SNAPSHOT\tNAME\tKIND\tSTATUS\tSIZE\tCREATED")
	}
	for _, s := range list.Snapshots {
		size := "-"
		if s.SizeGb != nil {
			size = num(s.SizeGb) + " GB"
		}
		cols := []string{s.SnapshotID, or(str(s.Name), "-"), or(str(s.Kind), "-"), or(str(s.Status), "-"), size, or(str(s.CreatedAt), "-")}
		if db == "" {
			cols = append([]string{cols[0], or(str(s.Database), "-")}, cols[1:]...)
		}
		fmt.Fprintln(t, strings.Join(cols, "\t"))
	}
	return t.Flush()
}

// ---------------------------------------------------------------- allow, password, delete

func (a *app) dbAllow(ctx context.Context, db, addr string, remove bool) error {
	addr = strings.TrimSpace(addr)
	if msg := manifest.CheckAllowedIP(addr); msg != "" {
		return usageErr("%q %s.", addr, msg)
	}
	c, err := a.client()
	if err != nil {
		return err
	}
	d, _, err := a.getDB(ctx, c, db)
	if err != nil {
		return err
	}
	if strings.EqualFold(addr, "me") {
		if addr, err = a.myIP(ctx, c); err != nil {
			return err
		}
	}
	same := func(x string) bool { return x == addr || x == addr+"/32" || x+"/32" == addr }
	list := []string{}
	found := false
	for _, x := range d.AllowedCidrs {
		if same(x) {
			found = true
			if remove {
				continue
			}
		}
		list = append(list, x)
	}
	name := or(d.Name, db)
	switch {
	case remove && !found:
		return failedErr("not_found", "%s isn't on %s's allowed list.", addr, name)
	case !remove && found:
		if a.g.json {
			writeJSON(a.stdout, map[string]any{"database": name, "allowedCidrs": list, "changed": false})
			return nil
		}
		a.ok("%s may already connect to %s", addr, name)
		return nil
	case !remove:
		list = append(list, addr)
	}
	raw, _, err := c.JSON(ctx, http.MethodPut, api.Path("databases", db, "allowed-ips"), map[string]any{"allowedCidrs": list})
	if err != nil {
		return err
	}
	if a.g.json {
		a.printRaw(raw)
		return nil
	}
	switch {
	case remove && len(list) == 0:
		a.ok("Removed %s: the list is empty, so any address may now try to connect to %s", addr, name)
	case remove:
		a.ok("Removed %s from %s's allowed IPs (within a minute)", addr, name)
	case len(d.AllowedCidrs) == 0:
		a.ok("Only %s may connect to %s now (it was open to any address), within a minute", addr, name)
	default:
		a.ok("%s may connect to %s (within a minute)", addr, name)
	}
	return nil
}

func (a *app) dbResetPassword(ctx context.Context, db string, yes bool) error {
	if !yes {
		return usageErr("This makes a new admin password for %s: apps using the old one fail when they next connect. Run again with --yes to confirm.", db)
	}
	c, err := a.client()
	if err != nil {
		return err
	}
	raw, _, err := c.Once().JSON(ctx, http.MethodPost, api.Path("databases", db, "password"), nil)
	if err != nil {
		return err
	}
	if a.g.json {
		a.printRaw(raw)
		return nil
	}
	d, err := readAnswer[dbInfo](raw)
	if err != nil || str(d.Password) == "" {
		return failedErr("internal", "The API didn't give the new password. Try again.")
	}
	a.ok("New password for %s", or(d.Name, db))
	fmt.Fprintln(a.stdout, *d.Password)
	fmt.Fprintln(a.stdout, "Copy it now: it won't be shown again. Connections made with the old one keep working until they reconnect.")
	return nil
}

func (a *app) dbDelete(ctx context.Context, db string, o dbFlags) error {
	if !o.yes {
		keep := "A final snapshot is kept, to restore from later."
		if o.noFinalSnapshot {
			keep = "No final snapshot is kept: its data is gone for good."
		}
		return usageErr("This deletes the database %s. %s Run again with --yes to confirm.", db, keep)
	}
	c, err := a.client()
	if err != nil {
		return err
	}
	// Deletion protection is on for every new database, so `db delete --yes` turns it off first: the --yes is the
	// customer's confirmation (8 Dec 2026). Without this, every delete was refused.
	if _, _, err := c.JSON(ctx, http.MethodPut, api.Path("databases", db, "deletion-protection"), map[string]any{"enabled": false}); err != nil {
		return err
	}
	q := url.Values{"finalSnapshot": {strconv.FormatBool(!o.noFinalSnapshot)}}
	if _, _, err := c.Do(ctx, http.MethodDelete, api.Path("databases", db), q, nil, ""); err != nil {
		return err
	}
	if a.g.json {
		writeJSON(a.stdout, map[string]any{"deleted": true, "database": db, "finalSnapshot": !o.noFinalSnapshot})
		return nil
	}
	if o.noFinalSnapshot {
		a.ok("Deleting %s (no final snapshot)", db)
	} else {
		a.ok("Deleting %s. Its final snapshot is listed by maizehost db snapshots.", db)
	}
	return nil
}

// ---------------------------------------------------------------- connect

// dbClient is the program connect runs: its name and arguments, and the environment it adds (the password).
type dbClient struct {
	name string
	args []string
	env  []string
}

// clientFor builds the psql or mysql command for a database. The password goes in the client's environment for this
// run only (PGPASSWORD / MYSQL_PWD); without one, the client asks for it itself.
func clientFor(d dbInfo, user, database, password string, extra []string) dbClient {
	host, port := str(d.Host), d.Port
	if cn := d.Connection; cn != nil {
		host, port = or(cn.Host, host), cn.Port
		user, database = or(user, cn.Username), or(database, cn.Database)
	}
	portText := num(port)
	if d.isMySQL() {
		args := []string{"--host=" + host, "--user=" + user, "--ssl-mode=REQUIRED", "--tls-sni-servername=" + host}
		if portText != "" {
			args = append(args, "--port="+portText)
		}
		var env []string
		if password != "" {
			env = []string{"MYSQL_PWD=" + password}
		} else {
			args = append(args, "--password") // asks for it
		}
		if database != "" {
			args = append(args, "--database="+database)
		}
		return dbClient{name: "mysql", args: append(args, extra...), env: env}
	}
	conn := []string{"host=" + host}
	if portText != "" {
		conn = append(conn, "port="+portText)
	}
	if database != "" {
		conn = append(conn, "dbname="+database)
	}
	conn = append(conn, "user="+user, "sslmode=require")
	var env []string
	if password != "" {
		env = []string{"PGPASSWORD=" + password}
	}
	return dbClient{name: "psql", args: append([]string{strings.Join(conn, " ")}, extra...), env: env}
}

// readPasswordLine reads the first line of standard input one byte at a time, so whatever follows is left for the
// client.
func readPasswordLine(r io.Reader) (string, error) {
	var b []byte
	one := make([]byte, 1)
	for len(b) <= 1024 {
		n, err := r.Read(one)
		if n == 1 {
			if one[0] == '\n' {
				break
			}
			b = append(b, one[0])
			continue
		}
		if err != nil {
			if err == io.EOF {
				break
			}
			return "", err
		}
	}
	return strings.TrimSuffix(string(b), "\r"), nil
}

func (a *app) dbConnect(ctx context.Context, db string, o dbFlags, extra []string) error {
	password := ""
	if o.passwordStdin {
		p, err := readPasswordLine(a.stdin)
		if err != nil || p == "" {
			return usageErr("--password-stdin: the first line of standard input is the password, and it was empty.")
		}
		password = p
	}
	c, err := a.client()
	if err != nil {
		return err
	}
	d, _, err := a.getDB(ctx, c, db)
	if err != nil {
		return err
	}
	switch str(d.Status) {
	case "AVAILABLE", "MODIFYING", "BACKING_UP", "":
	default:
		a.progress("%s is %s: the connection may be refused.", or(d.Name, db), dbStatusWords(str(d.Status)))
	}
	cl := clientFor(d, strings.TrimSpace(o.user), strings.TrimSpace(o.database), password, extra)
	look := a.lookPath
	if look == nil {
		look = exec.LookPath
	}
	path, err := look(cl.name)
	if err != nil {
		if cl.name == "mysql" {
			return failedErr("client_missing", "mysql isn't installed. Install the MySQL client, version 8.1 or later (it needs --tls-sni-servername), then try again.")
		}
		return failedErr("client_missing", "psql isn't installed. Install the PostgreSQL client, version 14 or later, then try again.")
	}
	a.progress("Connecting to %s with %s…", or(str(d.Host), db), cl.name)
	run := a.runClient
	if run == nil {
		run = a.runClientProcess
	}
	if err := run(ctx, path, cl.args, cl.env); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return failedErr("client", "%s ended with exit code %d.", cl.name, exit.ExitCode())
		}
		return failedErr("client", "Couldn't run %s: %s", cl.name, plainError(err))
	}
	return nil
}

// runClientProcess runs the client in this terminal. It isn't tied to ctx: Ctrl-C belongs to the client (it cancels a
// query there), not to us.
func (a *app) runClientProcess(_ context.Context, path string, args, env []string) error {
	cmd := exec.Command(path, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = a.stdin, a.stdout, a.stderr
	cmd.Env = append(os.Environ(), env...)
	return cmd.Run()
}
