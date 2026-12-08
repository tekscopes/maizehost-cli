package manifest

import (
	"net"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// Database is one entry of databases:: a managed database the workspace should have. maizehost deploy creates the
// ones that are missing (after showing the price; --yes confirms) and never changes or deletes an existing one.
type Database struct {
	Name string
	Line int
	// Engine is "postgres" or "mysql".
	Engine string
	// Version is the engine's major version ("17", "8.4"); "" for the newest.
	Version string
	// Plan is a plan code from maizehost db plans, e.g. db-small.
	Plan string
	// Disk is the disk in GB (20 when the file leaves it out).
	Disk int
	// AutoGrow lets the disk grow by itself, up to MaxDisk (nil: the API's default).
	AutoGrow *bool
	MaxDisk  *int
	// Region is where to create it; "" for the file's region, else the workspace's.
	Region string
	// AllowedIPs are the addresses that may connect: IPv4 addresses, IPv4 ranges, or "me" (the address deploy runs
	// from). nil (left out) and an empty list both mean anywhere.
	AllowedIPs []string
}

// DiskMin and DiskMax are the smallest and largest disk a database can have, in GB.
const (
	DiskMin = 20
	DiskMax = 65536
)

var (
	databaseKeys  = []string{"engine", "version", "plan", "disk", "autoGrow", "maxDisk", "region", "allowedIps"}
	databaseHints = map[string]string{
		"planCode":     "plan",
		"diskGb":       "disk",
		"maxDiskGb":    "maxDisk",
		"allowedCidrs": "allowedIps",
		"name":         "the name is the key under databases",
		"password":     "a database's password is never in the file: it's shown once when it's created",
	}
	databaseNameRe = regexp.MustCompile(`^[a-z][a-z0-9-]{2,39}$`)
)

// CheckDatabaseName says what's wrong with a database's name, or "" when it's fine.
func CheckDatabaseName(name string) string {
	if !databaseNameRe.MatchString(name) {
		return "must be 3 to 40 lowercase letters, digits or -, starting with a letter"
	}
	return ""
}

// DatabaseEngine is "postgres" or "mysql" for the names people use, else "".
func DatabaseEngine(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "postgres", "postgresql", "pg":
		return "postgres"
	case "mysql":
		return "mysql"
	}
	return ""
}

// CheckAllowedIP says what's wrong with an allowed address, or "" when it's fine: an IPv4 address, an IPv4 range, or
// "me".
func CheckAllowedIP(s string) string {
	if strings.EqualFold(s, "me") {
		return ""
	}
	if strings.Contains(s, "/") {
		if ip, _, err := net.ParseCIDR(s); err == nil && ip.To4() != nil {
			return ""
		}
	} else if ip := net.ParseIP(s); ip != nil && ip.To4() != nil {
		return ""
	}
	return "isn't an IPv4 address or range, e.g. 203.0.113.7 or 203.0.113.0/24 (or me)"
}

func (p *parser) databases(v *yaml.Node) []Database {
	if isNull(v) {
		return nil
	}
	if v.Kind != yaml.MappingNode {
		p.add(v.Line, "databases must list databases by name, e.g. databases: { shop: { engine: postgres, plan: db-small } }")
		return nil
	}
	var out []Database
	p.pairs(v, "databases.", func(name string, k, val *yaml.Node) {
		if msg := CheckDatabaseName(name); msg != "" {
			p.add(k.Line, "databases.%s: a database's name %s", name, msg)
			return
		}
		where := "databases." + name + "."
		if val.Kind != yaml.MappingNode {
			p.add(lineOf(k, val), "databases.%s must be the database's settings, e.g. { engine: postgres, plan: db-small, disk: 20 }", name)
			return
		}
		d := Database{Name: name, Line: k.Line, Disk: DiskMin}
		var engineSeen, planSeen bool
		p.pairs(val, where, func(key string, kk, vv *yaml.Node) {
			switch key {
			case "engine":
				engineSeen = true
				if s, ok := p.text(kk, vv, where+"engine must be postgres or mysql"); ok {
					if d.Engine = DatabaseEngine(s); d.Engine == "" {
						p.add(vv.Line, "%sengine must be postgres or mysql", where)
					}
				}
			case "version":
				d.Version, _ = p.text(kk, vv, where+"version must be the engine's version, e.g. \"17\" or \"8.4\"")
			case "plan":
				planSeen = true
				d.Plan, _ = p.text(kk, vv, where+"plan must be a plan code from maizehost db plans, e.g. db-small")
			case "disk":
				if n := p.intIn(vv, DiskMin, DiskMax, where+"disk must be a number of GB from 20 to 65536, e.g. 20"); n != nil {
					d.Disk = *n
				}
			case "autoGrow":
				if b, ok := p.boolean(vv, where+"autoGrow must be true or false"); ok {
					d.AutoGrow = &b
				}
			case "maxDisk":
				d.MaxDisk = p.intIn(vv, DiskMin, DiskMax, where+"maxDisk must be a number of GB from 20 to 65536, e.g. 100")
			case "region":
				d.Region, _ = p.text(kk, vv, where+"region must be a region code from the console's region list")
			case "allowedIps":
				if !isNull(vv) {
					d.AllowedIPs = p.list(where+"allowedIps", vv, CheckAllowedIP)
				}
			default:
				p.unknownHint(kk, key, where, databaseKeys, databaseHints)
			}
		})
		if !engineSeen {
			p.add(k.Line, "%sengine is required: postgres or mysql", where)
		}
		if !planSeen {
			p.add(k.Line, "%splan is required: a plan code from maizehost db plans, e.g. db-small", where)
		}
		if d.MaxDisk != nil && *d.MaxDisk < d.Disk {
			p.add(k.Line, "%smaxDisk (%d GB) can't be less than disk (%d GB)", where, *d.MaxDisk, d.Disk)
		}
		out = append(out, d)
	})
	return out
}
