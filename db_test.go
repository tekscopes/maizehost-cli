package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os/exec"
	"strings"
	"testing"
)

const (
	shopDB = `{"databaseId":"7b0c","name":"shop","engine":"POSTGRES","engineLabel":"PostgreSQL","version":"17","region":"lagos",` +
		`"planCode":"db-small","plan":{"name":"Small","vcpu":2,"memoryGb":4},"diskGb":20,"autoGrow":true,"maxDiskGb":40,` +
		`"status":"AVAILABLE","host":"shop-x7k2.db.maizehost.com","port":5432,"allowedCidrs":["203.0.113.7"],` +
		`"backupRetentionDays":7,"deletionProtection":true,"createdAt":"2026-12-08T09:00:00Z",` +
		`"connection":{"host":"shop-x7k2.db.maizehost.com","port":5432,"database":"defaultdb","username":"dbadmin","sslmode":"require"},` +
		`"connectionStrings":{"cli":"psql \"host=shop-x7k2.db.maizehost.com port=5432 dbname=defaultdb user=dbadmin sslmode=require\""}}`
	shopMySQL = `{"databaseId":"9d1e","name":"shop","engine":"MYSQL","version":"8.4","status":"AVAILABLE","host":"shop-x7k2.db.maizehost.com","port":3306,` +
		`"allowedCidrs":[],"connection":{"host":"shop-x7k2.db.maizehost.com","port":3306,"database":"defaultdb","username":"dbadmin","sslmode":"require"}}`
	dbQuoteJSON = `{"planMonthlyUsd":30.00,"diskMonthlyUsd":"4.60","monthlyUsd":34.6,"monthly":55360,"currency":"NGN","monthlyTax":4152,` +
		`"chargedNowUsd":27.5,"chargedNow":44000,"nextChargeOn":"2027-01-01","note":"Billed monthly in advance."}`
	dbCreated = `{"databaseId":"7b0c","name":"shop","engine":"POSTGRES","status":"PROVISIONING","host":"shop-x7k2.db.maizehost.com",` +
		`"connection":{"host":"shop-x7k2.db.maizehost.com","port":5432,"database":"defaultdb","username":"dbadmin"},` +
		`"password":"s3cret-Once-9","passwordNote":"Copy this password now."}`
)

func TestDBList(t *testing.T) {
	h := newHarness(t)
	h.handle("GET", "/v1/databases", 200, `{"databases":[`+shopDB+`]}`)
	h.wantExit(h.run("db", "list"), exitOK)
	out := h.stdout.String()
	for _, want := range []string{"NAME", "shop", "PostgreSQL 17", "db-small", "20 GB", "AVAILABLE", "shop-x7k2.db.maizehost.com"} {
		if !strings.Contains(out, want) {
			t.Fatalf("list %q lacks %q", out, want)
		}
	}
	h.handle("GET", "/v1/databases", 200, `{"databases":[]}`)
	h.wantExit(h.run("db", "ls"), exitOK)
	if !strings.Contains(h.stdout.String(), "No databases yet") {
		t.Fatalf("empty %q", h.stdout.String())
	}
	// An API without databases says so in words.
	delete(h.routes, "GET /v1/databases")
	h.wantExit(h.run("db", "list"), exitFailed)
	if !strings.Contains(h.stderr.String(), "doesn't offer databases yet") {
		t.Fatalf("stderr %q", h.stderr.String())
	}
}

func TestDBCreateShowsThePriceAndNeedsYes(t *testing.T) {
	h := newHarness(t)
	h.handle("GET", "/v1/database-quote", 200, dbQuoteJSON)
	h.handle("GET", "/v1/my-ip", 200, `{"ip":"198.51.100.4"}`)
	h.handle("POST", "/v1/databases", 201, dbCreated)

	h.wantExit(h.run("db", "create", "shop", "--engine", "postgres", "--plan", "db-small"), exitUsage)
	out := h.stdout.String()
	for _, want := range []string{"shop: PostgreSQL, db-small, 20 GB · $34.60 a month (plan $30.00 + disk $4.60)", "NGN 55360.00 a month + NGN 4152.00 VAT", "Pay now: $27.50 (NGN 44000.00)", "Next charge on 2027-01-01"} {
		if !strings.Contains(out, want) {
			t.Fatalf("quote %q lacks %q", out, want)
		}
	}
	if !strings.Contains(h.stderr.String(), "Nothing was changed ($34.60 a month, $27.50 now). Run again with --yes to create it.") {
		t.Fatalf("stderr %q", h.stderr.String())
	}
	reqs := h.requests()
	if len(reqs) != 1 || reqs[0].Path != "/v1/database-quote" || reqs[0].RawQuery != "diskGb=20&engine=POSTGRES&planCode=db-small" {
		t.Fatalf("requests %+v", reqs)
	}

	h.reqs = nil
	h.wantExit(h.run("db", "create", "--name", "shop", "--engine", "pg", "--plan", "db-small", "--version", "17", "--disk", "50", "--auto-grow", "--yes"), exitOK)
	reqs = h.requests()
	if len(reqs) != 3 || reqs[1].Path != "/v1/my-ip" || reqs[2].Method != "POST" || reqs[2].Header.Get("Idempotency-Key") == "" {
		t.Fatalf("requests %+v", reqs)
	}
	var body map[string]any
	json.Unmarshal(reqs[2].Body, &body)
	b, _ := json.Marshal(body)
	if string(b) != `{"allowedCidrs":["198.51.100.4"],"autoGrow":true,"diskGb":50,"engine":"POSTGRES","name":"shop","planCode":"db-small","version":"17"}` {
		t.Fatalf("body %s", b)
	}
	out = h.stdout.String()
	if !strings.Contains(out, "✓ Database shop created · PROVISIONING (setting up, up to 15 minutes) · shop-x7k2.db.maizehost.com") ||
		!strings.Contains(out, "Password for dbadmin: s3cret-Once-9") {
		t.Fatalf("stdout %q", out)
	}

	// --allow anywhere sends an empty list and asks nothing about this computer.
	h.reqs = nil
	h.wantExit(h.run("db", "create", "shop", "--engine", "mysql", "--plan", "db-small", "--allow", "anywhere", "--yes", "--json"), exitOK)
	reqs = h.requests()
	if len(reqs) != 2 || !strings.Contains(string(reqs[1].Body), `"allowedCidrs":[]`) || !strings.Contains(string(reqs[1].Body), `"engine":"MYSQL"`) {
		t.Fatalf("requests %+v", reqs)
	}
	if strings.TrimSpace(h.stdout.String()) != dbCreated {
		t.Fatalf("--json prints the answer: %q", h.stdout.String())
	}
}

func TestDBCreateWaitsWhileTheCloudIsSetUp(t *testing.T) {
	h := newHarness(t)
	h.handle("GET", "/v1/database-quote", 200, dbQuoteJSON)
	tries := 0
	keys := map[string]bool{}
	h.routes["POST /v1/databases"] = func(w http.ResponseWriter, r *http.Request) {
		tries++
		keys[r.Header.Get("Idempotency-Key")] = true
		w.Header().Set("Content-Type", "application/json")
		if tries < 3 {
			w.WriteHeader(http.StatusAccepted)
			io.WriteString(w, `{"code":"setting_up","message":"Your cloud is being set up."}`)
			return
		}
		w.WriteHeader(http.StatusCreated)
		io.WriteString(w, dbCreated)
	}
	h.wantExit(h.run("db", "create", "shop", "--engine", "postgres", "--plan", "db-small", "--allow", "203.0.113.0/24", "--yes"), exitOK)
	if tries != 3 || len(keys) != 3 || !strings.Contains(h.stderr.String(), "Setting up your cloud") {
		t.Fatalf("tries %d keys %d stderr %q", tries, len(keys), h.stderr.String())
	}
}

func TestDBCreateRefusals(t *testing.T) {
	h := newHarness(t)
	for args, want := range map[string]string{
		"db create": "give the database a name",
		"db create Shop --engine postgres --plan p":                           "must be 3 to 40 lowercase letters",
		"db create shop --engine oracle --plan p":                             "--engine is postgres or mysql",
		"db create shop --engine postgres":                                    "give a plan",
		"db create shop --engine postgres --plan p --disk 5":                  "--disk is 20 to 65536 GB",
		"db create shop --engine postgres --plan p --allow 2001:db8::1 --yes": "isn't an IPv4 address",
		"db create shop --engine postgres --plan p --user x":                  "doesn't take --user",
		"db frobnicate":          "unknown db command",
		"db show":                "give the database's name or id",
		"db list -- -c x":        "only maizehost db connect takes flags after --",
		"db restore --name copy": "give the snapshot's id",
		"db restore snap-1 --at 2026-12-08T00:00:00Z --name copy": "--at goes with --from",
		"db resize shop":                        "say what to change",
		"db delete shop":                        "A final snapshot is kept",
		"db reset-password shop":                "Run again with --yes",
		"db allow shop":                         "give the database and an address",
		"db users":                              "say what to do",
		"db users create shop Bob":              "A username is 1 to 32",
		"db users create shop bob --role admin": "--role is read-write or read-only",
		"db query shop":                         "give the SQL as one argument",
	} {
		h.handle("GET", "/v1/database-quote", 200, dbQuoteJSON)
		h.handle("GET", "/v1/databases/shop", 200, shopDB)
		code := h.run(strings.Fields(args)...)
		if code != exitUsage || !strings.Contains(h.stderr.String(), want) {
			t.Errorf("%s: exit %d stderr %q, want %q", args, code, h.stderr.String(), want)
		}
	}
}

func TestDBShow(t *testing.T) {
	h := newHarness(t)
	h.handle("GET", "/v1/databases/shop", 200, shopDB)
	h.wantExit(h.run("db", "show", "shop"), exitOK)
	out := h.stdout.String()
	for _, want := range []string{"PostgreSQL 17", "db-small (2 vCPU, 4 GB)", "20 GB, grows by itself up to 40 GB", "dbadmin", "defaultdb",
		"Allowed IPs", "203.0.113.7", "daily, kept 7 days", "Deletion protection  on", "Connect: psql", "maizehost db connect shop"} {
		if !strings.Contains(out, want) {
			t.Fatalf("show %q lacks %q", out, want)
		}
	}
	h.handle("GET", "/v1/databases/shop", 200, shopMySQL)
	h.wantExit(h.run("db", "show", "shop"), exitOK)
	if !strings.Contains(h.stdout.String(), "anywhere") || !strings.Contains(h.stdout.String(), "Any address may try to connect") {
		t.Fatalf("show %q", h.stdout.String())
	}
}

// fakeClient stands in for psql and mysql.
type fakeClient struct {
	path       string
	args, env  []string
	missing    bool
	stdinAfter string
}

func (f *fakeClient) install(h *harness) {
	h.app.lookPath = func(name string) (string, error) {
		if f.missing {
			return "", exec.ErrNotFound
		}
		return "/usr/bin/" + name, nil
	}
	h.app.runClient = func(_ context.Context, path string, args, env []string) error {
		f.path, f.args, f.env = path, args, env
		rest, _ := io.ReadAll(h.app.stdin)
		f.stdinAfter = string(rest)
		return nil
	}
}

func TestDBConnectPostgres(t *testing.T) {
	h := newHarness(t)
	h.handle("GET", "/v1/databases/shop", 200, shopDB)
	f := &fakeClient{}
	f.install(h)
	h.app.stdin = strings.NewReader("pa ss\nSELECT 1;\n")
	h.wantExit(h.run("db", "connect", "shop", "--password-stdin", "--", "-c", "select now()"), exitOK)
	want := []string{"host=shop-x7k2.db.maizehost.com port=5432 dbname=defaultdb user=dbadmin sslmode=require", "-c", "select now()"}
	if f.path != "/usr/bin/psql" || strings.Join(f.args, "|") != strings.Join(want, "|") {
		t.Fatalf("ran %s %q", f.path, f.args)
	}
	if len(f.env) != 1 || f.env[0] != "PGPASSWORD=pa ss" || f.stdinAfter != "SELECT 1;\n" {
		t.Fatalf("env %q, left on stdin %q", f.env, f.stdinAfter)
	}
	if strings.Contains(h.stdout.String()+h.stderr.String(), "pa ss") {
		t.Fatal("the password was printed")
	}

	// No --password-stdin: psql asks for it itself, and nothing is put in its environment. --user and --database win.
	h.app.stdin = strings.NewReader("")
	h.wantExit(h.run("db", "connect", "shop", "--user", "reader", "--database", "orders"), exitOK)
	if len(f.env) != 0 || f.args[0] != "host=shop-x7k2.db.maizehost.com port=5432 dbname=orders user=reader sslmode=require" {
		t.Fatalf("env %q args %q", f.env, f.args)
	}

	f.missing = true
	h.wantExit(h.run("db", "connect", "shop"), exitFailed)
	if !strings.Contains(h.stderr.String(), "psql isn't installed") {
		t.Fatalf("stderr %q", h.stderr.String())
	}
}

func TestDBConnectMySQL(t *testing.T) {
	h := newHarness(t)
	h.handle("GET", "/v1/databases/shop", 200, shopMySQL)
	f := &fakeClient{}
	f.install(h)
	h.app.stdin = strings.NewReader("pw\n")
	h.wantExit(h.run("db", "connect", "shop", "--password-stdin"), exitOK)
	want := "--host=shop-x7k2.db.maizehost.com|--user=dbadmin|--ssl-mode=REQUIRED|--tls-sni-servername=shop-x7k2.db.maizehost.com|--port=3306|--database=defaultdb"
	if f.path != "/usr/bin/mysql" || strings.Join(f.args, "|") != want || len(f.env) != 1 || f.env[0] != "MYSQL_PWD=pw" {
		t.Fatalf("ran %s %q env %q", f.path, f.args, f.env)
	}
	h.app.stdin = strings.NewReader("")
	h.wantExit(h.run("db", "connect", "shop"), exitOK)
	if len(f.env) != 0 || !strings.Contains(strings.Join(f.args, " "), "--password") {
		t.Fatalf("mysql asks for the password itself: %q %q", f.args, f.env)
	}
	h.app.stdin = strings.NewReader("\n")
	h.wantExit(h.run("db", "connect", "shop", "--password-stdin"), exitUsage)
}

func TestDBSnapshotsAndRestore(t *testing.T) {
	h := newHarness(t)
	h.handle("POST", "/v1/databases/shop/snapshots", 201, `{"snapshotId":"snap-1","name":"before launch","kind":"MANUAL","status":"CREATING"}`)
	h.wantExit(h.run("db", "snapshot", "shop", "--name", "before launch"), exitOK)
	reqs := h.requests()
	if string(reqs[0].Body) != `{"name":"before launch"}` || !strings.Contains(h.stdout.String(), "snap-1") {
		t.Fatalf("%s %q", reqs[0].Body, h.stdout.String())
	}

	h.handle("GET", "/v1/databases/shop/snapshots", 200, `{"snapshots":[{"snapshotId":"snap-1","name":"before launch","kind":"MANUAL","status":"AVAILABLE","sizeGb":20,"createdAt":"2026-12-08"}]}`)
	h.wantExit(h.run("db", "snapshots", "shop"), exitOK)
	if !strings.Contains(h.stdout.String(), "snap-1") || !strings.Contains(h.stdout.String(), "20 GB") {
		t.Fatalf("%q", h.stdout.String())
	}
	h.handle("GET", "/v1/database-snapshots", 200, `{"snapshots":[{"snapshotId":"snap-9","database":"old-shop","kind":"FINAL","status":"AVAILABLE"}]}`)
	h.wantExit(h.run("db", "snapshots"), exitOK)
	if !strings.Contains(h.stdout.String(), "old-shop") || !strings.Contains(h.stdout.String(), "FINAL") {
		t.Fatalf("%q", h.stdout.String())
	}

	// From a snapshot: priced when the plan and disk are given; nothing without --yes.
	h.handle("GET", "/v1/database-quote", 200, dbQuoteJSON)
	h.handle("POST", "/v1/database-restores", 201, `{"databaseId":"c1","name":"shop-copy","status":"RESTORING","host":"shop-copy-a1b2.db.maizehost.com"}`)
	h.reqs = nil
	h.wantExit(h.run("db", "restore", "snap-1", "--name", "shop-copy", "--plan", "db-small", "--disk", "20"), exitUsage)
	if len(h.requests()) != 1 {
		t.Fatalf("requests %+v", h.requests())
	}
	h.reqs = nil
	h.wantExit(h.run("db", "restore", "snap-1", "--name", "shop-copy", "--yes"), exitOK)
	reqs = h.requests()
	if len(reqs) != 1 || string(reqs[0].Body) != `{"fromSnapshotId":"snap-1","name":"shop-copy"}` || !strings.Contains(h.stdout.String(), "same admin user and password") {
		t.Fatalf("requests %+v stdout %q", reqs, h.stdout.String())
	}

	// From a database at a time: its id, and the quote at its plan and disk.
	h.handle("GET", "/v1/databases/shop", 200, shopDB)
	h.reqs = nil
	h.wantExit(h.run("db", "restore", "--from", "shop", "--at", "2026-12-08T09:30:00Z", "--name", "shop-copy", "--yes"), exitOK)
	reqs = h.requests()
	if len(reqs) != 3 || reqs[1].RawQuery != "diskGb=20&engine=POSTGRES&planCode=db-small" ||
		string(reqs[2].Body) != `{"fromDatabaseId":"7b0c","name":"shop-copy","pointInTime":"2026-12-08T09:30:00Z"}` {
		t.Fatalf("requests %+v", reqs)
	}
}

func TestDBResize(t *testing.T) {
	h := newHarness(t)
	h.handle("GET", "/v1/databases/shop", 200, shopDB)
	h.handle("GET", "/v1/database-quote", 200, `{"monthlyUsd":60,"chargedNowUsd":12.5,"change":"UP"}`)
	h.handle("PUT", "/v1/databases/shop/size", 200, `{"name":"shop","status":"MODIFYING","applied":true}`)
	h.wantExit(h.run("db", "resize", "shop", "--plan", "db-medium", "--disk", "40"), exitUsage)
	if !strings.Contains(h.stdout.String(), "restarts the database") || !strings.Contains(h.stdout.String(), "(bigger)") {
		t.Fatalf("%q", h.stdout.String())
	}
	h.reqs = nil
	h.wantExit(h.run("db", "resize", "shop", "--plan", "db-medium", "--disk", "40", "--no-auto-grow", "--yes"), exitOK)
	reqs := h.requests()
	if len(reqs) != 3 || reqs[1].RawQuery != "databaseId=7b0c&diskGb=40&engine=POSTGRES&planCode=db-medium" ||
		string(reqs[2].Body) != `{"autoGrow":false,"diskGb":40,"planCode":"db-medium"}` || !strings.Contains(h.stdout.String(), "MODIFYING") {
		t.Fatalf("requests %+v stdout %q", reqs, h.stdout.String())
	}
	h.wantExit(h.run("db", "resize", "shop", "--disk", "10"), exitUsage)
	h.wantExit(h.run("db", "resize", "shop", "--disk", "25", "--yes"), exitOK)
	h.wantExit(h.run("db", "resize", "shop", "--disk", "20", "--plan", "db-x", "--yes"), exitOK)
	h.handle("GET", "/v1/databases/shop", 200, strings.Replace(shopDB, `"diskGb":20`, `"diskGb":100`, 1))
	h.wantExit(h.run("db", "resize", "shop", "--disk", "50", "--yes"), exitUsage)
	if !strings.Contains(h.stderr.String(), "A disk only grows") {
		t.Fatalf("%q", h.stderr.String())
	}
}

func TestDBAllow(t *testing.T) {
	h := newHarness(t)
	h.handle("GET", "/v1/databases/shop", 200, shopDB)
	h.handle("GET", "/v1/my-ip", 200, `{"ip":"198.51.100.4"}`)
	h.handle("PUT", "/v1/databases/shop/allowed-ips", 200, shopDB)
	h.wantExit(h.run("db", "allow", "shop", "me"), exitOK)
	reqs := h.requests()
	if string(reqs[len(reqs)-1].Body) != `{"allowedCidrs":["203.0.113.7","198.51.100.4"]}` {
		t.Fatalf("body %s", reqs[len(reqs)-1].Body)
	}
	h.reqs = nil
	h.wantExit(h.run("db", "allow", "shop", "203.0.113.7/32"), exitOK)
	if len(h.requests()) != 1 || !strings.Contains(h.stdout.String(), "may already connect") {
		t.Fatalf("already there: %+v %q", h.requests(), h.stdout.String())
	}
	h.wantExit(h.run("db", "allow", "shop", "203.0.113.7", "--remove"), exitOK)
	reqs = h.requests()
	if string(reqs[len(reqs)-1].Body) != `{"allowedCidrs":[]}` || !strings.Contains(h.stdout.String(), "any address may now try") {
		t.Fatalf("body %s stdout %q", reqs[len(reqs)-1].Body, h.stdout.String())
	}
	h.wantExit(h.run("db", "allow", "shop", "192.0.2.1", "--remove"), exitFailed)
	h.wantExit(h.run("db", "allow", "shop", "nope"), exitUsage)
}

func TestDBDeleteAndPassword(t *testing.T) {
	h := newHarness(t)
	h.handle("PUT", "/v1/databases/shop/deletion-protection", 200, `{"name":"shop"}`)
	h.handle("DELETE", "/v1/databases/shop", 204, ``)
	h.wantExit(h.run("db", "delete", "shop", "--yes", "--no-final-snapshot"), exitOK)
	// --yes turns deletion protection off first (it's on for every new database), then deletes (8 Dec 2026).
	if reqs := h.requests(); string(reqs[0].Body) != `{"enabled":false}` || reqs[1].RawQuery != "finalSnapshot=false" {
		t.Fatalf("%+v", reqs)
	}
	h.wantExit(h.run("db", "rm", "shop", "-y", "--json"), exitOK)
	if reqs := h.requests(); reqs[3].RawQuery != "finalSnapshot=true" || !strings.Contains(h.stdout.String(), `"finalSnapshot":true`) {
		t.Fatalf("%+v %q", reqs, h.stdout.String())
	}
	h.handle("POST", "/v1/databases/shop/password", 200, `{"name":"shop","password":"n3w-Pass"}`)
	h.wantExit(h.run("db", "reset-password", "shop", "--yes"), exitOK)
	if !strings.Contains(h.stdout.String(), "n3w-Pass") {
		t.Fatalf("%q", h.stdout.String())
	}
}

func TestDBUsersAndQuery(t *testing.T) {
	h := newHarness(t)
	h.handle("GET", "/v1/databases/shop", 200, shopDB)
	// Not on this API yet: the database is there, so the words say the feature isn't.
	h.wantExit(h.run("db", "users", "list", "shop"), exitFailed)
	if !strings.Contains(h.stderr.String(), "Database users aren't available on this API yet") {
		t.Fatalf("%q", h.stderr.String())
	}
	h.wantExit(h.run("db", "query", "shop", "SELECT 1"), exitFailed)
	if !strings.Contains(h.stderr.String(), "SQL queries aren't available on this API yet") {
		t.Fatalf("%q", h.stderr.String())
	}
	// A database that isn't there keeps the API's refusal.
	h.wantExit(h.run("db", "users", "list", "nope"), exitFailed)
	if strings.Contains(h.stderr.String(), "aren't available") {
		t.Fatalf("%q", h.stderr.String())
	}

	h.handle("GET", "/v1/databases/shop/users", 200, `{"users":[{"username":"dbadmin","role":"ADMIN","status":"ACTIVE"},{"username":"reader","role":"READ_ONLY","databases":["defaultdb"],"status":"ACTIVE"}]}`)
	h.wantExit(h.run("db", "users", "list", "shop"), exitOK)
	if !strings.Contains(h.stdout.String(), "READ_ONLY") || !strings.Contains(h.stdout.String(), "reader") {
		t.Fatalf("%q", h.stdout.String())
	}
	h.handle("POST", "/v1/databases/shop/users", 201, `{"username":"reader","role":"READ_ONLY","password":"pw-once"}`)
	h.reqs = nil
	h.wantExit(h.run("db", "users", "create", "shop", "reader", "--role", "read-only", "--databases", "defaultdb, orders"), exitOK)
	if b := string(h.requests()[0].Body); b != `{"databases":["defaultdb","orders"],"role":"READ_ONLY","username":"reader"}` || !strings.Contains(h.stdout.String(), "pw-once") {
		t.Fatalf("%s %q", b, h.stdout.String())
	}
	h.handle("POST", "/v1/databases/shop/users/reader/password", 200, `{"username":"reader","password":"pw-two"}`)
	h.wantExit(h.run("db", "users", "password", "shop", "reader", "--yes"), exitOK)
	h.handle("DELETE", "/v1/databases/shop/users/reader", 204, ``)
	h.wantExit(h.run("db", "users", "delete", "shop", "reader", "--yes"), exitOK)

	h.handle("POST", "/v1/databases/shop/query", 200, `{"columns":["id","name"],"rows":[[1,"Ada"],[2,null]],"rowCount":2,"truncated":false,"elapsedMs":12}`)
	h.reqs = nil
	h.wantExit(h.run("db", "query", "shop", "SELECT id, name FROM people"), exitOK)
	if b := string(h.requests()[0].Body); b != `{"readOnly":true,"sql":"SELECT id, name FROM people"}` {
		t.Fatalf("%s", b)
	}
	if out := h.stdout.String(); !strings.Contains(out, "Ada") || !strings.Contains(out, "NULL") || !strings.Contains(h.stderr.String(), "2 rows · 12 ms") {
		t.Fatalf("%q %q", out, h.stderr.String())
	}
	h.handle("POST", "/v1/databases/shop/query", 200, `{"columns":[],"rows":[],"error":"relation \"people\" doesn't exist"}`)
	h.wantExit(h.run("db", "query", "shop", "DELETE FROM people", "--write", "--json"), exitFailed)
	if !strings.Contains(string(h.requests()[1].Body), `"readOnly":false`) || !strings.Contains(h.stdout.String(), `"code":"query"`) {
		t.Fatalf("%s %q", h.requests()[1].Body, h.stdout.String())
	}
}

const shopDBYAML = `function: shop-api
runtime: nodejs20
handler: index.handler
region: lagos
databases:
  shop:
    engine: postgres
    plan: db-small
    allowedIps: [me]
  shop-logs:
    engine: mysql
    plan: db-micro
    disk: 30
`

func TestDeployCreatesMissingDatabasesWithYes(t *testing.T) {
	h := newHarness(t)
	h.write("maizehost.yaml", shopDBYAML)
	h.write("index.js", "x")
	h.handle("GET", "/v1/databases", 200, `{"databases":[{"name":"shop-logs","planCode":"db-micro","diskGb":30,"status":"AVAILABLE"}]}`)
	h.handle("GET", "/v1/database-quote", 200, dbQuoteJSON)
	h.handle("GET", "/v1/my-ip", 200, `{"ip":"198.51.100.4"}`)
	h.handle("POST", "/v1/databases", 201, dbCreated)
	h.handle("POST", "/v1/functions/shop-api/deploy", 201, `{"deployId":"d-1","function":"shop-api","version":3,"status":"LIVE","url":null,"unchanged":false}`)

	// Without --yes: the price, and nothing changed (not even the function).
	h.wantExit(h.run("deploy"), exitUsage)
	if !strings.Contains(h.stdout.String(), "Database shop: PostgreSQL, db-small, 20 GB (to create) · $34.60 a month") ||
		!strings.Contains(h.stderr.String(), "deploy would create the database shop ($34.60 a month in all). Nothing was changed.") {
		t.Fatalf("stdout %q stderr %q", h.stdout.String(), h.stderr.String())
	}
	for _, r := range h.requests() {
		if r.Method != "GET" {
			t.Fatalf("changed something: %+v", r)
		}
	}

	h.reqs = nil
	h.wantExit(h.run("deploy", "--yes"), exitOK)
	out := h.stdout.String()
	if !strings.Contains(out, "✓ Database shop created") || !strings.Contains(out, "✓ Database shop-logs is there") || !strings.Contains(out, "shop-api version 3 is live") {
		t.Fatalf("stdout %q", out)
	}
	if strings.Contains(out, "s3cret-Once-9") || !strings.Contains(out, "maizehost db reset-password shop --yes") {
		t.Fatalf("deploy never prints the password: %q", out)
	}
	var posted []recorded
	for _, r := range h.requests() {
		if r.Method == "POST" && r.Path == "/v1/databases" {
			posted = append(posted, r)
		}
	}
	if len(posted) != 1 || !strings.Contains(string(posted[0].Body), `"allowedCidrs":["198.51.100.4"]`) || !strings.Contains(string(posted[0].Body), `"region":"lagos"`) {
		t.Fatalf("posted %+v", posted)
	}

	h.wantExit(h.run("deploy", "--yes", "--json", "--only", "databases"), exitOK)
	var res map[string]any
	if err := json.Unmarshal(h.stdout.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	dbs, _ := json.Marshal(res["databases"])
	if !strings.Contains(string(dbs), `"created":true,"host":"shop-x7k2.db.maizehost.com","name":"shop"`) || strings.Contains(h.stdout.String(), "s3cret") || res["function"] != nil {
		t.Fatalf("json %s", h.stdout.String())
	}
}

func TestDeployDatabasesDryRun(t *testing.T) {
	h := newHarness(t)
	h.write("maizehost.yaml", shopDBYAML)
	h.write("index.js", "x")
	h.wantExit(h.run("deploy", "--dry-run"), exitOK)
	if !strings.Contains(h.stdout.String(), "Database shop: PostgreSQL, db-small, 20 GB (created if missing; allowed: me)") ||
		!strings.Contains(h.stdout.String(), "Database shop-logs: MySQL, db-micro, 30 GB (created if missing; any address may connect)") {
		t.Fatalf("%q", h.stdout.String())
	}
	if len(h.requests()) != 0 {
		t.Fatalf("dry run called the API: %+v", h.requests())
	}
	h.wantExit(h.run("deploy", "--dry-run", "--json"), exitOK)
	if !strings.Contains(h.stdout.String(), `"databases":[{"body":{"allowedCidrs":["me"],"diskGb":20,"engine":"POSTGRES","name":"shop","planCode":"db-small","region":"lagos"}`) {
		t.Fatalf("%q", h.stdout.String())
	}
}
