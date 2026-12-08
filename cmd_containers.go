package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/tekscopes/maizehost-cli/internal/api"
	"github.com/tekscopes/maizehost-cli/internal/manifest"
)

// Containers (8 Dec 2026): apps from a public image, run as one or more copies of a size. Every call goes to /v1/containers… with the access token; a container is named by its name or
// its id. Settings' values are never printed.

const containersUsage = `Usage: maizehost containers list
       maizehost containers sizes [--region R]
       maizehost containers deploy <name> --image IMAGE --port N (--size S | --cpu N --memory MB) [--copies N]
                [--env K=V …] [--env-file .env] [--region R] [--wait] [--yes]
       maizehost containers show <container>
       maizehost containers update <container> [--image IMAGE] [--env K=V …] [--env-file .env] [--unset-env K …] [--wait]
       maizehost containers scale <container> --copies N [--wait]
       maizehost containers restart <container> [--wait]
       maizehost containers logs <container> [--since 1h] [--search TEXT] [--limit N] [--follow]
       maizehost containers delete <container> --yes

Containers run your app from a public image (Docker Hub, GitHub's registry and the like), as one or more copies of
a size. <container> is a container's name or id. maizehost container is the same command.

deploy prints the size and price first and creates nothing without --yes. A container that's already there isn't
deployed again: change it with update. A running container is billed by the hour, for each copy, plus its public
address.

Settings (--env, --env-file) are sent to the container and never printed: show lists their names only. update
adds or changes the settings it's given and keeps the others; --unset-env removes one.

  --image          the image to run, e.g. ghcr.io/acme/web:1.4 or nginx:1.27
  --port           the port the app listens on
  --size           a size code (maizehost containers sizes); or --cpu (CPUs, e.g. 0.5) and --memory (MB)
  --copies         how many copies run side by side: 1 to 20 (deploy's default 1); scale takes 0 to pause it
  --env K=V        a setting; give it again for more
  --env-file FILE  settings from a file of K=V lines (# comments; --env wins over the file)
  --unset-env K    update: remove a setting; give it again for more
  --region         where to create it (default the workspace's)
  --wait           wait until every copy is running (or paused, for 0 copies), or it fails; up to 10 minutes
  --since          logs: a time (2026-12-08T10:00:00Z) or a span back from now: 30s, 15m, 1h, 2d
  --search         logs: only lines with this text
  --follow, -f     logs: keep printing new lines (every 3 seconds) until Ctrl-C
  --yes            confirms deploy and delete`

// ---------------------------------------------------------------- answers

// containerInfo is a container as /v1/containers answers it.
type containerInfo struct {
	ContainerID     string   `json:"containerId"`
	Name            string   `json:"name"`
	Image           *string  `json:"image"`
	Status          *string  `json:"status"`
	Size            *string  `json:"size"`
	CPU             *float64 `json:"cpu"`
	Memory          *int     `json:"memory"`
	Port            *int     `json:"port"`
	DesiredCount    *int     `json:"desiredCount"`
	RunningCount    *int     `json:"runningCount"`
	Region          *string  `json:"region"`
	RegionName      *string  `json:"regionName"`
	URL             *string  `json:"url"`
	EnvironmentKeys []string `json:"environmentKeys"`
	// EnvironmentHash, when the API gives it, is settingsHash of the settings: deploy then skips unchanged ones.
	EnvironmentHash *string `json:"environmentHash"`
	CreatedAt       *string `json:"createdAt"`
	UpdatedAt       *string `json:"updatedAt"`
	// The answer while the workspace's cloud is being set up (202).
	Message *string `json:"message"`
}

func (c containerInfo) where() string { return or(str(c.RegionName), or(str(c.Region), "-")) }

// copiesWords is "2 of 2 running".
func (c containerInfo) copiesWords() string {
	if c.DesiredCount == nil && c.RunningCount == nil {
		return "-"
	}
	return fmt.Sprintf("%s of %s running", or(num(c.RunningCount), "0"), or(num(c.DesiredCount), "?"))
}

// sizeWords is "small (0.25 CPU, 512 MB)".
func (c containerInfo) sizeWords() string {
	s := str(c.Size)
	if c.CPU != nil && c.Memory != nil {
		s = strings.TrimSpace(s + " (" + resourcesWords(*c.CPU, *c.Memory) + ")")
	}
	return or(s, "-")
}

// cpuWords is "0.25 CPU".
func cpuWords(cpu float64) string { return trimFloat(cpu) + " CPU" }

func memoryWords(mb int) string {
	if mb >= 1024 && mb%512 == 0 {
		return trimFloat(float64(mb)/1024) + " GB"
	}
	return strconv.Itoa(mb) + " MB"
}

func resourcesWords(cpu float64, memory int) string {
	return cpuWords(cpu) + ", " + memoryWords(memory)
}

// containerStatusWords says what a container's status means.
func containerStatusWords(status string) string {
	switch strings.ToUpper(status) {
	case "SETTING_UP":
		return "SETTING_UP (your cloud is being set up)"
	case "PROVISIONING":
		return "PROVISIONING (starting, a few minutes)"
	case "UPDATING":
		return "UPDATING (changing over to new copies)"
	case "UNHEALTHY":
		return "UNHEALTHY (copies aren't answering their checks)"
	case "PAUSED":
		return "PAUSED (0 copies)"
	case "STOPPING":
		return "STOPPING"
	case "":
		return "-"
	}
	return status
}

// containerSize is one entry of GET /v1/container-sizes.
type containerSize struct {
	Code       string   `json:"code"`
	Name       *string  `json:"name"`
	CPU        *float64 `json:"cpu"`
	Memory     *int     `json:"memory"`
	HourlyUsd  money    `json:"hourlyUsd"`
	MonthlyUsd money    `json:"monthlyUsd"`
}

// ---------------------------------------------------------------- flags and routing

// multiFlag is a flag that may be given more than once.
type multiFlag []string

func (m *multiFlag) String() string     { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error { *m = append(*m, v); return nil }

type containerFlags struct {
	image, size, region, envFile, since, search string
	port, memory, copies, limit                 int
	cpu                                         float64
	env, unsetEnv                               multiFlag
	yes, wait, follow                           bool
}

// containerCommands are the containers sub-commands and the flags each takes.
var containerCommands = map[string][]string{
	"list": nil, "ls": nil,
	"sizes":   {"region"},
	"deploy":  {"image", "port", "size", "cpu", "memory", "copies", "env", "env-file", "region", "wait", "yes", "y"},
	"create":  {"image", "port", "size", "cpu", "memory", "copies", "env", "env-file", "region", "wait", "yes", "y"},
	"show":    nil,
	"get":     nil,
	"update":  {"image", "env", "env-file", "unset-env", "wait"},
	"scale":   {"copies", "wait"},
	"restart": {"wait"},
	"logs":    {"since", "search", "limit", "follow", "f"},
	"delete":  {"yes", "y"},
	"rm":      {"yes", "y"},
}

func (a *app) cmdContainers(ctx context.Context, args []string) error {
	fs := a.flags("containers")
	var o containerFlags
	for name, p := range map[string]*string{"image": &o.image, "size": &o.size, "region": &o.region,
		"env-file": &o.envFile, "since": &o.since, "search": &o.search} {
		fs.StringVar(p, name, "", "")
	}
	for name, p := range map[string]*int{"port": &o.port, "memory": &o.memory, "copies": &o.copies, "limit": &o.limit} {
		fs.IntVar(p, name, 0, "")
	}
	fs.Float64Var(&o.cpu, "cpu", 0, "")
	fs.Var(&o.env, "env", "")
	fs.Var(&o.unsetEnv, "unset-env", "")
	for name, p := range map[string]*bool{"yes": &o.yes, "y": &o.yes, "wait": &o.wait, "follow": &o.follow, "f": &o.follow} {
		fs.BoolVar(p, name, false, "")
	}
	pos, err := a.parse(fs, args)
	if err != nil {
		return err
	}
	given := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { given[f.Name] = true })
	if len(pos) == 0 {
		return usageErr("say what to do: maizehost containers list, sizes, deploy, show, update, scale, restart, logs or delete. See maizehost containers --help.")
	}
	cmd := pos[0]
	allowed, known := containerCommands[cmd]
	if !known {
		return usageErr("unknown containers command %q. See maizehost containers --help.", cmd)
	}
	for n := range given {
		if !globalFlags[n] && !contains(allowed, n) {
			return usageErr("maizehost containers %s doesn't take --%s. See maizehost containers --help.", cmd, n)
		}
	}
	rest := pos[1:]
	switch cmd {
	case "list", "ls", "sizes":
		if len(rest) > 0 {
			return usageErr("maizehost containers %s takes no arguments (got %q).", cmd, rest[0])
		}
		if cmd == "sizes" {
			return a.containerSizes(ctx, o.region)
		}
		return a.containersList(ctx)
	}
	if len(rest) != 1 || strings.TrimSpace(rest[0]) == "" {
		return usageErr("give the container's name or id: maizehost containers %s <container>", cmd)
	}
	name := strings.TrimSpace(rest[0])
	switch cmd {
	case "deploy", "create":
		return a.containerDeploy(ctx, name, o, given)
	case "show", "get":
		return a.containerShow(ctx, name)
	case "update":
		return a.containerUpdate(ctx, name, o, given)
	case "scale":
		if !given["copies"] {
			return usageErr("give the number of copies: maizehost containers scale %s --copies N", name)
		}
		if o.copies < 0 || o.copies > manifest.CopiesMax {
			return usageErr("--copies is 0 to %d.", manifest.CopiesMax)
		}
		return a.containerPatch(ctx, name, map[string]any{"copies": o.copies}, o.wait,
			fmt.Sprintf("%s: %d %s wanted", name, o.copies, plural(o.copies, "copy", "copies")))
	case "restart":
		return a.containerRestart(ctx, name, o.wait)
	case "logs":
		return a.containerLogs(ctx, name, o)
	default: // delete, rm
		return a.containerDelete(ctx, name, o.yes)
	}
}

// noContainersYet turns the answer from an API without containers into words.
func noContainersYet(err error) error {
	var apiErr *api.Error
	if errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound {
		return failedErr("not_available", "This API doesn't offer containers yet. Use the console, or try again after the next update.")
	}
	return err
}

// ---------------------------------------------------------------- settings

// parseEnvPairs reads K=V settings. The value is never put in an error.
func parseEnvPairs(pairs []string, from string) (map[string]string, error) {
	out := map[string]string{}
	for _, p := range pairs {
		k, v, ok := strings.Cut(p, "=")
		k = strings.TrimSpace(k)
		if !ok || k == "" {
			shown := k
			if !ok {
				shown = "(a setting without =)"
			}
			return nil, usageErr("%s takes NAME=value (got %s).", from, shown)
		}
		if msg := manifest.CheckEnvName(k); msg != "" {
			return nil, usageErr("%s: the name %q %s.", from, k, msg)
		}
		out[k] = v
	}
	return out, nil
}

// readEnvFile reads a .env file: K=V lines, # comments, blank lines, an optional "export ", and values in quotes.
func readEnvFile(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, usageErr("--env-file: couldn't read %s: %s", path, plainError(err))
	}
	defer f.Close()
	out := map[string]string{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	line := 0
	for sc.Scan() {
		line++
		s := strings.TrimSpace(sc.Text())
		if s == "" || strings.HasPrefix(s, "#") {
			continue
		}
		s = strings.TrimPrefix(s, "export ")
		k, v, ok := strings.Cut(s, "=")
		k = strings.TrimSpace(k)
		if !ok || manifest.CheckEnvName(k) != "" {
			return nil, usageErr("--env-file: %s line %d isn't NAME=value.", filepath.Base(path), line)
		}
		v = strings.TrimSpace(v)
		if len(v) >= 2 && (v[0] == '"' && v[len(v)-1] == '"' || v[0] == '\'' && v[len(v)-1] == '\'') {
			v = v[1 : len(v)-1]
		}
		out[k] = v
	}
	if err := sc.Err(); err != nil {
		return nil, usageErr("--env-file: couldn't read %s: %s", path, plainError(err))
	}
	return out, nil
}

// settingsFrom is --env-file then --env (which wins); nil when neither was given.
func (a *app) settingsFrom(o containerFlags) (map[string]string, error) {
	if o.envFile == "" && len(o.env) == 0 {
		return nil, nil
	}
	out := map[string]string{}
	if o.envFile != "" {
		p := o.envFile
		if !filepath.IsAbs(p) {
			if wd, err := a.workDir(); err == nil {
				p = filepath.Join(wd, p)
			}
		}
		fromFile, err := readEnvFile(p)
		if err != nil {
			return nil, err
		}
		for k, v := range fromFile {
			out[k] = v
		}
	}
	pairs, err := parseEnvPairs(o.env, "--env")
	if err != nil {
		return nil, err
	}
	for k, v := range pairs {
		out[k] = v
	}
	return out, nil
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// ---------------------------------------------------------------- list, sizes, show

func (a *app) containersList(ctx context.Context) error {
	c, err := a.client()
	if err != nil {
		return err
	}
	raw, _, err := c.Do(ctx, http.MethodGet, "/containers", nil, nil, "")
	if err != nil {
		return noContainersYet(err)
	}
	if a.g.json {
		a.printRaw(raw)
		return nil
	}
	list, err := readAnswer[struct {
		Containers []containerInfo `json:"containers"`
	}](raw)
	if err != nil {
		return err
	}
	if len(list.Containers) == 0 {
		fmt.Fprintln(a.stdout, "No containers yet. Deploy one with maizehost containers deploy <name> --image <image> --port <port> --size <size>.")
		return nil
	}
	t := a.table()
	fmt.Fprintln(t, "NAME\tSTATUS\tCOPIES\tSIZE\tIMAGE\tREGION")
	for _, x := range list.Containers {
		fmt.Fprintf(t, "%s\t%s\t%s\t%s\t%s\t%s\n", x.Name, or(str(x.Status), "-"), x.copiesWords(), or(str(x.Size), "-"),
			or(str(x.Image), "-"), x.where())
	}
	return t.Flush()
}

// sizesAnswer is GET /container-sizes: prices are for one copy; the public address is billed once per container.
type sizesAnswer struct {
	Sizes                   []containerSize `json:"sizes"`
	Region                  *string         `json:"region"`
	RegionName              *string         `json:"regionName"`
	PublicAddressHourlyUsd  money           `json:"publicAddressHourlyUsd"`
	PublicAddressMonthlyUsd money           `json:"publicAddressMonthlyUsd"`
}

// sizes reads GET /container-sizes.
func (a *app) sizes(ctx context.Context, c *api.Client, region string) (sizesAnswer, []byte, error) {
	var q url.Values
	if region = strings.TrimSpace(region); region != "" {
		q = url.Values{"region": {region}}
	}
	raw, _, err := c.Do(ctx, http.MethodGet, "/container-sizes", q, nil, "")
	if err != nil {
		return sizesAnswer{}, nil, noContainersYet(err)
	}
	ans, err := readAnswer[sizesAnswer](raw)
	return ans, raw, err
}

func (a *app) containerSizes(ctx context.Context, region string) error {
	c, err := a.client()
	if err != nil {
		return err
	}
	ans, raw, err := a.sizes(ctx, c, region)
	if err != nil {
		return err
	}
	list := ans.Sizes
	if a.g.json {
		a.printRaw(raw)
		return nil
	}
	if len(list) == 0 {
		fmt.Fprintln(a.stdout, "No sizes are offered here yet.")
		return nil
	}
	t := a.table()
	fmt.Fprintln(t, "SIZE\tNAME\tCPU\tMEMORY\tPER HOUR\tPER MONTH")
	for _, s := range list {
		cpu, mem := "-", "-"
		if s.CPU != nil {
			cpu = cpuWords(*s.CPU)
		}
		if s.Memory != nil {
			mem = memoryWords(*s.Memory)
		}
		fmt.Fprintf(t, "%s\t%s\t%s\t%s\t%s\t%s\n", s.Code, or(str(s.Name), "-"), cpu, mem, s.HourlyUsd.usd(), s.MonthlyUsd.usd())
	}
	if err := t.Flush(); err != nil {
		return err
	}
	fmt.Fprintln(a.stdout, "\nPrices are for one copy, billed by the hour while it runs.")
	if ans.PublicAddressMonthlyUsd.ok {
		fmt.Fprintf(a.stdout, "Each container's public address adds %s a month (%s an hour).\n", ans.PublicAddressMonthlyUsd.usd(), ans.PublicAddressHourlyUsd.usd())
	}
	return nil
}

func (a *app) getContainer(ctx context.Context, c *api.Client, name string) (containerInfo, []byte, error) {
	raw, _, err := c.Do(ctx, http.MethodGet, api.Path("containers", name), nil, nil, "")
	if err != nil {
		return containerInfo{}, nil, err
	}
	x, err := readAnswer[containerInfo](raw)
	return x, raw, err
}

func (a *app) containerShow(ctx context.Context, name string) error {
	c, err := a.client()
	if err != nil {
		return err
	}
	x, raw, err := a.getContainer(ctx, c, name)
	if err != nil {
		return err
	}
	if a.g.json {
		a.printRaw(raw)
		return nil
	}
	a.printContainer(x, name)
	return nil
}

func (a *app) printContainer(x containerInfo, name string) {
	t := a.table()
	row := func(k, v string) {
		if v != "" {
			fmt.Fprintf(t, "%s\t%s\n", k, v)
		}
	}
	row("Name", or(x.Name, name))
	row("ID", x.ContainerID)
	row("Status", containerStatusWords(str(x.Status)))
	row("Copies", x.copiesWords())
	row("URL", str(x.URL))
	row("Image", str(x.Image))
	row("Size", x.sizeWords())
	row("Port", num(x.Port))
	row("Region", x.where())
	if x.EnvironmentKeys != nil {
		row("Settings", or(strings.Join(x.EnvironmentKeys, ", "), "none"))
	}
	row("Created", str(x.CreatedAt))
	row("Updated", str(x.UpdatedAt))
	t.Flush()
}

// ---------------------------------------------------------------- deploy (priced first)

// pickSize finds the size for --size, or the one with --cpu and --memory.
func pickSize(list []containerSize, code string, cpu float64, memory int) (containerSize, bool) {
	for _, s := range list {
		switch {
		case code != "" && strings.EqualFold(s.Code, code):
			return s, true
		case code == "" && s.CPU != nil && s.Memory != nil && *s.CPU == cpu && *s.Memory == memory:
			return s, true
		}
	}
	return containerSize{}, false
}

// containerPrice prints what a new container costs: the size × the copies, and its public address on its own line.
// It answers the monthly total (ok false when it isn't known).
func (a *app) containerPrice(what string, s containerSize, found bool, copies int, address money) money {
	total := money{}
	if found && s.MonthlyUsd.ok {
		total = money{v: s.MonthlyUsd.v * float64(copies), ok: true}
	}
	copiesMonthly := total
	if total.ok && address.ok {
		total.v += address.v
	}
	if a.g.json {
		return total
	}
	line := what
	if found {
		size := s.Code
		if s.CPU != nil && s.Memory != nil {
			size += " (" + resourcesWords(*s.CPU, *s.Memory) + ")"
		}
		line += " · " + size
	}
	line += fmt.Sprintf(" × %d %s", copies, plural(copies, "copy", "copies"))
	if copiesMonthly.ok {
		line += " · about " + copiesMonthly.usd() + " a month"
		if s.HourlyUsd.ok {
			line += fmt.Sprintf(" (%s an hour a copy, while it runs)", s.HourlyUsd.usd())
		}
	} else {
		line += " · price: see maizehost containers sizes"
	}
	fmt.Fprintln(a.stdout, line)
	if address.ok && address.v > 0 {
		fmt.Fprintf(a.stdout, "  Public address: %s a month\n", address.usd())
		if total.ok {
			fmt.Fprintf(a.stdout, "  Together: about %s a month\n", total.usd())
		}
	}
	return total
}

func (a *app) containerDeploy(ctx context.Context, name string, o containerFlags, given map[string]bool) error {
	if msg := manifest.CheckContainerName(name); msg != "" {
		return usageErr("A container's name %s (got %q).", msg, name)
	}
	image := strings.TrimSpace(o.image)
	switch {
	case image == "":
		return usageErr("give the image: maizehost containers deploy %s --image <image> --port <port> --size <size>", name)
	case !given["port"] || o.port < manifest.PortMin || o.port > manifest.PortMax:
		return usageErr("give the port the app listens on: --port N (1 to 65535).")
	case given["size"] && (given["cpu"] || given["memory"]):
		return usageErr("give --size, or --cpu and --memory, not both.")
	case given["cpu"] != given["memory"]:
		return usageErr("--cpu and --memory go together.")
	case !given["size"] && !given["cpu"]:
		return usageErr("give a size: --size <code> (see maizehost containers sizes), or --cpu and --memory.")
	case given["cpu"] && o.cpu <= 0, given["memory"] && o.memory <= 0:
		return usageErr("--cpu is a number of CPUs (e.g. 0.5) and --memory a number of MB (e.g. 1024).")
	case given["copies"] && (o.copies < 1 || o.copies > manifest.CopiesMax):
		return usageErr("--copies is 1 to %d for a new container.", manifest.CopiesMax)
	}
	env, err := a.settingsFrom(o)
	if err != nil {
		return err
	}
	copies := 1
	if given["copies"] {
		copies = o.copies
	}
	c, err := a.client()
	if err != nil {
		return err
	}
	if x, _, err := a.getContainer(ctx, c, name); err == nil {
		return containerExists(or(x.Name, name), str(x.Image))
	} else if apiErr := (*api.Error)(nil); !errors.As(err, &apiErr) || apiErr.Status != http.StatusNotFound {
		return err
	}
	ans, _, err := a.sizes(ctx, c, o.region)
	if err != nil {
		return err
	}
	list := ans.Sizes
	size, found := pickSize(list, strings.TrimSpace(o.size), o.cpu, o.memory)
	if given["size"] && !found && len(list) > 0 {
		codes := make([]string, len(list))
		for i, s := range list {
			codes[i] = s.Code
		}
		return usageErr("there's no size %q. Pick one of: %s (see maizehost containers sizes).", o.size, strings.Join(codes, ", "))
	}
	monthly := a.containerPrice(name+": "+image, size, found, copies, ans.PublicAddressMonthlyUsd)
	if !o.yes {
		price := ""
		if monthly.ok {
			price = " (about " + monthly.usd() + " a month)"
		}
		return usageErr("Nothing was changed%s. Run again with --yes to deploy it.", price)
	}
	body := map[string]any{"name": name, "image": image, "port": o.port, "copies": copies}
	if given["size"] {
		body["size"] = strings.TrimSpace(o.size)
	} else {
		body["cpu"], body["memory"] = o.cpu, o.memory
	}
	if env != nil {
		body["env"] = env
	}
	if r := strings.TrimSpace(o.region); r != "" {
		body["region"] = r
	}
	a.progress("Deploying container %s…", name)
	raw, err := a.postCreate(ctx, c, "/containers", body)
	if err != nil {
		return createRefusal(err, name)
	}
	x, rerr := readAnswer[containerInfo](raw)
	if o.wait && rerr == nil {
		return a.waitAndPrint(ctx, c, name, "deployed")
	}
	if a.g.json {
		a.printRaw(raw)
		return nil
	}
	if rerr != nil {
		return failedErr("internal", "The API's answer couldn't be read. Check it with maizehost containers show %s.", name)
	}
	a.ok("Container %s deployed · %s", or(x.Name, name), containerStatusWords(str(x.Status)))
	if u := str(x.URL); u != "" {
		fmt.Fprintln(a.stdout, "URL: "+u)
	}
	fmt.Fprintf(a.stdout, "Follow it with maizehost containers show %s (or add --wait next time).\n", name)
	return nil
}

// containerExists is the refusal for a name that's taken: change it instead.
func containerExists(name, image string) error {
	what := ""
	if image != "" {
		what = " (" + image + ")"
	}
	return failedErr("exists", "There's already a container %s%s. Change it with maizehost containers update %s --image <image>, or scale it with maizehost containers scale %s --copies N.",
		name, what, name, name)
}

// createRefusal turns a refused create into words: 409 is a name that's taken; 404 is an API without containers.
func createRefusal(err error, name string) error {
	var apiErr *api.Error
	if errors.As(err, &apiErr) && apiErr.Status == http.StatusConflict {
		return containerExists(name, "")
	}
	return noContainersYet(err)
}

// ---------------------------------------------------------------- update, scale, restart

func (a *app) containerUpdate(ctx context.Context, name string, o containerFlags, given map[string]bool) error {
	body := map[string]any{}
	if given["image"] {
		image := strings.TrimSpace(o.image)
		if image == "" {
			return usageErr("--image needs an image, e.g. ghcr.io/acme/web:1.5")
		}
		body["image"] = image
	}
	env, err := a.settingsFrom(o)
	if err != nil {
		return err
	}
	if env != nil {
		body["env"] = env
	}
	if len(o.unsetEnv) > 0 {
		names := []string{}
		for _, n := range o.unsetEnv {
			for _, s := range strings.Split(n, ",") {
				if s = strings.TrimSpace(s); s == "" {
					continue
				} else if msg := manifest.CheckEnvName(s); msg != "" {
					return usageErr("--unset-env: the name %q %s.", s, msg)
				}
				if _, both := env[s]; both {
					return usageErr("%s is given with --env and --unset-env: pick one.", s)
				}
				names = append(names, s)
			}
		}
		body["unsetEnv"] = names
	}
	if len(body) == 0 {
		return usageErr("say what to change: --image, --env, --env-file or --unset-env. To change the copies: maizehost containers scale %s --copies N.", name)
	}
	what := name + " updated"
	if img, ok := body["image"].(string); ok {
		what += " · " + img
	}
	return a.containerPatch(ctx, name, body, o.wait, what)
}

// containerPatch sends PATCH /containers/{c}: the image, the copies or the settings.
func (a *app) containerPatch(ctx context.Context, name string, body map[string]any, wait bool, what string) error {
	c, err := a.client()
	if err != nil {
		return err
	}
	raw, _, err := c.JSON(ctx, http.MethodPatch, api.Path("containers", name), body)
	if err != nil {
		return err
	}
	if wait {
		return a.waitAndPrint(ctx, c, name, "updated")
	}
	if a.g.json {
		a.printRaw(raw)
		return nil
	}
	x, _ := readAnswer[containerInfo](raw)
	a.ok("%s · %s", what, containerStatusWords(str(x.Status)))
	return nil
}

func (a *app) containerRestart(ctx context.Context, name string, wait bool) error {
	c, err := a.client()
	if err != nil {
		return err
	}
	raw, _, err := c.Once().JSON(ctx, http.MethodPost, api.Path("containers", name, "restart"), nil)
	if err != nil {
		return err
	}
	if wait {
		return a.waitAndPrint(ctx, c, name, "restarted")
	}
	if a.g.json {
		a.printRaw(raw)
		return nil
	}
	x, _ := readAnswer[containerInfo](raw)
	a.ok("Starting fresh copies of %s · %s", or(x.Name, name), containerStatusWords(str(x.Status)))
	return nil
}

// ---------------------------------------------------------------- --wait

// containerWaitEvery and containerWaitTries: --wait looks every 5 seconds, for at most 10 minutes.
const (
	containerWaitEvery = 5 * time.Second
	containerWaitTries = 120
)

// containerFailed is true for a status that won't get to running by itself. --wait keeps waiting through
// PROVISIONING, UPDATING, UNHEALTHY and UNKNOWN.
func containerFailed(status string) bool {
	switch strings.ToUpper(status) {
	case "FAILED", "STOPPED":
		return true
	}
	return false
}

// containerReady is true when the container is running with every copy it wants, or paused when it wants none.
func containerReady(x containerInfo) bool {
	want, have := 0, 0
	if x.DesiredCount != nil {
		want = *x.DesiredCount
	}
	if x.RunningCount != nil {
		have = *x.RunningCount
	}
	if want == 0 && x.DesiredCount != nil {
		return strings.EqualFold(str(x.Status), "PAUSED")
	}
	return strings.EqualFold(str(x.Status), "RUNNING") && have >= want
}

// waitContainer reads the container until it's ready or has failed, for at most 10 minutes.
func (a *app) waitContainer(ctx context.Context, c *api.Client, name string) (containerInfo, []byte, error) {
	last := ""
	for try := 0; ; try++ {
		x, raw, err := a.getContainer(ctx, c, name)
		if err != nil {
			return x, raw, err
		}
		status := str(x.Status)
		if containerReady(x) {
			return x, raw, nil
		}
		if containerFailed(status) {
			return x, raw, failedErr("container_failed", "%s is %s (%s). See why with maizehost containers logs %s.",
				or(x.Name, name), containerStatusWords(status), x.copiesWords(), name)
		}
		if now := status + " " + x.copiesWords(); now != last {
			a.progress("%s: %s, %s", or(x.Name, name), containerStatusWords(status), x.copiesWords())
			last = now
		}
		if try == containerWaitTries {
			return x, raw, failedErr("timeout", "%s isn't running with every copy after 10 minutes (%s, %s). It may still get there: "+
				"check with maizehost containers show %s, and its logs.", or(x.Name, name), containerStatusWords(status), x.copiesWords(), name)
		}
		if err := a.sleep(ctx, containerWaitEvery); err != nil {
			return x, raw, err
		}
	}
}

func (a *app) waitAndPrint(ctx context.Context, c *api.Client, name, done string) error {
	a.progress("Waiting for every copy of %s to run…", name)
	x, raw, err := a.waitContainer(ctx, c, name)
	if err != nil {
		return err
	}
	if a.g.json {
		a.printRaw(raw)
		return nil
	}
	a.ok("%s %s · %s", or(x.Name, name), done, x.copiesWords())
	if u := str(x.URL); u != "" {
		fmt.Fprintln(a.stdout, "URL: "+u)
	}
	return nil
}

// ---------------------------------------------------------------- logs

type containerLogLine struct {
	Time    string `json:"time"`
	Message string `json:"message"`
}

// containerLogsEvery is how often logs --follow looks for new lines.
const containerLogsEvery = 3 * time.Second

func (a *app) containerLogs(ctx context.Context, name string, o containerFlags) error {
	if o.limit < 0 || o.limit > 1000 {
		return usageErr("--limit is 1 to 1000")
	}
	c, err := a.client()
	if err != nil {
		return err
	}
	fetch := func(since string) ([]containerLogLine, []byte, error) {
		q := url.Values{}
		if since != "" {
			q.Set("since", since)
		}
		if s := strings.TrimSpace(o.search); s != "" {
			q.Set("search", s)
		}
		if o.limit > 0 {
			q.Set("limit", strconv.Itoa(o.limit))
		}
		raw, _, err := c.Do(ctx, http.MethodGet, api.Path("containers", name, "logs"), q, nil, "")
		if err != nil {
			return nil, nil, err
		}
		ans, err := readAnswer[struct {
			Lines []containerLogLine `json:"lines"`
		}](raw)
		return ans.Lines, raw, err
	}
	since := strings.TrimSpace(o.since)
	if !o.follow {
		lines, raw, err := fetch(since)
		if err != nil {
			return err
		}
		if a.g.json {
			a.printRaw(raw)
			return nil
		}
		if len(lines) == 0 {
			a.progress("No log lines in that time.")
		}
		for _, l := range lines {
			a.printContainerLog(l)
		}
		return nil
	}
	err = a.followContainerLogs(ctx, since, fetch)
	if errors.Is(err, context.Canceled) || ctx.Err() != nil {
		return nil // Ctrl-C ends a follow
	}
	return err
}

// followContainerLogs prints the lines, then asks again every 3 seconds from the last line's time, printing only the
// lines it hasn't printed (the ones at exactly that time are counted, so a repeat is skipped and a new twin isn't).
func (a *app) followContainerLogs(ctx context.Context, since string, fetch func(string) ([]containerLogLine, []byte, error)) error {
	lastAt := ""
	seenAtLast := map[string]int{}
	for {
		from := since
		if lastAt != "" {
			from = lastAt
		}
		lines, _, err := fetch(from)
		if err != nil {
			var netErr *api.NetworkError
			if errors.As(err, &netErr) && netErr.Canceled {
				return context.Canceled
			}
			return err
		}
		skip := map[string]int{}
		for k, v := range seenAtLast {
			skip[k] = v
		}
		lastT, _ := time.Parse(time.RFC3339Nano, lastAt)
		for _, l := range lines {
			at, perr := time.Parse(time.RFC3339Nano, l.Time)
			if perr == nil && lastAt != "" {
				if at.Before(lastT) {
					continue
				}
				if at.Equal(lastT) && skip[l.Message] > 0 {
					skip[l.Message]--
					continue
				}
			}
			a.printContainerLog(l)
			if perr == nil {
				if lastAt == "" || !at.Equal(lastT) {
					lastAt, lastT = l.Time, at
					seenAtLast = map[string]int{}
				}
				seenAtLast[l.Message]++
			}
		}
		if err := a.sleep(ctx, containerLogsEvery); err != nil {
			return err
		}
	}
}

func (a *app) printContainerLog(l containerLogLine) {
	if a.g.json {
		writeJSON(a.stdout, l)
		return
	}
	fmt.Fprintln(a.stdout, a.paint(a.colorOut, dim, l.Time)+" "+l.Message)
}

// ---------------------------------------------------------------- delete

func (a *app) containerDelete(ctx context.Context, name string, yes bool) error {
	if !yes {
		return usageErr("This deletes the container %s and stops every copy; its address stops answering. Run again with --yes to confirm.", name)
	}
	c, err := a.client()
	if err != nil {
		return err
	}
	if _, _, err := c.Do(ctx, http.MethodDelete, api.Path("containers", name), nil, nil, ""); err != nil {
		return err
	}
	if a.g.json {
		writeJSON(a.stdout, map[string]any{"deleted": true, "container": name})
		return nil
	}
	a.ok("Deleting %s", name)
	return nil
}
