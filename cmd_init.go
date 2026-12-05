package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/tekscopes/maizehost-cli/internal/manifest"
)

const initUsage = `Usage: maizehost init [--runtime nodejs20] [--name NAME] [--force]

Writes a commented maizehost.yaml in this folder and, for Node.js or Python in an empty folder, a hello handler.

  --runtime  a runtime id (nodejs20, python3.12, …) or name (default nodejs20)
  --name     the function's name (default: this folder's name)
  --force    overwrite an existing maizehost.yaml`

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
# region: <code>            # a region code from the console's region list (first deploy only)

trigger:                    # exactly one of:
  http: { public: true }    #   a public address
  # http: { apiKey: true }  #   a private address: callers need an API key
  # schedule: { every: 5, unit: minutes }   # or { daily: "09:00", timezone: Africa/Lagos } or { cron: "0 9 * * 1-5" }

# env:                      # settings (environment variables); when given, they replace the function's settings
#   NODE_ENV: production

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
	var runtime, name string
	var force bool
	fs.StringVar(&runtime, "runtime", "nodejs20", "")
	fs.StringVar(&name, "name", "", "")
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
