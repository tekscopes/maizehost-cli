package manifest

import "testing"

func TestDatabases(t *testing.T) {
	m, ps := parse(t, `function: shop-api
databases:
  shop:
    engine: postgres
    version: 17
    plan: db-small
    disk: 50
    autoGrow: true
    maxDisk: 200
    region: lagos
    allowedIps: [me, 203.0.113.0/24, 198.51.100.7]
  cache-db:
    engine: MySQL
    version: "8.4"
    plan: db-micro
    allowedIps: []
`)
	if ps != nil {
		t.Fatal(ps)
	}
	if len(m.Databases) != 2 {
		t.Fatalf("databases %+v", m.Databases)
	}
	d := m.Databases[0]
	if d.Name != "shop" || d.Line != 3 || d.Engine != "postgres" || d.Version != "17" || d.Plan != "db-small" || d.Disk != 50 ||
		!*d.AutoGrow || *d.MaxDisk != 200 || d.Region != "lagos" || len(d.AllowedIPs) != 3 || d.AllowedIPs[0] != "me" {
		t.Fatalf("shop %+v", d)
	}
	d = m.Databases[1]
	if d.Engine != "mysql" || d.Version != "8.4" || d.Disk != DiskMin || d.AutoGrow != nil || d.MaxDisk != nil || d.AllowedIPs == nil || len(d.AllowedIPs) != 0 {
		t.Fatalf("cache-db %+v", d)
	}

	// allowedIps left out: nil (anywhere). A file of databases only is fine.
	m, ps = parse(t, "databases:\n  shop: { engine: pg, plan: db-small }\n")
	if ps != nil || m.Function != "" || m.Databases[0].AllowedIPs != nil || m.Databases[0].Engine != "postgres" {
		t.Fatalf("%v %+v", ps, m)
	}
}

func TestDatabaseProblems(t *testing.T) {
	cases := map[string]string{
		"databases:\n  Shop: { engine: postgres, plan: db-small }\n":                            "line 2: databases.Shop: a database's name must be 3 to 40 lowercase letters",
		"databases:\n  db: { engine: postgres, plan: db-small }\n":                              "databases.db: a database's name must be 3 to 40",
		"databases:\n  shop: { engine: oracle, plan: db-small }\n":                              "databases.shop.engine must be postgres or mysql",
		"databases:\n  shop: { plan: db-small }\n":                                              "line 2: databases.shop.engine is required",
		"databases:\n  shop: { engine: postgres }\n":                                            "databases.shop.plan is required",
		"databases:\n  shop: { engine: postgres, plan: db-small, disk: 10 }\n":                  "databases.shop.disk must be a number of GB from 20 to 65536",
		"databases:\n  shop: { engine: postgres, plan: db-small, disk: 50, maxDisk: 40 }\n":     "maxDisk (40 GB) can't be less than disk (50 GB)",
		"databases:\n  shop: { engine: postgres, plan: db-small, allowedIps: [2001:db8::1] }\n": "isn't an IPv4 address or range",
		"databases:\n  shop: { engine: postgres, plan: db-small, planCode: x }\n":               "unknown key databases.shop.planCode (in maizehost.yaml it's databases.shop.plan)",
		"databases:\n  shop: { engine: postgres, plan: db-small, password: hunter2 }\n":         "a database's password is never in the file",
		"databases:\n  shop: { engine: postgres, plan: db-small, autoGrow: yes please }\n":      "databases.shop.autoGrow must be true or false",
		"databases: [shop]\n":            "databases must list databases by name",
		"databases:\n  shop: postgres\n": "databases.shop must be the database's settings",
		"databases: {}\n":                "lists no APIs, queues, databases or containers: there's nothing to deploy",
		"databases:\n  shop: { engine: postgres, plan: db-small }\nruntime: nodejs20\n": "line 3: runtime describes a function, but the file has no function",
	}
	for text, want := range cases {
		wantProblem(t, text, want)
	}
}

func TestCheckAllowedIP(t *testing.T) {
	for _, ok := range []string{"me", "ME", "203.0.113.7", "203.0.113.0/24", "0.0.0.0/0"} {
		if msg := CheckAllowedIP(ok); msg != "" {
			t.Errorf("%s: %s", ok, msg)
		}
	}
	for _, bad := range []string{"", "anywhere", "203.0.113.300", "2001:db8::/32", "example.com"} {
		if CheckAllowedIP(bad) == "" {
			t.Errorf("%q passed", bad)
		}
	}
}
