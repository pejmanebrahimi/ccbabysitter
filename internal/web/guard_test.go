package web

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"ccbabysitter.dev/ccbabysitter/internal/state"
	"ccbabysitter.dev/ccbabysitter/internal/supervise"
)

func decodeBody(t *testing.T, resp *http.Response, v any) {
	t.Helper()
	defer resp.Body.Close()
	if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
		t.Fatal(err)
	}
}

// doRequest builds a request against the test server, carrying testKey
// unless the caller sets an Authorization header, and letting
// the caller override any header (including Host, which req.Host controls
// rather than req.Header).
func doRequest(t *testing.T, method, url string, headers map[string]string, body string) *http.Response {
	t.Helper()
	return doRequestWith(t, keyed, method, url, headers, body)
}

// doPlainRequest is doRequest without the key: only what the caller sets
// is sent.
func doPlainRequest(t *testing.T, method, url string, headers map[string]string, body string) *http.Response {
	t.Helper()
	return doRequestWith(t, &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}, method, url, headers, body)
}

func doRequestWith(t *testing.T, c *http.Client, method, url string, headers map[string]string, body string) *http.Response {
	t.Helper()
	var rd *strings.Reader
	if body != "" {
		rd = strings.NewReader(body)
	} else {
		rd = strings.NewReader("")
	}
	req, err := http.NewRequest(method, url, rd)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range headers {
		if k == "Host" {
			req.Host = v
			continue
		}
		req.Header.Set(k, v)
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func assertForbiddenNoCall(t *testing.T, e *fakeEngine, resp *http.Response) {
	t.Helper()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("want 403, got %d", resp.StatusCode)
	}
	var eb errorBody
	decodeBody(t, resp, &eb)
	if eb.OK || eb.Message == "" {
		t.Fatalf("403 body must be the error shape with a sentence: %+v", eb)
	}
	if len(e.calls) != 0 {
		t.Fatal("engine must not be called:", e.calls)
	}
}

func TestGuardRejectsForeignHost(t *testing.T) {
	ts, e, _ := newTS(t)
	defer ts.Close()
	resp := doRequest(t, http.MethodGet, ts.URL+"/api/state", map[string]string{"Host": "evil.example"}, "")
	assertForbiddenNoCall(t, e, resp)
}

func TestGuardRejectsHostThatMerelyContainsLoopback(t *testing.T) {
	ts, e, _ := newTS(t)
	defer ts.Close()
	resp := doRequest(t, http.MethodGet, ts.URL+"/api/state", map[string]string{"Host": "127.0.0.1.evil.example"}, "")
	assertForbiddenNoCall(t, e, resp)
}

func TestGuardRejectsForeignOrigin(t *testing.T) {
	ts, e, _ := newTS(t)
	defer ts.Close()
	resp := doRequest(t, http.MethodPost, ts.URL+"/api/sessions/"+testID1+"/babysit", map[string]string{
		"Content-Type": "application/json", "Origin": "http://evil.example",
	}, "")
	assertForbiddenNoCall(t, e, resp)
}

func TestGuardRejectsNonJSONContentType(t *testing.T) {
	ts, e, _ := newTS(t)
	defer ts.Close()
	resp := doRequest(t, http.MethodPost, ts.URL+"/api/sessions/"+testID1+"/babysit", map[string]string{
		"Content-Type": "text/plain",
	}, "")
	assertForbiddenNoCall(t, e, resp)
}

func TestGuardRejectsMissingContentType(t *testing.T) {
	ts, e, _ := newTS(t)
	defer ts.Close()
	resp := doRequest(t, http.MethodPost, ts.URL+"/api/sessions/"+testID1+"/babysit", map[string]string{}, "")
	assertForbiddenNoCall(t, e, resp)
}

func TestGuardRejectsCrossSitePost(t *testing.T) {
	ts, e, _ := newTS(t)
	defer ts.Close()
	resp := doRequest(t, http.MethodPost, ts.URL+"/api/sessions/"+testID1+"/babysit", map[string]string{
		"Content-Type": "application/json", "Sec-Fetch-Site": "cross-site",
	}, "")
	assertForbiddenNoCall(t, e, resp)
}

func TestGuardRejectsCrossSiteGet(t *testing.T) {
	ts, e, _ := newTS(t)
	defer ts.Close()
	resp := doRequest(t, http.MethodGet, ts.URL+"/api/state", map[string]string{"Sec-Fetch-Site": "cross-site"}, "")
	assertForbiddenNoCall(t, e, resp)
}

func TestGuardRejectsForeignOriginOnGetState(t *testing.T) {
	ts, e, _ := newTS(t)
	defer ts.Close()
	resp := doRequest(t, http.MethodGet, ts.URL+"/api/state", map[string]string{"Origin": "http://evil.example"}, "")
	assertForbiddenNoCall(t, e, resp)
}

func TestGuardRejectsForeignOriginOnEvents(t *testing.T) {
	ts, e, _ := newTS(t)
	defer ts.Close()
	resp := doRequest(t, http.MethodGet, ts.URL+"/api/events", map[string]string{"Origin": "http://evil.example"}, "")
	assertForbiddenNoCall(t, e, resp)
}

func TestGuardRejectsNullOriginOnGet(t *testing.T) {
	ts, e, _ := newTS(t)
	defer ts.Close()
	resp := doRequest(t, http.MethodGet, ts.URL+"/api/state", map[string]string{"Origin": "null"}, "")
	assertForbiddenNoCall(t, e, resp)
}

func TestGuardAcceptsLoopbackOriginOnGet(t *testing.T) {
	ts, _, _ := newTS(t)
	defer ts.Close()
	resp := doRequest(t, http.MethodGet, ts.URL+"/api/state", map[string]string{"Origin": "http://localhost:47391"}, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("want 200, got %d", resp.StatusCode)
	}
}

func TestGuardRejectsLoopbackOriginWithAPath(t *testing.T) {
	ts, e, _ := newTS(t)
	defer ts.Close()
	resp := doRequest(t, http.MethodPost, ts.URL+"/api/sessions/"+testID1+"/babysit", map[string]string{
		"Content-Type": "application/json", "Origin": "http://127.0.0.1:47391/x",
	}, "")
	assertForbiddenNoCall(t, e, resp)
}

func TestGuardAcceptsExpandedIPv6LoopbackHost(t *testing.T) {
	ts, _, _ := newTS(t)
	defer ts.Close()
	resp := doRequest(t, http.MethodGet, ts.URL+"/api/state", map[string]string{"Host": "[0:0:0:0:0:0:0:1]:47391"}, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("want 200, got %d", resp.StatusCode)
	}
}

func TestGuardAcceptsLocalhostWithTrailingDot(t *testing.T) {
	ts, _, _ := newTS(t)
	defer ts.Close()
	resp := doRequest(t, http.MethodGet, ts.URL+"/api/state", map[string]string{"Host": "localhost."}, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("want 200, got %d", resp.StatusCode)
	}
}

func TestGuardRejectsOptionsPreflight(t *testing.T) {
	ts, e, _ := newTS(t)
	defer ts.Close()
	resp := doRequest(t, http.MethodOptions, ts.URL+"/api/sessions/"+testID1+"/babysit", map[string]string{
		"Content-Type": "application/json",
	}, "")
	assertForbiddenNoCall(t, e, resp)
}

func TestGuardRejectsInvalidIDWithoutCallingEngine(t *testing.T) {
	ts, e, _ := newTS(t)
	defer ts.Close()
	resp := doRequest(t, http.MethodPost, ts.URL+"/api/sessions/not-a-real-id/babysit", map[string]string{
		"Content-Type": "application/json",
	}, "")
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("want 404, got %d", resp.StatusCode)
	}
	if len(e.calls) != 0 {
		t.Fatal("engine must not be called:", e.calls)
	}
}

func TestGuardEnforcesBodySizeLimit(t *testing.T) {
	ts, e, _ := newTS(t)
	defer ts.Close()
	big := `{"theme":"` + strings.Repeat("x", 70*1024) + `"}`
	resp := doRequest(t, http.MethodPut, ts.URL+"/api/settings", map[string]string{
		"Content-Type": "application/json",
	}, big)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("want 400 for an oversized body, got %d", resp.StatusCode)
	}
	if len(e.calls) != 0 {
		t.Fatal("engine must not be called with an oversized body:", e.calls)
	}
}

func TestGuardAcceptsLoopbackHostWithPort(t *testing.T) {
	ts, _, _ := newTS(t)
	defer ts.Close()
	resp := doRequest(t, http.MethodGet, ts.URL+"/api/state", map[string]string{"Host": "localhost:5000"}, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("want 200, got %d", resp.StatusCode)
	}
}

func TestGuardAcceptsBracketedIPv6HostWithPort(t *testing.T) {
	ts, _, _ := newTS(t)
	defer ts.Close()
	resp := doRequest(t, http.MethodGet, ts.URL+"/api/state", map[string]string{"Host": "[::1]:47391"}, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("want 200, got %d", resp.StatusCode)
	}
}

func TestGuardAcceptsLoopbackOrigin(t *testing.T) {
	ts, e, _ := newTS(t)
	defer ts.Close()
	resp := doRequest(t, http.MethodPost, ts.URL+"/api/sessions/"+testID1+"/babysit", map[string]string{
		"Content-Type": "application/json", "Origin": "http://127.0.0.1:47391",
	}, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("want 200, got %d", resp.StatusCode)
	}
	if len(e.calls) != 1 {
		t.Fatal("engine must be called for a legitimate loopback request:", e.calls)
	}
}

func TestGuardNeverSendsAccessControlHeaders(t *testing.T) {
	ts, _, _ := newTS(t)
	defer ts.Close()
	resp := doRequest(t, http.MethodGet, ts.URL+"/api/state", map[string]string{"Origin": "http://evil.example"}, "")
	for k := range resp.Header {
		if strings.HasPrefix(strings.ToLower(k), "access-control-") {
			t.Fatal("no Access-Control-* header must ever be sent:", k)
		}
	}
}

// keyRefusal is the sentence every request without the page's key is
// answered with.
const keyRefusal = "This needs the page's key."

// portOfTS is the port a test server listens on, as a string.
func portOfTS(t *testing.T, ts *httptest.Server) string {
	t.Helper()
	u, err := url.Parse(ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	return u.Port()
}

// The page's own files are served without the key: they are the same
// bytes for everyone and hold no data.
func TestStaticFilesNeedNoKey(t *testing.T) {
	ts, e, _ := newTS(t)
	for path, f := range staticFiles {
		resp := doPlainRequest(t, http.MethodGet, ts.URL+path, nil, "")
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		want, err := uiFS.ReadFile(f.file)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != f.contentType || string(body) != string(want) {
			t.Errorf("%s: %d %q", path, resp.StatusCode, resp.Header.Get("Content-Type"))
		}
	}
	if len(e.calls) != 0 {
		t.Fatal("engine must not be called:", e.calls)
	}
}

func TestNoKeyIsRefused(t *testing.T) {
	ts, e, _ := newTS(t)
	for _, path := range []string{"/api/state", "/api/events", "/api/activity", "/api/settings", "/nothing-here"} {
		resp := doPlainRequest(t, http.MethodGet, ts.URL+path, nil, "")
		var eb errorBody
		decodeBody(t, resp, &eb)
		if resp.StatusCode != http.StatusUnauthorized || eb.OK || eb.Message != KeyMessage {
			t.Errorf("%s: %d %+v", path, resp.StatusCode, eb)
		}
		if resp.Header.Get("Content-Security-Policy") != csp || resp.Header.Get("Cache-Control") != "no-store" {
			t.Errorf("%s: headers %v", path, resp.Header)
		}
	}
	resp := doPlainRequest(t, http.MethodPost, ts.URL+"/api/sessions/"+testID1+"/babysit", map[string]string{"Content-Type": "application/json"}, "{}")
	var eb errorBody
	decodeBody(t, resp, &eb)
	if resp.StatusCode != http.StatusUnauthorized || eb.Message != KeyMessage {
		t.Fatalf("POST without a key: %d %+v", resp.StatusCode, eb)
	}
	if len(e.calls) != 0 {
		t.Fatal("engine must not be called without the key:", e.calls)
	}
}

func TestHeaderKeyIsAccepted(t *testing.T) {
	ts, _, _ := newTS(t)
	for _, h := range []string{"token " + testKey, "Bearer " + testKey, "bearer " + testKey} {
		resp := doPlainRequest(t, http.MethodGet, ts.URL+"/api/state", map[string]string{"Authorization": h}, "")
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Errorf("Authorization %.6s...: %d, want 200", h, resp.StatusCode)
		}
	}
	other := strings.Repeat("cd", 32)
	for _, h := range []string{"token " + other, "Bearer " + other, testKey, "Basic " + testKey, "token " + testKey[:63]} {
		resp := doPlainRequest(t, http.MethodGet, ts.URL+"/api/state", map[string]string{"Authorization": h}, "")
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("Authorization %.6s...: %d, want 401", h, resp.StatusCode)
		}
	}
}

// A cookie is never a key: browsers send a cookie for 127.0.0.1 to every
// port on it, so another account's server would receive it. A request
// carrying only a cookie with the key gets no data, and the answer tells
// the browser to delete every key cookie an older version set.
func TestACookieIsNoKey(t *testing.T) {
	ts, e, _ := newTS(t)
	port := portOfTS(t, ts)
	cookie := map[string]string{"Cookie": "ccb_key_" + port + "=" + testKey + "; ccb_key_1=" + testKey + "; theme=dark"}
	for _, req := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/state", ""},
		{http.MethodGet, "/api/events", ""},
		{http.MethodPost, "/api/sessions/" + testID1 + "/babysit", "{}"},
	} {
		h := map[string]string{"Cookie": cookie["Cookie"], "Content-Type": "application/json"}
		resp := doPlainRequest(t, req.method, ts.URL+req.path, h, req.body)
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized || strings.Contains(string(body), "version") {
			t.Errorf("%s %s with only the cookie: %d %q", req.method, req.path, resp.StatusCode, body)
		}
		cleared := map[string]bool{}
		for _, c := range resp.Cookies() {
			if c.Value != "" || c.MaxAge >= 0 {
				t.Errorf("%s: sets the cookie %v, want only deletions", req.path, c)
			}
			cleared[c.Name] = true
		}
		if !cleared["ccb_key_"+port] || !cleared["ccb_key_1"] || cleared["theme"] {
			t.Errorf("%s: deleted %v, want both key cookies and nothing else", req.path, cleared)
		}
	}
	if len(e.calls) != 0 {
		t.Fatal("engine must not be called:", e.calls)
	}
}

// No answer sets a cookie: not the page, not the key exchange, not a
// launch, not the API.
func TestNoAnswerSetsACookie(t *testing.T) {
	ts, _, s := newTS(t)
	tok := launchToken(t, ts, s.LaunchURL(ts.URL))
	for _, req := range []struct {
		method, path, body string
		headers            map[string]string
	}{
		{http.MethodGet, "/", "", nil},
		{http.MethodGet, "/?token=" + testKey, "", navigationHeaders("cross-site")},
		{http.MethodGet, "/app.js", "", nil},
		{http.MethodPost, keyPath, `{"token":"` + testKey + `"}`, map[string]string{"Content-Type": "application/json"}},
		{http.MethodPost, keyPath, `{"token":"` + tok + `"}`, map[string]string{"Content-Type": "application/json"}},
		{http.MethodGet, "/api/state", "", map[string]string{"Authorization": "token " + testKey}},
		{http.MethodGet, "/api/state", "", nil},
	} {
		resp := doPlainRequest(t, req.method, ts.URL+req.path, req.headers, req.body)
		resp.Body.Close()
		if sc := resp.Header.Values("Set-Cookie"); len(sc) != 0 {
			t.Errorf("%s %s: Set-Cookie %q", req.method, req.path, sc)
		}
	}
}

// The token in an address is read by the page, never by the server: on
// any route, GET or POST, it is no key.
func TestTokenInTheAddressIsNoKey(t *testing.T) {
	ts, e, _ := newTS(t)
	resp := doPlainRequest(t, http.MethodGet, ts.URL+"/api/activity?n=5&token="+testKey, nil, "")
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("GET with ?token=: %d", resp.StatusCode)
	}
	resp = doPlainRequest(t, http.MethodPost, ts.URL+"/api/sessions/"+testID1+"/babysit?token="+testKey,
		map[string]string{"Content-Type": "application/json"}, "{}")
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized || len(e.calls) != 0 {
		t.Fatalf("POST with ?token=: %d %v", resp.StatusCode, e.calls)
	}
}

// postKey posts token to the key exchange, with headers added, and
// answers the status and what it says to keep.
func postKey(t *testing.T, ts *httptest.Server, token string, headers map[string]string) (int, string) {
	t.Helper()
	h := map[string]string{"Content-Type": "application/json"}
	for k, v := range headers {
		h[k] = v
	}
	body, _ := json.Marshal(keyRequest{Token: token})
	resp := doPlainRequest(t, http.MethodPost, ts.URL+keyPath, h, string(body))
	defer resp.Body.Close()
	var ans keyAnswer
	_ = json.NewDecoder(resp.Body).Decode(&ans)
	return resp.StatusCode, ans.Key
}

// The page swaps the key from the address for the key to keep, and
// anything else is refused without saying what the key is.
func TestKeyExchange(t *testing.T) {
	ts, e, _ := newTS(t)
	if code, got := postKey(t, ts, testKey, nil); code != http.StatusOK || got != testKey {
		t.Fatalf("the key: %d %q", code, got)
	}
	for _, bad := range []string{"", strings.Repeat("cd", 32), testKey[:63], testKey + "0"} {
		if code, got := postKey(t, ts, bad, nil); code != http.StatusUnauthorized || got != "" {
			t.Errorf("%q: %d %q", bad, code, got)
		}
	}
	resp := doPlainRequest(t, http.MethodPost, ts.URL+keyPath, map[string]string{"Content-Type": "application/json"}, "not json")
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("not JSON: %d", resp.StatusCode)
	}
	// Only POST exchanges; a GET is an ordinary request that needs the key.
	resp = doPlainRequest(t, http.MethodGet, ts.URL+keyPath+"?token="+testKey, nil, "")
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("GET: %d", resp.StatusCode)
	}
	if len(e.calls) != 0 {
		t.Fatal("engine must not be called:", e.calls)
	}
}

func TestEmptyKeyNeverMatches(t *testing.T) {
	for _, bad := range []string{"", "short", strings.Repeat("z", 64)} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("NewServer accepted the key %q", bad)
				}
			}()
			NewServer(&fakeEngine{}, nil, "0.1.0", bad)
		}()
	}

	ts, _, _ := newTS(t)
	for _, h := range []map[string]string{
		{"Authorization": "token "},
		{"Authorization": "token"},
		{"Authorization": "Bearer "},
	} {
		resp := doPlainRequest(t, http.MethodGet, ts.URL+"/api/state", h, "")
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("%v: %d, want 401", h, resp.StatusCode)
		}
	}

	// The guard itself never matches an empty key or session, whatever
	// reaches it.
	h := guard("", "", newLaunchTokens(), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("an empty key let %s %s through", r.Method, r.URL)
	}))
	for _, req := range []*http.Request{
		httptest.NewRequest(http.MethodGet, "http://127.0.0.1:47391/api/state", nil),
		httptest.NewRequest(http.MethodPost, "http://127.0.0.1:47391"+keyPath, strings.NewReader(`{"token":""}`)),
	} {
		req.Header.Set("Authorization", "token ")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s: %d, want 401", req.URL, rec.Code)
		}
	}
}

// The key is checked after every other guard check: a request from
// another site is refused as one, key or no key.
func TestKeyDoesNotOpenTheOtherChecks(t *testing.T) {
	ts, e, _ := newTS(t)
	resp := doPlainRequest(t, http.MethodGet, ts.URL+"/api/state", map[string]string{
		"Authorization": "token " + testKey, "Origin": "http://evil.example",
	}, "")
	assertForbiddenNoCall(t, e, resp)
	resp = doPlainRequest(t, http.MethodGet, ts.URL+"/api/state", map[string]string{"Host": "evil.example", "Authorization": "token " + testKey}, "")
	assertForbiddenNoCall(t, e, resp)
	resp = doPlainRequest(t, http.MethodGet, ts.URL+"/", map[string]string{"Host": "evil.example"}, "")
	assertForbiddenNoCall(t, e, resp)
}

// navigationHeaders are what a browser sends on a top-level navigation
// that another site, or a page opened from a file, started.
func navigationHeaders(site string) map[string]string {
	return map[string]string{"Sec-Fetch-Site": site, "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "document"}
}

// The printed address, followed from another page, a chat or a local
// file, arrives as a cross-site navigation, and gets the page's empty
// shell, with the token left for the page to read.
func TestCrossSiteNavigationGetsTheShell(t *testing.T) {
	ts, e, _ := newTS(t)
	shell, _ := uiFS.ReadFile("ui/index.html")
	for _, path := range []string{"/", "/?token=" + testKey} {
		resp := doPlainRequest(t, http.MethodGet, ts.URL+path, navigationHeaders("cross-site"), "")
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || string(body) != string(shell) {
			t.Errorf("%s: %d", path, resp.StatusCode)
		}
		if resp.Header.Get("Content-Security-Policy") != csp || resp.Header.Get("Referrer-Policy") != "no-referrer" {
			t.Errorf("%s: headers %v", path, resp.Header)
		}
	}
	if len(e.calls) != 0 {
		t.Fatal("engine must not be called:", e.calls)
	}
}

// The exception for a cross-site navigation is only ever the shell:
// another site's page still cannot read anything or reach the API, with
// or without the key, and cannot load the page's scripts either.
func TestCrossSiteStillCannotReachTheAPI(t *testing.T) {
	ts, e, _ := newTS(t)
	keyed := func(h map[string]string) map[string]string {
		out := map[string]string{"Authorization": "token " + testKey}
		for k, v := range h {
			out[k] = v
		}
		return out
	}
	for name, c := range map[string]struct {
		url     string
		headers map[string]string
	}{
		"navigation to the API":          {"/api/state", navigationHeaders("cross-site")},
		"navigation to the API, keyed":   {"/api/state", keyed(navigationHeaders("cross-site"))},
		"navigation to a script":         {"/app.js", navigationHeaders("cross-site")},
		"navigation to the events":       {"/api/events", keyed(navigationHeaders("cross-site"))},
		"an image":                       {"/api/state", keyed(map[string]string{"Sec-Fetch-Site": "cross-site", "Sec-Fetch-Mode": "no-cors", "Sec-Fetch-Dest": "image"})},
		"a script tag":                   {"/app.js", map[string]string{"Sec-Fetch-Site": "cross-site", "Sec-Fetch-Mode": "no-cors", "Sec-Fetch-Dest": "script"}},
		"a frame":                        {"/", map[string]string{"Sec-Fetch-Site": "cross-site", "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "iframe"}},
		"a fetch of the page":            {"/", map[string]string{"Sec-Fetch-Site": "cross-site", "Sec-Fetch-Mode": "cors", "Sec-Fetch-Dest": "empty"}},
		"a fetch of the API":             {"/api/state", keyed(map[string]string{"Sec-Fetch-Site": "cross-site", "Sec-Fetch-Mode": "cors", "Sec-Fetch-Dest": "empty"})},
		"a navigation with an origin":    {"/", map[string]string{"Origin": "http://evil.example", "Sec-Fetch-Site": "cross-site", "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "document"}},
		"a navigation from a null frame": {"/", map[string]string{"Origin": "null", "Sec-Fetch-Site": "cross-site", "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "document"}},
	} {
		resp := doPlainRequest(t, http.MethodGet, ts.URL+c.url, c.headers, "")
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("%s: %d, want 403", name, resp.StatusCode)
		}
	}
	// Nor can another site trade a token for the key.
	for name, h := range map[string]map[string]string{
		"cross-site":     {"Sec-Fetch-Site": "cross-site"},
		"another port":   {"Sec-Fetch-Site": "same-site"},
		"foreign origin": {"Origin": "http://evil.example"},
		"null origin":    {"Origin": "null"},
	} {
		if code, got := postKey(t, ts, testKey, h); code != http.StatusForbidden || got != "" {
			t.Errorf("key exchange from %s: %d %q", name, code, got)
		}
	}
	resp := doPlainRequest(t, http.MethodPost, ts.URL+keyPath, map[string]string{"Content-Type": "text/plain"}, `{"token":"`+testKey+`"}`)
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden || strings.Contains(string(body), testKey) {
		t.Errorf("key exchange as a simple request: %d %q", resp.StatusCode, body)
	}
	if len(e.calls) != 0 {
		t.Fatal("engine must not be called:", e.calls)
	}
}

// Every answer carries the same policy and sends no Referer, so the
// address with the token never leaves in one.
func TestEveryAnswerCarriesTheHeaders(t *testing.T) {
	ts, _, _ := newTS(t)
	for _, path := range []string{"/", "/?token=" + testKey, "/app.js", "/api/state"} {
		for _, keyed := range []bool{false, true} {
			h := map[string]string{}
			if keyed {
				h["Authorization"] = "token " + testKey
			}
			resp := doPlainRequest(t, http.MethodGet, ts.URL+path, h, "")
			resp.Body.Close()
			if resp.Header.Get("Content-Security-Policy") != csp || resp.Header.Get("Referrer-Policy") != "no-referrer" ||
				resp.Header.Get("X-Content-Type-Options") != "nosniff" || resp.Header.Get("Cache-Control") != "no-store" {
				t.Errorf("%s keyed %v: %v", path, keyed, resp.Header)
			}
		}
	}
	if strings.Contains(csp, "unsafe-inline") || !strings.Contains(csp, "frame-ancestors 'none'") {
		t.Fatalf("csp %q", csp)
	}
}

// launchToken pulls the token out of a LaunchURL answer.
func launchToken(t *testing.T, ts *httptest.Server, u string) string {
	t.Helper()
	tok, ok := strings.CutPrefix(u, ts.URL+"/?token=")
	if !ok || len(tok) != 64 || tok == testKey {
		t.Fatalf("launch URL %q", u)
	}
	return tok
}

// The browser is opened with a launch token, not the key: the page swaps
// it once for this run's session, and it is no key at all after that.
// Loading the page with it does not use it up; only the swap does.
func TestLaunchTokenWorksOnce(t *testing.T) {
	ts, _, s := newTS(t)
	u := s.LaunchURL(ts.URL)
	tok := launchToken(t, ts, u)
	if s.LaunchURL(ts.URL) == u {
		t.Fatal("two launches got the same token")
	}
	resp := doPlainRequest(t, http.MethodGet, u, nil, "")
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("the page at the launch address: %d", resp.StatusCode)
	}
	if code, got := postKey(t, ts, tok, nil); code != http.StatusOK || got != s.session || got == testKey {
		t.Fatalf("first use: %d %q, want this run's session", code, got)
	}
	if code, got := postKey(t, ts, tok, nil); code != http.StatusUnauthorized || got != "" {
		t.Fatalf("second use: %d %q", code, got)
	}
}

func TestLaunchTokenExpires(t *testing.T) {
	ts, _, s := newTS(t)
	now := time.Now()
	s.launch.now = func() time.Time { return now }

	fresh := launchToken(t, ts, s.LaunchURL(ts.URL))
	stale := launchToken(t, ts, s.LaunchURL(ts.URL))
	now = now.Add(launchTokenLife - time.Second)
	if code, _ := postKey(t, ts, fresh, nil); code != http.StatusOK {
		t.Fatalf("just inside its life: %d", code)
	}
	now = now.Add(2 * time.Second)
	if code, _ := postKey(t, ts, stale, nil); code != http.StatusUnauthorized {
		t.Fatalf("expired: %d", code)
	}
	if launchTokenLife != 2*time.Minute {
		t.Fatalf("launch token life %v", launchTokenLife)
	}
}

// A launch token is only ever swapped at the key exchange: it is not a
// key in a header, and attempts to use it as one do not use it up.
func TestLaunchTokenIsNotAKey(t *testing.T) {
	ts, e, s := newTS(t)
	tok := launchToken(t, ts, s.LaunchURL(ts.URL))
	for _, h := range []string{"token " + tok, "Bearer " + tok} {
		resp := doPlainRequest(t, http.MethodGet, ts.URL+"/api/state", map[string]string{"Authorization": h}, "")
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("as a header: %d", resp.StatusCode)
		}
	}
	resp := doPlainRequest(t, http.MethodPost, ts.URL+"/api/sessions/"+testID1+"/babysit?token="+tok, map[string]string{"Content-Type": "application/json"}, "{}")
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized || len(e.calls) != 0 {
		t.Fatalf("on a POST: %d %v", resp.StatusCode, e.calls)
	}
	if code, _ := postKey(t, ts, tok, map[string]string{"Sec-Fetch-Site": "cross-site"}); code != http.StatusForbidden {
		t.Fatalf("from another site: %d", code)
	}
	if code, _ := postKey(t, ts, tok, nil); code != http.StatusOK {
		t.Fatalf("the attempts above used it up: %d", code)
	}
}

// Two pages racing with the same launch token: exactly one wins.
func TestLaunchTokenRaceHasOneWinner(t *testing.T) {
	ts, _, s := newTS(t)
	tok := launchToken(t, ts, s.LaunchURL(ts.URL))
	const n = 8
	codes := make(chan int, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			body, _ := json.Marshal(keyRequest{Token: tok})
			req, _ := http.NewRequest(http.MethodPost, ts.URL+keyPath, strings.NewReader(string(body)))
			req.Header.Set("Content-Type", "application/json")
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				codes <- 0
				return
			}
			resp.Body.Close()
			codes <- resp.StatusCode
		}()
	}
	wg.Wait()
	close(codes)
	won := 0
	for c := range codes {
		if c == http.StatusOK {
			won++
		} else if c != http.StatusUnauthorized {
			t.Errorf("status %d", c)
		}
	}
	if won != 1 {
		t.Fatalf("%d requests swapped the same launch token", won)
	}
}

// A page that already sends the key keeps it when it follows a launch
// address: the launch does not trade the key for this run's session,
// which would stop working on the next restart. A page sending anything
// else is given the session.
func TestLaunchKeepsTheKey(t *testing.T) {
	ts, _, s := newTS(t)
	tok := launchToken(t, ts, s.LaunchURL(ts.URL))
	if code, got := postKey(t, ts, tok, map[string]string{"Authorization": "Bearer " + testKey}); code != http.StatusOK || got != testKey {
		t.Fatalf("with the key: %d %q, want the key kept", code, got)
	}
	for _, held := range []string{s.session, strings.Repeat("cd", 32)} {
		tok := launchToken(t, ts, s.LaunchURL(ts.URL))
		if code, got := postKey(t, ts, tok, map[string]string{"Authorization": "Bearer " + held}); code != http.StatusOK || got != s.session {
			t.Fatalf("holding %.6s...: %d %q, want this run's session", held, code, got)
		}
	}
}

// Whoever uses a launch token first, which may be another account that
// read it off the opener's command line, gets a session for this run of
// the server only, never the key: it stops working on a restart. The
// session is never swapped for anything itself.
func TestLaunchGivesASessionNotTheKey(t *testing.T) {
	ts, _, s := newTS(t)
	if !state.ValidPageKey(s.session) || s.session == testKey {
		t.Fatalf("session %q", s.session)
	}
	tok := launchToken(t, ts, s.LaunchURL(ts.URL))
	if _, got := postKey(t, ts, tok, nil); got != s.session {
		t.Fatalf("got %q", got)
	}
	resp := doPlainRequest(t, http.MethodGet, ts.URL+"/api/state", map[string]string{"Authorization": "Bearer " + s.session}, "")
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("the session on this server: %d", resp.StatusCode)
	}
	if code, got := postKey(t, ts, s.session, nil); code != http.StatusUnauthorized || got != "" {
		t.Fatalf("the session swapped: %d %q", code, got)
	}

	// A new run with the same key has a session of its own.
	log, err := state.NewLog(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	next := NewServer(&fakeEngine{view: supervise.View{Version: "0.1.0"}}, log, "0.1.0", testKey)
	ts2 := httptest.NewServer(next.Handler())
	t.Cleanup(ts2.Close)
	if next.session == s.session {
		t.Fatal("two runs share a session")
	}
	resp = doPlainRequest(t, http.MethodGet, ts2.URL+"/api/state", map[string]string{"Authorization": "Bearer " + s.session}, "")
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("the old session on a new run: %d, want 401", resp.StatusCode)
	}
}

// Another web page cannot make CC Babysitter quit: not by a cross-site
// post, not from a foreign origin, not as a form, and not without the key.
func TestAnotherPageCannotQuit(t *testing.T) {
	for name, headers := range map[string]map[string]string{
		"cross-site":     {"Content-Type": "application/json", "Sec-Fetch-Site": "cross-site"},
		"foreign origin": {"Content-Type": "application/json", "Origin": "http://evil.example"},
		"form post":      {"Content-Type": "application/x-www-form-urlencoded", "Sec-Fetch-Site": "same-origin"},
	} {
		ts, _, s := newTS(t)
		called := false
		s.OnQuit(func() { called = true })
		resp := doRequest(t, http.MethodPost, ts.URL+"/api/quit", headers, "{}")
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden || called {
			t.Errorf("%s: %d, hook called %v", name, resp.StatusCode, called)
		}
	}
	ts, _, s := newTS(t)
	called := false
	s.OnQuit(func() { called = true })
	resp := doPlainRequest(t, http.MethodPost, ts.URL+"/api/quit", map[string]string{"Content-Type": "application/json"}, "{}")
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized || called {
		t.Errorf("no key: %d, hook called %v", resp.StatusCode, called)
	}
}

// Another web page cannot get a launch address.
func TestAnotherPageCannotGetALaunchAddress(t *testing.T) {
	ts, _, _ := newTS(t)
	for name, headers := range map[string]map[string]string{
		"cross-site":     {"Content-Type": "application/json", "Sec-Fetch-Site": "cross-site"},
		"foreign origin": {"Content-Type": "application/json", "Origin": "http://evil.example"},
	} {
		resp := doRequest(t, http.MethodPost, ts.URL+"/api/launch", headers, "{}")
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden || strings.Contains(string(body), "token=") {
			t.Errorf("%s: %d %q", name, resp.StatusCode, body)
		}
	}
	resp := doPlainRequest(t, http.MethodPost, ts.URL+"/api/launch", map[string]string{"Content-Type": "application/json"}, "{}")
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("no key: %d", resp.StatusCode)
	}
}

// The token in a printed address gives the key itself, once, so a page
// opened from it keeps working after a restart, and the address is worth
// nothing after that or after its life.
func TestPrintedTokenGivesTheKeyOnce(t *testing.T) {
	ts, _, s := newTS(t)
	now := time.Now()
	s.launch.now = func() time.Time { return now }
	tok := launchToken(t, ts, s.PrintedURL(ts.URL))
	stale := launchToken(t, ts, s.PrintedURL(ts.URL))
	if code, got := postKey(t, ts, tok, nil); code != http.StatusOK || got != testKey {
		t.Fatalf("first use: %d %q, want the key", code, got)
	}
	if code, got := postKey(t, ts, tok, nil); code != http.StatusUnauthorized || got != "" {
		t.Fatalf("second use: %d %q", code, got)
	}
	for _, h := range []string{"token " + stale, "Bearer " + stale} {
		resp := doPlainRequest(t, http.MethodGet, ts.URL+"/api/state", map[string]string{"Authorization": h}, "")
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("as a header: %d", resp.StatusCode)
		}
	}
	now = now.Add(printedTokenLife + time.Second)
	if code, _ := postKey(t, ts, stale, nil); code != http.StatusUnauthorized {
		t.Fatalf("expired: %d", code)
	}
	if printedTokenLife != 10*time.Minute {
		t.Fatalf("printed token life %v", printedTokenLife)
	}
}

// The commands that print the page's address ask the running copy for
// one; another web page cannot, and nothing can without the key.
func TestAddressHandsOutAPrintedToken(t *testing.T) {
	ts, e, _ := newTS(t)
	e.view.URL = ts.URL
	r := postJSON(t, ts.URL+"/api/address", "{}")
	var got struct {
		OK  bool   `json:"ok"`
		URL string `json:"url"`
	}
	decodeBody(t, r, &got)
	if r.StatusCode != http.StatusOK || !got.OK {
		t.Fatalf("address = %d %+v", r.StatusCode, got)
	}
	if code, key := postKey(t, ts, launchToken(t, ts, got.URL), nil); code != http.StatusOK || key != testKey {
		t.Fatalf("its token: %d %q", code, key)
	}
	for name, headers := range map[string]map[string]string{
		"cross-site":     {"Content-Type": "application/json", "Sec-Fetch-Site": "cross-site"},
		"another port":   {"Content-Type": "application/json", "Sec-Fetch-Site": "same-site"},
		"foreign origin": {"Content-Type": "application/json", "Origin": "http://evil.example"},
	} {
		resp := doRequest(t, http.MethodPost, ts.URL+"/api/address", headers, "{}")
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden || strings.Contains(string(body), "token=") {
			t.Errorf("%s: %d %q", name, resp.StatusCode, body)
		}
	}
	resp := doPlainRequest(t, http.MethodPost, ts.URL+"/api/address", map[string]string{"Content-Type": "application/json"}, "{}")
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("no key: %d", resp.StatusCode)
	}
}

// A printed address is built on the host the request came to only when
// that is 127.0.0.1 with a port; any other loopback name gets the page's
// own address, since a name can resolve somewhere else.
func TestAddressIsOnlyEverOn127(t *testing.T) {
	ts, e, _ := newTS(t)
	e.view.URL = "http://127.0.0.1:47391"
	for host, want := range map[string]string{
		"127.0.0.1:47392": "http://127.0.0.1:47392/?token=",
		"localhost:47392": "http://127.0.0.1:47391/?token=",
		"127.0.0.2:47392": "http://127.0.0.1:47391/?token=",
		"[::1]:47392":     "http://127.0.0.1:47391/?token=",
		"127.0.0.1":       "http://127.0.0.1:47391/?token=",
	} {
		resp := doRequest(t, http.MethodPost, ts.URL+"/api/address", map[string]string{"Host": host, "Content-Type": "application/json"}, "{}")
		var got struct {
			URL string `json:"url"`
		}
		decodeBody(t, resp, &got)
		if !strings.HasPrefix(got.URL, want) {
			t.Errorf("Host %s: %q, want %s...", host, got.URL, want)
		}
	}
}
