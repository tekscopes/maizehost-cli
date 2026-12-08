package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/tekscopes/maizehost-cli/internal/api"
)

// Storage (8 Dec 2026): drives of files in the workspace. Every call goes to /v1/drives… with the access token; a
// drive is named by its name or its id. Files go up and come down through links the API hands out (cp, in
// storage_transfer.go).

const storageUsage = `Usage: maizehost storage drives
       maizehost storage create <drive> [--region R]
       maizehost storage delete <drive> [--force] --yes
       maizehost storage ls <drive>[/folder/] [--search TEXT]
       maizehost storage cp <local-file> <drive>[/path]
       maizehost storage cp -r <local-folder> <drive>[/path]
       maizehost storage cp <drive>/<key> <local-path|->
       maizehost storage rm <drive>/<key> … [-r] --yes
       maizehost storage mv <drive>/<from> <drive>/<to>
       maizehost storage mkdir <drive>/<folder>/
       maizehost storage share <drive>/<key> [--hours 24]
       maizehost storage shares <drive>[/<key>]
       maizehost storage unshare <share-link-id>
       maizehost storage usage

Drives keep your files. <drive> is a drive's name or id; a path inside it is <drive>/<key>, and a folder is a key
ending in /, e.g. shop/photos/.

cp uploads when <local-…> is a file or folder on this computer, and downloads otherwise. Uploading to a path that is
empty or ends in / keeps the file's (or folder's) own name: cp report.pdf shop/docs/ makes docs/report.pdf, and
cp -r site shop/ makes site/…. Any other path is the new name. Big files go up in parts, 4 at a time. Ctrl-C stops
an upload and throws away what was sent. Downloading to - writes the file to standard output.

  --region   create: where to make the drive (default the workspace's)
  --force    delete: delete the drive even when it has files, and every file in it
  --search   ls: only names starting with this text
  -r         cp: upload a folder and everything in it; rm: delete a folder and everything in it
  --hours    share: how long the link works, 1 to 168 (default 24)
  --yes      confirms delete and rm`

// ---------------------------------------------------------------- answers

// driveInfo is a drive as /v1/drives answers it.
type driveInfo struct {
	DriveID         *string `json:"driveId"`
	StorageBucketID *string `json:"storageBucketId"`
	BucketID        *string `json:"bucketId"`
	Name            string  `json:"name"`
	Region          *string `json:"region"`
	RegionName      *string `json:"regionName"`
	Status          *string `json:"status"`
	StatusReason    *string `json:"statusReason"`
	UsedBytes       *int64  `json:"usedBytes"`
	ObjectCount     *int64  `json:"objectCount"`
	CreatedAt       *string `json:"createdAt"`
}

// where is the region's name, as people know it (the code only when there's no name).
func (d driveInfo) where() string { return or(str(d.RegionName), or(str(d.Region), "-")) }

func (d driveInfo) id() string {
	return or(str(d.DriveID), or(str(d.StorageBucketID), str(d.BucketID)))
}

// driveStatusWords says what a drive's status means, as the console does.
func driveStatusWords(status string) string {
	switch status {
	case "PROVISIONING":
		return "PROVISIONING (setting up)"
	case "READ_ONLY":
		return "READ_ONLY (uploads are paused)"
	case "DELETING":
		return "DELETING"
	case "":
		return "-"
	}
	return status
}

type driveFile struct {
	Key          string  `json:"key"`
	Name         string  `json:"name"`
	Size         *int64  `json:"size"`
	ContentType  *string `json:"contentType"`
	LastModified *string `json:"lastModified"`
	ETag         *string `json:"etag"`
}

type driveFolder struct {
	Prefix string `json:"prefix"`
	Name   string `json:"name"`
}

type shareLink struct {
	ShareLinkID   string  `json:"shareLinkId"`
	URL           *string `json:"url"`
	Key           *string `json:"key"`
	Name          *string `json:"name"`
	ExpiresAt     *string `json:"expiresAt"`
	RevokedAt     *string `json:"revokedAt"`
	Active        *bool   `json:"active"`
	DownloadCount *int64  `json:"downloadCount"`
	CreatedAt     *string `json:"createdAt"`
}

// bytesWords is 1.5 GB (1 GB = 1024³ bytes).
func bytesWords(n int64) string {
	if n < 1024 {
		return strconv.FormatInt(n, 10) + " B"
	}
	f := float64(n)
	for _, unit := range []string{"KB", "MB", "GB", "TB"} {
		f /= 1024
		if f < 1024 || unit == "TB" {
			if f >= 100 {
				return fmt.Sprintf("%.0f %s", f, unit)
			}
			return strings.TrimSuffix(fmt.Sprintf("%.1f", f), ".0") + " " + unit
		}
	}
	return ""
}

func num64Or(p *int64, fallback string) string {
	if p == nil {
		return fallback
	}
	return strconv.FormatInt(*p, 10)
}

func bytesOr(p *int64, fallback string) string {
	if p == nil {
		return fallback
	}
	return bytesWords(*p)
}

// ---------------------------------------------------------------- flags and routing

type storageFlags struct {
	region, search string
	hours          int
	force, yes, r  bool
}

// storageCommands are the storage sub-commands and the flags each takes.
var storageCommands = map[string][]string{
	"drives": nil, "list": nil,
	"create":  {"region"},
	"delete":  {"force", "yes", "y"},
	"ls":      {"search"},
	"cp":      {"r", "recursive"},
	"rm":      {"r", "recursive", "yes", "y"},
	"mv":      nil,
	"mkdir":   nil,
	"share":   {"hours"},
	"shares":  nil,
	"unshare": nil,
	"usage":   nil,
}

func (a *app) cmdStorage(ctx context.Context, args []string) error {
	fs := a.flags("storage")
	var o storageFlags
	fs.StringVar(&o.region, "region", "", "")
	fs.StringVar(&o.search, "search", "", "")
	fs.IntVar(&o.hours, "hours", 24, "")
	for name, p := range map[string]*bool{"force": &o.force, "yes": &o.yes, "y": &o.yes, "r": &o.r, "recursive": &o.r} {
		fs.BoolVar(p, name, false, "")
	}
	pos, err := a.parse(fs, args)
	if err != nil {
		return err
	}
	given := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { given[f.Name] = true })
	if len(pos) == 0 {
		return usageErr("say what to do: maizehost storage drives, create, delete, ls, cp, rm, mv, mkdir, share, shares, unshare or usage. See maizehost storage --help.")
	}
	cmd := pos[0]
	allowed, known := storageCommands[cmd]
	if !known {
		return usageErr("unknown storage command %q. See maizehost storage --help.", cmd)
	}
	for n := range given {
		if !globalFlags[n] && !contains(allowed, n) {
			return usageErr("maizehost storage %s doesn't take --%s. See maizehost storage --help.", cmd, n)
		}
	}
	rest := pos[1:]
	switch cmd {
	case "drives", "list", "usage":
		if len(rest) > 0 {
			return usageErr("maizehost storage %s takes no arguments (got %q).", cmd, rest[0])
		}
		if cmd == "usage" {
			return a.storageUsage(ctx)
		}
		return a.drivesList(ctx)
	case "create":
		if len(rest) != 1 {
			return usageErr("give the drive a name: maizehost storage create <drive>")
		}
		return a.driveCreate(ctx, rest[0], strings.TrimSpace(o.region))
	case "delete":
		if len(rest) != 1 || strings.Contains(rest[0], "/") {
			return usageErr("give the drive's name or id: maizehost storage delete <drive> --yes (rm deletes files)")
		}
		return a.driveDelete(ctx, rest[0], o)
	case "ls":
		if len(rest) != 1 {
			return usageErr("give the drive, and a folder if you like: maizehost storage ls <drive>[/folder/]")
		}
		return a.storageLs(ctx, rest[0], o.search)
	case "cp":
		if len(rest) != 2 {
			return usageErr("give where from and where to: maizehost storage cp <local-file> <drive>/<path>, or cp <drive>/<key> <local-path>")
		}
		return a.storageCp(ctx, rest[0], rest[1], o.r)
	case "rm":
		return a.storageRm(ctx, rest, o)
	case "mv":
		if len(rest) != 2 {
			return usageErr("give where from and where to: maizehost storage mv <drive>/<from> <drive>/<to>")
		}
		return a.storageMv(ctx, rest[0], rest[1])
	case "mkdir":
		if len(rest) != 1 {
			return usageErr("give the folder: maizehost storage mkdir <drive>/<folder>/")
		}
		return a.storageMkdir(ctx, rest[0])
	case "share":
		if len(rest) != 1 {
			return usageErr("give the file: maizehost storage share <drive>/<key> [--hours 24]")
		}
		if o.hours < 1 || o.hours > 168 {
			return usageErr("--hours is 1 to 168 (7 days).")
		}
		return a.storageShare(ctx, rest[0], o.hours)
	case "shares":
		if len(rest) != 1 {
			return usageErr("give the drive, and a file if you like: maizehost storage shares <drive>[/<key>]")
		}
		return a.storageShares(ctx, rest[0])
	default: // unshare
		if len(rest) != 1 || strings.TrimSpace(rest[0]) == "" {
			return usageErr("give the share link's id (maizehost storage shares <drive> lists them): maizehost storage unshare <id>")
		}
		return a.storageUnshare(ctx, strings.TrimSpace(rest[0]))
	}
}

// splitDrivePath splits <drive>/<key> at the first /.
func splitDrivePath(s string) (drive, key string) {
	s = strings.TrimSpace(s)
	if i := strings.Index(s, "/"); i >= 0 {
		return s[:i], s[i+1:]
	}
	return s, ""
}

// drivePath is splitDrivePath with a drive required.
func drivePath(s, example string) (string, string, error) {
	drive, key := splitDrivePath(s)
	if drive == "" {
		return "", "", usageErr("give the drive first: %s", example)
	}
	return drive, key, nil
}

// noStorageYet turns the answer to GET /drives from an API without storage into words.
func noStorageYet(err error) error {
	var apiErr *api.Error
	if errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound {
		return failedErr("not_available", "This API doesn't offer storage yet. Use the console, or try again after the next update.")
	}
	return err
}

var driveNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,61}[a-z0-9]$`)

// ---------------------------------------------------------------- drives

func (a *app) drivesList(ctx context.Context) error {
	c, err := a.client()
	if err != nil {
		return err
	}
	raw, _, err := c.Do(ctx, http.MethodGet, "/drives", nil, nil, "")
	if err != nil {
		return noStorageYet(err)
	}
	if a.g.json {
		a.printRaw(raw)
		return nil
	}
	list, err := readAnswer[struct {
		Drives []driveInfo `json:"drives"`
	}](raw)
	if err != nil {
		return err
	}
	if len(list.Drives) == 0 {
		fmt.Fprintln(a.stdout, "No drives yet. Make one with maizehost storage create <name>.")
		return nil
	}
	t := a.table()
	fmt.Fprintln(t, "NAME\tREGION\tSTATUS\tUSED\tFILES\tCREATED")
	for _, d := range list.Drives {
		fmt.Fprintf(t, "%s\t%s\t%s\t%s\t%s\t%s\n", d.Name, d.where(), or(str(d.Status), "-"),
			bytesOr(d.UsedBytes, "-"), num64Or(d.ObjectCount, "-"), or(str(d.CreatedAt), "-"))
	}
	return t.Flush()
}

func (a *app) driveCreate(ctx context.Context, name, region string) error {
	name = strings.TrimSpace(name)
	if !driveNameRe.MatchString(name) || strings.Contains(name, "--") {
		return usageErr("A drive's name must be 3 to 63 lowercase letters, digits or single -, starting and ending with a letter or digit (got %q).", name)
	}
	c, err := a.client()
	if err != nil {
		return err
	}
	body := map[string]any{"name": name}
	if region != "" {
		body["region"] = region
	}
	a.progress("Creating drive %s…", name)
	raw, err := a.postCreate(ctx, c, "/drives", body)
	if err != nil {
		return noStorageYet(err)
	}
	if a.g.json {
		a.printRaw(raw)
		return nil
	}
	d, _ := readAnswer[driveInfo](raw)
	a.ok("Drive %s created · %s", or(d.Name, name), driveStatusWords(or(str(d.Status), "ACTIVE")))
	if str(d.Status) == "PROVISIONING" {
		fmt.Fprintln(a.stdout, "It's being set up (a few minutes): uploads work once maizehost storage drives shows it ACTIVE.")
	}
	return nil
}

func (a *app) driveDelete(ctx context.Context, drive string, o storageFlags) error {
	drive = strings.TrimSpace(drive)
	if !o.yes {
		what := "It's refused while the drive has files; add --force to delete them too."
		if o.force {
			what = "Every file in it is deleted too, for good."
		}
		return usageErr("This deletes the drive %s. %s Run again with --yes to confirm.", drive, what)
	}
	c, err := a.client()
	if err != nil {
		return err
	}
	q := url.Values{"force": {strconv.FormatBool(o.force)}}
	raw, status, err := c.Do(ctx, http.MethodDelete, api.Path("drives", drive), q, nil, "")
	if err != nil {
		if status == http.StatusConflict {
			var ans struct {
				ObjectCount *int64 `json:"objectCount"`
			}
			_ = json.Unmarshal(raw, &ans)
			files := "files"
			if ans.ObjectCount != nil {
				files = num64Or(ans.ObjectCount, "") + " file(s)"
			}
			return failedErr("not_empty", "The drive %s still has %s. Run again with --force --yes to delete it and every file in it.", drive, files)
		}
		return err
	}
	if a.g.json {
		writeJSON(a.stdout, map[string]any{"deleted": true, "drive": drive, "force": o.force})
		return nil
	}
	if o.force {
		a.ok("Deleting the drive %s and its files (in the background)", drive)
	} else {
		a.ok("Deleted the drive %s", drive)
	}
	return nil
}

// ---------------------------------------------------------------- files

func (a *app) storageLs(ctx context.Context, target, search string) error {
	drive, prefix, err := drivePath(target, "maizehost storage ls <drive>[/folder/]")
	if err != nil {
		return err
	}
	if prefix != "" && !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}
	c, err := a.client()
	if err != nil {
		return err
	}
	var folders []driveFolder
	var files []driveFile
	continuation := ""
	for page := 0; page < 1000; page++ {
		q := url.Values{"limit": {"1000"}}
		if prefix != "" {
			q.Set("prefix", prefix)
		}
		if search = strings.TrimSpace(search); search != "" {
			q.Set("search", search)
		}
		if continuation != "" {
			q.Set("continuation", continuation)
		}
		raw, _, err := c.Do(ctx, http.MethodGet, api.Path("drives", drive, "files"), q, nil, "")
		if err != nil {
			return err
		}
		ans, err := readAnswer[struct {
			Folders          []driveFolder `json:"folders"`
			Files            []driveFile   `json:"files"`
			NextContinuation *string       `json:"nextContinuation"`
		}](raw)
		if err != nil {
			return err
		}
		folders, files = append(folders, ans.Folders...), append(files, ans.Files...)
		continuation = str(ans.NextContinuation)
		if continuation == "" {
			break
		}
	}
	if a.g.json {
		if folders == nil {
			folders = []driveFolder{}
		}
		if files == nil {
			files = []driveFile{}
		}
		writeJSON(a.stdout, map[string]any{"drive": drive, "prefix": prefix, "folders": folders, "files": files})
		return nil
	}
	if len(folders) == 0 && len(files) == 0 {
		where := drive + "/" + prefix
		if search != "" {
			fmt.Fprintf(a.stdout, "Nothing in %s starts with %q.\n", where, search)
		} else {
			fmt.Fprintf(a.stdout, "%s is empty. Upload with maizehost storage cp <file> %s\n", where, where)
		}
		return nil
	}
	t := a.table()
	fmt.Fprintln(t, "NAME\tSIZE\tMODIFIED")
	for _, f := range folders {
		fmt.Fprintf(t, "%s\t%s\t%s\n", or(f.Name, path.Base(f.Prefix))+"/", "-", "-")
	}
	for _, f := range files {
		fmt.Fprintf(t, "%s\t%s\t%s\n", or(f.Name, path.Base(f.Key)), bytesOr(f.Size, "-"), or(str(f.LastModified), "-"))
	}
	return t.Flush()
}

func (a *app) storageRm(ctx context.Context, targets []string, o storageFlags) error {
	if len(targets) == 0 {
		return usageErr("give what to delete: maizehost storage rm <drive>/<key> --yes (a folder ends in / and needs -r)")
	}
	if len(targets) > 1000 {
		return usageErr("rm deletes at most 1,000 paths at once.")
	}
	drive := ""
	keys := []string{}
	for _, t := range targets {
		d, key, err := drivePath(t, "maizehost storage rm <drive>/<key> --yes")
		if err != nil {
			return err
		}
		if drive != "" && !strings.EqualFold(d, drive) {
			return usageErr("rm deletes from one drive at a time (got %s and %s).", drive, d)
		}
		drive = d
		if o.r && key != "" && !strings.HasSuffix(key, "/") {
			key += "/"
		}
		switch {
		case key == "":
			return usageErr("give a file or folder in %s. To delete the drive and every file in it: maizehost storage delete %s --force --yes", d, d)
		case strings.HasSuffix(key, "/") && !o.r:
			return usageErr("%s is a folder: add -r to delete it and everything in it.", t)
		}
		keys = append(keys, key)
	}
	if !o.yes {
		what := strings.Join(targets, ", ")
		if o.r {
			what += " and everything in it"
		}
		return usageErr("This deletes %s, for good. Run again with --yes to confirm.", what)
	}
	c, err := a.client()
	if err != nil {
		return err
	}
	var deleted, freed int64
	for round := 0; ; round++ {
		raw, _, err := c.Once().JSON(ctx, http.MethodPost, api.Path("drives", drive, "delete"), map[string]any{"keys": keys})
		if err != nil {
			return err
		}
		ans, err := readAnswer[struct {
			Deleted    int64 `json:"deleted"`
			BytesFreed int64 `json:"bytesFreed"`
			More       bool  `json:"more"`
		}](raw)
		if err != nil {
			return err
		}
		deleted, freed = deleted+ans.Deleted, freed+ans.BytesFreed
		if !ans.More || round >= 100000 {
			break
		}
		if ans.Deleted == 0 {
			return failedErr("stuck", "Deleting stopped making progress after %d file(s). Run the command again.", deleted)
		}
		a.progress("Deleted %d file(s) so far…", deleted)
	}
	if a.g.json {
		writeJSON(a.stdout, map[string]any{"drive": drive, "deleted": deleted, "bytesFreed": freed})
		return nil
	}
	if deleted == 0 {
		return failedErr("not_found", "Nothing was deleted: there's no file at %s.", strings.Join(targets, ", "))
	}
	a.ok("Deleted %d file(s) from %s (%s freed)", deleted, drive, bytesWords(freed))
	return nil
}

func (a *app) storageMv(ctx context.Context, from, to string) error {
	drive, src, err := drivePath(from, "maizehost storage mv <drive>/<from> <drive>/<to>")
	if err != nil {
		return err
	}
	toDrive, dst, err := drivePath(to, "maizehost storage mv <drive>/<from> <drive>/<to>")
	if err != nil {
		return err
	}
	if !strings.EqualFold(drive, toDrive) {
		return usageErr("mv works inside one drive. To copy between drives, download with cp and upload again.")
	}
	if src == "" {
		return usageErr("give the file or folder to move: maizehost storage mv %s/<from> %s/<to>", drive, drive)
	}
	switch {
	case strings.HasSuffix(src, "/") && dst != "" && !strings.HasSuffix(dst, "/"):
		dst += "/" // a folder moves to a folder
	case !strings.HasSuffix(src, "/") && (dst == "" || strings.HasSuffix(dst, "/")):
		dst += path.Base(src) // a file moved into a folder keeps its name
	}
	if dst == "" {
		return usageErr("give where to move %s to.", from)
	}
	c, err := a.client()
	if err != nil {
		return err
	}
	raw, _, err := c.Once().JSON(ctx, http.MethodPost, api.Path("drives", drive, "move"), map[string]any{"sourceKey": src, "destinationKey": dst})
	if err != nil {
		return err
	}
	if a.g.json {
		a.printRaw(raw)
		return nil
	}
	ans, _ := readAnswer[struct {
		Moved          int64   `json:"moved"`
		DestinationKey *string `json:"destinationKey"`
	}](raw)
	if ans.Moved == 0 {
		a.ok("Nothing to move")
		return nil
	}
	a.ok("Moved %s to %s/%s (%d file(s))", from, drive, or(str(ans.DestinationKey), dst), ans.Moved)
	return nil
}

func (a *app) storageMkdir(ctx context.Context, target string) error {
	drive, prefix, err := drivePath(target, "maizehost storage mkdir <drive>/<folder>/")
	if err != nil {
		return err
	}
	if strings.Trim(prefix, "/") == "" {
		return usageErr("give the folder's name: maizehost storage mkdir %s/<folder>/", drive)
	}
	if !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}
	c, err := a.client()
	if err != nil {
		return err
	}
	raw, _, err := c.Once().JSON(ctx, http.MethodPost, api.Path("drives", drive, "folders"), map[string]any{"prefix": prefix})
	if err != nil {
		return err
	}
	if a.g.json {
		a.printRaw(raw)
		return nil
	}
	a.ok("Made the folder %s/%s", drive, prefix)
	return nil
}

// ---------------------------------------------------------------- share links

func (a *app) storageShare(ctx context.Context, target string, hours int) error {
	drive, key, err := drivePath(target, "maizehost storage share <drive>/<key>")
	if err != nil {
		return err
	}
	if key == "" || strings.HasSuffix(key, "/") {
		return usageErr("share links are for one file: maizehost storage share %s/<key>", drive)
	}
	c, err := a.client()
	if err != nil {
		return err
	}
	raw, _, err := c.Once().JSON(ctx, http.MethodPost, api.Path("drives", drive, "share-links"), map[string]any{"key": key, "expiresInHours": hours})
	if err != nil {
		return err
	}
	if a.g.json {
		a.printRaw(raw)
		return nil
	}
	l, err := readAnswer[shareLink](raw)
	if err != nil || str(l.URL) == "" {
		return failedErr("internal", "The API didn't give the link. Try again.")
	}
	a.ok("Share link for %s/%s (id %s)", drive, or(str(l.Key), key), or(l.ShareLinkID, "-"))
	fmt.Fprintln(a.stdout, *l.URL)
	fmt.Fprintf(a.stdout, "Anyone with this link can download the file until %s. Copy it now: it can't be shown again.\n", or(str(l.ExpiresAt), "it expires"))
	return nil
}

func (a *app) storageShares(ctx context.Context, target string) error {
	drive, key, err := drivePath(target, "maizehost storage shares <drive>")
	if err != nil {
		return err
	}
	c, err := a.client()
	if err != nil {
		return err
	}
	var q url.Values
	if key != "" {
		q = url.Values{"key": {key}}
	}
	raw, _, err := c.Do(ctx, http.MethodGet, api.Path("drives", drive, "share-links"), q, nil, "")
	if err != nil {
		return err
	}
	if a.g.json {
		a.printRaw(raw)
		return nil
	}
	ans, err := readAnswer[struct {
		ShareLinks []shareLink `json:"shareLinks"`
	}](raw)
	if err != nil {
		return err
	}
	if len(ans.ShareLinks) == 0 {
		fmt.Fprintf(a.stdout, "No share links in %s. Make one with maizehost storage share %s/<key>.\n", drive, drive)
		return nil
	}
	active := func(l shareLink) bool { return l.Active != nil && *l.Active }
	sort.SliceStable(ans.ShareLinks, func(i, j int) bool { return active(ans.ShareLinks[i]) && !active(ans.ShareLinks[j]) })
	t := a.table()
	fmt.Fprintln(t, "ID\tFILE\tACTIVE\tEXPIRES\tDOWNLOADS")
	for _, l := range ans.ShareLinks {
		state := "no"
		if active(l) {
			state = "yes"
		}
		fmt.Fprintf(t, "%s\t%s\t%s\t%s\t%s\n", l.ShareLinkID, or(str(l.Key), "-"), state, or(str(l.ExpiresAt), "-"), num64Or(l.DownloadCount, "0"))
	}
	return t.Flush()
}

func (a *app) storageUnshare(ctx context.Context, id string) error {
	c, err := a.client()
	if err != nil {
		return err
	}
	if _, _, err := c.Do(ctx, http.MethodDelete, api.Path("share-links", id), nil, nil, ""); err != nil {
		return err
	}
	if a.g.json {
		writeJSON(a.stdout, map[string]any{"revoked": true, "shareLinkId": id})
		return nil
	}
	a.ok("Turned off the share link %s (within a minute)", id)
	return nil
}

// ---------------------------------------------------------------- usage

func (a *app) storageUsage(ctx context.Context) error {
	c, err := a.client()
	if err != nil {
		return err
	}
	raw, _, err := c.Do(ctx, http.MethodGet, "/storage-usage", nil, nil, "")
	if err != nil {
		return noStorageYet(err)
	}
	if a.g.json {
		a.printRaw(raw)
		return nil
	}
	u, err := readAnswer[struct {
		UsedBytes                int64       `json:"usedBytes"`
		QuotaBytes               int64       `json:"quotaBytes"`
		FreeBytes                *int64      `json:"freeBytes"`
		RemainingBytes           *int64      `json:"remainingBytes"`
		ObjectCount              *int64      `json:"objectCount"`
		Period                   *string     `json:"period"`
		DownloadedBytesThisMonth *int64      `json:"downloadedBytesThisMonth"`
		DownloadAllowanceBytes   *int64      `json:"downloadAllowanceBytes"`
		Status                   *string     `json:"status"`
		StatusReason             *string     `json:"statusReason"`
		Buckets                  []driveInfo `json:"buckets"`
		Drives                   []driveInfo `json:"drives"`
	}](raw)
	if err != nil {
		return err
	}
	line := fmt.Sprintf("Storage: %s of %s", bytesWords(u.UsedBytes), bytesWords(u.QuotaBytes))
	if u.QuotaBytes > 0 {
		line += fmt.Sprintf(" (%d%%)", u.UsedBytes*100/u.QuotaBytes)
	}
	if u.FreeBytes != nil && *u.FreeBytes > 0 {
		line += ", " + bytesWords(*u.FreeBytes) + " of it free"
	}
	fmt.Fprintln(a.stdout, line)
	if u.DownloadedBytesThisMonth != nil && u.DownloadAllowanceBytes != nil {
		fmt.Fprintf(a.stdout, "Downloads this month%s: %s of %s free\n", map[bool]string{true: " (" + str(u.Period) + ")", false: ""}[str(u.Period) != ""],
			bytesWords(*u.DownloadedBytesThisMonth), bytesWords(*u.DownloadAllowanceBytes))
	}
	if u.ObjectCount != nil {
		fmt.Fprintf(a.stdout, "Files: %d\n", *u.ObjectCount)
	}
	if s := str(u.Status); s != "" && s != "ACTIVE" {
		fmt.Fprintln(a.stdout, a.paint(a.colorOut, red, "! ")+driveStatusWords(s)+": "+or(str(u.StatusReason), "see the console's Storage page."))
	}
	drives := u.Drives
	if drives == nil {
		drives = u.Buckets
	}
	if len(drives) > 0 {
		fmt.Fprintln(a.stdout)
		t := a.table()
		fmt.Fprintln(t, "DRIVE\tREGION\tSTATUS\tUSED\tFILES")
		for _, d := range drives {
			fmt.Fprintf(t, "%s\t%s\t%s\t%s\t%s\n", d.Name, d.where(), or(str(d.Status), "-"), bytesOr(d.UsedBytes, "-"), num64Or(d.ObjectCount, "-"))
		}
		return t.Flush()
	}
	return nil
}

// statLocal answers what's at a local path, or nil when there's nothing.
func statLocal(p string) os.FileInfo {
	info, err := os.Stat(p)
	if err != nil {
		return nil
	}
	return info
}
