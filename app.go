package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/tekscopes/maizehost-cli/internal/api"
	"github.com/tekscopes/maizehost-cli/internal/manifest"
)

const (
	exitOK     = 0
	exitFailed = 1 // refused or failed
	exitUsage  = 2 // usage or config error
)

// multipartMax is the largest zip sent in one step with the deploy; larger ones go through an upload link.
const multipartMax = 5 * 1024 * 1024

// app is one run of the CLI. Everything it touches outside itself is a field, so tests can stand in for it.
type app struct {
	stdout, stderr io.Writer
	stdin          io.Reader
	getenv         func(string) string
	lookupEnvFn    func(string) (string, bool) // containers' secrets in deploy; nil: getenv, where empty is unset
	configDir      func() (string, error)      // the user config dir; credentials live in <dir>/maizehost/
	workDir        func() (string, error)
	httpClient     *http.Client
	sleep          func(ctx context.Context, d time.Duration) error
	git            func(ctx context.Context, dir string, args ...string) (string, error)
	colorOut       bool
	colorErr       bool
	multipartMax   int64
	pollEvery      time.Duration
	// The newer-version notice (update.go): where the latest release is read from ("" switches the check off),
	// the clock, and whether standard error is a terminal.
	latestURL string
	now       func() time.Time
	stderrTTY bool
	// db connect (8 Dec 2026): how the database client (psql, mysql) is found and run; nil for the real ones.
	lookPath  func(string) (string, error)
	runClient func(ctx context.Context, path string, args, env []string) error

	g globals
}

// globals are the flags every command takes.
type globals struct {
	json    bool
	noColor bool
	api     string
	token   string
}

func newApp() *app {
	color := os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "dumb"
	return &app{
		stdout:       os.Stdout,
		stderr:       os.Stderr,
		stdin:        os.Stdin,
		getenv:       os.Getenv,
		lookupEnvFn:  os.LookupEnv,
		configDir:    os.UserConfigDir,
		workDir:      os.Getwd,
		httpClient:   &http.Client{Timeout: 10 * time.Minute},
		sleep:        sleepCtx,
		git:          runGit,
		colorOut:     color && isTerminal(os.Stdout),
		colorErr:     color && isTerminal(os.Stderr),
		multipartMax: multipartMax,
		pollEvery:    2 * time.Second,
		latestURL:    latestReleaseURL,
		now:          time.Now,
		stderrTTY:    isTerminal(os.Stderr),
	}
}

func isTerminal(f *os.File) bool {
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func runGit(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// ---------------------------------------------------------------- errors

// cliError is a refusal of the CLI's own: exit says how it ends, code is its name in --json.
type cliError struct {
	exit int
	code string
	msg  string
}

func (e *cliError) Error() string { return e.msg }

func usageErr(format string, args ...any) error {
	return &cliError{exit: exitUsage, code: "usage", msg: fmt.Sprintf(format, args...)}
}

func configErr(format string, args ...any) error {
	return &cliError{exit: exitUsage, code: "invalid_config", msg: fmt.Sprintf(format, args...)}
}

func failedErr(code, format string, args ...any) error {
	return &cliError{exit: exitFailed, code: code, msg: fmt.Sprintf(format, args...)}
}

var errHelp = errors.New("help")

// fail prints err as "✗ <message>" on stderr (with --json: {"error":{…}} on stdout, so stdout always holds exactly
// one JSON answer) and answers the exit code.
func (a *app) fail(err error) int {
	exit, code, deployID := exitFailed, "failed", ""
	var messages []string
	// An API that deploy couldn't apply: its message is named after it, and --json says which were applied.
	var applyErr *applyError
	prefix, extra := "", map[string]any{}
	if errors.As(err, &applyErr) {
		prefix = applyErr.label() + " " + applyErr.slug + ": "
		applied := applyErr.applied
		if applied == nil {
			applied = []string{}
		}
		extra[strings.ToLower(applyErr.label())], extra["applied"] = applyErr.slug, applied
		if applyErr.deployed != nil {
			extra["deployed"] = applyErr.deployed
		}
		err = applyErr.err
	}
	var apiErr *api.Error
	var netErr *api.NetworkError
	var problems manifest.Problems
	var cliErr *cliError
	switch {
	case errors.As(err, &apiErr):
		code, deployID = apiErr.Code, apiErr.DeployID
		messages = []string{apiErr.Message}
	case errors.As(err, &netErr):
		code = "network"
		messages = []string{netErr.Message}
	case errors.As(err, &problems):
		exit, code = exitUsage, "invalid_config"
		for _, p := range problems {
			messages = append(messages, p.Error())
		}
	case errors.As(err, &cliErr):
		exit, code = cliErr.exit, cliErr.code
		messages = []string{cliErr.msg}
	default:
		messages = []string{err.Error()}
	}
	for i := range messages {
		messages[i] = a.scrub(prefix + messages[i])
	}
	if a.g.json {
		body := map[string]any{"code": code, "message": strings.Join(messages, "\n")}
		if deployID != "" {
			body["deployId"] = deployID
		}
		for k, v := range extra {
			body[k] = v
		}
		writeJSON(a.stdout, map[string]any{"error": body})
		return exit
	}
	for _, m := range messages {
		fmt.Fprintln(a.stderr, a.paint(a.colorErr, red, "✗ ")+m)
	}
	if deployID != "" {
		fmt.Fprintln(a.stderr, a.paint(a.colorErr, dim, "  deploy "+deployID+" (the live version didn't change)"))
	}
	if applyErr != nil {
		what := "API"
		if applyErr.queue {
			what = "queue"
		}
		note := "  No " + what + " was applied."
		if len(applyErr.applied) > 0 {
			note = "  Applied before it: " + strings.Join(applyErr.applied, ", ") + "."
		}
		after := " The APIs after it weren't tried."
		if applyErr.queue {
			after = " The queues after it, the function and the APIs weren't tried."
		}
		if applyErr.container {
			note = "  No container was changed."
			if len(applyErr.applied) > 0 {
				note = "  Changed before it: " + strings.Join(applyErr.applied, ", ") + "."
			}
			after = " The containers after it, the queues, the function and the APIs weren't tried."
		}
		if applyErr.database {
			note = "  No database was created."
			if len(applyErr.applied) > 0 {
				note = "  Created before it: " + strings.Join(applyErr.applied, ", ") + "."
			}
			after = " The databases after it, the queues, the function and the APIs weren't tried."
		}
		fmt.Fprintln(a.stderr, a.paint(a.colorErr, dim, note+after))
	}
	return exit
}

// scrub takes the token out of anything about to be printed, whatever put it there.
func (a *app) scrub(s string) string {
	for _, t := range []string{a.g.token, a.getenv("MAIZEHOST_TOKEN"), a.storedToken()} {
		if len(t) >= 8 {
			s = strings.ReplaceAll(s, t, "mzh_…")
		}
	}
	return s
}

// ---------------------------------------------------------------- output

const (
	green = "32"
	red   = "31"
	dim   = "2"
	bold  = "1"
)

func (a *app) paint(on bool, code, s string) string {
	if !on || a.g.noColor {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

// ok prints "✓ <message>" on stdout.
func (a *app) ok(format string, args ...any) {
	fmt.Fprintln(a.stdout, a.paint(a.colorOut, green, "✓ ")+fmt.Sprintf(format, args...))
}

// progress prints a step on stderr, so stdout carries only the result.
func (a *app) progress(format string, args ...any) {
	fmt.Fprintln(a.stderr, a.paint(a.colorErr, dim, fmt.Sprintf(format, args...)))
}

func writeJSON(w io.Writer, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		b = []byte(`{}`)
	}
	w.Write(append(b, '\n'))
}

// printRaw prints the API's answer as it came.
func (a *app) printRaw(raw []byte) {
	s := strings.TrimSpace(string(raw))
	if s == "" {
		s = "{}"
	}
	fmt.Fprintln(a.stdout, s)
}

// ---------------------------------------------------------------- flags

func (a *app) flags(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.BoolVar(&a.g.json, "json", a.g.json, "machine output")
	fs.BoolVar(&a.g.noColor, "no-color", a.g.noColor, "no colours")
	fs.StringVar(&a.g.api, "api", a.g.api, "API address")
	fs.StringVar(&a.g.token, "token", a.g.token, "access token")
	return fs
}

// parse reads flags anywhere among the arguments ("logs orders -f" and "logs -f orders" alike) and answers the rest.
func (a *app) parse(fs *flag.FlagSet, args []string) ([]string, error) {
	var tail []string
	for i, s := range args {
		if s == "--" {
			tail = append(tail, args[i+1:]...)
			args = args[:i]
			break
		}
	}
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil, errHelp
			}
			return nil, usageErr("%s. See maizehost %s --help.", flagMessage(err), fs.Name())
		}
		rest := fs.Args()
		if len(rest) == 0 {
			break
		}
		pos = append(pos, rest[0])
		args = rest[1:]
	}
	return append(pos, tail...), nil
}

func flagMessage(err error) string {
	msg := err.Error()
	switch {
	case strings.HasPrefix(msg, "flag provided but not defined: "):
		return "unknown flag " + strings.TrimPrefix(msg, "flag provided but not defined: ")
	case strings.HasPrefix(msg, "flag needs an argument: "):
		return strings.TrimPrefix(msg, "flag needs an argument: ") + " needs a value"
	case strings.HasPrefix(msg, "invalid value "):
		if i := strings.Index(msg, " for flag "); i > 0 {
			rest := msg[i+len(" for flag "):]
			if j := strings.Index(rest, ":"); j > 0 {
				rest = rest[:j]
			}
			return rest + " has an invalid value " + msg[len("invalid value "):i]
		}
	}
	return msg
}

// ---------------------------------------------------------------- auth and API

type credentials struct {
	Token string `json:"token"`
	API   string `json:"api,omitempty"`
}

func (a *app) credentialsPath() (string, error) {
	dir, err := a.configDir()
	if err != nil || dir == "" {
		return "", configErr("Couldn't find your user config folder to keep the login in. Use MAIZEHOST_TOKEN instead.")
	}
	return filepath.Join(dir, "maizehost", "credentials.json"), nil
}

func (a *app) readCredentials() credentials {
	var c credentials
	p, err := a.credentialsPath()
	if err != nil {
		return c
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return c
	}
	_ = json.Unmarshal(b, &c)
	return c
}

func (a *app) storedToken() string { return a.readCredentials().Token }

// token is --token, else MAIZEHOST_TOKEN, else the stored login.
func (a *app) token() (string, error) {
	if t := strings.TrimSpace(a.g.token); t != "" {
		return t, nil
	}
	if t := strings.TrimSpace(a.getenv("MAIZEHOST_TOKEN")); t != "" {
		return t, nil
	}
	if t := strings.TrimSpace(a.storedToken()); t != "" {
		return t, nil
	}
	return "", configErr("Not logged in. Run maizehost login --token mzh_…, or set MAIZEHOST_TOKEN.")
}

// apiBase is --api, else MAIZEHOST_API, else the address stored with the login, else the default.
func (a *app) apiBase() (string, error) {
	base := strings.TrimSpace(a.g.api)
	if base == "" {
		base = strings.TrimSpace(a.getenv("MAIZEHOST_API"))
	}
	if base == "" {
		base = strings.TrimSpace(a.readCredentials().API)
	}
	if base == "" {
		base = api.DefaultBase
	}
	if !strings.HasPrefix(base, "https://") && !strings.HasPrefix(base, "http://") {
		return "", configErr("The API address must start with https://, e.g. %s.", api.DefaultBase)
	}
	return strings.TrimRight(base, "/"), nil
}

func (a *app) source() string {
	switch strings.ToLower(strings.TrimSpace(a.getenv("CI"))) {
	case "true", "1":
		return "ci"
	}
	return "cli"
}

// client is an API client with the token; token is checked here so a missing login is a config error.
func (a *app) client() (*api.Client, error) {
	base, err := a.apiBase()
	if err != nil {
		return nil, err
	}
	token, err := a.token()
	if err != nil {
		return nil, err
	}
	return a.clientWith(base, token), nil
}

func (a *app) clientWith(base, token string) *api.Client {
	return &api.Client{
		Base:      base,
		Token:     token,
		Source:    a.source(),
		UserAgent: "maizehost-cli/" + version,
		HTTP:      a.httpClient,
	}
}

// ---------------------------------------------------------------- router

type command struct {
	name    string
	summary string
	usage   string
	run     func(a *app, ctx context.Context, args []string) error
}

var commands []command

func init() {
	commands = []command{
		{"login", "Store an access token", loginUsage, (*app).cmdLogin},
		{"logout", "Forget the stored token", "maizehost logout", (*app).cmdLogout},
		{"init", "Write a maizehost.yaml, or start from a template", initUsage, (*app).cmdInit},
		{"templates", "List the built-in function templates", templatesUsage, (*app).cmdTemplates},
		{"deploy", "Deploy the function and APIs in maizehost.yaml", deployUsage, (*app).cmdDeploy},
		{"functions", "List functions, or show one", functionsUsage, (*app).cmdFunctions},
		{"versions", "List a function's kept versions", "maizehost versions <name>", (*app).cmdVersions},
		{"rollback", "Make a kept version live again", rollbackUsage, (*app).cmdRollback},
		{"invoke", "Run a function once", invokeUsage, (*app).cmdInvoke},
		{"logs", "Read a function's logs", logsUsage, (*app).cmdLogs},
		{"metrics", "Show a function's runs, errors and run times", metricsUsage, (*app).cmdMetrics},
		{"delete", "Delete a function", deleteUsage, (*app).cmdDelete},
		{"secrets", "List, set and delete a function's secrets", secretsUsage, (*app).cmdSecrets},
		{"apis", "List, show and delete APIs; their keys and usage", apisUsage, (*app).cmdAPIs},
		{"alerts", "List, create, delete and test a function's alerts", alertsUsage, (*app).cmdAlerts},
		{"queues", "List, make and delete queues; send, redrive and purge", queuesUsage, (*app).cmdQueues},
		{"domains", "Serve an API or a function on your own domain", domainsUsage, (*app).cmdDomains},
		{"db", "Managed PostgreSQL and MySQL databases: create, connect, back up", dbUsage, (*app).cmdDB},
		{"storage", "Drives of files: upload, download, list, share", storageUsage, (*app).cmdStorage},
		{"cache", "Managed Redis caches: create, connect, change plan", cacheUsage, (*app).cmdCache},
		{"containers", "Run apps from an image: deploy, scale, update, logs", containersUsage, (*app).cmdContainers},
		{"version", "Print the CLI's version", "maizehost version", (*app).cmdVersion},
	}
}

const globalUsage = `Global flags:
  --json        machine output (JSON) for every command
  --api URL     the API (else MAIZEHOST_API, else https://api.maizehost.com/v1)
  --token TOKEN an access token (else MAIZEHOST_TOKEN, else the stored login)
  --no-color    no colours`

func helpText() string {
	var b strings.Builder
	b.WriteString("maizehost deploys and manages MaizeHost functions, containers, databases, storage and caches.\n\nUsage: maizehost <command> [flags]\n\nCommands:\n")
	for _, c := range commands {
		fmt.Fprintf(&b, "  %-10s %s\n", c.name, c.summary)
	}
	b.WriteString("\n" + globalUsage + "\n\nExit codes: 0 ok, 1 refused or failed, 2 usage or config error.\nRun maizehost <command> --help for a command's flags.\n")
	return b.String()
}

func (a *app) run(ctx context.Context, args []string) int {
	top := a.flags("maizehost")
	showVersion := top.Bool("version", false, "")
	if err := top.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(a.stdout, helpText())
			return exitOK
		}
		return a.fail(usageErr("%s. See maizehost --help.", flagMessage(err)))
	}
	if *showVersion {
		return a.result((*app).cmdVersion(a, ctx, nil))
	}
	rest := top.Args()
	if len(rest) == 0 {
		fmt.Fprint(a.stderr, helpText())
		return exitUsage
	}
	name := commandName(rest[0])
	if name == "help" {
		if len(rest) > 1 {
			for _, c := range commands {
				if c.name == commandName(rest[1]) {
					fmt.Fprintln(a.stdout, c.usage+"\n\n"+globalUsage)
					return exitOK
				}
			}
		}
		fmt.Fprint(a.stdout, helpText())
		return exitOK
	}
	for _, c := range commands {
		if c.name != name {
			continue
		}
		err := c.run(a, ctx, rest[1:])
		if errors.Is(err, errHelp) {
			fmt.Fprintln(a.stdout, c.usage+"\n\n"+globalUsage)
			return exitOK
		}
		code := a.result(err)
		if c.name != "version" {
			a.noticeAfterCommand(ctx) // at most once a day; never changes the output or the exit code
		}
		return code
	}
	return a.fail(usageErr("unknown command %q. See maizehost --help.", name))
}

// commandName is the command an alias stands for (8 Dec 2026: container is containers).
func commandName(name string) string {
	if name == "container" {
		return "containers"
	}
	return name
}

func (a *app) result(err error) int {
	if err == nil {
		return exitOK
	}
	return a.fail(err)
}

func (a *app) cmdVersion(_ context.Context, args []string) error {
	if args != nil {
		fs := a.flags("version")
		if _, err := a.parse(fs, args); err != nil {
			return err
		}
	}
	if a.g.json {
		writeJSON(a.stdout, map[string]string{"version": version})
		return nil
	}
	fmt.Fprintln(a.stdout, "maizehost "+version)
	// version always asks for the newest release (7 Dec 2026); it says nothing when it can't tell.
	if a.updateCheckAllowed() {
		latest := a.latestRelease(context.Background(), true)
		if msg := updateNotice(latest); msg != "" {
			fmt.Fprintln(a.stdout, msg)
		} else if latest != "" {
			fmt.Fprintln(a.stdout, "You have the latest version.")
		}
	}
	return nil
}

// noArgs refuses positional arguments a command doesn't take.
func noArgs(cmd string, pos []string) error {
	if len(pos) > 0 {
		return usageErr("maizehost %s takes no arguments (got %q). See maizehost %s --help.", cmd, pos[0], cmd)
	}
	return nil
}

// oneName is the single <name> argument of a command.
func oneName(cmd string, pos []string) (string, error) {
	if len(pos) != 1 {
		return "", usageErr("give the function's name: maizehost %s <name>", cmd)
	}
	return pos[0], nil
}
