package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"

	"github.com/tekscopes/maizehost-cli/internal/api"
)

const secretsUsage = `Usage: maizehost secrets list <function>
       maizehost secrets set <function> KEY [--value-file FILE]
       maizehost secrets delete <function> KEY --yes

A secret is a setting whose value is never shown again: the function reads it like any other setting, but no
answer, version, log or output of this CLI ever holds it. Setting or deleting one makes a new version.

set reads the value from standard input: pipe it in (printf '%s' "$STRIPE_KEY" | maizehost secrets set orders
STRIPE_KEY), or type or paste it when asked and press Enter (it shows as you type: use --value-file or a pipe
to keep it off the screen). --value-file FILE reads it from a file. The value is never taken as an argument, so it
stays out of your shell history. One trailing line break is dropped; the value can be at most 4 KB.

KEY is capital letters, digits and _, not starting with a digit, at most 64 characters, e.g. STRIPE_KEY.`

// secretValueMax is the largest value the API takes: 4 KB.
const secretValueMax = 4096

var secretNameRe = regexp.MustCompile(`^[A-Z_][A-Z0-9_]{0,63}$`)

// secretList is the API's list of a function's secrets: names only.
type secretList struct {
	Secrets []struct {
		Name      string  `json:"name"`
		UpdatedAt *string `json:"updatedAt"`
		UpdatedBy *struct {
			Name *string `json:"name"`
		} `json:"updatedBy"`
	} `json:"secrets"`
}

func (a *app) cmdSecrets(ctx context.Context, args []string) error {
	fs := a.flags("secrets")
	var valueFile string
	var yes bool
	fs.StringVar(&valueFile, "value-file", "", "")
	fs.BoolVar(&yes, "yes", false, "")
	fs.BoolVar(&yes, "y", false, "")
	pos, err := a.parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) == 0 {
		return usageErr("say what to do: maizehost secrets list <function>, secrets set <function> KEY, or secrets delete <function> KEY --yes")
	}
	switch pos[0] {
	case "list", "ls":
		name, err := oneName("secrets list", pos[1:])
		if err != nil {
			return err
		}
		return a.secretsList(ctx, name)
	case "set":
		if len(pos) > 3 {
			return usageErr("Don't put the value on the command line: it would stay in your shell history. Pipe it in, or use --value-file. See maizehost secrets --help.")
		}
		fn, key, err := functionAndKey("set", pos[1:])
		if err != nil {
			return err
		}
		return a.secretsSet(ctx, fn, key, valueFile)
	case "delete", "rm":
		fn, key, err := functionAndKey("delete", pos[1:])
		if err != nil {
			return err
		}
		if !yes {
			return usageErr("This removes the secret %s from %s (a new version). Run again with --yes to confirm.", key, fn)
		}
		return a.secretsDelete(ctx, fn, key)
	default:
		return usageErr("unknown secrets command %q: use list, set or delete", pos[0])
	}
}

// functionAndKey is "<function> KEY", the key checked.
func functionAndKey(cmd string, pos []string) (string, string, error) {
	if len(pos) != 2 {
		return "", "", usageErr("give the function and the secret's name: maizehost secrets %s <function> KEY", cmd)
	}
	if !secretNameRe.MatchString(pos[1]) {
		// Not echoed: a value given in its place would end up on screen and in a pipeline's log.
		return "", "", usageErr("That isn't a secret's name: capital letters, digits and _, not starting with a digit, at most 64 characters, e.g. STRIPE_KEY. The value never goes on the command line: pipe it in or use --value-file.")
	}
	return pos[0], pos[1], nil
}

func (a *app) secretsList(ctx context.Context, name string) error {
	c, err := a.client()
	if err != nil {
		return err
	}
	raw, _, err := c.Do(ctx, http.MethodGet, api.Path("functions", name, "secrets"), nil, nil, "")
	if err != nil {
		return err
	}
	if a.g.json {
		a.printRaw(raw)
		return nil
	}
	var list secretList
	if err := json.Unmarshal(raw, &list); err != nil {
		return failedErr("internal", "The API's answer couldn't be read.")
	}
	if len(list.Secrets) == 0 {
		fmt.Fprintf(a.stdout, "%s has no secrets. Set one with maizehost secrets set %s KEY.\n", name, name)
		return nil
	}
	t := a.table()
	fmt.Fprintln(t, "NAME\tUPDATED\tBY")
	for _, s := range list.Secrets {
		by := ""
		if s.UpdatedBy != nil {
			by = str(s.UpdatedBy.Name)
		}
		fmt.Fprintf(t, "%s\t%s\t%s\n", s.Name, or(str(s.UpdatedAt), "-"), or(by, "-"))
	}
	return t.Flush()
}

func (a *app) secretsSet(ctx context.Context, fn, key, valueFile string) error {
	c, err := a.client()
	if err != nil {
		return err
	}
	value, err := a.secretValue(key, valueFile)
	if err != nil {
		return err
	}
	raw, _, err := c.JSON(ctx, http.MethodPut, api.Path("functions", fn, "secrets", key), map[string]string{"value": value})
	if err != nil {
		return err
	}
	return a.secretChanged(raw, fn, key, "set on")
}

func (a *app) secretsDelete(ctx context.Context, fn, key string) error {
	c, err := a.client()
	if err != nil {
		return err
	}
	raw, _, err := c.Do(ctx, http.MethodDelete, api.Path("functions", fn, "secrets", key), nil, nil, "")
	if err != nil {
		return err
	}
	return a.secretChanged(raw, fn, key, "removed from")
}

// secretChanged prints a set or delete: "✓ STRIPE_KEY set on orders · version 8 is live". Never the value.
func (a *app) secretChanged(raw []byte, fn, key, done string) error {
	var ans struct {
		DeployID *string `json:"deployId"`
		Version  *int    `json:"version"`
	}
	_ = json.Unmarshal(raw, &ans)
	if a.g.json {
		writeJSON(a.stdout, map[string]any{"function": fn, "secret": key, "deployId": ans.DeployID, "version": ans.Version})
		return nil
	}
	line := fmt.Sprintf("%s %s %s", key, done, fn)
	if ans.Version != nil {
		line += fmt.Sprintf(" · version %d is live", *ans.Version)
	}
	a.ok("%s", line)
	return nil
}

// secretValue reads the value from --value-file, else standard input: all of a pipe, or one line typed (or pasted)
// at a prompt. One trailing line break is dropped. It's never printed.
func (a *app) secretValue(key, valueFile string) (string, error) {
	var data []byte
	switch {
	case valueFile != "":
		b, err := os.ReadFile(valueFile)
		if err != nil {
			return "", usageErr("Couldn't read %s: %s", valueFile, plainError(err))
		}
		data = b
	case a.stdinIsTerminal():
		fmt.Fprintf(a.stderr, "Value for %s (shown as you type; press Enter): ", key)
		line, err := bufio.NewReader(a.stdin).ReadString('\n')
		if err != nil && line == "" {
			return "", usageErr("no value given for %s", key)
		}
		data = []byte(line)
	default:
		b, err := io.ReadAll(io.LimitReader(a.stdin, secretValueMax+3))
		if err != nil {
			return "", usageErr("Couldn't read the value from standard input.")
		}
		data = b
	}
	value := strings.TrimSuffix(strings.TrimSuffix(string(data), "\n"), "\r")
	if value == "" {
		return "", usageErr("no value for %s: pipe it in, type it when asked, or use --value-file. See maizehost secrets --help.", key)
	}
	if len(value) > secretValueMax {
		return "", usageErr("A secret's value can be at most 4 KB.")
	}
	return value, nil
}

// stdinIsTerminal says whether standard input is someone typing (then set asks for the value).
func (a *app) stdinIsTerminal() bool {
	f, ok := a.stdin.(*os.File)
	return ok && isTerminal(f)
}
