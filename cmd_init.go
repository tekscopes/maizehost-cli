package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/tekscopes/maizehost-cli/internal/manifest"
)

const initUsage = `Usage: maizehost init [--runtime nodejs20 | --template ID] [--name NAME] [--force]

Writes a commented maizehost.yaml in this folder and, for Node.js or Python in an empty folder, a hello handler.
With --template, writes one of the built-in templates instead: its code and its maizehost.yaml (see maizehost templates).
--template container writes a maizehost.yaml for a container: an app from an image (see maizehost containers).

  --runtime   a runtime id (nodejs20, python3.12, …) or name (default nodejs20)
  --template  a template id, e.g. webhook-node or queue-worker-python; or container
  --name      the function's (or the container's) name (default: this folder's name)
  --force     overwrite files that are already there`

var (
	functionNameRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	notNameChars   = regexp.MustCompile(`[^A-Za-z0-9_-]+`)
)

const yamlTemplate = `# maizehost.yaml: what ` + "`maizehost deploy`" + ` packs and deploys. Every key is in the maizehost.yaml reference.

%-27s # 1 to 64 letters, digits, - or _
%-27s # a runtime id (nodejs20, python3.12, …) or name ("Node.js 20")
%-27s # the entry point: file.function%s
# size: small               # tiny, small, medium, large or x-large; or memory: 256 (MB), not both
timeout: 30                 # seconds
# architecture: arm         # x86 (the default) or arm, about 20%% cheaper; changing it redeploys the code
# region: <code>            # a region code from the console's region list (first deploy only)

trigger:                    # exactly one of:
  http: { public: true }    #   a public address
  # http: { apiKey: true }  #   a private address: callers need an API key
  # schedule: { every: 5, unit: minutes }   # or { daily: "09:00", timezone: Africa/Lagos } or { cron: "0 9 * * 1-5" }
  # queue: { name: orders, batchSize: 10 }  # messages from a queue (listed under queues: below, or made before)

# queues:                   # queues deploy makes (or changes) before the function
#   orders: { visibilityTimeout: 60, maxReceives: 5 }

# env:                      # settings (environment variables); when given, they replace the function's settings
#   NODE_ENV: production
# secrets: [STRIPE_KEY]     # names the function needs; set each value once: maizehost secrets set <function> KEY

# include: [dist/**, package.json]   # what to pack (default: everything in this folder)
exclude: [".env*", "*.zip"]          # .git/, .maizehost/ and this file are never packed
`

const nodeHello = `// A hello handler. Deploy it with: maizehost deploy
exports.handler = async (event) => {
  return {
    statusCode: 200,
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ message: "Hello from MaizeHost", path: event.rawPath || "/" }),
  };
};
`

const pythonHello = `# A hello handler. Deploy it with: maizehost deploy
import json


def handler(event, context):
    return {
        "statusCode": 200,
        "headers": {"content-type": "application/json"},
        "body": json.dumps({"message": "Hello from MaizeHost", "path": event.get("rawPath", "/")}),
    }
`

func (a *app) cmdInit(_ context.Context, args []string) error {
	fs := a.flags("init")
	var runtime, name, template string
	var force bool
	fs.StringVar(&runtime, "runtime", "nodejs20", "")
	fs.StringVar(&name, "name", "", "")
	fs.StringVar(&template, "template", "", "")
	fs.BoolVar(&force, "force", false, "")
	pos, err := a.parse(fs, args)
	if err != nil {
		return err
	}
	if err := noArgs("init", pos); err != nil {
		return err
	}
	wd, err := a.workDir()
	if err != nil {
		return failedErr("failed", "Couldn't tell which folder this is.")
	}
	if flagGiven(fs, "template") {
		if flagGiven(fs, "runtime") {
			return usageErr("give --template or --runtime, not both: a template comes with its runtime")
		}
		if strings.EqualFold(strings.TrimSpace(template), "container") {
			return a.initContainer(wd, name, force)
		}
		return a.initTemplate(wd, template, name, force)
	}
	runtime = strings.TrimSpace(runtime)
	if runtime == "" {
		return usageErr("--runtime needs a runtime, e.g. nodejs20")
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = defaultName(filepath.Base(wd))
	} else if !functionNameRe.MatchString(name) {
		return usageErr("--name must be 1 to 64 letters, digits, - or _")
	}

	target := filepath.Join(wd, manifest.DefaultFile)
	if _, err := os.Stat(target); err == nil && !force {
		return failedErr("exists", "%s already exists. Use --force to overwrite it.", manifest.DefaultFile)
	}
	empty := folderEmpty(wd)

	lower := strings.ToLower(runtime)
	handler, handlerNote, helloFile, hello := "main.handler", "  (change to yours)", "", ""
	switch {
	case strings.HasPrefix(lower, "nodejs") || strings.HasPrefix(lower, "node"):
		handler, handlerNote, helloFile, hello = "index.handler", "", "index.js", nodeHello
	case strings.HasPrefix(lower, "python"):
		handler, handlerNote, helloFile, hello = "main.handler", "", "main.py", pythonHello
	}
	text := fmt.Sprintf(yamlTemplate, "function: "+name, "runtime: "+yamlScalar(runtime), "handler: "+handler, handlerNote)
	// What init writes must pass the checks deploy makes.
	if _, err := manifest.Parse(manifest.DefaultFile, []byte(text)); err != nil {
		return usageErr("can't write a maizehost.yaml for --runtime %q: use a runtime id such as nodejs20", runtime)
	}
	if err := os.WriteFile(target, []byte(text), 0o644); err != nil {
		return failedErr("failed", "Couldn't write %s: %s", manifest.DefaultFile, plainError(err))
	}
	wrote := []string{manifest.DefaultFile}
	if empty && helloFile != "" {
		if err := os.WriteFile(filepath.Join(wd, helloFile), []byte(hello), 0o644); err != nil {
			return failedErr("failed", "Couldn't write %s: %s", helloFile, plainError(err))
		}
		wrote = append(wrote, helloFile)
	}
	if a.g.json {
		writeJSON(a.stdout, map[string]any{"function": name, "wrote": wrote})
		return nil
	}
	for _, f := range wrote {
		a.ok("Wrote %s", f)
	}
	if _, err := a.token(); err == nil {
		fmt.Fprintln(a.stdout, "Next: maizehost deploy")
	} else {
		fmt.Fprintln(a.stdout, "Next: maizehost login --token mzh_…, then maizehost deploy")
	}
	return nil
}

// flagGiven is true when the flag was on the command line, even with its default value.
func flagGiven(fs *flag.FlagSet, name string) bool {
	given := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == name {
			given = true
		}
	})
	return given
}

// functionLine is a maizehost.yaml's function: line, which init --template sets to the function's name.
var functionLine = regexp.MustCompile(`(?m)^function: .*$`)

// initTemplate writes template id's files and its maizehost.yaml (for the function name) in wd. Nothing is written when
// a file is already there, unless force.
func (a *app) initTemplate(wd, id, name string, force bool) error {
	t, err := findTemplate(id)
	if err != nil {
		return err
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = defaultName(filepath.Base(wd))
	} else if !functionNameRe.MatchString(name) {
		return usageErr("--name must be 1 to 64 letters, digits, - or _")
	}
	files := map[string][]byte{}
	for _, f := range t.Files {
		b, err := templateFile(t, f)
		if err != nil {
			return failedErr("internal", "The %s template couldn't be read.", t.ID)
		}
		files[f] = b
	}
	yaml, ok := files[manifest.DefaultFile]
	if !ok || !functionLine.Match(yaml) {
		return failedErr("internal", "The %s template has no %s.", t.ID, manifest.DefaultFile)
	}
	files[manifest.DefaultFile] = functionLine.ReplaceAll(yaml, []byte("function: "+name))
	// What init writes must pass the checks deploy makes.
	if _, err := manifest.Parse(manifest.DefaultFile, files[manifest.DefaultFile]); err != nil {
		return failedErr("internal", "The %s template's %s doesn't pass the checks: %s", t.ID, manifest.DefaultFile, plainError(err))
	}
	if !force {
		var there []string
		for _, f := range t.Files {
			if _, err := os.Stat(filepath.Join(wd, filepath.FromSlash(f))); err == nil {
				there = append(there, f)
			}
		}
		if len(there) == 1 {
			return failedErr("exists", "%s is already there. Use --force to overwrite it.", there[0])
		}
		if len(there) > 1 {
			return failedErr("exists", "%s are already there. Use --force to overwrite them.", strings.Join(there, ", "))
		}
	}
	for _, f := range t.Files {
		target := filepath.Join(wd, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return failedErr("failed", "Couldn't write %s: %s", f, plainError(err))
		}
		if err := os.WriteFile(target, files[f], 0o644); err != nil {
			return failedErr("failed", "Couldn't write %s: %s", f, plainError(err))
		}
	}
	if a.g.json {
		writeJSON(a.stdout, map[string]any{"function": name, "template": t.ID, "wrote": t.Files})
		return nil
	}
	for _, f := range t.Files {
		a.ok("Wrote %s", f)
	}
	fmt.Fprintf(a.stdout, "%s: %s\n", t.Name, t.Description)
	if _, err := a.token(); err == nil {
		fmt.Fprintln(a.stdout, "Next: maizehost deploy")
	} else {
		fmt.Fprintln(a.stdout, "Next: maizehost login --token mzh_…, then maizehost deploy")
	}
	return nil
}

// containerYAML is init --template container's maizehost.yaml (8 Dec 2026).
const containerYAML = `# maizehost.yaml: what ` + "`maizehost deploy`" + ` creates and updates. Every key is in the maizehost.yaml reference.
# deploy creates a container that's missing (it prints the price; --yes confirms) and changes the image, copies and
# settings of one that's there. It never deletes a container.

containers:
  - name: %s
    image: nginx:1.27             # a public image: change to yours, e.g. ghcr.io/your-org/web:1.0
    port: 80                      # the port the app listens on
    size: small                   # a size code from maizehost containers sizes (or cpu: 0.5 and memory: 1024)
    copies: 1                     # how many copies run side by side
    # env:                        # settings; when given (with secrets), they're all the container's settings
    #   LOG_LEVEL: info
    # secrets: [DATABASE_URL]     # names only: deploy reads each value from its own environment
    # region: <code>              # where to create it (first deploy only)
`

// initContainer writes a maizehost.yaml with one container in wd.
func (a *app) initContainer(wd, name string, force bool) error {
	name = strings.TrimSpace(name)
	if name == "" {
		name = strings.ToLower(defaultName(filepath.Base(wd)))
		if len(name) > 40 {
			name = strings.Trim(name[:40], "-")
		}
		if manifest.CheckContainerName(name) != "" {
			name = "web"
		}
	} else if msg := manifest.CheckContainerName(name); msg != "" {
		return usageErr("--name: a container's name %s.", msg)
	}
	target := filepath.Join(wd, manifest.DefaultFile)
	if _, err := os.Stat(target); err == nil && !force {
		return failedErr("exists", "%s already exists. Use --force to overwrite it.", manifest.DefaultFile)
	}
	text := fmt.Sprintf(containerYAML, name)
	// What init writes must pass the checks deploy makes.
	if _, err := manifest.Parse(manifest.DefaultFile, []byte(text)); err != nil {
		return failedErr("internal", "The container template doesn't pass the checks: %s", plainError(err))
	}
	if err := os.WriteFile(target, []byte(text), 0o644); err != nil {
		return failedErr("failed", "Couldn't write %s: %s", manifest.DefaultFile, plainError(err))
	}
	if a.g.json {
		writeJSON(a.stdout, map[string]any{"container": name, "template": "container", "wrote": []string{manifest.DefaultFile}})
		return nil
	}
	a.ok("Wrote %s", manifest.DefaultFile)
	fmt.Fprintln(a.stdout, "Set the image and port to your app's, pick a size (maizehost containers sizes), then: maizehost deploy")
	return nil
}

// defaultName is the folder's name as a function name.
func defaultName(folder string) string {
	n := strings.Trim(notNameChars.ReplaceAllString(folder, "-"), "-")
	if len(n) > 64 {
		n = n[:64]
	}
	if n == "" {
		return "my-function"
	}
	return n
}

// folderEmpty is true when dir has nothing but dot-entries (such as .git).
func folderEmpty(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), ".") {
			return false
		}
	}
	return true
}

// yamlScalar quotes s when it isn't a plain word ("Node.js 20" stays readable either way).
func yamlScalar(s string) string {
	if regexp.MustCompile(`^[A-Za-z0-9._-]+$`).MatchString(s) {
		return s
	}
	return fmt.Sprintf("%q", s)
}
