package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/tekscopes/maizehost-cli/internal/api"
)

// A database's users and the SQL console (8 Dec 2026): /v1/databases/{db}/users… and /v1/databases/{db}/query. They
// come with the next API update; until then the API answers 404, which is said in words.

var dbUserRe = regexp.MustCompile(`^[a-z_][a-z0-9_]{0,31}$`)

type dbUser struct {
	Username  string   `json:"username"`
	Role      *string  `json:"role"`
	Databases []string `json:"databases"`
	Status    *string  `json:"status"`
	CreatedAt *string  `json:"createdAt"`
	Password  *string  `json:"password"`
}

// notYet turns a 404 from a newer endpoint into words when the database itself is there (then the API doesn't have
// the endpoint yet); a database that isn't there keeps the API's refusal.
func (a *app) notYet(ctx context.Context, c *api.Client, db string, err error, what string) error {
	var apiErr *api.Error
	if !errors.As(err, &apiErr) || apiErr.Status != http.StatusNotFound {
		return err
	}
	if _, _, ferr := c.Do(ctx, http.MethodGet, api.Path("databases", db), nil, nil, ""); ferr != nil {
		return ferr
	}
	return failedErr("not_available", "%s aren't available on this API yet. Use the console, or try again after the next update.", what)
}

func (a *app) dbUsers(ctx context.Context, rest []string, o dbFlags, given map[string]bool) error {
	if len(rest) == 0 {
		return usageErr("say what to do: maizehost db users list <db>, create <db> <username>, password <db> <username> or delete <db> <username>.")
	}
	sub, args := rest[0], rest[1:]
	takes := map[string][]string{"list": nil, "ls": nil, "create": {"role", "databases"}, "password": {"yes", "y"}, "delete": {"yes", "y"}, "rm": {"yes", "y"}}
	allowed, known := takes[sub]
	if !known {
		return usageErr("unknown db users command %q: use list, create, password or delete", sub)
	}
	for n := range given {
		if !globalFlags[n] && !contains(allowed, n) {
			return usageErr("maizehost db users %s doesn't take --%s. See maizehost db --help.", sub, n)
		}
	}
	if sub == "list" || sub == "ls" {
		if len(args) != 1 {
			return usageErr("give the database: maizehost db users list <db>")
		}
		return a.dbUsersList(ctx, args[0])
	}
	if len(args) != 2 {
		return usageErr("give the database and the user: maizehost db users %s <db> <username>", sub)
	}
	db, user := strings.TrimSpace(args[0]), strings.TrimSpace(args[1])
	if !dbUserRe.MatchString(user) {
		return usageErr("A username is 1 to 32 lowercase letters, digits or _, not starting with a digit (got %q).", user)
	}
	switch sub {
	case "create":
		return a.dbUserCreate(ctx, db, user, o)
	case "password":
		if !o.yes {
			return usageErr("This makes a new password for %s on %s: apps using the old one fail when they next connect. Run again with --yes to confirm.", user, db)
		}
		return a.dbUserPassword(ctx, db, user)
	default: // delete, rm
		if !o.yes {
			return usageErr("This deletes the user %s from %s: its sign-ins stop within a minute. Run again with --yes to confirm.", user, db)
		}
		return a.dbUserDelete(ctx, db, user)
	}
}

func (a *app) dbUsersList(ctx context.Context, db string) error {
	c, err := a.client()
	if err != nil {
		return err
	}
	raw, _, err := c.Do(ctx, http.MethodGet, api.Path("databases", db, "users"), nil, nil, "")
	if err != nil {
		return a.notYet(ctx, c, db, err, "Database users")
	}
	if a.g.json {
		a.printRaw(raw)
		return nil
	}
	list, err := readAnswer[struct {
		Users []dbUser `json:"users"`
	}](raw)
	if err != nil {
		return err
	}
	t := a.table()
	fmt.Fprintln(t, "USER\tROLE\tDATABASES\tSTATUS\tCREATED")
	for _, u := range list.Users {
		fmt.Fprintf(t, "%s\t%s\t%s\t%s\t%s\n", u.Username, or(str(u.Role), "-"), or(strings.Join(u.Databases, ", "), "all"),
			or(str(u.Status), "-"), or(str(u.CreatedAt), "-"))
	}
	return t.Flush()
}

// roleForAPI is READ_WRITE or READ_ONLY.
func roleForAPI(role string) (string, bool) {
	switch strings.ToLower(strings.ReplaceAll(strings.TrimSpace(role), "_", "-")) {
	case "", "read-write", "readwrite", "rw":
		return "READ_WRITE", true
	case "read-only", "readonly", "ro":
		return "READ_ONLY", true
	}
	return "", false
}

func (a *app) dbUserCreate(ctx context.Context, db, user string, o dbFlags) error {
	role, ok := roleForAPI(o.role)
	if !ok {
		return usageErr("--role is read-write or read-only (the admin user is made with the database).")
	}
	body := map[string]any{"username": user, "role": role}
	if s := strings.TrimSpace(o.databases); s != "" {
		var names []string
		for _, n := range strings.Split(s, ",") {
			if n = strings.TrimSpace(n); n != "" {
				names = append(names, n)
			}
		}
		body["databases"] = names
	}
	c, err := a.client()
	if err != nil {
		return err
	}
	raw, _, err := c.Once().JSON(ctx, http.MethodPost, api.Path("databases", db, "users"), body)
	if err != nil {
		return a.notYet(ctx, c, db, err, "Database users")
	}
	if a.g.json {
		a.printRaw(raw)
		return nil
	}
	u, _ := readAnswer[dbUser](raw)
	a.ok("User %s created on %s (%s)", or(u.Username, user), db, strings.ToLower(strings.ReplaceAll(or(str(u.Role), role), "_", "-")))
	if p := str(u.Password); p != "" {
		fmt.Fprintln(a.stdout, "Password: "+p)
		fmt.Fprintln(a.stdout, "Copy it now: it won't be shown again.")
	}
	return nil
}

func (a *app) dbUserPassword(ctx context.Context, db, user string) error {
	c, err := a.client()
	if err != nil {
		return err
	}
	raw, _, err := c.Once().JSON(ctx, http.MethodPost, api.Path("databases", db, "users", user, "password"), nil)
	if err != nil {
		return a.notYet(ctx, c, db, err, "Database users")
	}
	if a.g.json {
		a.printRaw(raw)
		return nil
	}
	u, _ := readAnswer[dbUser](raw)
	if str(u.Password) == "" {
		return failedErr("internal", "The API didn't give the new password. Try again.")
	}
	a.ok("New password for %s on %s", user, db)
	fmt.Fprintln(a.stdout, *u.Password)
	fmt.Fprintln(a.stdout, "Copy it now: it won't be shown again.")
	return nil
}

func (a *app) dbUserDelete(ctx context.Context, db, user string) error {
	c, err := a.client()
	if err != nil {
		return err
	}
	if _, _, err := c.Do(ctx, http.MethodDelete, api.Path("databases", db, "users", user), nil, nil, ""); err != nil {
		return a.notYet(ctx, c, db, err, "Database users")
	}
	if a.g.json {
		writeJSON(a.stdout, map[string]any{"deleted": true, "database": db, "user": user})
		return nil
	}
	a.ok("Deleted the user %s from %s", user, db)
	return nil
}

// ---------------------------------------------------------------- query

// sqlMax is the longest statement query sends: 100 KB.
const sqlMax = 100 * 1024

type queryAnswer struct {
	Columns   []string            `json:"columns"`
	Rows      [][]json.RawMessage `json:"rows"`
	RowCount  *int                `json:"rowCount"`
	Truncated bool                `json:"truncated"`
	ElapsedMs *int                `json:"elapsedMs"`
	Error     *string             `json:"error"`
}

func (a *app) dbQuery(ctx context.Context, rest []string, o dbFlags, given map[string]bool) error {
	if len(rest) == 0 {
		return usageErr("give the database and the SQL: maizehost db query <db> \"SELECT 1\"")
	}
	db := strings.TrimSpace(rest[0])
	var sql string
	switch {
	case given["file"] && len(rest) > 1:
		return usageErr("give the SQL or --file, not both.")
	case given["file"]:
		b, err := os.ReadFile(o.file)
		if err != nil {
			return usageErr("Couldn't read %s: %s", o.file, plainError(err))
		}
		sql = string(b)
	case len(rest) == 2:
		sql = rest[1]
	default:
		return usageErr("give the SQL as one argument, in quotes: maizehost db query <db> \"SELECT 1\" (or --file FILE)")
	}
	if strings.TrimSpace(sql) == "" {
		return usageErr("the SQL is empty.")
	}
	if len(sql) > sqlMax || !utf8.ValidString(sql) {
		return usageErr("the SQL is text of at most 100 KB.")
	}
	body := map[string]any{"sql": sql, "readOnly": !o.write}
	if d := strings.TrimSpace(o.database); d != "" {
		body["database"] = d
	}
	c, err := a.client()
	if err != nil {
		return err
	}
	raw, _, err := c.JSON(ctx, http.MethodPost, api.Path("databases", db, "query"), body)
	if err != nil {
		return a.notYet(ctx, c, db, err, "SQL queries")
	}
	ans, err := readAnswer[queryAnswer](raw)
	if err != nil {
		return err
	}
	if msg := str(ans.Error); msg != "" {
		return failedErr("query", "%s", msg)
	}
	if a.g.json {
		a.printRaw(raw)
		return nil
	}
	if len(ans.Columns) > 0 {
		t := a.table()
		fmt.Fprintln(t, strings.Join(ans.Columns, "\t"))
		for _, r := range ans.Rows {
			cells := make([]string, len(r))
			for i, v := range r {
				cells[i] = cellText(v)
			}
			fmt.Fprintln(t, strings.Join(cells, "\t"))
		}
		if err := t.Flush(); err != nil {
			return err
		}
	}
	count := len(ans.Rows)
	if ans.RowCount != nil {
		count = *ans.RowCount
	}
	line := fmt.Sprintf("%d %s", count, plural(count, "row", "rows"))
	if ans.Truncated {
		line += fmt.Sprintf(" (only the first %d shown)", len(ans.Rows))
	}
	if ans.ElapsedMs != nil {
		line += fmt.Sprintf(" · %d ms", *ans.ElapsedMs)
	}
	a.progress("%s", line)
	return nil
}

// cellText is a value as text: strings without quotes, null as NULL, tabs and line breaks as spaces.
func cellText(v json.RawMessage) string {
	s := strings.TrimSpace(string(v))
	if s == "null" || s == "" {
		return "NULL"
	}
	var text string
	if json.Unmarshal(v, &text) == nil {
		s = text
	}
	return strings.NewReplacer("\t", " ", "\n", " ", "\r", " ").Replace(s)
}
