package web

import (
	"crypto/subtle"
	"encoding/json"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"
)

// maxBodyBytes caps every request body this server reads. Nothing it
// accepts is ever larger, and a page that reached this address by accident
// or on purpose should not be able to make it read an unbounded amount of
// data.
const maxBodyBytes = 64 * 1024

// errorBody is the JSON shape of every error response: a plain sentence
// meant to be shown to whoever is looking, not a machine-readable code.
type errorBody struct {
	OK      bool   `json:"ok"`
	Message string `json:"message"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, errorBody{Message: msg})
}

// csp is the Content-Security-Policy every answer carries. It is a
// variable rather than a constant because it is a header's syntax, not a
// sentence, and the test that holds string constants to the sentence rules
// is not meant for it.
var csp = "default-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'"

// keyPath is the one API route that answers without the page's key (the
// page's own static files are the other exception, see isStatic): the
// page posts the token from the address it was opened on, and gets back
// what to keep (see exchangeKey).
const keyPath = "/api/key"

// guard wraps every route this server has, including static files and the
// event stream. Any page open in the user's browser can address
// 127.0.0.1, and this server can terminate processes and start sessions,
// so the browser's own same-origin policy is not trusted on its own: every
// request is checked here before a handler ever sees it.
//
//   - The Host header must name loopback, so a DNS name an attacker
//     controls (rebound to point at this machine) cannot be used to reach
//     it: browsers send the Host the address bar shows, and only a
//     loopback address is ever typed into it by this program.
//   - Any request, GET and HEAD included, that carries an Origin header is
//     refused unless that origin is this same loopback origin. A cross-
//     origin page's request, and a sandboxed iframe or a file:// page
//     (which send "Origin: null"), are refused. This is what stands in for
//     Fetch Metadata on a browser that does not send Sec-Fetch-Site at all.
//   - A GET or HEAD whose Sec-Fetch-Site says cross-site is refused too,
//     which stops another site's page from reading this server's state
//     through a no-cors image or script tag. The one exception is a
//     top-level navigation to the page itself, "/", which is answered with
//     the page's empty shell and nothing else: that is how the printed
//     address arrives when it is followed from another page, a chat or a
//     local file rather than typed or opened directly.
//   - A request that is not GET or HEAD must also declare itself as JSON,
//     and any Sec-Fetch-Site header present must say the request came from
//     this same loopback origin. A plain form post or a cross-site fetch
//     cannot produce an application/json request body without JavaScript
//     reading the response, which the browser blocks for a cross-origin
//     target; requiring the header closes the one gap that leaves (a
//     "simple" request with a text/plain body).
//   - No Access-Control-* header is ever sent, so a browser never learns
//     it may hand a cross-origin response back to page script.
//   - Last, every request must carry the page's key, except the page's
//     static files (see isStatic), which are the same bytes for everyone
//     and hold no data, and the key exchange at keyPath. The checks above
//     stop other web pages, but any other account on the same machine can
//     reach 127.0.0.1 with a program of its own, and the port is no
//     secret; the key lives in a file only this account can read. It is
//     accepted only as an "Authorization: token KEY" (or "Bearer KEY")
//     header, which the command line and the page both send; the page
//     keeps its copy in the browser's localStorage, which, unlike a
//     cookie, belongs to this port alone. This run's session, which a
//     one-time launch token is exchanged for, is accepted there too. No
//     cookie is ever accepted: browsers send a cookie for 127.0.0.1 to
//     every port on it, so another account's server on another port would
//     receive it. A cookie an older version set is deleted (see
//     clearOldCookies). A request without the key, or with a wrong one, is
//     answered 401 and never reaches a handler.
func guard(key, session string, launch *launchTokens, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", csp)
		// The address the page is opened on may carry the key as its token,
		// so nothing loaded from the page says where it came from.
		w.Header().Set("Referrer-Policy", "no-referrer")

		if r.Method == http.MethodOptions {
			writeError(w, http.StatusForbidden, "this server does not answer cross-origin preflight requests")
			return
		}
		if !loopbackHost(r.Host) {
			writeError(w, http.StatusForbidden, "this server only answers requests addressed to a loopback host")
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" && !loopbackOrigin(origin) {
			writeError(w, http.StatusForbidden, "cross-origin requests are not accepted")
			return
		}
		clearOldCookies(w, r)

		sfs := r.Header.Get("Sec-Fetch-Site")
		readOnly := r.Method == http.MethodGet || r.Method == http.MethodHead
		if readOnly {
			if sfs == "cross-site" && !shellNavigation(r) {
				writeError(w, http.StatusForbidden, "cross-site requests are not accepted")
				return
			}
		} else {
			if !jsonContentType(r.Header.Get("Content-Type")) {
				writeError(w, http.StatusForbidden, "requests must be sent as application/json")
				return
			}
			if sfs != "" && sfs != "same-origin" && sfs != "none" {
				writeError(w, http.StatusForbidden, "cross-site requests are not accepted")
				return
			}
		}

		r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
		switch {
		case readOnly && isStatic(r.URL.Path):
		case r.Method == http.MethodPost && r.URL.Path == keyPath:
			exchangeKey(w, r, key, session, launch)
			return
		case !hasKey(r, key, session):
			writeError(w, http.StatusUnauthorized, KeyMessage)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// KeyMessage is what a request without the page's key, or with a wrong
// one, is told. It names the two ways a person gets the page again, and
// never the key itself. A page that ccbabysitter opened holds only that
// run's session, so after a restart running ccbabysitter opens it again.
const KeyMessage = "This needs the page's key. Run ccbabysitter to open the page again, or open the address ccbabysitter status prints."

// keyMatches compares a key a request carries with the page's key in
// constant time, so the time an answer takes says nothing about how much
// of a guess was right. An empty value never matches, whatever key is.
func keyMatches(got, key string) bool {
	if got == "" || key == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(key)) == 1
}

// headerKey is the value of r's Authorization header when it uses the
// token or Bearer scheme, and "" otherwise.
func headerKey(r *http.Request) string {
	scheme, value, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if ok && (strings.EqualFold(scheme, "token") || strings.EqualFold(scheme, "Bearer")) {
		return value
	}
	return ""
}

// hasKey reports whether r carries the page's key, or this run's session,
// in an Authorization header of the token or Bearer scheme.
func hasKey(r *http.Request, key, session string) bool {
	got := headerKey(r)
	return keyMatches(got, key) || keyMatches(got, session)
}

// shellNavigation reports whether a cross-site GET is a top-level
// navigation to the page itself, which is answered with the page's shell:
// the same bytes for everyone, with no data in them. Nothing else from
// another site qualifies: not a frame, an image, a script or a fetch, and
// not any other path.
func shellNavigation(r *http.Request) bool {
	return r.Method == http.MethodGet && r.URL.Path == "/" &&
		r.Header.Get("Sec-Fetch-Mode") == "navigate" &&
		r.Header.Get("Sec-Fetch-Dest") == "document"
}

// oldCookiePrefix starts the name of the cookie older versions kept the
// key in, one per port.
const oldCookiePrefix = "ccb_key_"

// clearOldCookies tells the browser to delete every key cookie an older
// version set that came with r. Browsers keep cookies per host, not per
// port, so one set by a copy on any port arrives here, and this deletes
// it for all of them; until it is gone, the browser would keep sending it
// to every port on 127.0.0.1.
func clearOldCookies(w http.ResponseWriter, r *http.Request) {
	for _, c := range r.Cookies() {
		if strings.HasPrefix(c.Name, oldCookiePrefix) {
			http.SetCookie(w, &http.Cookie{Name: c.Name, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteStrictMode})
		}
	}
}

// keyRequest is the body the page posts to keyPath.
type keyRequest struct {
	Token string `json:"token"`
}

// keyAnswer is what keyPath answers a right token with: what the page is
// to keep and send from then on.
type keyAnswer struct {
	OK  bool   `json:"ok"`
	Key string `json:"key"`
}

// exchangeKey answers the page's POST to keyPath with what it is to keep
// for the token it was opened with: the key for the key or for a printed
// token, and this run's session for a launch token, either token used up
// if it is still good. A page
// that already sends the key keeps it when it follows a launch address,
// so a launch never trades the key for a session that ends with this run.
// Anything else is answered 401. The address the page was opened on is
// the only place the token was, and the page takes it out of the address
// bar and the history itself.
func exchangeKey(w http.ResponseWriter, r *http.Request, key, session string, launch *launchTokens) {
	var req keyRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "CC Babysitter could not read that request")
		return
	}
	value := ""
	switch {
	case keyMatches(req.Token, key):
		value = key
	default:
		if ok, givesKey := launch.redeem(req.Token); ok {
			value = session
			if givesKey || keyMatches(headerKey(r), key) {
				value = key
			}
		}
	}
	if value == "" {
		writeError(w, http.StatusUnauthorized, KeyMessage)
		return
	}
	writeJSON(w, http.StatusOK, keyAnswer{OK: true, Key: value})
}

// loopbackHost reports whether a Host or Origin host (with or without a
// port, bracketed or not) names loopback: the literal name "localhost"
// (case-insensitive, an optional trailing dot ignored), or any literal IP
// address for which net.IP.IsLoopback reports true. That covers 127.0.0.1
// and every other address in 127.0.0.0/8, ::1, and the equivalent
// unabbreviated IPv6 form some clients send, [0:0:0:0:0:0:0:1]. Anything
// that is not itself a loopback name or a loopback IP is rejected, even
// when it merely contains one as a substring, such as
// 127.0.0.1.evil.example.
func loopbackHost(h string) bool {
	host := h
	if hostPart, _, err := net.SplitHostPort(h); err == nil {
		host = hostPart
	}
	host = strings.Trim(host, "[]")
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback()
	}
	name := strings.ToLower(strings.TrimSuffix(host, "."))
	return name == "localhost"
}

// loopbackOrigin reports whether an Origin header is exactly "http://"
// followed by a loopback host, any port, and nothing else: no path, query
// or fragment. Browsers never put one of those on an Origin header, so
// requiring their absence only rejects a value that was hand-crafted to
// look like a loopback origin while naming something else.
func loopbackOrigin(origin string) bool {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "http" || u.Host == "" {
		return false
	}
	if u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	return loopbackHost(u.Host)
}

// jsonContentType reports whether a Content-Type header names
// application/json, ignoring parameters such as charset.
func jsonContentType(ct string) bool {
	if ct == "" {
		return false
	}
	mt, _, err := mime.ParseMediaType(ct)
	if err != nil {
		return false
	}
	return mt == "application/json"
}
