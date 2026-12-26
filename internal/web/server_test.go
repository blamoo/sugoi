package web

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	_ "image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/blamoo/sugoi/internal/catalog"
	"github.com/blamoo/sugoi/internal/config"
	"github.com/blamoo/sugoi/internal/library"
	"github.com/blamoo/sugoi/internal/metadata"
	"github.com/blamoo/sugoi/internal/search"
)

const (
	testUser     = "user"
	testPassword = "secret123"
	bookKey      = "{{LIB}}/Some Collection/[bar] A Book.cbz"
)

type testServer struct {
	t       *testing.T
	cfg     *config.Config
	cat     *catalog.Catalog
	handler http.Handler
	hash    string
}

// writeBook creates a .cbz with two PNG pages, 300px wide.
func writeBook(t *testing.T, name string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0755); err != nil {
		t.Fatal(err)
	}
	out, err := os.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()

	zw := zip.NewWriter(out)
	for i, c := range []color.RGBA{{200, 30, 30, 255}, {30, 30, 200, 255}} {
		img := image.NewRGBA(image.Rect(0, 0, 300, 400))
		for x := 0; x < 300; x++ {
			for y := 0; y < 400; y++ {
				img.Set(x, y, c)
			}
		}
		w, err := zw.Create(fmt.Sprintf("%d.png", i+1))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(w, img); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
}

func newTestServer(t *testing.T, debug bool) *testServer {
	t.Helper()

	dir := t.TempDir()
	writeBook(t, filepath.Join(dir, "library", "Some Collection", "[bar] A Book.cbz"))

	hash, err := bcrypt.GenerateFromPassword([]byte(testPassword), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}

	cfg := &config.Config{
		Debug:               debug,
		CacheThumbnails:     true,
		CacheDir:            t.TempDir(),
		DatabaseDir:         dir,
		MaxConcurrency:      2,
		DirVars:             map[string]string{"LIB": filepath.Join(dir, "library")},
		SessionCookieName:   "sugoi",
		SessionCookieMaxAge: 60,
		SessionCookieKey:    []byte("0123456789abcdef0123456789abcdef"),
		Users:               map[string]string{testUser: string(hash)},
		QuickFilters:        []config.QuickFilter{{Add: "rating:5"}},
		SlideshowPresets:    []config.SlideshowPreset{{Seconds: 5, Default: true}},
	}

	lib := library.New(cfg, []string{bookKey})
	index, err := search.OpenMem()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { index.Close() })

	cat := catalog.New(cfg, lib, index)
	file := lib.List[0]

	static := metadata.Static{
		Id:     []int{7},
		Artist: metadata.StringArray{"bar"},
		Tags:   metadata.StringArray{"Glasses"},
		Title:  "A Book",
		Series: metadata.StringArray{"Some Series"},
		Urls:   metadata.StringArray{"https://example.com/item?a=1&b=<x>"},
	}
	if err := metadata.Write(file.StaticMetaPath(), static); err != nil {
		t.Fatal(err)
	}
	if err := cat.Reindex.Start(); err != nil {
		t.Fatal(err)
	}
	if !cat.Reindex.Wait(10 * time.Second) {
		t.Fatal("reindex didn't finish")
	}

	// the templates and static files live at the repository root
	srv := NewServer(cfg, cat, "../..")
	return &testServer{t: t, cfg: cfg, cat: cat, handler: srv.Handler(), hash: file.Hash}
}

// do sends a request; auth adds HTTP Basic credentials.
func (ts *testServer) do(method, target string, form url.Values, auth bool) *httptest.ResponseRecorder {
	ts.t.Helper()

	var req *http.Request
	if form != nil {
		req = httptest.NewRequest(method, target, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	} else {
		req = httptest.NewRequest(method, target, nil)
	}
	if auth {
		req.SetBasicAuth(testUser, testPassword)
	}

	rec := httptest.NewRecorder()
	ts.handler.ServeHTTP(rec, req)
	return rec
}

func (ts *testServer) get(target string) *httptest.ResponseRecorder {
	return ts.do(http.MethodGet, target, nil, true)
}

func (ts *testServer) post(target string, form url.Values) *httptest.ResponseRecorder {
	if form == nil {
		form = url.Values{}
	}
	return ts.do(http.MethodPost, target, form, true)
}

func decodeJSON(t *testing.T, rec *httptest.ResponseRecorder, v any) {
	t.Helper()
	if err := json.Unmarshal(rec.Body.Bytes(), v); err != nil {
		t.Fatalf("decoding %q: %v", rec.Body.String(), err)
	}
}

func expectStatus(t *testing.T, rec *httptest.ResponseRecorder, want int) {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("status = %d, want %d; body: %.300s", rec.Code, want, rec.Body.String())
	}
}

func expectBody(t *testing.T, rec *httptest.ResponseRecorder, want string) {
	t.Helper()
	if !strings.Contains(rec.Body.String(), want) {
		t.Fatalf("body doesn't contain %q: %.500s", want, rec.Body.String())
	}
}

// bothModes runs a test with templates parsed once (Debug off) and parsed per
// request (Debug on): the details page once panicked only in Debug mode.
func bothModes(t *testing.T, fn func(t *testing.T, ts *testServer)) {
	for _, debug := range []bool{false, true} {
		t.Run(fmt.Sprintf("debug=%v", debug), func(t *testing.T) {
			fn(t, newTestServer(t, debug))
		})
	}
}

func TestAuthentication(t *testing.T) {
	bothModes(t, func(t *testing.T, ts *testServer) {
		rec := ts.do(http.MethodGet, "/?q=x", nil, false)
		expectStatus(t, rec, http.StatusFound)
		if loc := rec.Header().Get("Location"); !strings.HasPrefix(loc, "/login?return=") {
			t.Errorf("redirect to %q", loc)
		}

		rec = ts.do(http.MethodPost, "/thing/"+ts.hash+"/rating.json", url.Values{"rate": {"3"}}, false)
		expectStatus(t, rec, http.StatusForbidden)

		rec = ts.do(http.MethodGet, "/autocomplete.json?q=ba", nil, false)
		expectStatus(t, rec, http.StatusForbidden)

		// login page keeps the typed user
		rec = ts.do(http.MethodPost, "/login", url.Values{"user": {"user"}, "password": {"wrong"}}, false)
		expectStatus(t, rec, http.StatusOK)
		expectBody(t, rec, "Wrong or empty password")
		expectBody(t, rec, `value="user"`)

		// a successful login sets a session cookie that works without Basic
		rec = ts.do(http.MethodPost, "/login", url.Values{"user": {"USER"}, "password": {testPassword}, "return": {"/system"}}, false)
		expectStatus(t, rec, http.StatusFound)
		if loc := rec.Header().Get("Location"); loc != "/system" {
			t.Errorf("redirect to %q, want /system", loc)
		}
		cookies := rec.Result().Cookies()
		if len(cookies) == 0 {
			t.Fatal("no session cookie")
		}

		req := httptest.NewRequest(http.MethodGet, "/", nil)
		for _, c := range cookies {
			req.AddCookie(c)
		}
		rec = httptest.NewRecorder()
		ts.handler.ServeHTTP(rec, req)
		expectStatus(t, rec, http.StatusOK)

		// an open redirect is refused
		rec = ts.do(http.MethodPost, "/login", url.Values{"user": {testUser}, "password": {testPassword}, "return": {"https://example.com"}}, false)
		if loc := rec.Header().Get("Location"); loc != "/" {
			t.Errorf("external return redirected to %q", loc)
		}
	})
}

func TestPages(t *testing.T) {
	bothModes(t, func(t *testing.T, ts *testServer) {
		rec := ts.get("/")
		expectStatus(t, rec, http.StatusOK)
		expectBody(t, rec, "A Book")
		expectBody(t, rec, `data-autocomplete`)

		rec = ts.get("/?q=" + url.QueryEscape(`artist_kw:"bar" tags:glasses`))
		expectStatus(t, rec, http.StatusOK)
		expectBody(t, rec, "1 result")

		rec = ts.get("/?q=" + url.QueryEscape(`artist_kw:"bar" tags:nothing`))
		expectBody(t, rec, "No results")

		// quick filter badge: replaces the rating clause, keeps the rest
		rec = ts.get("/?page=0&q=" + url.QueryEscape(`alice rating:1`))
		expectBody(t, rec, `href="/?q=alice+rating%3A5" data-quick-filter="0">rating:5</a>`)
		rec = ts.get("/?q=" + url.QueryEscape(`alice +rating:5`))
		expectBody(t, rec, `<a class="badge bg-success text-decoration-none" href="/?q=alice" data-quick-filter="0" title="Remove this filter">rating:5`)

		// the search form sends qf when a badge is clicked
		rec = ts.get("/?page=0&order=Title&q=" + url.QueryEscape("alice landscape") + "&qf=0")
		expectStatus(t, rec, http.StatusFound)
		if loc := rec.Header().Get("Location"); loc != "/?order=Title&q=alice+landscape+rating%3A5" {
			t.Errorf("qf redirected to %q", loc)
		}

		rec = ts.get("/?q=" + url.QueryEscape(`artist:^bar$`)) // syntax error
		expectStatus(t, rec, http.StatusBadRequest)

		// an unknown order falls back to score (it once sorted by a field
		// that doesn't exist while the select showed "Score")
		rec = ts.get("/?order=bogus")
		expectStatus(t, rec, http.StatusOK)
		expectBody(t, rec, `<option value="" selected >Score</option>`)
		rec = ts.get("/?order=-title")
		expectBody(t, rec, `<option value="-title" selected >Title desc</option>`)
		// what is sent to Bleve: the lowercased copy and the tie-break
		rec = ts.get("/?order=-title&debug=query")
		expectBody(t, rec, `"sort":["-title_sort","_id"]`)
		rec = ts.get("/?order=bogus&debug=query")
		expectBody(t, rec, `"sort":["-_score","_id"]`)

		for _, format := range []string{"covers", "table", "full"} {
			rec := ts.get("/?format=" + format)
			expectStatus(t, rec, http.StatusOK)
			if strings.Contains(rec.Body.String(), "1.png 2.png") {
				t.Fatalf("format=%s lists page files instead of the page count", format)
			}
		}

		rec = ts.get("/thing/details/" + ts.hash)
		expectStatus(t, rec, http.StatusOK)
		expectBody(t, rec, "Read count") // rendered by Thing.HtmlTable
		// the page count, not the list of page files (a Pages() method once
		// shadowed the Pages field in the templates)
		expectBody(t, rec, "<td>2</td>")
		if strings.Contains(rec.Body.String(), "1.png 2.png") {
			t.Fatal("details table lists page files instead of the page count")
		}
		expectBody(t, rec, `artist_kw%3A%22bar%22`)
		expectBody(t, rec, `href="/?q=%2Bid%3A7">7</a>`)                                       // NewSearchTermInt
		expectBody(t, rec, `href="/?q=%2Bseries%3A%22Some&#43;Series%22">Some Series</a>`)     // SeriesUrls
		expectBody(t, rec, `title="url" href="https://example.com/item?a=1&amp;b=&lt;x&gt;">`) // UrlButtons, escaped

		rec = ts.get("/thing/editMetadata/" + ts.hash + "?format=edit")
		expectStatus(t, rec, http.StatusOK)
		expectBody(t, rec, `name="created_at"`)

		rec = ts.get("/thing/read/" + ts.hash + "/1")
		expectStatus(t, rec, http.StatusOK)
		expectBody(t, rec, "window.sugoi.reader.load(")

		rec = ts.get("/system")
		expectStatus(t, rec, http.StatusOK)

		expectStatus(t, ts.get("/thing/details/0000"), http.StatusBadRequest)
		expectStatus(t, ts.get("/static/main.css"), http.StatusOK)

		// assets are linked with their version and cached for good with it
		m := regexp.MustCompile(`src="(/static/main\.js\?v=[0-9a-f]{12})"`).FindStringSubmatch(ts.get("/").Body.String())
		if m == nil {
			t.Fatal("main.js isn't linked with a version")
		}
		rec = ts.get(m[1])
		expectStatus(t, rec, http.StatusOK)
		if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") {
			t.Errorf("versioned asset Cache-Control = %q", cc)
		}
		expectStatus(t, ts.get("/favicon.ico"), http.StatusOK)

		rec = ts.get("/?random=1")
		expectStatus(t, rec, http.StatusFound)
		if loc := rec.Header().Get("Location"); loc != "/thing/read/"+ts.hash {
			t.Errorf("random redirected to %q", loc)
		}
	})
}

func TestJSONEndpoints(t *testing.T) {
	ts := newTestServer(t, false)

	var details struct {
		File  struct{ Hash string }
		Title string `json:"title"`
		Pages int    `json:"pages"`
	}
	decodeJSON(t, ts.get("/thing/details/"+ts.hash+".json"), &details)
	if details.File.Hash != ts.hash || details.Title != "A Book" || details.Pages != 2 {
		t.Errorf("details = %+v", details)
	}

	var reader ReaderData
	decodeJSON(t, ts.get("/thing/read/"+ts.hash+"/1?json=1"), &reader)
	prefix := "/thing/file/" + ts.hash + "/"
	if len(reader.Pages) != 2 || reader.Pages[0] != prefix+"1.png" || reader.Page != 1 {
		t.Errorf("reader = %+v", reader)
	}

	var suggestions []search.AutocompleteEntry
	decodeJSON(t, ts.get("/autocomplete.json?q=ba"), &suggestions)
	if len(suggestions) == 0 || suggestions[0].Insert != `artist_kw:"bar"` {
		t.Errorf("suggestions = %+v", suggestions)
	}

	var files []struct{ Hash string }
	decodeJSON(t, ts.get("/files.json"), &files)
	if len(files) != 1 || files[0].Hash != ts.hash {
		t.Errorf("files = %+v", files)
	}
}

func TestWrites(t *testing.T) {
	ts := newTestServer(t, false)
	thing := "/thing/" + ts.hash

	var rating struct{ Rating int }
	decodeJSON(t, ts.post(thing+"/rating.json", url.Values{"rate": {"4"}}), &rating)
	if rating.Rating != 4 {
		t.Errorf("rating = %d", rating.Rating)
	}
	decodeJSON(t, ts.post(thing+"/rating.json", url.Values{"rate": {"4"}, "toggle": {"true"}}), &rating)
	if rating.Rating != 0 {
		t.Errorf("toggled rating = %d, want 0", rating.Rating)
	}
	expectStatus(t, ts.post(thing+"/rating.json", url.Values{"rate": {"9"}}), http.StatusBadRequest)
	expectStatus(t, ts.post(thing+"/rating.json", url.Values{"rate": {"x"}}), http.StatusBadRequest)

	var marks struct{ Marks int }
	decodeJSON(t, ts.post(thing+"/addMark.json", nil), &marks)
	decodeJSON(t, ts.post(thing+"/addMark.json", nil), &marks)
	decodeJSON(t, ts.post(thing+"/subMark.json", nil), &marks)
	if marks.Marks != 1 {
		t.Errorf("marks = %d, want 1", marks.Marks)
	}

	marks.Marks = -1
	decodeJSON(t, ts.get(thing+"/addMark.json"), &marks)
	if marks.Marks != 1 {
		t.Errorf("GET addMark = %d marks, want 1", marks.Marks)
	}

	for _, path := range []string{"/thing/0000/addMark.json", "/thing/0000/subMark.json", "/thing/pushRead/0000"} {
		expectStatus(t, ts.post(path, nil), http.StatusNotFound)
	}
	for _, path := range []string{thing + "/addMark.json", thing + "/subMark.json", "/thing/pushRead/" + ts.hash} {
		expectStatus(t, ts.do(http.MethodPut, path, nil, true), http.StatusMethodNotAllowed)
	}

	var count int
	decodeJSON(t, ts.post("/thing/pushRead/"+ts.hash, nil), &count)
	if count != 1 {
		t.Errorf("read count = %d", count)
	}

	var cover struct{ Cover string }
	page2 := "/thing/file/" + ts.hash + "/2.png"
	decodeJSON(t, ts.post(thing+"/cover.json", url.Values{"file": {page2}}), &cover)
	if cover.Cover != "2.png" {
		t.Errorf("cover = %q", cover.Cover)
	}
	expectStatus(t, ts.post(thing+"/cover.json", url.Values{"file": {"/thing/file/" + ts.hash + "/9.png"}}), http.StatusBadRequest)

	rec := ts.post("/thing/saveMetadata/"+ts.hash, url.Values{"title": {"Renamed"}, "tagsText": {"Glasses\nHat"}})
	expectStatus(t, rec, http.StatusFound)
	expectBody(t, ts.get("/?q="+url.QueryEscape(`tags_kw:"Hat"`)), "Renamed")
	expectStatus(t, ts.get("/thing/saveMetadata/"+ts.hash), http.StatusMethodNotAllowed)
}

func TestFilesAndThumbnails(t *testing.T) {
	ts := newTestServer(t, false)
	base := "/thing/file/" + ts.hash

	rec := ts.get(base + "/1.png")
	expectStatus(t, rec, http.StatusOK)
	if ct := rec.Header().Get("Content-Type"); ct != "image/png" {
		t.Errorf("content type = %q", ct)
	}

	for i, source := range []string{"generated", "cache"} {
		rec = ts.get(base + "/1.png?size=thumb")
		expectStatus(t, rec, http.StatusOK)
		if ct := rec.Header().Get("Content-Type"); ct != "image/jpeg" {
			t.Fatalf("%s: content type = %q", source, ct)
		}
		img, _, err := image.Decode(rec.Body)
		if err != nil {
			t.Fatalf("%s: %v", source, err)
		}
		if w := img.Bounds().Dx(); w != 256 {
			t.Errorf("%s: thumbnail width = %d, want 256", source, w)
		}
		if i == 0 {
			if _, err := os.Stat(filepath.Join(ts.cfg.CacheDir, "thing/file", ts.hash, "1.png")); err != nil {
				t.Fatalf("thumbnail not cached: %v", err)
			}
		}
	}

	// a failed thumbnail must not be cached by the browser
	rec = ts.get(base + "/missing.png?size=thumb")
	expectStatus(t, rec, http.StatusBadRequest)
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}
}

func TestReindexFromSystemPage(t *testing.T) {
	ts := newTestServer(t, false)

	rec := ts.post("/system", url.Values{"action": {"reindex"}})
	expectStatus(t, rec, http.StatusFound)
	if !ts.cat.Reindex.Wait(10 * time.Second) {
		t.Fatal("reindex didn't finish")
	}

	var status catalog.ReindexStatus
	decodeJSON(t, ts.get("/system?action=reindexStatus"), &status)
	if status.Running || status.Ok != 1 || status.Total != 1 {
		t.Errorf("status = %+v", status)
	}

	var reload JsonResponse
	if err := os.WriteFile(filepath.Join(ts.cfg.DatabaseDir, "files.txt"), []byte(bookKey+"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	decodeJSON(t, ts.post("/system", url.Values{"action": {"reload"}}), &reload)
	if reload.Message != "1 files found (previously 1 files)" {
		t.Errorf("reload = %+v", reload)
	}

	expectStatus(t, ts.post("/system", url.Values{"action": {"nope"}}), http.StatusInternalServerError)
}

// Otherwise pages still open in a browser would bring back the directories
// removed by CleanCache.
func TestUnknownThumbnailLeavesNoCacheDirectory(t *testing.T) {
	ts := newTestServer(t, false)
	gone := strings.Repeat("0", 40)

	expectStatus(t, ts.get("/thing/file/"+gone+"/1.png?size=thumb"), http.StatusNotFound)
	if _, err := os.Stat(filepath.Join(ts.cfg.CacheDir, "thing/file", gone)); !os.IsNotExist(err) {
		t.Errorf("directory created for an unknown item: %v", err)
	}
}

func TestLogout(t *testing.T) {
	ts := newTestServer(t, false)

	withCookies := func(method, target string, cookies []*http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, nil)
		for _, c := range cookies {
			req.AddCookie(c)
		}
		rec := httptest.NewRecorder()
		ts.handler.ServeHTTP(rec, req)
		return rec
	}

	rec := ts.do(http.MethodPost, "/login", url.Values{"user": {testUser}, "password": {testPassword}}, false)
	expectStatus(t, rec, http.StatusFound)
	session := rec.Result().Cookies()
	expectStatus(t, withCookies(http.MethodGet, "/", session), http.StatusOK)

	// GET doesn't log out (a link or prefetch shouldn't end the session)
	rec = withCookies(http.MethodGet, "/logout", session)
	expectStatus(t, rec, http.StatusFound)
	if len(rec.Result().Cookies()) != 0 {
		t.Error("GET /logout changed the session cookie")
	}

	rec = withCookies(http.MethodPost, "/logout", session)
	expectStatus(t, rec, http.StatusFound)
	if loc := rec.Header().Get("Location"); loc != "/login" {
		t.Errorf("logout redirected to %q", loc)
	}
	loggedOut := rec.Result().Cookies()
	if len(loggedOut) == 0 {
		t.Fatal("logout didn't replace the session cookie")
	}
	rec = withCookies(http.MethodGet, "/", loggedOut)
	expectStatus(t, rec, http.StatusFound)
	if loc := rec.Header().Get("Location"); !strings.HasPrefix(loc, "/login") {
		t.Errorf("after logout / redirected to %q", loc)
	}
}

func TestReindexStatusPolling(t *testing.T) {
	ts := newTestServer(t, false) // ran a reindex just now

	var status struct {
		Stop    bool
		Message string
	}
	decodeJSON(t, ts.get("/system/reindexStatus"), &status)
	if status.Stop || status.Message == "" {
		t.Errorf("right after a reindex: %+v, want its last log line", status)
	}

	status.Stop, status.Message = false, ""
	decodeJSON(t, ts.do(http.MethodGet, "/system/reindexStatus", nil, false), &status)
	if !status.Stop || status.Message != "" {
		t.Errorf("logged out: %+v, want Stop and no message", status)
	}
}
