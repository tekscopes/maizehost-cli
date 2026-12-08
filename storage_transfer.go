package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tekscopes/maizehost-cli/internal/api"
)

// storage cp (8 Dec 2026): files go up through the upload link POST /v1/drives/{drive}/upload-url hands out, either one
// PUT of the raw file (up to 100 MB) or in parts: create, the parts (partSize each, up to 4 at once, each tried up to 4
// times), complete; abort when it fails or is stopped. Downloads come from GET …/download-url's link. Both stream
// from and to disk: a file is never read into memory whole. Progress goes to standard error when it's a terminal.

const (
	partWorkers = 4 // parts sent at once
	partRetries = 3 // tries after the first, per part (and per simple upload)
)

// driveUploadLink is POST /v1/drives/{drive}/upload-url's answer.
type driveUploadLink struct {
	Mode            string `json:"mode"`
	Key             string `json:"key"`
	URL             string `json:"url"`
	Method          string `json:"method"`
	CreateURL       string `json:"createUrl"`
	PartURLTemplate string `json:"partUrlTemplate"`
	CompleteURL     string `json:"completeUrl"`
	AbortURL        string `json:"abortUrl"`
	PartSize        int64  `json:"partSize"`
	MaxBytes        *int64 `json:"maxBytes"`
}

// uploaded is what an upload ends with.
type uploaded struct {
	Drive string `json:"drive"`
	Key   string `json:"key"`
	Size  int64  `json:"size"`
	ETag  string `json:"etag,omitempty"`
	From  string `json:"from"`
}

// transferClient is the client for upload and download links: no time limit on a whole transfer (a big file takes as
// long as it takes; Ctrl-C stops it).
func (a *app) transferClient(c *api.Client) *api.Client {
	cp := *c
	if a.httpClient != nil {
		h := *a.httpClient
		h.Timeout = 0
		cp.HTTP = &h
	}
	return &cp
}

// localPath is p from the working folder.
func (a *app) localPath(p string) string {
	if filepath.IsAbs(p) {
		return p
	}
	if wd, err := a.workDir(); err == nil {
		return filepath.Join(wd, p)
	}
	return p
}

func (a *app) storageCp(ctx context.Context, from, to string, recursive bool) error {
	if from == "-" {
		return usageErr("cp uploads files from disk, not standard input. Save it to a file first.")
	}
	if info := statLocal(a.localPath(from)); info != nil {
		return a.upload(ctx, a.localPath(from), info, from, to, recursive)
	}
	drive, key, err := drivePath(from, "maizehost storage cp <drive>/<key> <local-path>")
	if err != nil {
		return err
	}
	if !strings.Contains(from, "/") {
		return failedErr("not_found", "There's no file or folder %s on this computer. To download, give <drive>/<key>.", from)
	}
	if recursive {
		return usageErr("-r uploads a folder; cp downloads one file at a time.")
	}
	if key == "" || strings.HasSuffix(key, "/") {
		return usageErr("cp downloads one file: give its key, e.g. %s/photos/a.jpg.", drive)
	}
	return a.download(ctx, drive, key, to)
}

// ---------------------------------------------------------------- upload

func (a *app) upload(ctx context.Context, local string, info os.FileInfo, shown, to string, recursive bool) error {
	drive, dest, err := drivePath(to, "maizehost storage cp <local-file> <drive>/<path>")
	if err != nil {
		return err
	}
	if !info.IsDir() && !info.Mode().IsRegular() {
		return usageErr("%s isn't a regular file.", shown)
	}
	if info.IsDir() && !recursive {
		return usageErr("%s is a folder: add -r to upload it and everything in it.", shown)
	}
	// A path that's empty or ends in / keeps the local name; any other is the new name.
	if dest == "" || strings.HasSuffix(dest, "/") {
		dest += filepath.Base(filepath.Clean(local))
	}
	c, err := a.client()
	if err != nil {
		return err
	}
	var done []uploaded
	if !info.IsDir() {
		u, err := a.uploadFile(ctx, c, drive, dest, local, info.Size())
		if err != nil {
			return err
		}
		done = append(done, u)
	} else {
		type item struct {
			path, key string
			size      int64
		}
		var items []item
		skipped := 0
		err := filepath.WalkDir(local, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				return nil
			}
			if !d.Type().IsRegular() {
				skipped++ // links and devices aren't uploaded
				return nil
			}
			fi, err := d.Info()
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(local, p)
			if err != nil {
				return err
			}
			items = append(items, item{p, strings.TrimSuffix(dest, "/") + "/" + filepath.ToSlash(rel), fi.Size()})
			return nil
		})
		if err != nil {
			return failedErr("local", "Couldn't read %s: %s", shown, plainError(err))
		}
		if len(items) == 0 {
			return usageErr("%s has no files to upload.", shown)
		}
		if skipped > 0 {
			a.progress("Skipping %d link(s) or special file(s) in %s.", skipped, shown)
		}
		for i, it := range items {
			if len(items) > 1 {
				a.progress("[%d/%d] %s", i+1, len(items), it.key)
			}
			u, err := a.uploadFile(ctx, c, drive, it.key, it.path, it.size)
			if err != nil {
				if len(done) > 0 {
					return fmt.Errorf("%s (%d of %d file(s) were uploaded before it)", errText(err), len(done), len(items))
				}
				return err
			}
			done = append(done, u)
			if !a.g.json {
				a.ok("Uploaded %s → %s/%s (%s)", it.path, drive, u.Key, bytesWords(u.Size))
			}
		}
	}
	if a.g.json {
		if len(done) == 1 && !info.IsDir() {
			writeJSON(a.stdout, done[0])
		} else {
			writeJSON(a.stdout, map[string]any{"drive": drive, "uploaded": done})
		}
		return nil
	}
	if !info.IsDir() {
		a.ok("Uploaded %s → %s/%s (%s)", shown, drive, done[0].Key, bytesWords(done[0].Size))
	} else {
		var total int64
		for _, u := range done {
			total += u.Size
		}
		a.ok("Uploaded %d file(s) to %s (%s)", len(done), drive, bytesWords(total))
	}
	return nil
}

// errText is an error's words, the API's or the CLI's.
func errText(err error) string {
	var apiErr *api.Error
	if errors.As(err, &apiErr) {
		return apiErr.Message
	}
	return err.Error()
}

// uploadFile sends one file to key in drive.
func (a *app) uploadFile(ctx context.Context, c *api.Client, drive, key, local string, size int64) (uploaded, error) {
	contentType := mime.TypeByExtension(strings.ToLower(filepath.Ext(local)))
	body := map[string]any{"key": key, "size": size}
	if contentType != "" {
		body["contentType"] = contentType
	}
	raw, _, err := c.Once().JSON(ctx, http.MethodPost, api.Path("drives", drive, "upload-url"), body)
	if err != nil {
		return uploaded{}, err
	}
	link, err := readAnswer[driveUploadLink](raw)
	if err != nil {
		return uploaded{}, err
	}
	if link.MaxBytes != nil && size > *link.MaxBytes {
		return uploaded{}, failedErr("too_large", "%s is %s; there's room for %s. Delete files or choose a bigger size in the console.",
			local, bytesWords(size), bytesWords(*link.MaxBytes))
	}
	f, err := os.Open(local)
	if err != nil {
		return uploaded{}, failedErr("local", "Couldn't open %s: %s", local, plainError(err))
	}
	defer f.Close()
	tc := a.transferClient(c)
	bar := a.newProgressBar(path.Base(filepath.ToSlash(local)), size)
	defer bar.finish()
	var ans []byte
	if link.Mode == "multipart" {
		ans, err = a.uploadParts(ctx, tc, link, f, size, contentType, bar)
	} else {
		ans, err = a.uploadSimple(ctx, tc, link, f, size, contentType, bar)
	}
	if err != nil {
		return uploaded{}, err
	}
	u := uploaded{Drive: drive, Key: or(link.Key, key), Size: size, From: local}
	var done struct {
		Key  string `json:"key"`
		Size *int64 `json:"size"`
		ETag string `json:"etag"`
	}
	if json.Unmarshal(ans, &done) == nil {
		u.Key, u.ETag = or(done.Key, u.Key), done.ETag
		if done.Size != nil {
			u.Size = *done.Size
		}
	}
	return u, nil
}

// withRetries runs try until it works, it fails in a way trying again can't help, or it has failed partRetries more
// times. A 429 waits a second; other failures wait 1, 2, 4 s.
func (a *app) withRetries(ctx context.Context, try func() error) error {
	for n := 0; ; n++ {
		err := try()
		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		wait, again := retryWait(err, n)
		if !again || n == partRetries {
			return err
		}
		if err := a.sleep(ctx, wait); err != nil {
			return err
		}
	}
}

func retryWait(err error, n int) (time.Duration, bool) {
	var apiErr *api.Error
	var netErr *api.NetworkError
	switch {
	case errors.As(err, &apiErr) && apiErr.Status == http.StatusTooManyRequests:
		return time.Second, true
	case errors.As(err, &apiErr) && apiErr.Status >= 500:
		return time.Second << n, true
	case errors.As(err, &netErr) && !netErr.Canceled:
		return time.Second << n, true
	}
	return 0, false
}

// transferErr says what a failed upload means.
func transferErr(ctx context.Context, err error, what string) error {
	if ctx.Err() != nil {
		return failedErr("stopped", "Stopped: %s wasn't uploaded.", what)
	}
	var apiErr *api.Error
	if errors.As(err, &apiErr) && apiErr.Status == http.StatusUnauthorized {
		return failedErr("link_expired", "The upload link for %s expired before it was sent. Run the command again.", what)
	}
	return err
}

func (a *app) uploadSimple(ctx context.Context, c *api.Client, link driveUploadLink, f *os.File, size int64, contentType string, bar *progressBar) ([]byte, error) {
	if link.URL == "" {
		return nil, failedErr("internal", "The API didn't give an upload link. Try again.")
	}
	method := strings.ToUpper(or(link.Method, http.MethodPut))
	var ans []byte
	err := a.withRetries(ctx, func() error {
		bar.set(0)
		body := &countingReader{r: io.NewSectionReader(f, 0, size), bar: bar}
		var err error
		ans, _, _, err = c.Raw(ctx, method, link.URL, body, size, or(contentType, "application/octet-stream"))
		return err
	})
	if err != nil {
		return nil, transferErr(ctx, err, f.Name())
	}
	return ans, nil
}

// fill puts the upload's id and a part's number into a link from the API.
func fill(link, uploadID string, part int) string {
	link = strings.ReplaceAll(link, "{uploadId}", url.PathEscape(uploadID))
	return strings.ReplaceAll(link, "{partNumber}", strconv.Itoa(part))
}

type partDone struct {
	PartNumber int    `json:"partNumber"`
	ETag       string `json:"etag"`
}

func (a *app) uploadParts(ctx context.Context, c *api.Client, link driveUploadLink, f *os.File, size int64, contentType string, bar *progressBar) ([]byte, error) {
	if link.CreateURL == "" || link.PartURLTemplate == "" || link.CompleteURL == "" || link.PartSize <= 0 {
		return nil, failedErr("internal", "The API's upload link is incomplete. Try again.")
	}
	var created []byte
	err := a.withRetries(ctx, func() error {
		var err error
		created, _, _, err = c.Raw(ctx, http.MethodPost, link.CreateURL, nil, 0, "")
		return err
	})
	if err != nil {
		return nil, transferErr(ctx, err, f.Name())
	}
	var up struct {
		UploadID string `json:"uploadId"`
	}
	if json.Unmarshal(created, &up) != nil || up.UploadID == "" {
		return nil, failedErr("internal", "The upload address didn't start the upload. Try again.")
	}
	abort := func() {
		if link.AbortURL == "" {
			return
		}
		actx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_, _, _, _ = c.Raw(actx, http.MethodDelete, fill(link.AbortURL, up.UploadID, 0), nil, 0, "")
	}

	count := int((size + link.PartSize - 1) / link.PartSize)
	if count < 1 {
		count = 1
	}
	parts := make([]partDone, count)
	pctx, cancel := context.WithCancel(ctx)
	defer cancel()
	jobs := make(chan int)
	var wg sync.WaitGroup
	var once sync.Once
	var firstErr error
	workers := partWorkers
	if count < workers {
		workers = count
	}
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				off := int64(i) * link.PartSize
				n := link.PartSize
				if off+n > size {
					n = size - off
				}
				target := fill(link.PartURLTemplate, up.UploadID, i+1)
				var etag string
				err := a.withRetries(pctx, func() error {
					ans, hdr, _, err := c.Raw(pctx, http.MethodPut, target, io.NewSectionReader(f, off, n), n, or(contentType, "application/octet-stream"))
					if err != nil {
						return err
					}
					var p partDone
					_ = json.Unmarshal(ans, &p)
					etag = or(p.ETag, hdr.Get("ETag"))
					if etag == "" {
						return failedErr("internal", "The upload address didn't confirm part %d.", i+1)
					}
					return nil
				})
				if err != nil {
					once.Do(func() { firstErr = err; cancel() })
					continue
				}
				parts[i] = partDone{PartNumber: i + 1, ETag: etag}
				bar.add(n)
			}
		}()
	}
feed:
	for i := 0; i < count; i++ {
		select {
		case jobs <- i:
		case <-pctx.Done():
			break feed
		}
	}
	close(jobs)
	wg.Wait()
	if firstErr == nil && ctx.Err() != nil {
		firstErr = ctx.Err()
	}
	if firstErr != nil {
		abort()
		return nil, transferErr(ctx, firstErr, f.Name())
	}
	sort.Slice(parts, func(i, j int) bool { return parts[i].PartNumber < parts[j].PartNumber })
	body, _ := json.Marshal(map[string]any{"parts": parts})
	var ans []byte
	err = a.withRetries(ctx, func() error {
		var err error
		ans, _, _, err = c.Raw(ctx, http.MethodPost, fill(link.CompleteURL, up.UploadID, 0), strings.NewReader(string(body)), int64(len(body)), "application/json")
		return err
	})
	if err != nil {
		abort()
		return nil, transferErr(ctx, err, f.Name())
	}
	return ans, nil
}

// ---------------------------------------------------------------- download

func (a *app) download(ctx context.Context, drive, key, to string) error {
	c, err := a.client()
	if err != nil {
		return err
	}
	raw, _, err := c.Do(ctx, http.MethodGet, api.Path("drives", drive, "download-url"), url.Values{"key": {key}}, nil, "")
	if err != nil {
		return err
	}
	link, err := readAnswer[struct {
		URL  string `json:"url"`
		Name string `json:"name"`
		Size *int64 `json:"size"`
	}](raw)
	if err != nil || link.URL == "" {
		return failedErr("internal", "The API didn't give a download link. Try again.")
	}
	name := or(link.Name, path.Base(key))
	tc := a.transferClient(c)
	body, length, err := tc.Stream(ctx, link.URL)
	if err != nil {
		return err
	}
	defer body.Close()
	if length < 0 && link.Size != nil {
		length = *link.Size
	}
	host := ""
	if u, perr := url.Parse(link.URL); perr == nil {
		host = u.Host
	}
	if to == "-" {
		if _, err := io.Copy(a.stdout, body); err != nil {
			return streamErr(ctx, host, err)
		}
		return nil
	}
	dest := a.localPath(to)
	if info := statLocal(dest); (info != nil && info.IsDir()) || strings.HasSuffix(to, "/") || strings.HasSuffix(to, string(filepath.Separator)) {
		dest = filepath.Join(dest, filepath.Base(filepath.FromSlash(name)))
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return failedErr("local", "Couldn't make the folder for %s: %s", dest, plainError(err))
	}
	// Into a file beside it first, so a download that stops never leaves half a file under the real name.
	tmp, err := os.CreateTemp(filepath.Dir(dest), "."+filepath.Base(dest)+".part-*")
	if err != nil {
		return failedErr("local", "Couldn't write in %s: %s", filepath.Dir(dest), plainError(err))
	}
	bar := a.newProgressBar(name, length)
	n, err := io.Copy(tmp, &countingReader{r: body, bar: bar})
	bar.finish()
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp.Name())
		return streamErr(ctx, host, err)
	}
	if err := os.Rename(tmp.Name(), dest); err != nil {
		os.Remove(tmp.Name())
		return failedErr("local", "Couldn't save %s: %s", dest, plainError(err))
	}
	if a.g.json {
		writeJSON(a.stdout, map[string]any{"drive": drive, "key": key, "path": dest, "size": n})
		return nil
	}
	a.ok("Downloaded %s/%s → %s (%s)", drive, key, dest, bytesWords(n))
	return nil
}

func streamErr(ctx context.Context, host string, err error) error {
	if ctx.Err() != nil {
		return failedErr("stopped", "Stopped: the download didn't finish, and nothing was saved.")
	}
	var pe *os.PathError
	if errors.As(err, &pe) {
		return failedErr("local", "Couldn't write the file: %s", plainError(err))
	}
	return api.StreamError(host, err)
}

// ---------------------------------------------------------------- progress

// progressBar prints "name  45%  12 MB of 27 MB" on standard error, at most 5 times a second, only when it's a
// terminal (and never with --json).
type progressBar struct {
	a     *app
	name  string
	total int64
	done  atomic.Int64
	on    bool
	mu    sync.Mutex
	last  time.Time
	shown bool
}

func (a *app) newProgressBar(name string, total int64) *progressBar {
	return &progressBar{a: a, name: name, total: total, on: a.stderrTTY && !a.g.json}
}

func (p *progressBar) set(n int64) { p.done.Store(n); p.draw(false) }
func (p *progressBar) add(n int64) { p.done.Add(n); p.draw(false) }

func (p *progressBar) draw(final bool) {
	if !p.on {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !final && time.Since(p.last) < 200*time.Millisecond {
		return
	}
	p.last = time.Now()
	done := p.done.Load()
	line := fmt.Sprintf("%s  %s", p.name, bytesWords(done))
	if p.total > 0 {
		line = fmt.Sprintf("%s  %3d%%  %s of %s", p.name, done*100/p.total, bytesWords(done), bytesWords(p.total))
	}
	fmt.Fprintf(p.a.stderr, "\r\x1b[K%s", line)
	p.shown = true
}

func (p *progressBar) finish() {
	if !p.on || !p.shown {
		return
	}
	p.draw(true)
	p.mu.Lock()
	defer p.mu.Unlock()
	fmt.Fprintln(p.a.stderr)
	p.on = false
}

// countingReader moves a progress bar as it's read.
type countingReader struct {
	r   io.Reader
	bar *progressBar
}

func (c *countingReader) Read(b []byte) (int, error) {
	n, err := c.r.Read(b)
	if n > 0 {
		c.bar.add(int64(n))
	}
	return n, err
}
