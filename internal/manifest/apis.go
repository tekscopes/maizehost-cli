package manifest

import (
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

// API is one entry of apis:: the API at https://<Slug>.fn.maizehost.com, made if the workspace has none.
//
// Each setting is a nil *Setting when the file leaves it out (the API keeps what it has), and a Setting with a nil
// Value when the file says null (the API's value is cleared).
type API struct {
	Slug      string
	Line      int
	Name      *Setting[string]
	RateLimit *Setting[int]
	CORS      *Setting[CORS]
	IPAllow   *Setting[[]string]
	IPDeny    *Setting[[]string]
	JWT       *Setting[JWT]
	// Routes is the API's whole set of routes, in file order.
	Routes []Route
}

// Setting is an API setting the file gives; Value is nil when it's null.
type Setting[T any] struct {
	Value *T
}

// CORS is the API's CORS settings, in the console's form. A list left out is nil (the API's default).
type CORS struct {
	AllowOrigins     []string  `json:"allowOrigins"`
	AllowMethods     *[]string `json:"allowMethods,omitempty"`
	AllowHeaders     *[]string `json:"allowHeaders,omitempty"`
	ExposeHeaders    *[]string `json:"exposeHeaders,omitempty"`
	AllowCredentials *bool     `json:"allowCredentials,omitempty"`
	MaxAgeSec        *int      `json:"maxAgeSec,omitempty"`
}

// JWT is how the API checks sign-in tokens.
type JWT struct {
	Issuer    string   `json:"issuer"`
	Audiences []string `json:"audiences"`
	JwksURL   string   `json:"jwksUrl"`
}

// Route is one "<METHOD> <path>" of an API. A field the file leaves out has its default: auth none, target live, no
// staging target, no scopes, no rate limit of its own.
type Route struct {
	Method    string // GET, POST, PUT, PATCH, DELETE or ANY
	Path      string // a template: /orders/{id}, /files/{path+}
	Line      int
	Function  string // the function's name; the file's function when the route doesn't name one
	Auth      string // none, key or jwt
	Scopes    []string
	Target    string // "live" or a version number
	Staging   string // "" (none), "live" or a version number
	RateLimit *int
}

// Key is the route's key as the file writes it: "GET /orders/{id}".
func (r Route) Key() string { return r.Method + " " + r.Path }

var (
	apiKeys   = []string{"name", "rateLimit", "cors", "ipAllow", "ipDeny", "jwt", "routes"}
	routeKeys = []string{"function", "auth", "scopes", "target", "staging", "rateLimit"}
	corsKeys  = []string{"allowOrigins", "allowMethods", "allowHeaders", "exposeHeaders", "allowCredentials", "maxAgeSec"}
	jwtKeys   = []string{"issuer", "audiences", "jwksUrl"}

	// Methods are a route's methods; ANY matches what no other route of the path takes.
	Methods     = []string{"GET", "POST", "PUT", "PATCH", "DELETE", "ANY"}
	corsMethods = []string{"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"}

	// Names the API takes that the file writes differently.
	apiHints   = map[string]string{"rateLimitRps": "rateLimit", "slug": "the slug is the key under apis", "status": "an API's status is set in the console"}
	routeHints = map[string]string{"rateLimitRps": "rateLimit", "stagingTarget": "staging", "method": "the method is in the route's key, e.g. \"GET /orders\"", "path": "the path is in the route's key, e.g. \"GET /orders\""}

	slugRe    = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
	literalRe = regexp.MustCompile(`^[A-Za-z0-9._~-]+$`)
	paramRe   = regexp.MustCompile(`^\{([A-Za-z_][A-Za-z0-9_]{0,63})(\+?)\}$`)
	scopeRe   = regexp.MustCompile(`^[\x21-\x7E]{1,100}$`)
	originRe  = regexp.MustCompile(`^(https?)://([^/:?#]+)(?::(\d{1,5}))?$`)
	headerRe  = regexp.MustCompile("^[A-Za-z0-9!#$%&'*+.^_`|~-]+$")
	versionRe = regexp.MustCompile(`^[1-9][0-9]{0,9}$`)

	reservedSlugs = map[string]bool{"www": true, "api": true, "app": true, "admin": true, "console": true, "docs": true,
		"status": true, "mail": true, "fn": true, "staging": true, "test": true, "internal": true, "maizehost": true,
		"domains": true}
)

const (
	apiNameMax = 60
	pathMax    = 200
	maxAgeMax  = 86400
)

// CheckSlug says what's wrong with an API's address (slug), or "" when it's fine.
func CheckSlug(slug string) string {
	switch {
	case len(slug) < 3 || len(slug) > 40:
		return "must be 3 to 40 characters"
	case !slugRe.MatchString(slug):
		return "can only have lowercase letters, digits and hyphens, and must start with a letter"
	case strings.Contains(slug, "--") || strings.HasSuffix(slug, "-"):
		return "can't have two hyphens in a row or end with one"
	case strings.HasPrefix(slug, "staging-"):
		return "can't start with staging- (that's the staging address)"
	case reservedSlugs[slug]:
		return "is reserved: pick another address"
	}
	return ""
}

// CheckPath says what's wrong with a route's path template, or "" when it's fine; shape is the path with its
// parameter names blanked, so /orders/{id} and /orders/{orderId} are seen to be the same route.
func CheckPath(p string) (shape, problem string) {
	switch {
	case p == "":
		return "", "needs a path, e.g. /orders/{id}"
	case utf8.RuneCountInString(p) > pathMax:
		return "", fmt.Sprintf("the path can be %d characters at most", pathMax)
	case !strings.HasPrefix(p, "/"):
		return "", "the path starts with /, e.g. /orders/{id}"
	case p == "/":
		return "/", ""
	}
	segments := strings.Split(p[1:], "/")
	seen := map[string]bool{}
	shapes := make([]string, len(segments))
	for i, seg := range segments {
		if seg == "" {
			return "", "the path can't have empty parts (//) or end with /"
		}
		if m := paramRe.FindStringSubmatch(seg); m != nil {
			name, greedy := m[1], m[2] != ""
			if greedy && i != len(segments)-1 {
				return "", fmt.Sprintf("{%s+} takes the rest of the path, so it can only be the last part", name)
			}
			if seen[name] {
				return "", fmt.Sprintf("{%s} is in the path twice: give each part its own name", name)
			}
			seen[name] = true
			shapes[i] = "{}"
			if greedy {
				shapes[i] = "{+}"
			}
			continue
		}
		if strings.ContainsAny(seg, "{}") {
			return "", fmt.Sprintf("%q isn't a path part we can match: use a whole {name} (letters, digits, _) or plain text", seg)
		}
		if !literalRe.MatchString(seg) {
			return "", fmt.Sprintf("%q has characters a path can't have: use letters, digits and . _ ~ -", seg)
		}
		shapes[i] = seg
	}
	return "/" + strings.Join(shapes, "/"), ""
}

func (p *parser) apis(v *yaml.Node) []API {
	if isNull(v) {
		return nil
	}
	if v.Kind != yaml.MappingNode {
		p.add(v.Line, "apis must list APIs by their address, e.g. apis: { shop: { routes: { \"GET /orders\": {} } } }")
		return nil
	}
	var out []API
	p.pairs(v, "apis.", func(slug string, k, val *yaml.Node) {
		if msg := CheckSlug(slug); msg != "" {
			p.add(k.Line, "apis.%s: the API's address (slug) %s", slug, msg)
			return
		}
		if a, ok := p.api(slug, k, val); ok {
			out = append(out, a)
		}
	})
	return out
}

func (p *parser) api(slug string, k, v *yaml.Node) (API, bool) {
	a := API{Slug: slug, Line: k.Line}
	where := "apis." + slug + "."
	if v.Kind != yaml.MappingNode {
		p.add(lineOf(k, v), "apis.%s must be the API's settings and routes, e.g. { routes: { \"GET /orders\": {} } }", slug)
		return a, false
	}
	before := len(p.problems)
	hasRoutes := false
	p.pairs(v, where, func(key string, kk, val *yaml.Node) {
		switch key {
		case "name":
			a.Name = &Setting[string]{}
			if !isNull(val) {
				if s, ok := p.text(kk, val, where+"name must be text, e.g. Shop API"); ok {
					if utf8.RuneCountInString(s) > apiNameMax {
						p.add(val.Line, "%sname can be %d characters at most", where, apiNameMax)
					}
					a.Name.Value = &s
				}
			}
		case "rateLimit":
			a.RateLimit = &Setting[int]{}
			if !isNull(val) {
				a.RateLimit.Value = p.positiveInt(val, where+"rateLimit must be a whole number of calls a second, e.g. 100")
			}
		case "cors":
			a.CORS = &Setting[CORS]{}
			if !isNull(val) {
				a.CORS.Value = p.cors(where+"cors.", kk, val)
			}
		case "ipAllow", "ipDeny":
			s := &Setting[[]string]{}
			if !isNull(val) {
				s.Value = p.cidrs(where+key, val)
			}
			if key == "ipAllow" {
				a.IPAllow = s
			} else {
				a.IPDeny = s
			}
		case "jwt":
			a.JWT = &Setting[JWT]{}
			if !isNull(val) {
				a.JWT.Value = p.jwt(where+"jwt.", kk, val)
			}
		case "routes":
			hasRoutes = true
			a.Routes = p.routes(where+"routes", kk, val)
		default:
			p.unknownHint(kk, key, where, apiKeys, apiHints)
		}
	})
	if !hasRoutes {
		p.add(k.Line, "%sroutes is required: the API's whole set of routes (routes: {} for none)", where)
	}
	if a.JWT != nil && a.JWT.Value == nil {
		for _, r := range a.Routes {
			if r.Auth == "jwt" {
				p.add(r.Line, "%sroutes.%q: auth: jwt needs the API's jwt settings, and jwt is null here", where, r.Key())
			}
		}
	}
	return a, len(p.problems) == before
}

func (p *parser) routes(where string, k, v *yaml.Node) []Route {
	if isNull(v) || (v.Kind == yaml.MappingNode && len(v.Content) == 0) {
		return []Route{}
	}
	if v.Kind != yaml.MappingNode {
		p.add(lineOf(k, v), "%s must be routes by \"<METHOD> <path>\", e.g. \"GET /orders/{id}\": { auth: key }", where)
		return []Route{}
	}
	routes := []Route{}
	shapes := map[string]int{} // method + shape → line, so /a/{id} and /a/{x} aren't both given
	p.pairs(v, where+".", func(key string, kk, val *yaml.Node) {
		r, ok := p.route(where, key, kk, val)
		if !ok {
			return
		}
		shape, _ := CheckPath(r.Path)
		if first, dup := shapes[r.Method+" "+shape]; dup {
			p.add(kk.Line, "%s.%q is the same route as the one on line %d", where, key, first)
			return
		}
		shapes[r.Method+" "+shape] = kk.Line
		routes = append(routes, r)
	})
	return routes
}

func (p *parser) route(where, key string, k, v *yaml.Node) (Route, bool) {
	r := Route{Line: k.Line, Auth: "none", Target: "live"}
	fields := strings.Fields(key)
	if len(fields) != 2 {
		p.add(k.Line, "%s: %q must be \"<METHOD> <path>\", e.g. \"GET /orders/{id}\"", where, key)
		return r, false
	}
	method := strings.ToUpper(fields[0])
	known := false
	for _, m := range Methods {
		known = known || m == method
	}
	if !known {
		msg := fmt.Sprintf("%s: %q: the method must be one of %s", where, key, strings.Join(Methods, ", "))
		if s := closest(method, Methods); s != "" {
			msg += fmt.Sprintf(" (did you mean %s?)", s)
		}
		p.add(k.Line, "%s", msg)
		return r, false
	}
	if _, problem := CheckPath(fields[1]); problem != "" {
		p.add(k.Line, "%s: %q: %s", where, key, problem)
		return r, false
	}
	r.Method, r.Path = method, fields[1]
	at := fmt.Sprintf("%s.%q.", where, r.Key())
	if isNull(v) {
		return r, true
	}
	if v.Kind != yaml.MappingNode {
		p.add(lineOf(k, v), "%s.%q must be the route's settings, e.g. { auth: key } ({} for the defaults)", where, key)
		return r, false
	}
	before := len(p.problems)
	var scopesLine int
	p.pairs(v, at, func(field string, kk, val *yaml.Node) {
		switch field {
		case "function":
			if s, ok := p.text(kk, val, at+"function must be a function's name, e.g. orders-create"); ok {
				if !nameRe.MatchString(s) {
					p.add(val.Line, "%sfunction must be 1 to 64 letters, digits, - or _", at)
				} else {
					r.Function = s
				}
			}
		case "auth":
			if s, ok := p.text(kk, val, at+"auth must be none, key or jwt"); ok {
				switch strings.ToLower(s) {
				case "none", "key", "jwt":
					r.Auth = strings.ToLower(s)
				default:
					p.add(val.Line, "%sauth must be none, key (an API key) or jwt (a sign-in token)", at)
				}
			}
		case "scopes":
			scopesLine = kk.Line
			r.Scopes = p.list(at+"scopes", val, func(s string) string {
				if !scopeRe.MatchString(s) {
					return "isn't a scope: no spaces, 100 characters at most"
				}
				return ""
			})
		case "target":
			r.Target = p.target(at+"target", val)
		case "staging":
			if !isNull(val) {
				r.Staging = p.target(at+"staging", val)
			}
		case "rateLimit":
			r.RateLimit = p.positiveInt(val, at+"rateLimit must be a whole number of calls a second, e.g. 20")
		default:
			p.unknownHint(kk, field, at, routeKeys, routeHints)
		}
	})
	if len(r.Scopes) > 0 && r.Auth != "jwt" {
		p.add(scopesLine, "%sscopes go with auth: jwt (the scopes a sign-in token must have)", at)
	}
	return r, len(p.problems) == before
}

// target is "live" or a version number, as text.
func (p *parser) target(label string, v *yaml.Node) string {
	if v.Kind == yaml.ScalarNode {
		s := strings.TrimSpace(v.Value)
		if strings.EqualFold(s, "live") {
			return "live"
		}
		if (v.Tag == "!!int" || v.Tag == "!!str") && versionRe.MatchString(s) {
			if n, err := strconv.Atoi(s); err == nil && n > 0 {
				return s
			}
		}
	}
	p.add(v.Line, "%s must be live or a version number, e.g. 3", label)
	return ""
}

func (p *parser) cors(where string, k, v *yaml.Node) *CORS {
	if v.Kind != yaml.MappingNode {
		p.add(lineOf(k, v), "%s must be CORS settings, e.g. { allowOrigins: [https://shop.example] } (null turns CORS off)", strings.TrimSuffix(where, "."))
		return nil
	}
	c := &CORS{}
	var originsLine, credentialsLine int
	p.pairs(v, where, func(key string, kk, val *yaml.Node) {
		switch key {
		case "allowOrigins":
			originsLine = kk.Line
			c.AllowOrigins = p.list(where+key, val, func(s string) string {
				if !origin(s) {
					return "isn't an origin we can allow: use https://host (with a port if needed), http://localhost:port, or *"
				}
				return ""
			})
		case "allowMethods":
			methods := p.list(where+key, val, func(s string) string {
				for _, m := range corsMethods {
					if strings.EqualFold(s, m) {
						return ""
					}
				}
				return "isn't a method CORS can allow: use " + strings.Join(corsMethods, ", ")
			})
			for i := range methods {
				methods[i] = strings.ToUpper(methods[i])
			}
			c.AllowMethods = &methods
		case "allowHeaders", "exposeHeaders":
			star := key == "allowHeaders"
			headers := p.list(where+key, val, func(s string) string {
				if (s == "*" && star) || headerRe.MatchString(s) {
					return ""
				}
				return "isn't a header name"
			})
			if star {
				c.AllowHeaders = &headers
			} else {
				c.ExposeHeaders = &headers
			}
		case "allowCredentials":
			credentialsLine = kk.Line
			if b, ok := p.boolean(val, where+"allowCredentials must be true or false"); ok {
				c.AllowCredentials = &b
			}
		case "maxAgeSec":
			if val.Kind != yaml.ScalarNode || val.Tag != "!!int" {
				p.add(val.Line, "%smaxAgeSec must be a whole number of seconds from 0 to %d", where, maxAgeMax)
				return
			}
			n, err := strconv.Atoi(val.Value)
			if err != nil || n < 0 || n > maxAgeMax {
				p.add(val.Line, "%smaxAgeSec must be a whole number of seconds from 0 to %d", where, maxAgeMax)
				return
			}
			c.MaxAgeSec = &n
		default:
			p.unknownHint(kk, key, where, corsKeys, nil)
		}
	})
	switch {
	case originsLine == 0:
		p.add(k.Line, "%sallowOrigins is required: the origins that may call the API, e.g. [https://shop.example]", where)
	case len(c.AllowOrigins) == 0:
		p.add(originsLine, "%sallowOrigins needs at least one origin, e.g. [https://shop.example]", where)
	case len(c.AllowOrigins) > 1 && contains(c.AllowOrigins, "*"):
		p.add(originsLine, "%sallowOrigins: allow every origin (*) on its own, or list the origins", where)
	case contains(c.AllowOrigins, "*") && c.AllowCredentials != nil && *c.AllowCredentials:
		p.add(credentialsLine, "%sallowCredentials can't be true for every origin (*): list the origins instead", where)
	}
	return c
}

func (p *parser) jwt(where string, k, v *yaml.Node) *JWT {
	if v.Kind != yaml.MappingNode {
		p.add(lineOf(k, v), "%s must be { issuer, audiences, jwksUrl } (null turns sign-in tokens off)", strings.TrimSuffix(where, "."))
		return nil
	}
	j := &JWT{}
	p.pairs(v, where, func(key string, kk, val *yaml.Node) {
		switch key {
		case "issuer":
			if s, ok := p.text(kk, val, where+"issuer must be an https address, e.g. https://login.example.com/"); ok {
				if !strings.HasPrefix(s, "https://") {
					p.add(val.Line, "%sissuer must be an https address, e.g. https://login.example.com/", where)
				}
				j.Issuer = s
			}
		case "audiences":
			j.Audiences = p.list(where+key, val, func(s string) string {
				if utf8.RuneCountInString(s) > 200 {
					return "is too long: 200 characters at most"
				}
				return ""
			})
		case "jwksUrl":
			if s, ok := p.text(kk, val, where+"jwksUrl must be the https address of the issuer's keys"); ok {
				if !strings.HasPrefix(s, "https://") {
					p.add(val.Line, "%sjwksUrl must be the https address of the issuer's keys, e.g. https://login.example.com/.well-known/jwks.json", where)
				}
				j.JwksURL = s
			}
		default:
			p.unknownHint(kk, key, where, jwtKeys, nil)
		}
	})
	for _, need := range []struct {
		key   string
		empty bool
	}{{"issuer", j.Issuer == ""}, {"audiences", len(j.Audiences) == 0}, {"jwksUrl", j.JwksURL == ""}} {
		if need.empty && !p.hasProblemAbout(where+need.key) {
			p.add(k.Line, "%s%s is required", where, need.key)
		}
	}
	return j
}

// cidrs is a list of addresses or ranges, IPv4 or IPv6.
func (p *parser) cidrs(label string, v *yaml.Node) *[]string {
	list := p.list(label, v, func(s string) string {
		if strings.Contains(s, "/") {
			if _, _, err := net.ParseCIDR(s); err == nil {
				return ""
			}
		} else if net.ParseIP(s) != nil {
			return ""
		}
		return "isn't an address or range, e.g. 203.0.113.0/24 or 2001:db8::/32"
	})
	return &list
}

// list is a list of text (one value is a list of one), each checked by check ("" when fine).
func (p *parser) list(label string, v *yaml.Node, check func(string) string) []string {
	var items []*yaml.Node
	switch {
	case v.Kind == yaml.ScalarNode && !isNull(v):
		items = []*yaml.Node{v}
	case v.Kind == yaml.SequenceNode:
		for _, it := range v.Content {
			items = append(items, resolve(it))
		}
	default:
		p.add(v.Line, "%s must be a list, e.g. [a, b]", label)
		return nil
	}
	out := []string{}
	for _, it := range items {
		if it.Kind != yaml.ScalarNode || isNull(it) || strings.TrimSpace(it.Value) == "" {
			p.add(it.Line, "%s entries must be text", label)
			continue
		}
		s := strings.TrimSpace(it.Value)
		if msg := check(s); msg != "" {
			p.add(it.Line, "%s: %q %s", label, s, msg)
			continue
		}
		out = append(out, s)
	}
	return out
}

// routeFunctions gives routes without a function the file's function; with none, each such route is a problem.
func (p *parser) routeFunctions(m *Manifest) {
	for i := range m.APIs {
		for j := range m.APIs[i].Routes {
			r := &m.APIs[i].Routes[j]
			switch {
			case r.Function != "":
			case m.Function != "":
				r.Function = m.Function
			case !p.hasProblemAbout("function"):
				p.add(r.Line, "apis.%s.routes.%q needs function: <name>: the file has no function for it to default to", m.APIs[i].Slug, r.Key())
			}
		}
	}
}

// unknownHint is unknown, with a word for keys the API (or the console) names differently.
func (p *parser) unknownHint(k *yaml.Node, key, where string, known []string, hints map[string]string) {
	if hint, ok := hints[key]; ok {
		if strings.Contains(hint, " ") {
			p.add(k.Line, "unknown key %s%s (%s)", where, key, hint)
		} else {
			p.add(k.Line, "unknown key %s%s (in maizehost.yaml it's %s%s)", where, key, where, hint)
		}
		return
	}
	p.unknown(k, key, where, known)
}

// origin is *, https://host[:port], or http://localhost or 127.0.0.1 with a port: no path, query or trailing slash.
func origin(s string) bool {
	if s == "*" {
		return true
	}
	m := originRe.FindStringSubmatch(s)
	if m == nil {
		return false
	}
	if m[3] != "" {
		if n, err := strconv.Atoi(m[3]); err != nil || n < 1 || n > 65535 {
			return false
		}
	}
	if m[1] == "http" {
		return m[2] == "localhost" || m[2] == "127.0.0.1"
	}
	return strings.Contains(m[2], ".")
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
