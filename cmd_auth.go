package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/tekscopes/maizehost-cli/internal/api"
)

const loginUsage = `Usage: maizehost login --token mzh_…

Checks the access token (make one in the console: Settings, Access tokens) and keeps it in your user config
folder (maizehost/credentials.json, readable only by you). --token - reads it from standard input, which keeps it
out of your shell history. Use --api to log in to another API address; it is kept with the token.`

func (a *app) cmdLogin(ctx context.Context, args []string) error {
	fs := a.flags("login")
	pos, err := a.parse(fs, args)
	if err != nil {
		return err
	}
	if err := noArgs("login", pos); err != nil {
		return err
	}
	token := strings.TrimSpace(a.g.token)
	if token == "-" {
		line, rerr := bufio.NewReader(a.stdin).ReadString('\n')
		if rerr != nil && line == "" {
			return usageErr("no token on standard input")
		}
		token = strings.TrimSpace(line)
	}
	if token == "" {
		token = strings.TrimSpace(a.getenv("MAIZEHOST_TOKEN"))
	}
	if token == "" {
		return usageErr("give the token: maizehost login --token mzh_… (make one in the console: Settings, Access tokens)")
	}
	a.g.token = token // so anything printed is scrubbed of it
	if !strings.HasPrefix(token, "mzh_") {
		return usageErr("That isn't an access token: they start with mzh_.")
	}

	// The address checked against is the one kept: --api, else MAIZEHOST_API, else the default (not an older login's).
	base := strings.TrimSpace(a.g.api)
	if base == "" {
		base = strings.TrimSpace(a.getenv("MAIZEHOST_API"))
	}
	if base == "" {
		base = api.DefaultBase
	}
	a.g.api = base
	if base, err = a.apiBase(); err != nil {
		return err
	}
	raw, _, err := a.clientWith(base, token).Do(ctx, http.MethodGet, "/functions", nil, nil, "")
	if err != nil {
		return err
	}
	var list struct {
		Functions []json.RawMessage `json:"functions"`
	}
	_ = json.Unmarshal(raw, &list)

	path, err := a.credentialsPath()
	if err != nil {
		return err
	}
	creds := credentials{Token: token}
	if base != api.DefaultBase {
		creds.API = base
	}
	if err := writeCredentials(path, creds); err != nil {
		return failedErr("failed", "Couldn't keep the login in %s: %s", path, plainError(err))
	}
	if a.g.json {
		writeJSON(a.stdout, map[string]any{"loggedIn": true, "api": base, "functions": len(list.Functions), "credentials": path})
		return nil
	}
	a.ok("Logged in to %s (%d %s in this workspace). The token is kept in %s.", base, len(list.Functions),
		plural(len(list.Functions), "function", "functions"), path)
	return nil
}

// writeCredentials writes the file readable only by its owner (0600), in a folder only they can open (0700).
func writeCredentials(path string, c credentials) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".credentials-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil && !errors.Is(err, errors.ErrUnsupported) {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return err
	}
	return os.Chmod(path, 0o600)
}

func plainError(err error) string {
	var pe *os.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	var le *os.LinkError
	if errors.As(err, &le) {
		return le.Err.Error()
	}
	return err.Error()
}

func (a *app) cmdLogout(_ context.Context, args []string) error {
	fs := a.flags("logout")
	pos, err := a.parse(fs, args)
	if err != nil {
		return err
	}
	if err := noArgs("logout", pos); err != nil {
		return err
	}
	path, err := a.credentialsPath()
	if err != nil {
		return err
	}
	err = os.Remove(path)
	removed := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return failedErr("failed", "Couldn't remove %s: %s", path, plainError(err))
	}
	if a.g.json {
		writeJSON(a.stdout, map[string]any{"loggedOut": removed})
		return nil
	}
	if removed {
		a.ok("Logged out. The stored token is gone.")
	} else {
		fmt.Fprintln(a.stdout, "Not logged in.")
	}
	if strings.TrimSpace(a.getenv("MAIZEHOST_TOKEN")) != "" {
		a.progress("MAIZEHOST_TOKEN is still set, and commands will use it.")
	}
	return nil
}
