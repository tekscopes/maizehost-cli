package main

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"
)

// The built-in function templates (6 Dec 2026), the same files the console's templates are made from: a copy of the
// backend's, kept byte for byte (scripts/sync-function-templates.sh in the backend repo, and a test). They are inside
// the binary, so init --template works offline.
//
//go:embed templates/functions
var templateFiles embed.FS

const templatesRoot = "templates/functions"

const templatesUsage = `Usage: maizehost templates

Lists the built-in function templates. Start a function from one with: maizehost init --template <id>`

// functionTemplate is a template's template.json.
type functionTemplate struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Runtime     string          `json:"runtime"`
	RuntimeName string          `json:"runtimeName"`
	Handler     string          `json:"handler"`
	Trigger     string          `json:"trigger"`
	Access      string          `json:"access,omitempty"`
	Schedule    json.RawMessage `json:"schedule,omitempty"`
	Queue       json.RawMessage `json:"queue,omitempty"`
	Files       []string        `json:"files"`
}

// templateOrder is the order the templates are listed in: hello, webhook, schedule, queue worker; Node.js first.
var templateOrder = []string{"hello", "webhook", "schedule", "queue-worker"}

// loadTemplates reads every embedded template, in templateOrder.
func loadTemplates() ([]functionTemplate, error) {
	entries, err := fs.ReadDir(templateFiles, templatesRoot)
	if err != nil {
		return nil, err
	}
	var out []functionTemplate
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		raw, err := templateFiles.ReadFile(path.Join(templatesRoot, e.Name(), "template.json"))
		if err != nil {
			return nil, err
		}
		var t functionTemplate
		if err := json.Unmarshal(raw, &t); err != nil {
			return nil, fmt.Errorf("template %s: %w", e.Name(), err)
		}
		out = append(out, t)
	}
	rank := func(t functionTemplate) int {
		for i, kind := range templateOrder {
			if strings.TrimSuffix(strings.TrimSuffix(t.ID, "-node"), "-python") == kind {
				return i
			}
		}
		return len(templateOrder)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if rank(out[i]) != rank(out[j]) {
			return rank(out[i]) < rank(out[j])
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// findTemplate is the embedded template id, or a usage error listing the ids there are.
func findTemplate(id string) (functionTemplate, error) {
	all, err := loadTemplates()
	if err != nil {
		return functionTemplate{}, failedErr("internal", "The built-in templates couldn't be read.")
	}
	var ids []string
	for _, t := range all {
		if t.ID == strings.TrimSpace(id) {
			return t, nil
		}
		ids = append(ids, t.ID)
	}
	return functionTemplate{}, usageErr("there's no template %q. Pick one of: %s (see maizehost templates)", id, strings.Join(ids, ", "))
}

// templateFile is one of template t's files.
func templateFile(t functionTemplate, name string) ([]byte, error) {
	return templateFiles.ReadFile(path.Join(templatesRoot, t.ID, name))
}

func (a *app) cmdTemplates(_ context.Context, args []string) error {
	fs := a.flags("templates")
	pos, err := a.parse(fs, args)
	if err != nil {
		return err
	}
	if err := noArgs("templates", pos); err != nil {
		return err
	}
	all, err := loadTemplates()
	if err != nil {
		return failedErr("internal", "The built-in templates couldn't be read.")
	}
	if a.g.json {
		writeJSON(a.stdout, map[string]any{"templates": all})
		return nil
	}
	t := a.table()
	fmt.Fprintln(t, "ID\tRUNTIME\tTRIGGER\tWHAT IT DOES")
	for _, tp := range all {
		fmt.Fprintf(t, "%s\t%s\t%s\t%s\n", tp.ID, tp.RuntimeName, tp.Trigger, tp.Description)
	}
	if err := t.Flush(); err != nil {
		return err
	}
	fmt.Fprintln(a.stdout, "\nStart one in this folder: maizehost init --template <id> [--name NAME]")
	fmt.Fprintln(a.stdout, "For an app from an image instead: maizehost init --template container [--name NAME]")
	return nil
}
