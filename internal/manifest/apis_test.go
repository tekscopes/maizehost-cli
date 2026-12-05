package manifest

import (
	"strings"
	"testing"
)

const shopYAML = `function: orders-read
runtime: nodejs20
apis:
  shop:
    name: Shop API
    rateLimit: 100
    cors: { allowOrigins: [https://shop.example], allowCredentials: false }
    ipAllow: [41.58.0.0/16]
    jwt: { issuer: https://login.example.com/, audiences: [shop], jwksUrl: https://login.example.com/.well-known/jwks.json }
    routes:
      "GET /orders/{id}": { auth: key }
      "POST /orders": { function: orders-create, auth: jwt, scopes: [orders:write] }
      "GET /health": {}
      "GET /v2/orders/{id}": { target: 3, staging: live, rateLimit: 20 }
      GET /files/{path+}:
  admin-api:
    routes: {}
`

func TestAPIsFullExample(t *testing.T) {
	m, ps := parse(t, shopYAML)
	if ps != nil {
		t.Fatal(ps)
	}
	if len(m.APIs) != 2 || m.APIs[0].Slug != "shop" || m.APIs[1].Slug != "admin-api" || m.APIs[0].Line != 4 {
		t.Fatalf("apis %+v", m.APIs)
	}
	a := m.APIs[0]
	if *a.Name.Value != "Shop API" || *a.RateLimit.Value != 100 || strings.Join(*a.IPAllow.Value, ",") != "41.58.0.0/16" || a.IPDeny != nil {
		t.Fatalf("settings %+v", a)
	}
	if c := a.CORS.Value; c == nil || c.AllowOrigins[0] != "https://shop.example" || c.AllowCredentials == nil || *c.AllowCredentials || c.AllowMethods != nil {
		t.Fatalf("cors %+v", a.CORS.Value)
	}
	if j := a.JWT.Value; j.Issuer != "https://login.example.com/" || j.Audiences[0] != "shop" || !strings.HasSuffix(j.JwksURL, "jwks.json") {
		t.Fatalf("jwt %+v", j)
	}
	want := []Route{
		{Method: "GET", Path: "/orders/{id}", Line: 11, Function: "orders-read", Auth: "key", Target: "live"},
		{Method: "POST", Path: "/orders", Line: 12, Function: "orders-create", Auth: "jwt", Scopes: []string{"orders:write"}, Target: "live"},
		{Method: "GET", Path: "/health", Line: 13, Function: "orders-read", Auth: "none", Target: "live"},
		{Method: "GET", Path: "/v2/orders/{id}", Line: 14, Function: "orders-read", Auth: "none", Target: "3", Staging: "live"},
		{Method: "GET", Path: "/files/{path+}", Line: 15, Function: "orders-read", Auth: "none", Target: "live"},
	}
	if len(a.Routes) != len(want) {
		t.Fatalf("routes %+v", a.Routes)
	}
	for i, w := range want {
		r := a.Routes[i]
		if r.Method != w.Method || r.Path != w.Path || r.Line != w.Line || r.Function != w.Function || r.Auth != w.Auth ||
			r.Target != w.Target || r.Staging != w.Staging || strings.Join(r.Scopes, ",") != strings.Join(w.Scopes, ",") {
			t.Fatalf("route %d: %+v, want %+v", i, r, w)
		}
	}
	if *a.Routes[3].RateLimit != 20 || a.Routes[3].Key() != "GET /v2/orders/{id}" {
		t.Fatalf("route 3 %+v", a.Routes[3])
	}
	if b := m.APIs[1]; b.Name != nil || b.CORS != nil || b.Routes == nil || len(b.Routes) != 0 {
		t.Fatalf("admin-api %+v", b)
	}
}

func TestAPIsLeftOutKeepsNullClears(t *testing.T) {
	m, ps := parse(t, "function: f\napis:\n  shop:\n    cors: null\n    jwt: ~\n    rateLimit:\n    ipDeny: []\n    routes: {}\n")
	if ps != nil {
		t.Fatal(ps)
	}
	a := m.APIs[0]
	if a.CORS == nil || a.CORS.Value != nil || a.JWT == nil || a.JWT.Value != nil || a.RateLimit == nil || a.RateLimit.Value != nil {
		t.Fatalf("null should be given with no value: %+v", a)
	}
	if a.IPDeny == nil || a.IPDeny.Value == nil || len(*a.IPDeny.Value) != 0 || a.IPAllow != nil || a.Name != nil {
		t.Fatalf("got %+v", a)
	}
}

func TestAPIsOnlyFile(t *testing.T) {
	m, ps := parse(t, "apis:\n  shop:\n    routes:\n      \"GET /a\": { function: a }\n      \"ANY /b/{rest+}\": { function: b }\n")
	if ps != nil {
		t.Fatal(ps)
	}
	if m.Function != "" || len(m.APIs) != 1 || m.APIs[0].Routes[1].Method != "ANY" || m.APIs[0].Routes[1].Function != "b" {
		t.Fatalf("got %+v", m)
	}
	wantProblem(t, "apis:\n  shop:\n    routes:\n      \"GET /a\": { function: a }\n      \"GET /b\": {}\n",
		`line 5: apis.shop.routes."GET /b" needs function: <name>: the file has no function for it to default to`)
	wantProblem(t, "runtime: nodejs20\napis:\n  shop:\n    routes: {}\n",
		"line 1: runtime describes a function, but the file has no function")
	wantProblem(t, "apis: {}\n", "line 1: apis lists no APIs and the file has no function")
	wantProblem(t, "apis:\n", "apis lists no APIs")
	// With a function, an empty apis is fine.
	if _, ps := parse(t, "function: f\napis: {}\n"); ps != nil {
		t.Fatal(ps)
	}
}

func TestAPIProblems(t *testing.T) {
	bad := map[string]string{
		"apis: [shop]":                                                                                                        "line 2: apis must list APIs by their address",
		"apis:\n  Shop:\n    routes: {}":                                                                                      "line 3: apis.Shop: the API's address (slug) can only have lowercase letters",
		"apis:\n  ab:\n    routes: {}":                                                                                        "the API's address (slug) must be 3 to 40 characters",
		"apis:\n  staging-shop:\n    routes: {}":                                                                              "can't start with staging-",
		"apis:\n  my--shop:\n    routes: {}":                                                                                  "two hyphens in a row",
		"apis:\n  admin:\n    routes: {}":                                                                                     "is reserved",
		"apis:\n  shop: {}":                                                                                                   "line 3: apis.shop.routes is required",
		"apis:\n  shop:\n    rateLimt: 5\n    routes: {}":                                                                     "line 4: unknown key apis.shop.rateLimt (did you mean apis.shop.rateLimit?)",
		"apis:\n  shop:\n    rateLimitRps: 5\n    routes: {}":                                                                 "unknown key apis.shop.rateLimitRps (in maizehost.yaml it's apis.shop.rateLimit)",
		"apis:\n  shop:\n    slug: x\n    routes: {}":                                                                         "(the slug is the key under apis)",
		"apis:\n  shop:\n    rateLimit: fast\n    routes: {}":                                                                 "line 4: apis.shop.rateLimit must be a whole number",
		"apis:\n  shop:\n    name: [a]\n    routes: {}":                                                                       "apis.shop.name must be text",
		"apis:\n  shop:\n    ipAllow: [10.0.0.0/33]\n    routes: {}":                                                          `apis.shop.ipAllow: "10.0.0.0/33" isn't an address or range`,
		"apis:\n  shop:\n    ipDeny: { a: b }\n    routes: {}":                                                                "apis.shop.ipDeny must be a list",
		"apis:\n  shop:\n    routes: [a]":                                                                                     "line 4: apis.shop.routes must be routes by",
		"apis:\n  shop:\n    routes:\n      GET: {}":                                                                          `line 5: apis.shop.routes: "GET" must be "<METHOD> <path>"`,
		"apis:\n  shop:\n    routes:\n      GTE /a: {}":                                                                       `"GTE /a": the method must be one of GET, POST, PUT, PATCH, DELETE, ANY (did you mean GET?)`,
		"apis:\n  shop:\n    routes:\n      FETCH /a: {}":                                                                     "the method must be one of",
		"apis:\n  shop:\n    routes:\n      GET a: {}":                                                                        "the path starts with /",
		"apis:\n  shop:\n    routes:\n      GET /a//b: {}":                                                                    "empty parts",
		"apis:\n  shop:\n    routes:\n      GET /a/: {}":                                                                      "empty parts",
		"apis:\n  shop:\n    routes:\n      GET /{p+}/x: {}":                                                                  "{p+} takes the rest of the path, so it can only be the last part",
		"apis:\n  shop:\n    routes:\n      GET /a{id}: {}":                                                                   `"a{id}" isn't a path part we can match`,
		"apis:\n  shop:\n    routes:\n      GET /{id}/{id}: {}":                                                               "{id} is in the path twice",
		"apis:\n  shop:\n    routes:\n      GET /a b: {}":                                                                     `must be "<METHOD> <path>"`,
		"apis:\n  shop:\n    routes:\n      GET /a?x: {}":                                                                     "has characters a path can't have",
		"apis:\n  shop:\n    routes:\n      GET /a: { auth: open }":                                                           `line 5: apis.shop.routes."GET /a".auth must be none, key (an API key) or jwt`,
		"apis:\n  shop:\n    routes:\n      GET /a: { target: latest }":                                                       `apis.shop.routes."GET /a".target must be live or a version number`,
		"apis:\n  shop:\n    routes:\n      GET /a: { target: 0 }":                                                            "target must be live or a version number",
		"apis:\n  shop:\n    routes:\n      GET /a: { target: 1.5 }":                                                          "target must be live or a version number",
		"apis:\n  shop:\n    routes:\n      GET /a: { staging: soon }":                                                        "staging must be live or a version number",
		"apis:\n  shop:\n    routes:\n      GET /a: { rateLimit: 0 }":                                                         "rateLimit must be a whole number",
		"apis:\n  shop:\n    routes:\n      GET /a: { stagingTarget: 2 }":                                                     `unknown key apis.shop.routes."GET /a".stagingTarget (in maizehost.yaml it's apis.shop.routes."GET /a".staging)`,
		"apis:\n  shop:\n    routes:\n      GET /a: { auht: key }":                                                            `unknown key apis.shop.routes."GET /a".auht (did you mean apis.shop.routes."GET /a".auth?)`,
		"apis:\n  shop:\n    routes:\n      GET /a: { method: GET }":                                                          "(the method is in the route's key",
		"apis:\n  shop:\n    routes:\n      GET /a: { scopes: [a] }":                                                          "scopes go with auth: jwt",
		"apis:\n  shop:\n    routes:\n      GET /a: { auth: jwt, scopes: [a b] }":                                             `"a b" isn't a scope`,
		"apis:\n  shop:\n    routes:\n      GET /a: { function: \"no way\" }":                                                 "function must be 1 to 64",
		"apis:\n  shop:\n    routes:\n      GET /a: key":                                                                      `apis.shop.routes."GET /a" must be the route's settings`,
		"apis:\n  shop:\n    routes:\n      GET /a/{id}: {}\n      get /a/{x}: {}":                                            `line 6: apis.shop.routes."get /a/{x}" is the same route as the one on line 5`,
		"apis:\n  shop:\n    routes:\n      GET /a: {}\n      GET /a: {}":                                                     "line 6: apis.shop.routes.GET /a is given twice (first on line 5)",
		"apis:\n  shop:\n    jwt: null\n    routes:\n      GET /a: { auth: jwt }":                                             "auth: jwt needs the API's jwt settings, and jwt is null here",
		"apis:\n  shop:\n    cors: { allowOrigins: [] }\n    routes: {}":                                                      "line 4: apis.shop.cors.allowOrigins needs at least one origin",
		"apis:\n  shop:\n    cors: { allowCredentials: true }\n    routes: {}":                                                "apis.shop.cors.allowOrigins is required",
		"apis:\n  shop:\n    cors: { allowOrigins: [http://shop.example] }\n    routes: {}":                                   "isn't an origin we can allow",
		"apis:\n  shop:\n    cors: { allowOrigins: [https://shop.example/] }\n    routes: {}":                                 "isn't an origin we can allow",
		"apis:\n  shop:\n    cors: { allowOrigins: [\"*\", https://a.example] }\n    routes: {}":                              "allow every origin (*) on its own",
		"apis:\n  shop:\n    cors: { allowOrigins: \"*\", allowCredentials: true }\n    routes: {}":                           "allowCredentials can't be true for every origin",
		"apis:\n  shop:\n    cors: { allowOrigins: [https://a.example], allowMethods: [TRACE] }\n    routes: {}":              `"TRACE" isn't a method CORS can allow`,
		"apis:\n  shop:\n    cors: { allowOrigins: [https://a.example], maxAgeSec: 99999 }\n    routes: {}":                   "maxAgeSec must be a whole number of seconds from 0 to 86400",
		"apis:\n  shop:\n    cors: { allowOrigins: [https://a.example], origins: [x] }\n    routes: {}":                       "unknown key apis.shop.cors.origins",
		"apis:\n  shop:\n    cors: yes\n    routes: {}":                                                                       "apis.shop.cors must be CORS settings",
		"apis:\n  shop:\n    jwt: { issuer: http://a.example, audiences: [x], jwksUrl: https://a.example/k }\n    routes: {}": "apis.shop.jwt.issuer must be an https address",
		"apis:\n  shop:\n    jwt: { issuer: https://a.example }\n    routes: {}":                                              "apis.shop.jwt.audiences is required",
		"apis:\n  shop:\n    jwt: { issuer: https://a.example, audiences: [x], jwksUri: y }\n    routes: {}":                  "unknown key apis.shop.jwt.jwksUri (did you mean apis.shop.jwt.jwksUrl?)",
	}
	for text, want := range bad {
		wantProblem(t, "function: x\n"+text+"\n", want)
	}
}

func TestAPIsGoodValues(t *testing.T) {
	m, ps := parse(t, `function: x
apis:
  shop-2:
    ipAllow: 10.0.0.1
    ipDeny: ["2001:db8::/32", 192.168.0.0/16]
    cors:
      allowOrigins: "*"
      allowMethods: [get, POST]
      allowHeaders: []
      exposeHeaders: [X-Request-Id]
      maxAgeSec: 0
    routes:
      "GET /": {}
      "DELETE /items/{id}": { target: "12", staging: 11 }
`)
	if ps != nil {
		t.Fatal(ps)
	}
	a := m.APIs[0]
	if strings.Join(*a.IPAllow.Value, ",") != "10.0.0.1" || len(*a.IPDeny.Value) != 2 {
		t.Fatalf("ips %+v %+v", a.IPAllow.Value, a.IPDeny.Value)
	}
	c := a.CORS.Value
	if c.AllowOrigins[0] != "*" || strings.Join(*c.AllowMethods, ",") != "GET,POST" || c.AllowHeaders == nil || len(*c.AllowHeaders) != 0 || *c.MaxAgeSec != 0 {
		t.Fatalf("cors %+v", c)
	}
	if r := a.Routes[1]; r.Target != "12" || r.Staging != "11" || a.Routes[0].Path != "/" {
		t.Fatalf("routes %+v", a.Routes)
	}
}

func TestCheckPathShapes(t *testing.T) {
	for in, want := range map[string]string{"/": "/", "/orders/{id}": "/orders/{}", "/files/{path+}": "/files/{+}", "/a.b/c_d~e-f": "/a.b/c_d~e-f"} {
		if shape, problem := CheckPath(in); problem != "" || shape != want {
			t.Errorf("CheckPath(%q) = %q, %q", in, shape, problem)
		}
	}
	if _, problem := CheckPath("/" + strings.Repeat("a", 200)); !strings.Contains(problem, "200 characters") {
		t.Fatalf("got %q", problem)
	}
	if CheckSlug("shop") != "" || CheckSlug("a-b-c") != "" || CheckSlug("shop-") == "" || CheckSlug("1shop") == "" || CheckSlug(strings.Repeat("a", 41)) == "" {
		t.Fatal("slug rules")
	}
}
