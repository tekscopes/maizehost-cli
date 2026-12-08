package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// Storage (8 Dec 2026): maizehost storage against the /v1/drives contract, with a fake upload address on the same
// server. The upload links carry their own secret (?token=SECRET) and must never be printed.

const (
	shopDrive  = `{"storageBucketId":"d-1","name":"shop","region":"r-code-1","regionName":"Lagos","status":"ACTIVE","usedBytes":1572864,"objectCount":3,"createdAt":"2026-12-08T09:00:00Z"}`
	linkSecret = "SECRETlinktoken123"
)

func TestStorageDrives(t *testing.T) {
	h := newHarness(t)
	h.handle("GET", "/v1/drives", 200, `{"drives":[`+shopDrive+`]}`)
	h.wantExit(h.run("storage", "drives"), exitOK)
	out := h.stdout.String()
	for _, want := range []string{"NAME", "shop", "Lagos", "ACTIVE", "1.5 MB", "3"} {
		if !strings.Contains(out, want) {
			t.Fatalf("drives %q lacks %q", out, want)
		}
	}
	h.handle("GET", "/v1/drives", 200, `{"drives":[]}`)
	h.wantExit(h.run("storage", "list"), exitOK)
	if !strings.Contains(h.stdout.String(), "No drives yet") {
		t.Fatalf("empty %q", h.stdout.String())
	}
	h.wantExit(h.run("storage", "drives", "--json"), exitOK)
	if strings.TrimSpace(h.stdout.String()) != `{"drives":[]}` {
		t.Fatalf("--json %q", h.stdout.String())
	}
	delete(h.routes, "GET /v1/drives")
	h.wantExit(h.run("storage", "drives"), exitFailed)
	if !strings.Contains(h.stderr.String(), "doesn't offer storage yet") {
		t.Fatalf("stderr %q", h.stderr.String())
	}
}

func TestStorageCreateWaitsWhileTheCloudIsSetUp(t *testing.T) {
	h := newHarness(t)
	tries := 0
	h.routes["POST /v1/drives"] = func(w http.ResponseWriter, r *http.Request) {
		tries++
		w.Header().Set("Content-Type", "application/json")
		if tries == 1 {
			w.WriteHeader(http.StatusAccepted)
			io.WriteString(w, `{"status":"SETTING_UP","message":"Your cloud is being set up."}`)
			return
		}
		w.WriteHeader(http.StatusCreated)
		io.WriteString(w, `{"driveId":"d-1","name":"shop","status":"PROVISIONING"}`)
	}
	h.wantExit(h.run("storage", "create", "shop", "--region", "lagos"), exitOK)
	reqs := h.requests()
	if tries != 2 || string(reqs[1].Body) != `{"name":"shop","region":"lagos"}` || reqs[0].Header.Get("Idempotency-Key") == reqs[1].Header.Get("Idempotency-Key") {
		t.Fatalf("tries %d requests %+v", tries, reqs)
	}
	if !strings.Contains(h.stdout.String(), "✓ Drive shop created · PROVISIONING (setting up)") || !strings.Contains(h.stderr.String(), "Setting up your cloud") {
		t.Fatalf("stdout %q stderr %q", h.stdout.String(), h.stderr.String())
	}
}

func TestStorageRefusals(t *testing.T) {
	h := newHarness(t)
	h.write("site/a.txt", "a")
	for args, want := range map[string]string{
		"storage":                          "say what to do",
		"storage frob":                     "unknown storage command",
		"storage create Shop":              "lowercase letters",
		"storage create a--b":              "lowercase letters",
		"storage ls shop --hours 2":        "doesn't take --hours",
		"storage delete shop":              "Run again with --yes",
		"storage delete shop/x --yes":      "give the drive's name or id",
		"storage rm shop/photos/ --yes":    "add -r",
		"storage rm shop --yes":            "storage delete shop --force --yes",
		"storage rm shop/a.txt":            "Run again with --yes",
		"storage rm shop/a b/c --yes":      "one drive at a time",
		"storage mv shop/a other/a":        "inside one drive",
		"storage mkdir shop":               "give the folder's name",
		"storage share shop/photos/":       "one file",
		"storage share shop/a --hours 200": "--hours is 1 to 168",
		"storage cp site shop/":            "add -r",
		"storage cp shop/ x":               "cp downloads one file",
		"storage cp nothing-here x":        "no file or folder nothing-here",
		"storage cp - shop/x":              "not standard input",
	} {
		code := h.run(strings.Fields(args)...)
		if code == exitOK || !strings.Contains(h.stderr.String(), want) {
			t.Fatalf("%s: exit %d, stderr %q, want %q", args, code, h.stderr.String(), want)
		}
	}
	for _, r := range h.requests() {
		t.Fatalf("a refusal called the API: %s %s", r.Method, r.Path)
	}
}

func TestStorageDelete(t *testing.T) {
	h := newHarness(t)
	h.handle("DELETE", "/v1/drives/shop", 409, `{"error":{"code":"conflict","message":"This drive has 12 files. Delete them with it by adding force=true."},"objectCount":12}`)
	h.wantExit(h.run("storage", "delete", "shop", "--yes"), exitFailed)
	if !strings.Contains(h.stderr.String(), "The drive shop still has 12 file(s). Run again with --force --yes") || strings.Contains(h.stderr.String(), "force=true") {
		t.Fatalf("stderr %q", h.stderr.String())
	}
	h.handle("DELETE", "/v1/drives/shop", 204, ``)
	h.reqs = nil
	h.wantExit(h.run("storage", "delete", "shop", "--force", "--yes"), exitOK)
	if r := h.requests(); len(r) != 1 || r[0].RawQuery != "force=true" {
		t.Fatalf("requests %+v", r)
	}
}

func TestStorageLsFollowsPages(t *testing.T) {
	h := newHarness(t)
	h.routes["GET /v1/drives/shop/files"] = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("continuation") == "" {
			io.WriteString(w, `{"folders":[{"prefix":"photos/2026/","name":"2026"}],"files":[{"key":"photos/a.jpg","name":"a.jpg","size":2048,"lastModified":"2026-12-08T10:00:00Z"}],"nextContinuation":"p2"}`)
			return
		}
		io.WriteString(w, `{"folders":[],"files":[{"key":"photos/b.jpg","name":"b.jpg","size":10}],"nextContinuation":null}`)
	}
	h.wantExit(h.run("storage", "ls", "shop/photos", "--search", "a"), exitOK)
	out := h.stdout.String()
	for _, want := range []string{"2026/", "a.jpg", "2 KB", "b.jpg", "10 B"} {
		if !strings.Contains(out, want) {
			t.Fatalf("ls %q lacks %q", out, want)
		}
	}
	reqs := h.requests()
	if len(reqs) != 2 || reqs[0].RawQuery != "limit=1000&prefix=photos%2F&search=a" || !strings.Contains(reqs[1].RawQuery, "continuation=p2") {
		t.Fatalf("requests %+v", reqs)
	}
	h.wantExit(h.run("storage", "ls", "shop/photos/", "--json"), exitOK)
	var ans struct {
		Files []driveFile `json:"files"`
	}
	if json.Unmarshal(h.stdout.Bytes(), &ans) != nil || len(ans.Files) != 2 {
		t.Fatalf("--json %q", h.stdout.String())
	}
}

// uploadFake records what reached the fake upload address.
type uploadFake struct {
	mu      sync.Mutex
	parts   map[string]string // part number → body
	fails   map[string]int    // part number → failures left
	auth    []string          // Authorization headers seen there
	aborted bool
	done    string // the complete body
}

func (h *harness) uploadAddress(f *uploadFake, partStatus int) {
	f.parts, f.auth = map[string]string{}, nil
	base := "/up/v1/storage"
	record := func(r *http.Request) {
		f.mu.Lock()
		f.auth = append(f.auth, r.Header.Get("Authorization"))
		f.mu.Unlock()
	}
	h.routes["PUT "+base+"/object"] = func(w http.ResponseWriter, r *http.Request) {
		record(r)
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.parts["simple"] = string(body) + "|" + r.Header.Get("Content-Type")
		f.mu.Unlock()
		io.WriteString(w, `{"key":"docs/a.txt","size":5,"etag":"e-simple"}`)
	}
	h.routes["POST "+base+"/uploads"] = func(w http.ResponseWriter, r *http.Request) {
		record(r)
		io.WriteString(w, `{"uploadId":"U1"}`)
	}
	for _, n := range []string{"1", "2", "3"} {
		n := n
		h.routes["PUT "+base+"/uploads/U1/parts/"+n] = func(w http.ResponseWriter, r *http.Request) {
			record(r)
			body, _ := io.ReadAll(r.Body)
			f.mu.Lock()
			fail := f.fails[n] > 0
			if fail {
				f.fails[n]--
			}
			f.mu.Unlock()
			if fail {
				w.WriteHeader(http.StatusInternalServerError)
				io.WriteString(w, `{"error":"try again"}`)
				return
			}
			if partStatus != 200 {
				w.WriteHeader(partStatus)
				io.WriteString(w, `{"error":"Your storage is full."}`)
				return
			}
			f.mu.Lock()
			f.parts[n] = string(body)
			f.mu.Unlock()
			io.WriteString(w, `{"partNumber":`+n+`,"etag":"e`+n+`"}`)
		}
	}
	h.routes["POST "+base+"/uploads/U1/complete"] = func(w http.ResponseWriter, r *http.Request) {
		record(r)
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.done = string(body)
		f.mu.Unlock()
		io.WriteString(w, `{"key":"big.bin","size":10,"etag":"e-big"}`)
	}
	h.routes["DELETE "+base+"/uploads/U1"] = func(w http.ResponseWriter, r *http.Request) {
		record(r)
		f.mu.Lock()
		f.aborted = true
		f.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}
}

func (h *harness) simpleLink() string {
	return `{"mode":"simple","key":"docs/a.txt","url":"` + h.server.URL + `/up/v1/storage/object?token=` + linkSecret + `","method":"PUT","expiresAt":"2026-12-08T11:00:00Z","maxBytes":1000}`
}

func (h *harness) multipartLink() string {
	b := h.server.URL + "/up/v1/storage"
	return `{"mode":"multipart","key":"big.bin","createUrl":"` + b + `/uploads?token=` + linkSecret + `","partUrlTemplate":"` + b +
		`/uploads/{uploadId}/parts/{partNumber}?token=` + linkSecret + `","completeUrl":"` + b + `/uploads/{uploadId}/complete?token=` + linkSecret +
		`","abortUrl":"` + b + `/uploads/{uploadId}?token=` + linkSecret + `","partSize":4,"expiresAt":"2026-12-09T10:00:00Z","maxBytes":1000}`
}

func (h *harness) noLinkSecret() {
	h.t.Helper()
	if strings.Contains(h.stdout.String()+h.stderr.String(), linkSecret) {
		h.t.Fatalf("the link's secret was printed:\n%s\n%s", h.stdout.String(), h.stderr.String())
	}
}

func TestStorageUploadSimple(t *testing.T) {
	h := newHarness(t)
	h.write("a.txt", "hello")
	f := &uploadFake{}
	h.uploadAddress(f, 200)
	h.handle("POST", "/v1/drives/shop/upload-url", 200, h.simpleLink())
	h.wantExit(h.run("storage", "cp", "a.txt", "shop/docs/"), exitOK)
	h.noLinkSecret()
	reqs := h.requests()
	var asked map[string]any
	json.Unmarshal(reqs[0].Body, &asked)
	if asked["key"] != "docs/a.txt" || asked["size"] != float64(5) || asked["contentType"] != "text/plain; charset=utf-8" {
		t.Fatalf("upload-url body %s", reqs[0].Body)
	}
	if f.parts["simple"] != "hello|text/plain; charset=utf-8" {
		t.Fatalf("sent %q", f.parts["simple"])
	}
	for _, a := range f.auth {
		if a != "" {
			t.Fatal("the access token went to the upload address")
		}
	}
	if !strings.Contains(h.stdout.String(), "✓ Uploaded a.txt → shop/docs/a.txt (5 B)") {
		t.Fatalf("stdout %q", h.stdout.String())
	}

	// Too big for the space left: refused before anything is sent.
	h.handle("POST", "/v1/drives/shop/upload-url", 200, strings.Replace(h.simpleLink(), `"maxBytes":1000`, `"maxBytes":3`, 1))
	f.parts = map[string]string{}
	h.wantExit(h.run("storage", "cp", "a.txt", "shop/x.txt"), exitFailed)
	if !strings.Contains(h.stderr.String(), "there's room for 3 B") || len(f.parts) != 0 {
		t.Fatalf("stderr %q parts %v", h.stderr.String(), f.parts)
	}

	// The API refuses the link (storage full): its words.
	h.handle("POST", "/v1/drives/shop/upload-url", 400, `{"error":{"code":"invalid_request","message":"Your storage is full. Delete files or choose a bigger size."}}`)
	h.wantExit(h.run("storage", "cp", "a.txt", "shop/x.txt", "--json"), exitFailed)
	if !strings.Contains(h.stdout.String(), "Your storage is full") {
		t.Fatalf("stdout %q", h.stdout.String())
	}
}

func TestStorageUploadMultipartRetriesAPart(t *testing.T) {
	h := newHarness(t)
	h.write("big.bin", "0123456789")
	f := &uploadFake{fails: map[string]int{"2": 1}}
	h.uploadAddress(f, 200)
	h.handle("POST", "/v1/drives/shop/upload-url", 200, h.multipartLink())
	h.wantExit(h.run("storage", "cp", "big.bin", "shop", "--json"), exitOK)
	h.noLinkSecret()
	if f.parts["1"] != "0123" || f.parts["2"] != "4567" || f.parts["3"] != "89" {
		t.Fatalf("parts %v", f.parts)
	}
	if f.done != `{"parts":[{"partNumber":1,"etag":"e1"},{"partNumber":2,"etag":"e2"},{"partNumber":3,"etag":"e3"}]}` || f.aborted {
		t.Fatalf("complete %q aborted %v", f.done, f.aborted)
	}
	var u uploaded
	if json.Unmarshal(h.stdout.Bytes(), &u) != nil || u.Key != "big.bin" || u.Size != 10 || u.Drive != "shop" {
		t.Fatalf("--json %q", h.stdout.String())
	}
}

func TestStorageUploadMultipartAbortsOnFailure(t *testing.T) {
	h := newHarness(t)
	h.write("big.bin", "0123456789")
	f := &uploadFake{}
	h.uploadAddress(f, http.StatusRequestEntityTooLarge)
	h.handle("POST", "/v1/drives/shop/upload-url", 200, h.multipartLink())
	h.wantExit(h.run("storage", "cp", "big.bin", "shop/big.bin"), exitFailed)
	h.noLinkSecret()
	if !f.aborted || f.done != "" || !strings.Contains(h.stderr.String(), "Your storage is full.") {
		t.Fatalf("aborted %v done %q stderr %q", f.aborted, f.done, h.stderr.String())
	}

	// Ctrl-C while a part is on its way: the upload is aborted too.
	h2 := newHarness(t)
	h2.write("big.bin", "0123456789")
	f2 := &uploadFake{}
	h2.uploadAddress(f2, 200)
	h2.handle("POST", "/v1/drives/shop/upload-url", 200, h2.multipartLink())
	ctx, cancel := context.WithCancel(context.Background())
	part := h2.routes["PUT /up/v1/storage/uploads/U1/parts/1"]
	h2.routes["PUT /up/v1/storage/uploads/U1/parts/1"] = func(w http.ResponseWriter, r *http.Request) {
		cancel()
		part(w, r)
	}
	h2.wantExit(h2.runCtx(ctx, "storage", "cp", "big.bin", "shop/"), exitFailed)
	if !f2.aborted || f2.done != "" || !strings.Contains(h2.stderr.String(), "Stopped") {
		t.Fatalf("aborted %v done %q stderr %q", f2.aborted, f2.done, h2.stderr.String())
	}
}

func TestStorageUploadFolder(t *testing.T) {
	h := newHarness(t)
	h.write("site/index.html", "<p>")
	h.write("site/css/app.css", "p{}")
	f := &uploadFake{}
	h.uploadAddress(f, 200)
	var keys []string
	h.routes["POST /v1/drives/shop/upload-url"] = func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		json.NewDecoder(r.Body).Decode(&b)
		keys = append(keys, b["key"].(string))
		io.WriteString(w, h.simpleLink())
	}
	h.wantExit(h.run("storage", "cp", "-r", "site", "shop/"), exitOK)
	if strings.Join(keys, ",") != "site/css/app.css,site/index.html" {
		t.Fatalf("keys %v", keys)
	}
	keys = nil
	h.wantExit(h.run("storage", "cp", "site", "shop/www", "-r"), exitOK)
	if strings.Join(keys, ",") != "www/css/app.css,www/index.html" || !strings.Contains(h.stdout.String(), "Uploaded 2 file(s) to shop") {
		t.Fatalf("keys %v stdout %q", keys, h.stdout.String())
	}
}

func TestStorageDownload(t *testing.T) {
	h := newHarness(t)
	h.handle("GET", "/v1/drives/shop/download-url", 200, `{"url":"`+h.server.URL+`/up/v1/storage/object?token=`+linkSecret+`","expiresAt":"2026-12-08T10:15:00Z","name":"a.jpg","size":7}`)
	h.routes["GET /up/v1/storage/object"] = func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("the access token went to the download address")
		}
		io.WriteString(w, "JPEGDAT")
	}
	os.MkdirAll(filepath.Join(h.dir, "out"), 0o755)
	h.wantExit(h.run("storage", "cp", "shop/photos/a.jpg", "out"), exitOK)
	h.noLinkSecret()
	if b, _ := os.ReadFile(filepath.Join(h.dir, "out", "a.jpg")); string(b) != "JPEGDAT" {
		t.Fatalf("saved %q", b)
	}
	if r := h.requests(); r[0].RawQuery != "key=photos%2Fa.jpg" {
		t.Fatalf("query %q", r[0].RawQuery)
	}
	h.wantExit(h.run("storage", "cp", "shop/photos/a.jpg", "copy.jpg"), exitOK)
	if b, _ := os.ReadFile(filepath.Join(h.dir, "copy.jpg")); string(b) != "JPEGDAT" {
		t.Fatalf("saved %q", b)
	}
	h.wantExit(h.run("storage", "cp", "shop/photos/a.jpg", "-"), exitOK)
	if h.stdout.String() != "JPEGDAT" {
		t.Fatalf("stdout %q", h.stdout.String())
	}
	entries, _ := os.ReadDir(h.dir)
	for _, e := range entries {
		if strings.Contains(e.Name(), ".part-") {
			t.Fatalf("a part file was left: %s", e.Name())
		}
	}
	h.handle("GET", "/v1/drives/shop/download-url", 404, `{"error":{"code":"not_found","message":"There's no drive shop in this workspace."}}`)
	h.wantExit(h.run("storage", "cp", "shop/a.jpg", "x.jpg"), exitFailed)
	if !strings.Contains(h.stderr.String(), "There's no drive shop in this workspace.") {
		t.Fatalf("stderr %q", h.stderr.String())
	}
}

func TestStorageRmMvMkdir(t *testing.T) {
	h := newHarness(t)
	calls := 0
	h.routes["POST /v1/drives/shop/delete"] = func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			io.WriteString(w, `{"deleted":1000,"bytesFreed":1048576,"more":true}`)
			return
		}
		io.WriteString(w, `{"deleted":5,"bytesFreed":1024,"more":false}`)
	}
	h.wantExit(h.run("storage", "rm", "-r", "shop/photos", "--yes"), exitOK)
	reqs := h.requests()
	if calls != 2 || string(reqs[0].Body) != `{"keys":["photos/"]}` || !strings.Contains(h.stdout.String(), "Deleted 1005 file(s) from shop (1 MB freed)") {
		t.Fatalf("calls %d body %s stdout %q", calls, reqs[0].Body, h.stdout.String())
	}
	h.handle("POST", "/v1/drives/shop/delete", 200, `{"deleted":0,"bytesFreed":0,"more":false}`)
	h.wantExit(h.run("storage", "rm", "shop/nope.txt", "--yes"), exitFailed)

	h.handle("POST", "/v1/drives/shop/move", 200, `{"moved":1,"destinationKey":"archive/a.jpg"}`)
	h.reqs = nil
	h.wantExit(h.run("storage", "mv", "shop/photos/a.jpg", "shop/archive/"), exitOK)
	if r := h.requests(); string(r[0].Body) != `{"destinationKey":"archive/a.jpg","sourceKey":"photos/a.jpg"}` {
		t.Fatalf("move body %s", r[0].Body)
	}
	h.reqs = nil
	h.wantExit(h.run("storage", "mv", "shop/photos/", "shop/pictures"), exitOK)
	if r := h.requests(); string(r[0].Body) != `{"destinationKey":"pictures/","sourceKey":"photos/"}` {
		t.Fatalf("move body %s", r[0].Body)
	}

	h.handle("POST", "/v1/drives/shop/folders", 201, `{"prefix":"docs/2026/","name":"2026"}`)
	h.reqs = nil
	h.wantExit(h.run("storage", "mkdir", "shop/docs/2026"), exitOK)
	if r := h.requests(); string(r[0].Body) != `{"prefix":"docs/2026/"}` || !strings.Contains(h.stdout.String(), "Made the folder shop/docs/2026/") {
		t.Fatalf("mkdir %s %q", r[0].Body, h.stdout.String())
	}
}

func TestStorageShareLinksAndUsage(t *testing.T) {
	h := newHarness(t)
	h.handle("POST", "/v1/drives/shop/share-links", 201, `{"shareLinkId":"s-1","url":"https://upload.maizehost.com/v1/storage/s/abc","key":"a.pdf","name":"a.pdf","expiresAt":"2026-12-09T10:00:00Z"}`)
	h.wantExit(h.run("storage", "share", "shop/a.pdf", "--hours", "48"), exitOK)
	if r := h.requests(); string(r[0].Body) != `{"expiresInHours":48,"key":"a.pdf"}` {
		t.Fatalf("share body %s", r[0].Body)
	}
	if out := h.stdout.String(); !strings.Contains(out, "https://upload.maizehost.com/v1/storage/s/abc") || !strings.Contains(out, "until 2026-12-09T10:00:00Z") {
		t.Fatalf("share %q", out)
	}

	h.handle("GET", "/v1/drives/shop/share-links", 200, `{"shareLinks":[{"shareLinkId":"s-0","key":"old.pdf","active":false,"downloadCount":1},`+
		`{"shareLinkId":"s-1","key":"a.pdf","expiresAt":"2026-12-09T10:00:00Z","active":true,"downloadCount":4}]}`)
	h.reqs = nil
	h.wantExit(h.run("storage", "shares", "shop/a.pdf"), exitOK)
	out := h.stdout.String()
	if h.requests()[0].RawQuery != "key=a.pdf" || strings.Index(out, "s-1") > strings.Index(out, "s-0") {
		t.Fatalf("shares %q (active ones first)", out)
	}

	h.handle("DELETE", "/v1/share-links/s-1", 204, ``)
	h.wantExit(h.run("storage", "unshare", "s-1"), exitOK)

	h.handle("GET", "/v1/storage-usage", 200, `{"usedBytes":1073741824,"quotaBytes":5368709120,"freeBytes":5368709120,"objectCount":42,"period":"2026-12",`+
		`"downloadedBytesThisMonth":0,"downloadAllowanceBytes":5368709120,"status":"READ_ONLY","statusReason":"Unpaid invoice.",`+
		`"buckets":[{"storageBucketId":"d-1","name":"shop","region":"lagos","status":"ACTIVE","usedBytes":1073741824,"objectCount":42}]}`)
	h.wantExit(h.run("storage", "usage"), exitOK)
	out = h.stdout.String()
	for _, want := range []string{"Storage: 1 GB of 5 GB (20%)", "Downloads this month (2026-12): 0 B of 5 GB free", "Files: 42", "READ_ONLY (uploads are paused): Unpaid invoice.", "DRIVE", "shop"} {
		if !strings.Contains(out, want) {
			t.Fatalf("usage %q lacks %q", out, want)
		}
	}
}
