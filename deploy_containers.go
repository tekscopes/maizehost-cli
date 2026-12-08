package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/tekscopes/maizehost-cli/internal/api"
	"github.com/tekscopes/maizehost-cli/internal/manifest"
)

// containers: in maizehost.yaml (8 Dec 2026). deploy creates each container that's missing (after printing its price;
// --yes confirms) and changes the image, the copies and the settings of the ones that are there. It never deletes a
// container: one the workspace has that isn't in the file gets a hint. secrets: are names whose values come from the
// environment of the machine running deploy; no value is ever printed.

// containerOutput is one container in deploy --json.
type containerOutput struct {
	Name    string   `json:"name"`
	Created bool     `json:"created"`
	Changes []string `json:"changes"`
	Status  *string  `json:"status"`
	URL     *string  `json:"url"`
}

// containerPlan is what deploy does about each container in the file.
type containerPlan struct {
	missing  map[string]bool
	existing map[string]containerInfo
	monthly  float64
	priced   bool
	env      map[string]map[string]string // the settings to send, by container (env and secrets' values)
}

// containerEnv is a container's settings: env, and each secret's value from this machine's environment. A secret that
// isn't set stops deploy before anything changes; its name is said, never a value.
func (a *app) containerEnv(spec manifest.Container) (map[string]string, error) {
	if !spec.HasSettings() {
		return nil, nil
	}
	out := map[string]string{}
	for k, v := range spec.Env {
		out[k] = v
	}
	var missing []string
	for _, name := range spec.Secrets {
		v, ok := a.lookupEnv(name)
		if !ok {
			missing = append(missing, name)
			continue
		}
		out[name] = v
	}
	if len(missing) > 0 {
		return nil, configErr("containers.%s.secrets: %s %s not set in this machine's environment. deploy reads each secret's value from there "+
			"(in a pipeline, from the pipeline's secrets). Nothing was changed.", spec.Name, strings.Join(missing, ", "), plural(len(missing), "is", "are"))
	}
	return out, nil
}

// lookupEnv is an environment variable and whether it's set (an empty value counts as set only when the getenv in use
// can tell: the real one can).
func (a *app) lookupEnv(name string) (string, bool) {
	if a.lookupEnvFn != nil {
		return a.lookupEnvFn(name)
	}
	v := a.getenv(name)
	return v, v != ""
}

// settingsHash is the fingerprint of a container's settings: sha256 of the sorted NAME=value lines. When the API gives
// it (environmentHash), deploy sends the settings only when they changed.
func settingsHash(env map[string]string) string {
	h := sha256.New()
	for _, k := range sortedKeys(env) {
		h.Write([]byte(k + "=" + env[k] + "\n"))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// containerBody is POST /containers's body for a container in the file.
func containerBody(spec manifest.Container, region string, env map[string]string) map[string]any {
	body := map[string]any{"name": spec.Name, "image": spec.Image, "port": spec.Port, "copies": 1}
	if spec.Copies != nil {
		body["copies"] = *spec.Copies
	}
	if spec.Size != "" {
		body["size"] = spec.Size
	} else if spec.CPU != nil && spec.Memory != nil {
		body["cpu"], body["memory"] = *spec.CPU, *spec.Memory
	}
	if env != nil {
		body["env"] = env
	}
	if spec.Region != "" {
		region = spec.Region
	}
	if region != "" {
		body["region"] = region
	}
	return body
}

// planContainers reads the workspace's containers, checks every secret is set, and prices each missing container,
// printing the price. Nothing changes.
func (a *app) planContainers(ctx context.Context, c *api.Client, specs []manifest.Container, region string) (*containerPlan, error) {
	p := &containerPlan{missing: map[string]bool{}, existing: map[string]containerInfo{}, priced: true, env: map[string]map[string]string{}}
	for _, spec := range specs {
		env, err := a.containerEnv(spec)
		if err != nil {
			return nil, err
		}
		p.env[spec.Name] = env
	}
	raw, _, err := c.Do(ctx, http.MethodGet, "/containers", nil, nil, "")
	if err != nil {
		return nil, noContainersYet(err)
	}
	list, err := readAnswer[struct {
		Containers []containerInfo `json:"containers"`
	}](raw)
	if err != nil {
		return nil, err
	}
	have := map[string]containerInfo{}
	for _, x := range list.Containers {
		have[strings.ToLower(x.Name)] = x
	}
	inFile := map[string]bool{}
	sizesByRegion := map[string]sizesAnswer{}
	for _, spec := range specs {
		inFile[spec.Name] = true
		if x, ok := have[spec.Name]; ok {
			p.existing[spec.Name] = x
			if spec.Size != "" && str(x.Size) != "" && !strings.EqualFold(str(x.Size), spec.Size) {
				a.progress("Container %s is size %s: deploy doesn't change a container's size (the file says %s).", spec.Name, str(x.Size), spec.Size)
			}
			if x.Port != nil && *x.Port != spec.Port {
				a.progress("Container %s listens on port %d: deploy doesn't change the port (the file says %d).", spec.Name, *x.Port, spec.Port)
			}
			continue
		}
		where := spec.Region
		if where == "" {
			where = region
		}
		ans, ok := sizesByRegion[where]
		if !ok {
			if ans, _, err = a.sizes(ctx, c, where); err != nil {
				return nil, &applyError{slug: spec.Name, err: err, container: true}
			}
			sizesByRegion[where] = ans
		}
		cpu, memory := 0.0, 0
		if spec.CPU != nil && spec.Memory != nil {
			cpu, memory = *spec.CPU, *spec.Memory
		}
		size, found := pickSize(ans.Sizes, spec.Size, cpu, memory)
		copies := 1
		if spec.Copies != nil {
			copies = *spec.Copies
		}
		total := a.containerPrice("Container "+spec.Name+" (to create): "+spec.Image, size, found, copies, ans.PublicAddressMonthlyUsd)
		if total.ok {
			p.monthly += total.v
		} else {
			p.priced = false
		}
		p.missing[spec.Name] = true
	}
	var others []string
	for _, x := range list.Containers {
		if !inFile[strings.ToLower(x.Name)] {
			others = append(others, x.Name)
		}
	}
	sort.Strings(others)
	for _, name := range others {
		a.progress("Container %s isn't in the file: deploy leaves it as it is. Delete it with maizehost containers delete %s --yes if it's no longer needed.", name, name)
	}
	return p, nil
}

// confirm refuses to go on without --yes when there's a container to create.
func (p *containerPlan) confirm(specs []manifest.Container, yes bool) error {
	if len(p.missing) == 0 || yes {
		return nil
	}
	var names []string
	for _, s := range specs {
		if p.missing[s.Name] {
			names = append(names, s.Name)
		}
	}
	price := ""
	if p.priced {
		price = fmt.Sprintf(" (about %s a month in all)", money{v: p.monthly, ok: true}.usd())
	}
	return usageErr("deploy would create the %s %s%s. Nothing was changed. Run again with --yes to create %s, or deploy %s with maizehost containers deploy.",
		plural(len(names), "container", "containers"), strings.Join(names, ", "), price, plural(len(names), "it", "them"), plural(len(names), "it", "them"))
}

// containerChanges is the PATCH body that makes an existing container match the file, and the names of what changes.
func containerChanges(spec manifest.Container, x containerInfo, env map[string]string) (map[string]any, []string) {
	body := map[string]any{}
	var changes []string
	if spec.Image != str(x.Image) {
		body["image"] = spec.Image
		changes = append(changes, "image")
	}
	if spec.Copies != nil && (x.DesiredCount == nil || *spec.Copies != *x.DesiredCount) {
		body["copies"] = *spec.Copies
		changes = append(changes, "copies")
	}
	if env != nil {
		var unset []string
		for _, k := range x.EnvironmentKeys {
			if _, keep := env[k]; !keep {
				unset = append(unset, k)
			}
		}
		sort.Strings(unset)
		sameNames := len(unset) == 0 && len(x.EnvironmentKeys) == len(env)
		// The values can't be read back: the settings are sent unless the API's fingerprint says they're the same.
		if !sameNames || x.EnvironmentHash == nil || *x.EnvironmentHash != settingsHash(env) {
			body["env"] = env
			if len(unset) > 0 {
				body["unsetEnv"] = unset
			}
			changes = append(changes, "settings")
		}
	}
	return body, changes
}

// applyContainers creates the missing containers and updates the others, in the file's order.
func (a *app) applyContainers(ctx context.Context, c *api.Client, specs []manifest.Container, region string, p *containerPlan) ([]containerOutput, error) {
	out := []containerOutput{}
	var done []string
	for _, spec := range specs {
		env := p.env[spec.Name]
		if p.missing[spec.Name] {
			a.progress("Deploying container %s…", spec.Name)
			raw, err := a.postCreate(ctx, c, "/containers", containerBody(spec, region, env))
			if err != nil {
				return out, &applyError{slug: spec.Name, applied: done, err: createRefusal(err, spec.Name), container: true}
			}
			x, _ := readAnswer[containerInfo](raw)
			done = append(done, spec.Name)
			out = append(out, containerOutput{Name: spec.Name, Created: true, Changes: []string{}, Status: x.Status, URL: x.URL})
			if !a.g.json {
				line := "Container " + spec.Name + " deployed · " + containerStatusWords(str(x.Status))
				if u := str(x.URL); u != "" {
					line += " · " + u
				}
				a.ok("%s", line)
			}
			continue
		}
		x := p.existing[spec.Name]
		body, changes := containerChanges(spec, x, env)
		if len(body) == 0 {
			out = append(out, containerOutput{Name: spec.Name, Changes: []string{}, Status: x.Status, URL: x.URL})
			if !a.g.json {
				a.ok("Container %s unchanged · %s", spec.Name, x.copiesWords())
			}
			continue
		}
		a.progress("Updating container %s (%s)…", spec.Name, strings.Join(changes, ", "))
		raw, _, err := c.JSON(ctx, http.MethodPatch, api.Path("containers", spec.Name), body)
		if err != nil {
			return out, &applyError{slug: spec.Name, applied: done, err: err, container: true}
		}
		y, _ := readAnswer[containerInfo](raw)
		if y.Status == nil {
			y.Status = x.Status
		}
		if y.URL == nil {
			y.URL = x.URL
		}
		done = append(done, spec.Name)
		out = append(out, containerOutput{Name: spec.Name, Changes: changes, Status: y.Status, URL: y.URL})
		if !a.g.json {
			a.ok("Container %s updated (%s) · %s", spec.Name, strings.Join(changes, ", "), containerStatusWords(str(y.Status)))
		}
	}
	return out, nil
}

// printContainerPlan prints what deploy would do about a container (for --dry-run). Values are never printed.
func (a *app) printContainerPlan(spec manifest.Container) {
	size := spec.Size
	if size == "" && spec.CPU != nil && spec.Memory != nil {
		size = resourcesWords(*spec.CPU, *spec.Memory)
	}
	copies := "copies kept (1 when created)"
	if spec.Copies != nil {
		copies = fmt.Sprintf("%d %s", *spec.Copies, plural(*spec.Copies, "copy", "copies"))
	}
	line := fmt.Sprintf("Container %s: %s, port %d, %s, %s (created if missing, else updated)", spec.Name, spec.Image, spec.Port, size, copies)
	if names := dryRunSettings(spec); len(names) > 0 {
		line += "; settings: " + strings.Join(names, ", ")
	}
	fmt.Fprintln(a.stdout, line)
}

// dryRunSettings is a container's settings' names, the secrets marked as such.
func dryRunSettings(spec manifest.Container) []string {
	names := sortedKeys(spec.Env)
	for _, s := range spec.Secrets {
		names = append(names, s+" (secret, from the environment)")
	}
	return names
}

// containerDryRun is a container in deploy --dry-run --json: no values.
func containerDryRun(spec manifest.Container, region string) map[string]any {
	body := containerBody(spec, region, nil)
	keys := sortedKeys(spec.Env)
	secrets := spec.Secrets
	if secrets == nil {
		secrets = []string{}
	}
	return map[string]any{"name": spec.Name, "body": body, "envKeys": keys, "secrets": secrets}
}
