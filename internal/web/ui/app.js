/* The page. It reads one JSON view over an event stream and keeps the
   document in step with it, updating the fields of nodes that are already
   there instead of rebuilding lists, so a re-render never takes away a
   scroll position, an open dialog, a half-typed field or the focus ring.
   Nothing here builds markup out of values that came from the machine:
   every one of them is set as text. */

"use strict";

(function () {

  /* ---------- tiny DOM helpers ---------- */

  function $(sel, root) { return (root || document).querySelector(sel); }
  function $$(sel, root) { return Array.prototype.slice.call((root || document).querySelectorAll(sel)); }
  function f(root, name) { return root.querySelector('[data-f="' + name + '"]'); }
  function el(root, name) { return root.querySelector('[data-el="' + name + '"]'); }

  function setText(node, value) {
    if (!node) { return; }
    var next = value === null || value === undefined ? "" : String(value);
    if (node.textContent !== next) { node.textContent = next; }
  }

  function setTitle(node, value) {
    if (!node) { return; }
    var next = value || "";
    if (node.getAttribute("title") !== next) { node.setAttribute("title", next); }
  }

  function show(node, on) {
    if (node && node.hidden === !!on) { node.hidden = !on; }
  }

  function clone(id) {
    return $(id).content.firstElementChild.cloneNode(true);
  }

  /* ---------- formatting ---------- */

  var DOT = " \u00b7 ";

  function pad2(n) { return n < 10 ? "0" + n : String(n); }

  function fmtPercent(n) { return (n || 0).toFixed(1) + "%"; }

  function fmtBytes(n) {
    var mb = (n || 0) / 1048576;
    if (mb < 1024) { return (mb < 10 ? mb.toFixed(1) : String(Math.round(mb))) + " MB"; }
    return (mb / 1024).toFixed(1) + " GB";
  }

  /* fmtTokens writes a token count short: as it is under a thousand, then
     in thousands, millions or billions, with one decimal below ten of the
     unit. */
  function fmtTokens(n) {
    n = Math.max(0, Math.round(n || 0));
    if (n < 1000) { return String(n); }
    var units = ["k", "M", "B"];
    var i = 0;
    var value = n / 1000;
    while (i < units.length - 1 && Math.round(value) >= 1000) {
      i++;
      value = n / Math.pow(1000, i + 1);
    }
    return (value < 9.95 ? value.toFixed(1) : String(Math.round(value))) + units[i];
  }

  function fmtDuration(seconds) {
    var s = Math.max(0, Math.floor(seconds || 0));
    var d = Math.floor(s / 86400);
    var h = Math.floor((s % 86400) / 3600);
    var m = Math.floor((s % 3600) / 60);
    if (d > 0) { return d + "d " + h + "h"; }
    if (h > 0) { return h + "h " + m + "m"; }
    if (m > 0) { return m + "m"; }
    return s + "s";
  }

  function whenOf(iso) {
    var t = new Date(iso);
    if (isNaN(t.getTime()) || t.getFullYear() < 1980) { return null; }
    return t;
  }

  function clockOf(t, withSeconds) {
    var s = pad2(t.getHours()) + ":" + pad2(t.getMinutes());
    return withSeconds ? s + ":" + pad2(t.getSeconds()) : s;
  }

  var MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

  /* closedWhen says when an app closed the way the In background card
     puts it: the time alone today, yesterday and the time, and otherwise
     the day and the time. It is empty when the time is not known. */
  function closedWhen(iso, now) {
    var t = whenOf(iso);
    if (!t) { return ""; }
    var today = new Date(now.getFullYear(), now.getMonth(), now.getDate());
    var yesterday = new Date(now.getFullYear(), now.getMonth(), now.getDate() - 1);
    var at = clockOf(t, false);
    if (t >= today) { return "at " + at; }
    if (t >= yesterday) { return "yesterday at " + at; }
    return MONTHS[t.getMonth()] + " " + t.getDate() + " at " + at;
  }

  /* wentDown is how an In background card says why the session went to
     the background: after the time it happened, the reason its rescue gave
     in Activity, without the versions. It is empty without a reason. */
  function wentDown(cause, when) {
    var c = String(cause || "").replace(/ from [0-9.]+ to [0-9.]+$/, "");
    if (!c) { return ""; }
    if (!when) { return c.charAt(0).toUpperCase() + c.slice(1); }
    return when.charAt(0).toUpperCase() + when.slice(1) + ", " + c;
  }

  /* stayFor says how long a session has been in the background: in
     minutes under an hour, in hours under two days, in days after that. */
  function stayFor(iso, now) {
    var t = whenOf(iso);
    if (!t) { return ""; }
    var s = Math.max(0, (now.getTime() - t.getTime()) / 1000);
    if (s < 3600) { return "for " + Math.max(1, Math.floor(s / 60)) + " min"; }
    if (s < 172800) { return "for " + Math.floor(s / 3600) + " h"; }
    return "for " + Math.floor(s / 86400) + " days";
  }

  /* fmtAgo says how long ago something happened in one unit, which is
     all a list of old conversations needs. */
  function fmtAgo(iso) {
    var t = whenOf(iso);
    if (!t) { return ""; }
    var s = Math.max(0, (Date.now() - t.getTime()) / 1000);
    if (s < 60) { return "just now"; }
    if (s < 3600) { return Math.floor(s / 60) + "m ago"; }
    if (s < 86400) { return Math.floor(s / 3600) + "h ago"; }
    return Math.floor(s / 86400) + "d ago";
  }

  var HOME_PREFIX = [
    /^(\/Users\/[^/]+)(?=\/|$)/,
    /^(\/home\/[^/]+)(?=\/|$)/,
    /^([A-Za-z]:\\Users\\[^\\]+)(?=\\|$)/
  ];

  /* shortenPath writes a path the way the person who typed it would: the
     home folder as a tilde, everything else untouched. The full path is
     always kept in the title, so nothing is ever only guessed at. */
  function shortenPath(p) {
    if (!p) { return ""; }
    if (p.charAt(0) === "~") { return p; }
    for (var i = 0; i < HOME_PREFIX.length; i++) {
      var m = HOME_PREFIX[i].exec(p);
      if (m) { return "~" + p.slice(m[1].length); }
    }
    return p;
  }

  function fillPath(node, raw) {
    var full = raw || "";
    setText(node, shortenPath(full));
    setTitle(node, full);
  }

  /* ---------- names for hosts and states ---------- */

  var HOST_LABEL = {
    terminal: "Terminal", background: "Background", desktop: "Desktop",
    vscode: "VS Code", other: "Other program", none: "Not running"
  };
  var HOST_PHRASE = {
    terminal: "a terminal window", background: "the background", desktop: "the desktop app",
    vscode: "VS Code", other: "another program", none: "no app"
  };
  /* What closes, in the babysit dialog's first line. A background session
     has no app to close and gets a promise of its own. */
  var HOST_APP = {
    terminal: "the terminal", desktop: "the desktop app", vscode: "VS Code"
  };
  /* What closed, on an In background card, and the ways that end its
     background copy, with the words of the dialog that asks first: back to
     Desktop, VS Code or a terminal that opens, which keep the session
     babysat, or, for a session from a terminal, ending the copy and the
     babysitting to resume the session by hand. */
  var ORIGIN_PHRASE = { desktop: "The desktop app", vscode: "VS Code", terminal: "The terminal" };
  var BACK = {
    desktop: { label: "Back to Desktop", stays: true },
    vscode: { label: "Back to VS Code", stays: true },
    open: { label: "Back to Terminal", stays: true },
    terminal: {
      label: "End background copy",
      done: "Background copy ended. Paste the command in any terminal to carry on."
    }
  };
  /* Where a session was handed back to from the background: a Not
     running conversation in the last day, or a babysat one that waits. */
  var HANDED_BACK = { desktop: "Handed back to Desktop", vscode: "Handed back to VS Code", terminal: "Handed back to a terminal" };
  /* Only an address of the one shape the engine builds is ever a link. */
  var REMOTE_URL = /^https:\/\/claude\.ai\/code\/session_[A-Za-z0-9_-]+$/;
  var POSE = { watching: "calm", background: "alert", starting: "alert", stuck: "worried", handedback: "calm" };
  var STATUS_WORDS = { busy: "busy", idle: "idle" };

  function phrase(host) { return HOST_PHRASE[host] || "an app"; }

  /* hostMark shows an app as its pixel icon and, where there is room, its
     name. It rebuilds only when the app changes. */
  function hostMark(node, host, entrypoint, withLabel) {
    var label = host === "other" ? (entrypoint || HOST_LABEL.other) : (HOST_LABEL[host] || "Unknown");
    var key = (host || "none") + " " + label + " " + withLabel;
    if (node.dataset.mark !== key) {
      node.dataset.mark = key;
      var parts = [window.ccbArt.hostIcon(host)];
      if (withLabel) { parts.push(document.createTextNode(label)); }
      node.replaceChildren.apply(node, parts);
    }
    node.className = "hostmark h-" + (host || "none");
    setTitle(node, host === "other" ? "Started by " + label + ", so CC Babysitter leaves it alone" : label);
  }

  function attachCommand(short) { return "claude attach " + short; }

  /* nameTip is the tooltip on a name: the other name the session goes by,
     when the one shown is the name its app shows, and its id otherwise. */
  function nameTip(alsoCalled, id) {
    return alsoCalled ? "Also called " + alsoCalled : id;
  }

  /* backOf is the kind of app an In background card treats its session as
     coming from: Desktop, VS Code, or a terminal for anything else. */
  function backOf(host) { return host === "desktop" || host === "vscode" ? host : "terminal"; }

  /* backLabel names a way back: the one to a terminal by what opens here,
     which the engine names in the button that opens it. */
  function backLabel(kind) {
    var opens = (state.view || {}).terminalLabel || "";
    return kind === "open" && opens.indexOf("Open in ") === 0 ? "Back to " + opens.slice(8) : BACK[kind].label;
  }

  /* chip shows an app on an In background card's trail as its pixel icon
     and its name. It rebuilds only when the app changes. */
  function chip(node, host, role) {
    var label = HOST_LABEL[host] || HOST_LABEL.other;
    if (node.dataset.mark !== host) {
      node.dataset.mark = host;
      node.replaceChildren(window.ccbArt.hostIcon(host), document.createTextNode(label));
    }
    node.className = "hop " + role + " h-" + host;
  }

  /* The same four sentences the engine gives a babysat session. A session
     that is not babysat has no watch to carry one, so the page has to say
     it itself; a test compares these four with the engine's own wording so
     the two can never drift apart. */
  function rcHintFor(host, short) {
    if (host === "terminal") { return "Type /rc in that terminal session."; }
    if (host === "desktop") { return "Switch Remote Control on in the desktop app for this session."; }
    if (host === "vscode") { return "Switch Remote Control on in the VS Code panel for this session."; }
    if (host === "background") { return "Attach with `" + attachCommand(short) + "` and type /rc."; }
    return "";
  }

  /* asClause turns one of those sentences into the end of another one. */
  function asClause(sentence) {
    var s = sentence.replace(/\.$/, "");
    return s.charAt(0).toLowerCase() + s.slice(1);
  }

  /* poseOf is the kangaroo's pose for the page as a whole: worried when a
     watch is stuck, alert while a copy carries a session or is starting,
     calm while every watch is simply watching, asleep when nothing is
     babysat. */
  function poseOf(watches) {
    var rank = { asleep: 0, calm: 1, alert: 2, worried: 3 };
    var pose = "asleep";
    for (var i = 0; i < watches.length; i++) {
      var p = POSE[watches[i].state] || "calm";
      if (rank[p] > rank[pose]) { pose = p; }
    }
    return pose;
  }

  /* ---------- page state ---------- */

  var state = {
    view: null,
    firstRender: true,
    activity: [],
    filter: "",
    search: "",
    pending: {},
    drawer: null,
    returnFocus: null,
    /* saving counts the settings changes on their way to the server, and
       saveChain sends them one after the other, in the order they were
       made. */
    saving: 0,
    saveChain: Promise.resolve(),
    dialog: { id: null },
    /* openWays is the arrow button of the ways menu that is open, if any. */
    openWays: null,
    /* startStep is the New session dialog's step: the folder, or the trust
       question. startPath is the folder the trust question is about, and
       startSeq counts the requests, so only the latest one's answer is
       shown. */
    startStep: "path",
    startPath: "",
    startSeq: 0
  };

  function watchById(id) {
    var list = (state.view && state.view.watches) || [];
    for (var i = 0; i < list.length; i++) { if (list[i].sessionId === id) { return list[i]; } }
    return null;
  }

  function sessionById(id) {
    var list = (state.view && state.view.sessions) || [];
    for (var i = 0; i < list.length; i++) { if (list[i].id === id) { return list[i]; } }
    return null;
  }

  function pastById(id) {
    var list = (state.view && state.view.notRunning) || [];
    for (var i = 0; i < list.length; i++) { if (list[i].id === id) { return list[i]; } }
    return null;
  }

  /* matches is the search: name, folder or short id, ignoring case. */
  function matches(name, cwd, shortId) {
    var q = state.search;
    if (!q) { return true; }
    return [name, cwd, shortId].some(function (v) { return String(v || "").toLowerCase().indexOf(q) >= 0; });
  }

  /* ---------- talking to the server ---------- */

  /* The page's key lives in this browser's localStorage, which belongs to
     this address and port alone, and goes with every request as an
     Authorization header. It is never a cookie: a browser sends a cookie
     for 127.0.0.1 to every port on it, another account's server included. */
  var KEY_STORE = "ccb.key";

  function storedKey() {
    try { return window.localStorage.getItem(KEY_STORE) || ""; } catch (err) { return ""; }
  }

  function keepKey(key) {
    try { window.localStorage.setItem(KEY_STORE, key); } catch (err) { /* the page then asks again */ }
  }

  /* call is fetch with the page's key added. The key is read afresh each
     time, so a key another tab kept is used from the next request on. */
  function call(url, init) {
    var opts = {};
    var headers = {};
    Object.keys(init || {}).forEach(function (k) { opts[k] = init[k]; });
    Object.keys((init && init.headers) || {}).forEach(function (k) { headers[k] = init.headers[k]; });
    var key = storedKey();
    if (key) { headers.Authorization = "Bearer " + key; }
    opts.headers = headers;
    return fetch(url, opts);
  }

  /* addressToken answers the token in the address the page was opened
     on: the key, a one-time printed or launch token, or null when there
     was none. */
  function addressToken() {
    return new URLSearchParams(window.location.search).get("token");
  }

  /* dropToken takes the token out of the address and out of its entry in
     the history. */
  function dropToken() {
    var params = new URLSearchParams(window.location.search);
    params.delete("token");
    var rest = params.toString();
    window.history.replaceState(null, "", window.location.pathname + (rest ? "?" + rest : "") + window.location.hash);
  }

  /* takeKey swaps the token from the address for what to keep: the key
     itself, for the key or a printed token, or for a launch token this
     run's session. A token the server
     does not take leaves whatever was kept before in place, so a link
     with a wrong token cannot throw away a key that works. The token
     leaves the address once the server has answered, and stays when it
     did not answer, so a reload can try again. */
  function takeKey() {
    var token = addressToken();
    if (!token) { return Promise.resolve(); }
    return call("/api/key", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ token: token })
    }).then(function (res) {
      dropToken();
      return res.ok ? res.json() : null;
    }).then(function (body) {
      if (body && body.key) { keepKey(body.key); }
    }, function () { /* the stream says what is wrong */ });
  }

  function statusMessage(status) {
    if (status === 401) { return "This needs the page's key. Run ccbabysitter to open the page again, or open the address ccbabysitter status prints."; }
    if (status === 403) { return "CC Babysitter refused that request. Open this page from the address it printed when it started."; }
    if (status === 404) { return "That session is not there any more."; }
    if (status === 400) { return "CC Babysitter could not read that request."; }
    if (status === 503) { return "Too many pages are connected to CC Babysitter. Close one and try again."; }
    return "CC Babysitter could not do that. The server answered " + status + ".";
  }

  /* hasCommand reports whether a message carries a command to run, which
     the engine always writes between backticks. */
  function hasCommand(message) { return /`[^`]+`/.test(message); }

  /* send posts an action and shows what came back. An action that says
     something of its own when it works passes that as okMessage. A
     refusal that names a command to run by hand stays until it is
     dismissed, so the command can be selected and copied. */
  function send(method, url, payload, okMessage) {
    return call(url, {
      method: method,
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload || {})
    }).then(function (res) {
      return res.json().catch(function () { return null; }).then(function (body) {
        var message = body && body.message ? body.message : statusMessage(res.status);
        if (!res.ok || (body && body.ok === false)) {
          toast(message, true, hasCommand(message));
          return null;
        }
        toast(okMessage || message, false);
        return body;
      });
    }, function () {
      toast(notAnswered(state.view), true);
      return null;
    });
  }

  /* getJSON reads the server's own sentence out of a refusal rather than
     throwing a bare status code, so a caller that wants to show the person
     what went wrong has something worth showing. */
  function getJSON(url) {
    return call(url).then(function (res) {
      if (res.ok) { return res.json(); }
      return res.json().catch(function () { return null; }).then(function (body) {
        throw new Error(body && body.message ? body.message : statusMessage(res.status));
      });
    });
  }

  /* ---------- busy buttons ---------- */

  function busyKey(id, act) { return id + " " + act; }

  function anyPending(id) {
    for (var key in state.pending) {
      if (state.pending[key] && key.indexOf(id + " ") === 0) { return true; }
    }
    return false;
  }

  /* run marks one button as working, so the card keeps its shape and the
     rest of its buttons stay out of the way until the answer lands. */
  function run(id, act, work) {
    var key = busyKey(id, act);
    if (state.pending[key]) { return Promise.resolve(); }
    state.pending[key] = true;
    render();
    return Promise.resolve()
      .then(work)
      .then(null, function () { toast("Something went wrong in the page while doing that.", true); })
      .then(function () {
        delete state.pending[key];
        render();
      });
  }

  function markBusy(node, id) {
    /* A choice in the ways menu closes the menu, so the card's main button
       shows that it is under way. */
    var fromMenu = $$(".ways [data-act]", node).some(function (item) { return !!state.pending[busyKey(id, item.dataset.act)]; });
    $$("button[data-act]", node).forEach(function (button) {
      /* The arrow of the ways menu starts nothing, and stays able to take
         focus back from a choice made in its menu. */
      if (button.dataset.act === "ways") { return; }
      var mine = !!state.pending[busyKey(id, button.dataset.act)] || (fromMenu && button.dataset.el === "main");
      button.classList.toggle("busy", mine);
      button.disabled = mine || anyPending(id);
    });
  }

  /* ---------- toasts ---------- */

  /* A toast that stays is one the person has to act on, such as a command
     to select by hand. It goes only when it is dismissed, and when there
     are too many toasts the ones that would go anyway are dropped first. */
  function toast(message, bad, stays) {
    var list = $("#toasts");
    var node = clone("#tpl-toast");
    node.classList.toggle("err", !!bad);
    node.classList.toggle("stays", !!stays);
    setText($(".tmsg", node), message);
    var close = $(".tclose", node);
    setText(close, "\u00d7");
    close.addEventListener("click", function () { node.remove(); });
    list.append(node);
    while (list.children.length > 4) {
      (list.querySelector(".toast:not(.stays)") || list.firstElementChild).remove();
    }
    if (!stays) {
      window.setTimeout(function () { node.remove(); }, bad ? 9000 : 6000);
    }
  }

  /* copyText puts a command on the clipboard. A browser that will not let
     the page do that gets the command itself in the message, so it can
     always be selected and copied by hand, even from a row that does not
     show it. */
  function copyText(value) {
    function byHand() { toast("Copy it by hand: " + value, true, true); }
    if (!navigator.clipboard) { byHand(); return; }
    navigator.clipboard.writeText(value).then(function () {
      toast("Copied.", false);
    }, byHand);
  }

  /* ---------- keyed lists ---------- */

  /* sync updates the nodes that are already in the container, creates one
     only for a key it has never seen, and moves nodes rather than
     replacing them. Anything the user is in the middle of inside a node
     that is staying survives it. A key holds one node: an item whose key
     is already placed is skipped, and every node not used in this pass
     goes, a second one with the same key included. */
  function sync(container, items, keyOf, make, fill) {
    var known = Object.create(null);
    var kids = Array.prototype.slice.call(container.children);
    for (var i = 0; i < kids.length; i++) {
      if (!known[kids[i].dataset.key]) { known[kids[i].dataset.key] = kids[i]; }
    }

    var placed = Object.create(null);
    var used = [];
    var previous = null;
    for (var j = 0; j < items.length; j++) {
      var key = keyOf(items[j]);
      if (placed[key]) { continue; }
      placed[key] = true;
      var node = known[key];
      var fresh = !node;
      if (fresh) {
        node = make();
        node.dataset.key = key;
      }
      fill(node, items[j], fresh);
      var wanted = previous ? previous.nextSibling : container.firstChild;
      if (node !== wanted) { container.insertBefore(node, wanted); }
      previous = node;
      used.push(node);
    }
    for (var k = 0; k < kids.length; k++) {
      if (used.indexOf(kids[k]) < 0) { kids[k].remove(); }
    }
  }

  /* ---------- rendering ---------- */

  function applyView(view) {
    state.view = view;
    render();
  }

  function render() {
    var view = state.view;
    if (!view) { return; }

    renderHeader(view);
    renderInfo(view);
    /* A session can be started from here only on a machine with no
       display; elsewhere people start them in their own apps. */
    show($("#open-start"), !!(view.env && view.env.headless));

    var watches = (view.watches || []).filter(function (w) { return matches(w.name, w.cwd, w.shortId); });
    var listed = (view.sessions || []).filter(function (s) { return matches(s.name, s.cwd, s.shortId); });
    /* Scheduled task runs are never babysat, so they are listed apart, in
       a section that only shows when there is one. */
    var sessions = listed.filter(function (s) { return !s.scheduledTask; });
    var scheduled = listed.filter(function (s) { return !!s.scheduledTask; });
    var allPast = (view.notRunning || []).filter(function (p) { return matches(p.name, p.cwd, p.shortId); });
    /* So are the runs that are not running, which would otherwise push
       the conversations down. */
    var past = allPast.filter(function (p) { return !p.scheduledTask; });
    var pastScheduled = allPast.filter(function (p) { return !!p.scheduledTask; });

    renderBabysatEmpty(view, view.watches || [], watches);
    $("#sessions-empty").dataset.none = view.env && view.env.headless
      ? "No Claude Code sessions are running. Press New session above to start one."
      : "No Claude Code sessions are running.";
    section("#running-count", "#sessions-empty", sessions.length);
    if (!state.search && sessions.length === 0 && scheduled.length > 0) {
      setText($("#sessions-empty"), "Only scheduled task runs are running.");
    }
    section("#past-count", "#past-empty", past.length);
    if (!state.search && past.length === 0 && pastScheduled.length > 0) {
      setText($("#past-empty"), "Only scheduled task runs are not running.");
    }
    show($("#sect-past-scheduled"), pastScheduled.length > 0);
    /* A search that matches nothing anywhere offers to clear it. */
    show($("#clear-search"), !!state.search && watches.length + sessions.length + scheduled.length + past.length + pastScheduled.length === 0);
    setText($("#past-scheduled-count"), String(pastScheduled.length));
    show($("#sect-scheduled"), scheduled.length > 0);
    setText($("#scheduled-count"), String(scheduled.length));
    /* The section stays as the person left it, closed at first, and its
       header says when something in it was just handed back. */
    var handed = handedBackCount(past);
    show($("#past-handed"), handed > 0);
    setText($("#past-handed"), handed > 0 ? handed + " handed back" : "");

    sync($("#watches"), watches, function (w) { return w.sessionId; },
      function () { return clone("#tpl-watch"); }, fillWatch);
    /* A card that left the list took its open menu with it. */
    if (state.openWays && !document.contains(state.openWays)) { state.openWays = null; }
    sync($("#sessions"), sessions, function (s) { return s.id; },
      function () { return clone("#tpl-session"); }, fillSession);
    sync($("#scheduled"), scheduled, function (s) { return s.id; },
      function () { return clone("#tpl-session"); }, fillSession);
    sync($("#past"), past, function (p) { return p.id; },
      function () { return clone("#tpl-past"); }, fillPast);
    sync($("#past-scheduled"), pastScheduled, function (p) { return p.id; },
      function () { return clone("#tpl-past"); }, fillPast);
    state.firstRender = false;

    /* While a change is on its way the view may still carry the setting
       from before it, which must not undo what the person just did. */
    if (!state.saving) {
      applyTheme(view.settings ? view.settings.theme : "dark");
      if (state.drawer === "settings") { paintSettings(view); }
      fillAbout(view);
    }
    fillBabysitDialog();
    fillStopDialog();
    fillBackDialog();
  }

  /* section writes a count and, when a list is empty, says why: nothing
     there at all, or nothing that matches the search. */
  function section(countSel, emptySel, n) {
    setText($(countSel), n);
    var empty = $(emptySel);
    show(empty, n === 0);
    setText(empty, state.search ? "Nothing matches." : empty.dataset.none);
  }

  /* The Babysat section has no plain empty sentence: when there is nothing
     babysat at all, it shows the hero instead. A search that matches
     nothing out of an otherwise non-empty list still just says so. */
  function renderBabysatEmpty(view, all, watches) {
    setText($("#babysat-count"), watches.length);
    /* While searching, the hero's next step would be about sessions the
       search hides, so the area says what the other lists say. */
    var hero = all.length === 0 && !state.search;
    show($("#watches-empty"), !hero && watches.length === 0);
    setText($("#watches-empty"), "Nothing matches.");
    show($("#watches-hero"), hero);
    if (hero) { fillBabysatHero(view); }
  }

  /* The command that starts a background session on a server, with Remote
     Control on from the start. */
  var START_CMD = "claude --bg --remote-control";

  /* canBabysit is the rule a row follows for showing its Babysit button:
     every session but one another program owns and a scheduled task's run,
     which Claude Desktop starts again by itself. A row's other buttons
     follow only whether another program owns the session. */
  function canBabysit(s) { return !!s.actionable && !s.scheduledTask; }

  /* heroSteps is what the empty hero asks the person to do next. A Claude
     Code CLI that is missing or not logged in comes first, and is the only
     thing said, since nothing else can work until it is fixed. Otherwise
     it follows what is running: press Babysit when there is something to
     press it on, and otherwise start a session first, on a server with
     the command to do it. A word to be shown bold is written as {b: word};
     command is the command to show and copy, or nothing, and link
     says to show the hero's link to what to do. */
  function heroSteps(view) {
    view = view || {};
    var env = view.env || {};
    var headless = !!env.headless;
    if (env.cliFound === false) {
      return {
        next: ["Install Claude Code first. CC Babysitter brings sessions back with it."], command: "", after: [], blocked: true,
        link: true
      };
    }
    if (env.cliLoggedIn === "no") {
      return { next: ["Log in to Claude Code first. Run this on this machine:"], command: "claude auth login", after: [], blocked: true };
    }
    if ((view.sessions || []).some(canBabysit)) {
      return { next: ["Press ", { b: "Babysit" }, " on a session below to start."], command: "", after: [] };
    }
    if (!headless) {
      return { next: ["Start a Claude Code session, then press ", { b: "Babysit" }, " on it here."], command: "", after: [] };
    }
    var auto = !!(view.settings || {}).autoBabysit;
    return {
      next: ["Press ", { b: "New session" }, " above, or start a background session in a project folder:"],
      command: START_CMD,
      after: auto ? ["It is babysat as soon as it starts."] : ["A session started that way needs ", { b: "Babysit" }, " on it here."]
    };
  }

  /* fillParts writes a sentence of text and bold words into a node, and
     leaves the node alone when the sentence has not changed. */
  function fillParts(node, parts) {
    var key = JSON.stringify(parts);
    if (node.dataset.parts === key) { return; }
    node.dataset.parts = key;
    node.replaceChildren.apply(node, parts.map(function (part) {
      return typeof part === "string" ? document.createTextNode(part) : boldWord(part.b);
    }));
  }

  /* fillBabysatHero writes the mascot, the promise and the next step for
     the empty Babysat hero, none of it as markup: every part is text or an
     element built by hand. */
  function fillBabysatHero(view) {
    var hero = $("#watches-hero");
    var slot = el(hero, "mascot");
    if (!slot.firstChild) { slot.append(window.ccbArt.mascot("asleep", "")); }

    var headless = !!(view.env || {}).headless;
    setText(f(hero, "promise"), headless
      ? "A babysat session stays on your remote list. If it stops or the server reboots, it comes back in the background with Remote Control on."
      : "A babysat session comes back on its own. If its app crashes or closes, it carries on in the background, reachable from your other devices.");

    var steps = heroSteps(view);
    show(f(hero, "promise"), !steps.blocked);
    fillParts(f(hero, "next"), steps.next);
    show(el(hero, "startbox"), !!steps.command);
    setText(f(hero, "startcmd"), steps.command);
    show(f(hero, "after"), steps.after.length > 0);
    fillParts(f(hero, "after"), steps.after);
    /* The link to what to do, written in the page itself. */
    show(el(hero, "link"), !!steps.link);
  }

  /* boldWord returns a new <b> element holding the given text, for a
     sentence built by hand out of elements rather than markup. */
  function boldWord(text) {
    var b = document.createElement("b");
    b.textContent = text;
    return b;
  }

  function renderHeader(view) {
    var logo = $("#logo");
    if (!logo.firstChild) { logo.append(window.ccbArt.mascot("asleep", "CC Babysitter")); }
    window.ccbArt.setPose(logo.firstChild, poseOf(view.watches || []));

    /* The computer is kept awake while a session is babysat, which is a
       rule rather than a setting, so the header reports it. */
    var keep = view.keepAwake || {};
    var on = !!keep.held;
    $("#awake-held").classList.toggle("on", on);
    $("#awake").classList.toggle("on", on);
    setText($("#awake-text"), on ? "Computer awake: " + (keep.activeWatches || 0) + " babysat" : "Computer not kept awake");
    var env = view.env || {};
    setTitle($("#awake"), keep.supported === false ? "This system cannot hold the keep-awake request" :
      on && env.lidSleeps ? "The computer does not sleep while it is idle. Closing its lid still puts it to sleep." : "");

    /* The page names its machine, in the header and the tab, so a page
       for a laptop and one for a server cannot be mixed up. */
    var machine = machineLabel(env);
    setText($("#machine"), machine);
    show($("#machine"), machine !== "");
    document.title = machine ? machine + " - CC Babysitter" : "CC Babysitter";
  }

  /* machineLabel is the computer's name and its system, as in
     "build-box (Linux)", or nothing when the name is not known. */
  function machineLabel(env) {
    env = env || {};
    if (!env.hostname) { return ""; }
    var system = { darwin: "macOS", linux: "Linux", windows: "Windows" }[env.platform] || env.platform || "";
    return system ? env.hostname + " (" + system + ")" : env.hostname;
  }

  /* versionsLine lists what is installed: the Claude Code CLI always, with
     its version, and said to be missing when it is not there, then Desktop
     and the VS Code extension only when they are found. */
  function versionsLine(env) {
    env = env || {};
    var parts = ["Claude Code " + (env.cliVersion || (env.cliFound ? "found" : "not found"))];
    if (env.desktopInstalled) {
      parts.push("Desktop " + (env.desktopVersion || "installed") + (env.desktopRunning ? " running" : ""));
    }
    if (env.vscodeExtVersion) {
      parts.push("VS Code extension " + env.vscodeExtVersion);
    }
    return parts;
  }

  /* renderInfo is the one line under the header: versions, then totals.
     Under it, a second line says when the CLI is not logged in, which
     nothing else on the page could explain. */
  function renderInfo(view) {
    var env = view.env || {};
    var totals = view.totals || {};
    var parts = versionsLine(env).concat([
      (totals.sessions || 0) + " running",
      (totals.remoteControlled || 0) + " with Remote Control",
      (totals.babysat || 0) + " babysat",
      "CPU " + fmtPercent(totals.cpuPercent),
      fmtBytes(totals.rssBytes),
      "v" + (view.version || "")
    ]);
    setText($("#info"), parts.join(DOT));
    show($("#login-note"), env.cliLoggedIn === "no");
  }

  function fillStats(node, stats, tree) {
    stats = stats || {};
    tree = tree || {};
    setText(f(node, "cpu"), fmtPercent(tree.cpuPercent));
    setText(f(node, "mem"), fmtBytes(tree.rssBytes));
    setText(f(node, "uptime"), fmtDuration(tree.uptimeSeconds));
    setText(f(node, "turns"), stats.turns || 0);
    setText(f(node, "tokensIn"), fmtTokens(stats.inputTokens));
    setText(f(node, "tokensOut"), fmtTokens(stats.outputTokens));
    setText(f(node, "cache"), fmtTokens((stats.cacheReadTokens || 0) + (stats.cacheWriteTokens || 0)));
    setTitle(f(node, "cache"), "read " + fmtTokens(stats.cacheReadTokens) + DOT + "write " + fmtTokens(stats.cacheWriteTokens));
    /* A session that has not answered yet has no model, and then the
       stat is left out rather than shown empty. */
    setText(f(node, "model"), stats.model || "");
    show(f(node, "model").parentNode, !!stats.model);
  }

  /* stuckOnTrust reports whether a babysat session is stuck because Claude
     Code does not trust its folder. Its card offers Allow rescue first,
     before Try again: once the folder is trusted, the session comes back
     by itself. */
  function stuckOnTrust(w) {
    return w.state === "stuck" && (w.pauseReason || "").indexOf("Claude Code does not trust this folder") === 0;
  }

  /* allowRescue reports whether a card offers Allow rescue: its session is
     stuck on the trust, or its warning says it would be if its app
     closed. */
  function allowRescue(w) {
    return stuckOnTrust(w) || (w.fallbackWarning || "").indexOf("Won't come back if its app closes. Claude Code needs") === 0;
  }

  /* stateLines is what a card says about where its session is, in words. */
  function stateLines(w) {
    if (w.state === "starting") {
      /* Just after start, apps that restore their own sessions go first,
         and the card says so rather than looking stuck. */
      if (state.view && state.view.graceUntil) { return ["Waiting for apps to restore their sessions first"]; }
      return ["Starting in the background"];
    }
    if (w.state === "handedback") {
      return [(HANDED_BACK[w.handedBackTo] || "Handed back to its app"), "Babysat again once it runs there. Until then it is not brought back."];
    }
    if (w.state === "stuck") { return ["Stuck: " + (w.pauseReason || "three starts failed in five minutes")]; }
    /* A session frozen in an app is left there, and the card says so. */
    if (w.notResponding) { return ["Not responding in " + phrase(w.host || w.originHost) + ": busy waiting on the model for 20 minutes"]; }
    return ["Watching in " + phrase(w.host || w.originHost)];
  }

  function fillWatch(node, w, fresh) {
    ["watching", "background", "starting", "stuck", "handedback"].forEach(function (s) {
      node.classList.toggle("s-" + s, w.state === s);
    });
    /* An In background card tells what happened while the person was
       away, in place of where the session is, and stacks its ways on. */
    var rescued = w.state === "background";
    node.classList.toggle("rescued", rescued);

    var slot = el(node, "mascot");
    var pose = POSE[w.state] || "calm";
    if (!slot.firstChild) { slot.append(window.ccbArt.mascot(pose, "")); }
    window.ccbArt.setPose(slot.firstChild, pose);
    /* A watch that starts while the page is open plays the hop once; the
       ones already there when the page loads do not. */
    if (fresh && !state.firstRender) { window.ccbArt.hop(slot.firstChild); }

    hostMark(el(node, "host"), w.host || w.originHost, "", true);
    show(el(node, "host"), !rescued);
    setText(f(node, "name"), w.name || w.shortId);
    setTitle(f(node, "name"), nameTip(w.alsoCalled, w.sessionId));
    /* Remote Control is a fact about a running session, so it is only
       shown while the session runs somewhere. */
    var live = w.live || [];
    var rc = f(node, "rc");
    show(rc, live.length > 0);
    setText(rc, w.remoteControl ? "Remote Control on" : "Remote Control off");
    rc.classList.toggle("on", !!w.remoteControl);
    var multi = f(node, "multi");
    show(multi, live.length > 1);
    if (live.length > 1) { setText(multi, "open in " + live.length + " apps"); }
    fillPath(f(node, "cwd"), w.cwd);

    var lines = rescued ? [] : stateLines(w);
    show(f(node, "state"), lines.length > 0);
    setText(f(node, "state"), lines[0] || "");
    setTitle(f(node, "state"), w.state === "stuck" ? lines[0] : "");
    show(f(node, "state2"), lines.length > 1);
    setText(f(node, "state2"), lines[1] || "");
    fillRescue(node, w, rescued);

    show(f(node, "warning"), !!w.fallbackWarning);
    setText(f(node, "warning"), w.fallbackWarning || "");
    show(el(node, "warnhelp"), !!w.fallbackWarning);
    /* A Stuck, Handed back or Not responding line links to its entry. */
    var stateHelp = w.state === "stuck" ? (allowRescue(w) ? "wont-come-back" : "stuck") : w.state === "handedback" ? "handed-back" : w.notResponding && !rescued ? "not-responding" : "";
    /* The warning below links there already. */
    if (stateHelp === "wont-come-back" && w.fallbackWarning) { stateHelp = ""; }
    if (stateHelp) { el(node, "statehelp").hash = stateHelp; }
    show(el(node, "statehelp"), !!stateHelp);
    /* A watched session shows how to switch Remote Control on; a
       background copy shows it only once Remote Control did not come up,
       after one restart or when none could be tried. */
    var hint = w.state === "watching" && !w.remoteControl ? (w.rcHint || rcHintFor(w.host, w.shortId)) :
      w.rcGaveUp ? w.rcHint : "";
    show(f(node, "rchint"), !!hint);
    setText(f(node, "rchint"), hint);
    show(el(node, "rchelp"), !!hint);

    /* An In background card shows the Attach row only when copying that
       command is its main way, so the command can be read before it is
       copied; fillWaysOn decides. */
    show(el(node, "attachbox"), !!w.attachCmd && !rescued);
    setText(f(node, "attach"), w.attachCmd || "");
    show(el(node, "sshbox"), !!w.sshAttachCmd);
    setText(f(node, "sshattach"), w.sshAttachCmd || "");

    /* One that went back to a terminal can be carried on in any other. */
    show(el(node, "resumebox"), w.state === "handedback" && w.handedBackTo === "terminal" && !!w.resumeCmd);
    setText(f(node, "resumecmd"), w.resumeCmd || "");

    fillStats(node, w.stats, w.tree);
    fillWaysOn(node, w, rescued);
    /* Open in Terminal leaves the copy running where it is, so the card
       would look unchanged; it says a terminal is attached instead. */
    show(f(node, "attachednote"), rescued && !!w.attached);

    show(node.querySelector('[data-act="unbabysit"]'), !!w.canUnbabysit && w.state !== "stuck");
    show(node.querySelector('[data-act="stop"]'), !!w.canStop && !rescued);
    show(node.querySelector('[data-act="trust"]'), allowRescue(w));
    /* Try again stays on every stuck card, as ccbabysitter retry does; on
       one stuck on the trust, Allow rescue is the main button. */
    show(node.querySelector('[data-act="resume"]'), w.state === "stuck");
    node.querySelector('[data-act="resume"]').classList.toggle("primary", !stuckOnTrust(w));
    show(node.querySelector('[data-act="forget"]'), !!w.canUnbabysit && w.state === "stuck");
    markBusy(node, w.sessionId);
  }

  /* fillRescue writes the panel an In background card shows: why it went
     to the background and when, or what closed when that is not known,
     that the session kept going, and how long it has been in the
     background. The page renders on every view the stream brings, which
     keeps the time current without a timer of its own. */
  function fillRescue(node, w, rescued) {
    show(el(node, "rescue"), rescued);
    if (!rescued) { return; }
    var now = new Date();
    var when = closedWhen(w.backgroundSince, now);
    var down = wentDown(w.backgroundCause, when) ||
      (ORIGIN_PHRASE[w.originHost] || "Its app") + " closed" + (when ? " " + when : "");
    setText(f(node, "rescue"), down + ". " +
      (w.name || w.shortId) + (w.remoteControl ? " kept running and stayed reachable from your other devices." : " kept running in the background."));
    /* The CLI runs one copy of a session at a time, so Desktop cannot open
       a session its background copy holds and calls it crashed. */
    var crash = w.originHost === "desktop";
    show(f(node, "crashnote"), crash);
    setText(f(node, "crashnote"), crash ? 'Desktop shows it as "Claude Code crashed" until you press Back to Desktop, then Try again there.' : "");
    chip(el(node, "from"), w.originHost, "from");
    chip(el(node, "to"), "background", "to");
    var since = stayFor(w.backgroundSince, now);
    show(f(node, "since"), !!since);
    setText(f(node, "since"), since);
  }

  /* waysOn is what an In background card offers, from the kind of app the
     session came from and the ways that can work here: the action of its
     main button, and which items its menu shows. A session from Desktop or
     VS Code leads back to that app. One from a terminal, or any other app,
     leads with attaching to the copy where it runs, which loses nothing:
     in the terminal CC Babysitter can open, or else as a command to copy.
     Going back to a terminal, where one can be opened, and ending the copy
     are then in the menu, and ending it is the main way when neither attach
     can work. */
  function waysOn(kind, can) {
    var main = "back";
    if (kind === "terminal" && can.terminal) {
      main = "open-terminal";
    } else if (kind === "terminal" && can.copy) {
      main = "copy-attach";
    }
    return {
      main: main,
      remote: !!can.remote,
      terminal: !!can.terminal && main !== "open-terminal",
      copy: !!can.copy && main !== "copy-attach",
      backterminal: kind === "terminal" && !!can.open,
      endcopy: kind === "terminal" && main !== "back"
    };
  }

  /* fillWaysOn fills the way on of an In background card: one split button
     for its main way and a menu with the others, each shown only where it
     can work. */
  function fillWaysOn(node, w, rescued) {
    var view = state.view || {};
    var env = view.env || {};
    var kind = backOf(w.originHost);
    el(node, "acts").classList.toggle("stack", rescued);
    show(el(node, "way"), rescued && !!w.canStop);

    var remote = el(node, "remote");
    var url = rescued && REMOTE_URL.test(w.remoteUrl || "") ? w.remoteUrl : "";
    if (url && remote.getAttribute("href") !== url) { remote.setAttribute("href", url); }
    if (!url && remote.hasAttribute("href")) { remote.removeAttribute("href"); }

    /* The engine names what really opens here, and names nothing where
       nothing can be opened. */
    var terminal = !!w.attachCmd && rescued && !env.headless && !!view.terminalLabel;
    var copy = rescued && !!w.attachCmd;
    var ways = waysOn(kind, { remote: !!url, terminal: terminal, copy: copy, open: terminal });
    var main = el(node, "main");
    main.dataset.act = ways.main;
    setText(main, ways.main === "open-terminal" ? view.terminalLabel : ways.main === "copy-attach" ? "Copy attach command" : BACK[kind].label);
    setTitle(main, ways.main === "open-terminal" ? "Keeps it running in the background" : ways.main === "copy-attach" ? w.attachCmd : "");
    show(remote, ways.remote);
    show(el(node, "terminal"), ways.terminal);
    setText(f(node, "terminal"), view.terminalLabel || "");
    show(el(node, "copyattach"), ways.copy);
    setText(f(node, "attachcmd"), w.attachCmd || "");
    show(el(node, "backterminal"), ways.backterminal);
    setText(f(node, "backterminal"), backLabel("open"));
    show(el(node, "endcopy"), ways.endcopy);
    if (rescued) { show(el(node, "attachbox"), ways.main === "copy-attach"); }

    var more = ways.remote || ways.terminal || ways.copy || ways.backterminal || ways.endcopy;
    var arrow = node.querySelector('[data-act="ways"]');
    var menu = el(node, "ways");
    menu.id = "ways-" + w.sessionId;
    arrow.setAttribute("aria-controls", menu.id);
    show(arrow, more);
    node.querySelector(".wayon .split").classList.toggle("alone", !more);
    if (state.openWays && node.contains(state.openWays) && (!rescued || !more)) { closeWays(false); }
  }

  /* ---------- the ways menu ---------- */

  /* menuStep is where focus goes in an open menu of count items from the
     item at index, for key: the next or the previous item, round the ends,
     the first or the last, or -1 to close the menu. Any other key leaves
     it where it is. */
  function menuStep(key, index, count) {
    switch (key) {
      case "ArrowDown": return (index + 1) % count;
      case "ArrowUp": return (index - 1 + count) % count;
      case "Home": return 0;
      case "End": return count - 1;
      case "Escape": case "Tab": return -1;
    }
    return index;
  }

  /* MENU_MOVES are the keys that move focus in an open menu. */
  var MENU_MOVES = { ArrowDown: true, ArrowUp: true, Home: true, End: true };

  /* menuItems are the items a menu shows. */
  function menuItems(menu) {
    return $$('[role="menuitem"]', menu).filter(function (item) { return !item.hidden; });
  }

  /* openWays opens the ways menu of the arrow button, with focus on its
     first item, or its last when last is set. */
  function openWays(button, last) {
    closeWays(false);
    var menu = el(button.closest(".wayon"), "ways");
    var items = menuItems(menu);
    if (!items.length) { return; }
    show(menu, true);
    button.setAttribute("aria-expanded", "true");
    state.openWays = button;
    items[last ? items.length - 1 : 0].focus();
  }

  /* closeWays closes the open ways menu, if any, and gives focus back to
     its button when refocus is set. */
  function closeWays(refocus) {
    var button = state.openWays;
    if (!button) { return; }
    state.openWays = null;
    button.setAttribute("aria-expanded", "false");
    var wayon = button.closest(".wayon");
    if (wayon) { show(el(wayon, "ways"), false); }
    if (refocus && document.contains(button)) { button.focus(); }
  }

  function toggleWays(button) {
    if (state.openWays === button) { closeWays(true); } else { openWays(button, false); }
  }

  /* onWaysFocusOut closes the open menu once focus has left it and its
     arrow, by Tab or any other way. */
  function onWaysFocusOut(event) {
    var button = state.openWays;
    if (!button) { return; }
    var wayon = button.closest(".wayon");
    if (!wayon || !el(wayon, "ways").contains(event.target)) { return; }
    if (event.relatedTarget && wayon.contains(event.relatedTarget)) { return; }
    closeWays(false);
  }

  /* closeWaysOnClick closes the open menu on a click anywhere but its own
     arrow button, which toggles it. A choice in it closes it too, and
     gives focus back to the arrow button. */
  function closeWaysOnClick(event) {
    var button = state.openWays;
    if (!button || button.contains(event.target)) { return; }
    var wayon = button.closest(".wayon");
    closeWays(!!wayon && el(wayon, "ways").contains(event.target));
  }

  /* onWaysKey opens a ways menu from its arrow button with the up and down
     arrows, and moves through an open one, as menuStep says. */
  function onWaysKey(event) {
    var button = event.target.closest('[data-act="ways"]');
    if (button && (event.key === "ArrowDown" || event.key === "ArrowUp")) {
      event.preventDefault();
      openWays(button, event.key === "ArrowUp");
      return;
    }
    var menu = event.target.closest('[role="menu"]');
    if (!menu || !state.openWays) { return; }
    var items = menuItems(menu);
    var at = items.indexOf(event.target.closest('[role="menuitem"]'));
    /* Tab moves focus on as it always does, and the menu closes once focus
       has left it. */
    if (event.key === "Tab") { return; }
    var next = menuStep(event.key, at, items.length);
    if (next === -1) {
      /* Escape: the page's own Escape, which closes a dialog or the
         drawer, is not for this key. */
      event.preventDefault();
      event.stopPropagation();
      closeWays(true);
      return;
    }
    /* A key that moves focus never scrolls the page, even where focus has
       nowhere to go. */
    if (!MENU_MOVES[event.key]) { return; }
    event.preventDefault();
    if (next !== at) { items[next].focus(); }
  }

  function fillSession(node, s) {
    hostMark(el(node, "host"), s.host, s.entrypoint, true);
    setText(f(node, "name"), s.name || s.shortId);
    setTitle(f(node, "name"), nameTip(s.alsoCalled, s.id));
    var live = s.live || [];
    var multi = f(node, "multi");
    show(multi, live.length > 1);
    setText(multi, live.length > 1 ? "open in " + live.length + " apps" : "");
    show(f(node, "sched"), !!s.scheduledTask);
    fillPath(f(node, "cwd"), s.cwd);
    var dot = f(node, "rcdot");
    dot.classList.toggle("on", !!s.remoteControl);
    setTitle(dot, s.remoteControl ? "Remote Control on" : "Remote Control off");
    setText(f(node, "status"), STATUS_WORDS[String(s.status || "").toLowerCase()] || "");
    /* The row's buttons show while one of them is wanted, so a run in its
       own app gets no empty row. */
    show(el(node, "acts"), !!s.actionable && (canBabysit(s) || !!s.canStop || !!s.attachCmd || !!s.sshAttachCmd));
    show(node.querySelector('[data-act="babysit"]'), canBabysit(s));
    show(node.querySelector('[data-act="stop"]'), !!s.canStop);
    var attach = node.querySelector('[data-act="copy-attach"]');
    show(attach, !!s.attachCmd);
    setTitle(attach, s.attachCmd || "");
    var ssh = node.querySelector('[data-act="copy-ssh"]');
    show(ssh, !!s.sshAttachCmd);
    setTitle(ssh, s.sshAttachCmd || "");
    markBusy(node, s.id);
  }

  /* handedBackCount counts the conversations handed back to their app. */
  function handedBackCount(list) {
    var n = 0;
    for (var i = 0; i < list.length; i++) {
      if (HANDED_BACK[list[i].handedBackTo]) { n++; }
    }
    return n;
  }

  function fillPast(node, p) {
    setText(f(node, "name"), p.name || p.shortId);
    setTitle(f(node, "name"), p.id);
    var handed = HANDED_BACK[p.handedBackTo] || "";
    show(f(node, "handed"), !!handed);
    setText(f(node, "handed"), handed);
    fillPath(f(node, "cwd"), p.cwd);
    node.dataset.when = p.lastActivity || "";
    setText(f(node, "when"), fmtAgo(p.lastActivity));
    var cmd = pastCommand(p);
    setText(f(node, "cmd"), cmd);
    setTitle(f(node, "cmd"), cmd);
    show(el(node, "sshbox"), !!p.sshAttachCmd);
    setText(f(node, "sshattach"), p.sshAttachCmd || "");
    setTitle(f(node, "sshattach"), p.sshAttachCmd || "");
  }

  /* pastCommand is the command a Not running row offers: the attach
     command of a background session CC Babysitter stopped, which starts it
     again as it was, and the resume command for any other. */
  function pastCommand(p) { return p.attachCmd || p.resumeCmd || ""; }

  function tickTimes() {
    $$("#past [data-when], #past-scheduled [data-when]").forEach(function (node) { setText(f(node, "when"), fmtAgo(node.dataset.when)); });
    window.setTimeout(tickTimes, 30000);
  }

  /* ---------- theme ---------- */

  /* theme.js turns the setting into the palette that is painted, and
     remembers it for the next load. */
  function applyTheme(theme) {
    window.ccbTheme.apply(theme);
  }

  /* ---------- dialogs ---------- */

  /* The cancel button is focused by hand rather than left to autofocus,
     which a browser honours only the first time a dialog is opened. The
     way out of a dialog has to be the thing under the fingers every
     single time, not just once. */
  function openDialog(dialog) {
    if (!dialog.open) { dialog.showModal(); }
    var cancel = dialog.querySelector('[data-act="cancel"]');
    if (cancel) { cancel.focus(); }
  }

  function closeDialog(dialog) {
    if (dialog.open) { dialog.close(); }
  }

  /* ---------- new session ---------- */

  /* startStepFor is where the New session dialog goes after the engine
     answered with status and body: done, the trust question when Claude
     Code does not trust the folder yet, or back to the folder with the
     reason. */
  function startStepFor(status, body) {
    if (body && body.ok) { return "done"; }
    if (body && body.needsTrust) { return "trust"; }
    return "path";
  }

  /* postJSON sends payload and resolves with the status and the body,
     refusals included, so the caller can read why. */
  function postJSON(url, payload) {
    return call(url, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload || {})
    }).then(function (res) {
      return res.json().catch(function () { return null; }).then(function (body) {
        return { status: res.status, body: body };
      });
    }, function () {
      return { status: 0, body: null };
    });
  }

  /* startAnswerFits reports whether the answer to request seq still
     belongs in the dialog: it is the latest request and the dialog is
     open. */
  function startAnswerFits(seq, latest, open) {
    return seq === latest && open;
  }

  /* LOGIN_FIRST is what New session says while Claude Code is not logged
     in, before a folder is typed: a session could not start. */
  var LOGIN_FIRST = "Claude Code is not logged in on this machine, so a session could not start. Run claude auth login here first.";

  function openStart() {
    var go = $('[data-act="go"]', $("#dlg-start"));
    var loggedOut = ((state.view || {}).env || {}).cliLoggedIn === "no";
    state.startSeq++;
    go.classList.remove("busy");
    go.disabled = loggedOut;
    $("#start-path").disabled = loggedOut;
    showStartStep("path", loggedOut ? LOGIN_FIRST : "");
    openDialog($("#dlg-start"));
    if (loggedOut) {
      $('[data-act="cancel"]', $("#dlg-start")).focus();
    } else {
      $("#start-path").focus();
    }
  }

  /* clearSearch empties the search, so every list shows again. */
  function clearSearch() {
    $("#search").value = "";
    state.search = "";
    render();
    $("#search").focus();
  }

  /* showStartStep shows the folder field, with message as the reason it
     was refused, or Claude Code's trust question in message. */
  function showStartStep(step, message) {
    var dialog = $("#dlg-start");
    state.startStep = step;
    show(el(dialog, "start-path"), step === "path");
    /* The text is cleared first, so the same refusal twice is still
       announced. */
    setText(f(dialog, "starterr"), "");
    setText(f(dialog, "trustq"), "");
    show(f(dialog, "starterr"), step === "path" && !!message);
    setText(f(dialog, "starterr"), step === "path" ? message : "");
    show(f(dialog, "trustq"), step === "trust");
    setText(f(dialog, "trustq"), step === "trust" ? message : "");
    setText($('[data-act="go"]', dialog), step === "trust" ? "Trust and start" : "Start");
  }

  /* doStart asks the engine to start a session in the folder typed in,
     trusting it first only on the trust step, where the person has read
     the question about that folder and pressed Trust and start. */
  function doStart() {
    var dialog = $("#dlg-start");
    var go = $('[data-act="go"]', dialog);
    if (go.disabled) { return; }
    var trust = state.startStep === "trust";
    var path = trust ? state.startPath : $("#start-path").value.trim();
    var seq = ++state.startSeq;
    go.classList.add("busy");
    go.disabled = true;
    $("#start-path").disabled = true;
    postJSON("/api/start", { path: path, trust: trust }).then(function (r) {
      var step = startStepFor(r.status, r.body);
      var message = r.body && r.body.message ? r.body.message : (r.status ? statusMessage(r.status) : notAnswered(state.view));
      if (!startAnswerFits(seq, state.startSeq, dialog.open)) {
        /* A session that started is still news, wherever the dialog is. */
        if (step === "done") { toast(message, false); }
        return;
      }
      go.classList.remove("busy");
      go.disabled = false;
      $("#start-path").disabled = false;
      if (step === "done") {
        closeDialog(dialog);
        toast(message, false);
        return;
      }
      if (step === "trust") { state.startPath = path; }
      showStartStep(step, message);
      if (step === "path") { $("#start-path").focus(); } else { f(dialog, "trustq").focus(); }
    });
  }

  function openBabysit(id) {
    state.dialog.id = id;
    $("#babysit-login").checked = false;
    if (fillBabysitDialog()) { openDialog($("#dlg-babysit")); }
  }

  /* offerStartAtLogin says whether the babysit dialog offers to switch
     start at login on: only while it is off, where it is supported, and
     never on a server, where the systemd unit does that job. */
  function offerStartAtLogin() {
    var view = state.view || {};
    var env = view.env || {};
    var settings = view.settings || {};
    return !env.headless && !settings.autostart && view.autostartSupported !== false;
  }

  /* babysitPromise is the dialog's first line. A server is not kept awake
     by babysitting, and what closes there is the terminal or the SSH
     connection it runs over. A background session has no app to close and
     gets a promise of its own. */
  function babysitPromise(s, headless, lidSleeps) {
    var promise;
    if (s.host === "background") {
      promise = "If this session stops, it is started again in the background with Remote Control.";
    } else if (headless) {
      promise = "If the terminal or your SSH connection closes, this session continues in the background with Remote Control.";
    } else {
      promise = "If " + (HOST_APP[s.host] || "its app") + " closes, this session continues in the background with Remote Control.";
    }
    return headless ? promise : (lidSleeps ? "Keeps the computer awake while its lid is open. " : "Keeps the computer awake. ") + promise;
  }

  /* rcMissing says what Remote Control being off means right now, and what
     to do about it, in the words of the app the session is in. */
  function rcMissing(s) {
    if (s.remoteControl) { return ""; }
    return "Remote Control is off, so your other devices can't reach it yet: " + asClause(rcHintFor(s.host, s.shortId)) + ".";
  }

  /* The babysit dialog is at most three lines: the promise, what to do
     about Remote Control when it is off, and why a background copy would
     not start here when that is known. */
  function fillBabysitDialog() {
    var dialog = $("#dlg-babysit");
    var s = sessionById(state.dialog.id);
    if (!s) {
      if (dialog.open) { closeDialog(dialog); }
      return false;
    }
    var env = (state.view && state.view.env) || {};
    setText(f(dialog, "name"), s.name || s.shortId);
    setText(f(dialog, "promise"), babysitPromise(s, !!env.headless, !!env.lidSleeps));
    var rcLine = rcMissing(s);
    show(f(dialog, "rc"), !!rcLine);
    setText(f(dialog, "rc"), rcLine);
    show(f(dialog, "fallback"), !!s.fallbackWarning);
    setText(f(dialog, "fallback"), s.fallbackWarning || "");
    /* Under the lines, on a machine with a display, what makes the promise
       survive a restart. A server runs as a service already. */
    show(el(dialog, "login"), offerStartAtLogin());
    return true;
  }

  function doBabysit() {
    var id = state.dialog.id;
    if (!sessionById(id)) { return; }
    var startAtLogin = offerStartAtLogin() && $("#babysit-login").checked;
    closeDialog($("#dlg-babysit"));
    run(id, "babysit", function () {
      return send("POST", "/api/sessions/" + id + "/babysit", { startAtLogin: startAtLogin });
    });
  }

  function openStop(id) {
    state.dialog.id = id;
    if (fillStopDialog()) { openDialog($("#dlg-stop")); }
  }

  function fillStopDialog() {
    var dialog = $("#dlg-stop");
    var subject = watchById(state.dialog.id) || sessionById(state.dialog.id);
    if (!subject || !subject.canStop) {
      if (dialog.open) { closeDialog(dialog); }
      return false;
    }
    setText(f(dialog, "name"), subject.name || subject.shortId);
    return true;
  }

  function doStop() {
    var id = state.dialog.id;
    closeDialog($("#dlg-stop"));
    run(id, "stop", function () {
      return send("POST", "/api/sessions/" + id + "/stop", {});
    });
  }

  /* doQuit says how to start CC Babysitter again from the moment the
     person confirms, not only once the answer arrives: the answer can be
     cut off by the shutdown it starts, and the pill must not fall back to
     Reconnecting or Not running meanwhile. */
  function doQuit() {
    closeDialog($("#dlg-quit"));
    closeDrawer();
    quitHere = true;
    show($("#reconnect"), true);
    reconnectSays(QUIT_SAYS, false);
    send("POST", "/api/quit", {});
  }

  function openBack(id, open) {
    state.dialog.id = id;
    state.dialog.open = !!open;
    if (fillBackDialog()) { openDialog($("#dlg-back")); }
  }

  /* backKind is the way back the dialog asks about: the app the session
     came from, or a terminal that opens, when that was chosen. */
  function backKind(w) {
    var kind = backOf(w.originHost);
    return kind === "terminal" && state.dialog.open ? "open" : kind;
  }

  /* The back dialog comes in one of four versions, one for each way back,
     and closes itself once the card it was opened from
     is no longer In background. */
  function fillBackDialog() {
    var dialog = $("#dlg-back");
    var w = watchById(state.dialog.id);
    if (!w || w.state !== "background" || !w.canStop) {
      if (dialog.open) { closeDialog(dialog); }
      return false;
    }
    var kind = backKind(w);
    setText(f(dialog, "title"), backLabel(kind));
    show(el(dialog, "back-stays"), !!BACK[kind].stays);
    ["desktop", "vscode", "open", "terminal"].forEach(function (k) { show(el(dialog, "back-" + k), k === kind); });
    $$('[data-f="name"]', dialog).forEach(function (node) { setText(node, w.name || w.shortId); });
    setText(f(dialog, "resume"), w.resumeCmd || "");
    setText($('[data-act="go"]', dialog), backLabel(kind));
    return true;
  }

  /* doBack hands the session back, which the engine answers with what to do
     next, or ends its background copy and babysitting the way Stop does. */
  function doBack() {
    var id = state.dialog.id;
    var w = watchById(id);
    closeDialog($("#dlg-back"));
    if (!w) { return; }
    var kind = backKind(w);
    run(id, kind === "open" ? "back-terminal" : "back", function () {
      return BACK[kind].stays ? send("POST", "/api/sessions/" + id + "/back", {}) :
        send("POST", "/api/sessions/" + id + "/stop", {}, BACK[kind].done);
    });
  }

  /* ---------- activity panel ---------- */

  /* The panel sits beside the sessions on a wide screen and along the
     bottom on a narrow one, and never on top of them. Whether it is open
     is remembered in this browser only. */
  function setActivity(open) {
    show($("#activity"), open);
    $("#layout").classList.toggle("with-activity", open);
    $("#toggle-activity").setAttribute("aria-pressed", open ? "true" : "false");
    try { window.localStorage.setItem("ccb.activity", open ? "open" : "closed"); } catch (err) { /* storage is optional */ }
  }

  function activityWasOpen() {
    try { return window.localStorage.getItem("ccb.activity") === "open"; } catch (err) { return false; }
  }

  function activityMatches(entry) {
    return !state.filter || entry.session === state.filter;
  }

  /* The entry in the docs' troubleshooting page for each reason an
     automatic Activity line can give, by how the reason begins. The page's
     address is in the links in index.html; only the entry is set here. */
  var REASON_HELP = [
    ["Claude Code does not trust this folder", "could-not-bring-back"],
    ["its folder is trusted now", "could-not-bring-back"],
    ["its session runs again", "could-not-bring-back"],
    ["resume forked a copy", "could-not-bring-back"],
    ["three failed resumes", "stuck"],
    ["it froze three times", "stuck"],
    ["no saved conversation", "nothing-to-bring-back"],
    ["saved conversation gone", "nothing-to-bring-back"],
    ["a saved conversation is there now", "nothing-to-bring-back"],
    ["the session is running again", "nothing-to-bring-back"],
    ["archived in Claude Desktop", "archived-in-desktop"],
    ["deleted in Claude Desktop", "archived-in-desktop"],
    ["quit in its terminal", "quit-in-terminal"],
    ["server auto-babysit", "adopted"],
    ["session found running elsewhere", "found-elsewhere"],
    ["session open in", "found-elsewhere"],
    ["more than one background copy", "extra-copies"],
    ["the background job runs another conversation", "job-moved-on"],
    ["Remote Control did not come up", "remote-control-off"],
    ["not responding: busy", "not-responding"]
  ];

  /* helpFor is the troubleshooting entry for an Activity entry: by its
     reason; else, for any other automatic line with a reason, which gives
     why a session went down, the entry on sessions brought back when it was
     and the one on sessions that could not be when it was not; else none. */
  function helpFor(entry) {
    var reason = entry.reason || "";
    for (var i = 0; i < REASON_HELP.length; i++) {
      if (reason.indexOf(REASON_HELP[i][0]) === 0) { return REASON_HELP[i][1]; }
    }
    if (!entry.automatic || !reason) { return ""; }
    /* A line brought in from an older log keeps its session in front of
       the message. */
    return /(^|: )resumed as background /.test(entry.message || "") ? "brought-back" : "could-not-bring-back";
  }

  function makeActivityNode(entry) {
    var node = clone("#tpl-activity");
    var when = whenOf(entry.time);
    var time = $(".t", node);
    setText(time, when ? clockOf(when, true) : "");
    if (when) { setTitle(time, when.toString()); }
    var session = $(".sess", node);
    setText(session, entry.session || "");
    show(session, !!entry.session);
    show($(".chip", node), !!entry.automatic);
    var message = $(".msg", node);
    setText(message, entry.message || "");
    message.classList.toggle("err", entry.level === "ERROR");
    var why = $(".why", node);
    setText(why, entry.reason ? "Reason: " + entry.reason : "");
    show(why, !!entry.reason);
    var help = helpFor(entry);
    var link = $(".whylink", node);
    if (help) { link.hash = help; }
    show(link, !!help);
    return node;
  }

  function renderActivity() {
    var list = $("#activity-list");
    var body = list.parentElement;
    var top = body.scrollTop;
    list.replaceChildren();
    var shown = 0;
    for (var i = 0; i < state.activity.length; i++) {
      if (activityMatches(state.activity[i])) {
        list.append(makeActivityNode(state.activity[i]));
        shown++;
      }
    }
    show($("#activity-empty"), shown === 0);
    body.scrollTop = top;
    renderActivityFilter();
  }

  function renderActivityFilter() {
    var select = $("#activity-filter");
    var names = [];
    var seen = {};
    for (var i = 0; i < state.activity.length; i++) {
      var name = state.activity[i].session;
      if (name && !seen[name]) { seen[name] = true; names.push(name); }
    }
    names.sort();
    if (select.dataset.names === names.join("\n")) { return; }
    select.dataset.names = names.join("\n");
    var current = state.filter;
    select.replaceChildren();
    var all = document.createElement("option");
    all.value = "";
    all.textContent = "All sessions";
    select.append(all);
    names.forEach(function (name) {
      var option = document.createElement("option");
      option.value = name;
      option.textContent = name;
      select.append(option);
    });
    select.value = names.indexOf(current) >= 0 ? current : "";
    state.filter = select.value;
  }

  /* activityKey identifies one entry well enough to spot the same one
     arriving twice: once down the stream and once in the history the page
     asks for when it starts. The parts are joined with a newline, which
     none of them can contain on its own. */
  function activityKey(entry) {
    return [entry.time || "", entry.session || "", entry.message || ""].join("\n");
  }

  /* mergeActivity folds the history into whatever the stream has already
     delivered. The stream is connected first, so an entry written while
     the history was being fetched arrives on both paths; dropping the
     duplicate is what keeps it from being shown twice, and merging rather
     than replacing is what keeps it from being lost. */
  function mergeActivity(entries) {
    var seen = {};
    var merged = [];
    function take(list) {
      for (var i = 0; i < list.length; i++) {
        var key = activityKey(list[i]);
        if (seen[key]) { continue; }
        seen[key] = true;
        merged.push(list[i]);
      }
    }
    take(state.activity);
    take(entries || []);
    merged.sort(function (a, b) {
      return (Date.parse(b.time) || 0) - (Date.parse(a.time) || 0);
    });
    state.activity = merged.slice(0, 400);
    renderActivity();
  }

  function addActivity(entry) {
    state.activity.unshift(entry);
    while (state.activity.length > 400) { state.activity.pop(); }
    if (!activityMatches(entry)) { renderActivityFilter(); return; }
    var list = $("#activity-list");
    list.insertBefore(makeActivityNode(entry), list.firstChild);
    while (list.children.length > 400) { list.lastElementChild.remove(); }
    show($("#activity-empty"), false);
    renderActivityFilter();
  }

  /* ---------- drawers ---------- */

  /* openDrawer opens the drawer by its name, settings or about, with focus
     on its first control. One is open at a time: opening the other swaps
     them, and focus still goes back to what had it before the first. */
  function openDrawer(name) {
    if (state.drawer === name) { return; }
    if (state.drawer) {
      $("#drawer-" + state.drawer).hidden = true;
      setExpanded(state.drawer, false);
    } else {
      state.returnFocus = document.activeElement;
    }
    state.drawer = name;
    setExpanded(name, true);
    $("#scrim").hidden = false;
    var node = $("#drawer-" + name);
    node.hidden = false;
    var first = node.querySelector("button, select, input, a");
    if (first) { first.focus(); }
  }

  /* setExpanded tells the header button that opens a drawer whether that
     drawer is open. */
  function setExpanded(name, open) {
    var button = $("#open-" + name);
    if (button) { button.setAttribute("aria-expanded", open ? "true" : "false"); }
  }

  function closeDrawer() {
    if (!state.drawer) { return; }
    $("#drawer-" + state.drawer).hidden = true;
    setExpanded(state.drawer, false);
    state.drawer = null;
    $("#scrim").hidden = true;
    if (state.returnFocus && state.returnFocus.focus) { state.returnFocus.focus(); }
  }

  /* ---------- about drawer ---------- */

  var SYSTEM_NAMES = { darwin: "macOS", windows: "Windows", linux: "Linux" };

  /* versionReport is the About panel's version details, as plain text to
     copy into a bug report: CC Babysitter's version, the system, and the
     versions of Claude Code it found. It carries no address and no key. */
  function versionReport(view) {
    var env = view.env || {};
    var system = SYSTEM_NAMES[env.platform] || env.platform || "unknown";
    if (env.arch) { system += ", " + env.arch; }
    if (env.headless) { system += ", no display"; }
    var lines = [
      "CC Babysitter " + (view.version || "unknown"),
      "System: " + system,
      "Claude Code CLI: " + (env.cliVersion || (env.cliFound ? "found" : "not found"))
    ];
    if (env.desktopInstalled) { lines.push("Claude Desktop: " + (env.desktopVersion || "installed")); }
    if (env.vscodeExtVersion) { lines.push("VS Code extension: " + env.vscodeExtVersion); }
    return lines.join("\n");
  }

  /* updateCommand is, of the install commands the page carries, the one
     for the system: run again, it updates to the latest release. */
  function updateCommand(platform, commands) {
    return platform === "windows" ? commands.windows : commands.unix;
  }

  /* updateCommands are the install commands, which the page itself carries,
     so this script names no address of its own. */
  function updateCommands() {
    return f($("#drawer-about"), "about-update").dataset;
  }

  /* fillAbout writes the About panel from the view, on every render, so it
     stays current while it is open. */
  function fillAbout(view) {
    var drawer = $("#drawer-about");
    setText(f(drawer, "about-version"), versionReport(view));
    setText(f(drawer, "about-update"), updateCommand((view.env || {}).platform, updateCommands()));
  }

  function openAbout() {
    fillAbout(state.view || {});
    openDrawer("about");
  }

  function pressSegment(group, attribute, value) {
    var buttons = $$("button", group);
    for (var i = 0; i < buttons.length; i++) {
      var on = buttons[i].dataset[attribute] === value;
      if ((buttons[i].getAttribute("aria-pressed") === "true") !== on) {
        buttons[i].setAttribute("aria-pressed", on ? "true" : "false");
      }
    }
  }

  /* themeOf is the theme a setting names, as the buttons name it. */
  function themeOf(settings) {
    var theme = (settings || {}).theme;
    return theme === "light" || theme === "auto" ? theme : "dark";
  }

  /* paintSettings shows the saved settings. A server has no login of its
     own to start at and no browser to open, so it is offered babysitting
     every new background session instead, which only a server does. */
  function paintSettings(view) {
    var settings = view.settings || {};
    var headless = !!(view.env || {}).headless;
    show($("#set-desktop"), !headless);
    show($("#set-server"), headless);
    $("#set-autostart").checked = !!settings.autostart;
    $("#set-open-browser").checked = !!settings.autoOpenBrowser;
    $("#set-auto-babysit").checked = !!settings.autoBabysit;
    var supported = view.autostartSupported !== false;
    $("#set-autostart").disabled = !supported;
    show($("#set-autostart-note"), !supported);
    pressSegment($("#set-theme-seg"), "themeMode", themeOf(settings));
  }

  function settingsError(message) {
    setText($("#set-error"), message);
    show($("#set-error"), !!message);
  }

  function openSettings() {
    settingsError("");
    paintSettings(state.view || {});
    openDrawer("settings");
  }

  /* putSetting sends one change and answers with what went wrong, or with
     nothing when it was saved. */
  function putSetting(change) {
    return call("/api/settings", {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(change)
    }).then(function (res) {
      return res.json().catch(function () { return null; }).then(function (body) {
        if (!res.ok || !body || body.ok === false) { return body && body.message ? body.message : statusMessage(res.status); }
        return "";
      });
    }, function () {
      return notAnswered(state.view);
    });
  }

  /* saveSetting saves one setting the moment it is changed. When the
     server says no, the control goes back to what it was and the reason
     is shown in Settings, where the change was made. */
  function saveSetting(name, value, undo) {
    var change = {};
    change[name] = value;
    state.saving++;
    settingsError("");
    state.saveChain = state.saveChain.then(function () {
      return putSetting(change);
    }).then(function (problem) {
      if (problem) {
        undo();
        settingsError(problem);
      } else if (state.view && state.view.settings) {
        state.view.settings[name] = value;
      }
    }).then(null, function () {
      settingsError("Something went wrong in the page while doing that.");
    }).then(function () {
      state.saving--;
      render();
    });
  }

  function onSettingBox(selector, name) {
    $(selector).addEventListener("change", function (event) {
      var box = event.currentTarget;
      var value = box.checked;
      saveSetting(name, value, function () { box.checked = !value; });
    });
  }

  /* A theme is painted the moment it is pressed, and put back with its
     button if it could not be saved. */
  function onThemeButton(event) {
    var button = event.target.closest("button[data-theme-mode]");
    if (!button) { return; }
    var group = $("#set-theme-seg");
    var pressed = group.querySelector('[aria-pressed="true"]');
    var before = pressed ? pressed.dataset.themeMode : themeOf((state.view || {}).settings);
    var next = button.dataset.themeMode;
    if (next === before) { return; }
    pressSegment(group, "themeMode", next);
    applyTheme(next);
    saveSetting("theme", next, function () {
      pressSegment(group, "themeMode", before);
      applyTheme(before);
    });
  }

  /* ---------- the event stream ---------- */

  var stream = null;
  var backoff = 1000;
  /* wasDropped is set when the stream goes down, so that coming back up is
     told apart from connecting for the first time. */
  var wasDropped = false;
  /* A page that says "Reconnecting" forever will not tell you the one thing
     you need to know, which is that the program is not running any more. A
     few attempts are ordinary; five are not. */
  var attempts = 0;
  var PATIENCE = 5;
  /* quitHere is set once this page has asked CC Babysitter to quit, so the
     pill says how to start it again instead of counting attempts. It is
     cleared when the stream comes back, which is CC Babysitter running
     again. */
  var quitHere = false;
  var QUIT_SAYS = "CC Babysitter has quit. Run ccbabysitter to start it again.";

  function reconnectSays(text, dots) {
    setText($("#reconnect-text"), text);
    show($("#reconnect-dots"), dots);
  }

  /* downSays is what the pill says once the page has given up hoping the
     stream comes straight back. A server's page is reached through an
     ssh connection, which is the usual thing to have gone, so it says that
     and what to run; any other page says CC Babysitter is not running. */
  function downSays(view) {
    if (view && view.env && view.env.headless) {
      return "Lost the connection to the server. Run the ssh command again, or ccbabysitter on the server if it stopped there.";
    }
    return "Not running. Start CC Babysitter to reconnect.";
  }

  /* notAnswered is what an action says when nothing answered it at all,
     in the same terms as downSays. */
  function notAnswered(view) {
    if (view && view.env && view.env.headless) {
      return "The server did not answer. Check that the ssh connection is still open.";
    }
    return "CC Babysitter did not answer. It may have stopped running.";
  }

  /* keyRefusal is what the page says when asking for the state was
     answered with status and body: the server's own words when it is
     running but does not take this page's key, and "" for any other
     answer. */
  function keyRefusal(status, body) {
    if (status !== 401) { return ""; }
    return body && body.message ? body.message : statusMessage(401);
  }

  /* frameOf reads one event-stream frame, the lines between two blank
     lines, into its event name and its data, or null for a frame with no
     data, such as the comment the server sends to keep the line open. */
  function frameOf(text) {
    var event = "message";
    var data = [];
    text.split("\n").forEach(function (line) {
      var colon = line.indexOf(":");
      if (colon <= 0) { return; }
      var field = line.slice(0, colon);
      var value = line.slice(colon + 1).replace(/^ /, "");
      if (field === "event") { event = value; }
      if (field === "data") { data.push(value); }
    });
    return data.length ? { event: event, text: data.join("\n") } : null;
  }

  /* readFrames hands each frame of an event-stream body to onFrame as it
     arrives, and settles when the body ends. */
  function readFrames(body, onFrame) {
    var reader = body.getReader();
    var decoder = new TextDecoder();
    var held = "";
    function next() {
      return reader.read().then(function (part) {
        if (part.done) { return; }
        held += decoder.decode(part.value, { stream: true });
        var end = held.indexOf("\n\n");
        while (end >= 0) {
          var frame = frameOf(held.slice(0, end));
          held = held.slice(end + 2);
          if (frame) { onFrame(frame); }
          end = held.indexOf("\n\n");
        }
        return next();
      });
    }
    return next();
  }

  function streamOpened() {
    show($("#reconnect"), false);
    backoff = 1000;
    attempts = 0;
    quitHere = false;
    reconnectSays("Reconnecting", true);
    if (wasDropped) {
      wasDropped = false;
      /* Anything written while the stream was down never reached this
         page, and the stream only carries what happens from now on. */
      loadActivity();
    }
  }

  function streamFrame(frame) {
    if (frame.event === "view") {
      /* A copy that is quitting sends one last view on its way out, which
         must not hide the sentence saying it has quit. */
      if (!quitHere) { show($("#reconnect"), false); }
      backoff = 1000;
      try { applyView(JSON.parse(frame.text)); } catch (err) { /* a truncated frame is dropped */ }
    }
    if (frame.event === "activity") {
      try { addActivity(JSON.parse(frame.text)); } catch (err) { /* same */ }
    }
  }

  /* streamDropped is the stream ending or failing. refusal is the
     server's sentence when it is running but does not take this page's
     key, which the pill then says rather than calling it not running. */
  function streamDropped(refusal) {
    stream = null;
    wasDropped = true;
    attempts++;
    show($("#reconnect"), true);
    if (quitHere) {
      reconnectSays(QUIT_SAYS, false);
    } else if (refusal) {
      reconnectSays(refusal, false);
    } else if (attempts >= PATIENCE) {
      reconnectSays(downSays(state.view), false);
    }
    var wait = backoff;
    backoff = Math.min(backoff * 2, 15000);
    window.setTimeout(connect, wait);
  }

  /* connect opens the event stream with fetch, so the request can carry
     the key in a header, which the browser's own event-stream reader
     cannot send. A stream that a later connect
     has replaced says nothing more. */
  function connect() {
    var mine = {};
    stream = mine;
    call("/api/events", { headers: { Accept: "text/event-stream" } }).then(function (res) {
      if (!res.ok) {
        return res.json().then(null, function () { return null; }).then(function (body) {
          return keyRefusal(res.status, body);
        });
      }
      if (stream !== mine) { return ""; }
      streamOpened();
      return readFrames(res.body, function (frame) {
        if (stream === mine) { streamFrame(frame); }
      }).then(function () { return ""; });
    }).then(function (refusal) {
      if (stream === mine) { streamDropped(refusal); }
    }, function () {
      if (stream === mine) { streamDropped(""); }
    });
  }

  /* ---------- wiring ---------- */

  function onAction(container, handle) {
    container.addEventListener("click", function (event) {
      var button = event.target.closest("button[data-act]");
      if (!button || !container.contains(button)) { return; }
      var item = button.closest("[data-key]");
      if (item) { handle(button.dataset.act, item.dataset.key, button); }
    });
  }

  function onDialog(dialog, go) {
    dialog.addEventListener("click", function (event) {
      var button = event.target.closest("button[data-act]");
      if (!button) { return; }
      if (button.dataset.act === "cancel") { closeDialog(dialog); }
      if (button.dataset.act === "go") { go(button); }
    });
  }

  function wire() {
    onAction($("#watches"), function (act, id, button) {
      var w = watchById(id);
      if (!w) { return; }
      if (act === "ways") { toggleWays(button); return; }
      /* A choice in the menu closes it first, before what it starts puts
         the card's buttons to sleep, so focus goes back to the arrow. */
      if (state.openWays && button.closest(".ways")) { closeWays(true); }
      if (act === "unbabysit" || act === "forget") {
        run(id, act, function () { return send("POST", "/api/sessions/" + id + "/unbabysit", {}); });
      }
      if (act === "resume") {
        run(id, act, function () { return send("POST", "/api/sessions/" + id + "/resume-watch", {}); });
      }
      if (act === "trust") {
        run(id, act, function () { return send("POST", "/api/trust", { path: w.cwd }); });
      }
      if (act === "stop") { openStop(id); }
      if (act === "back") { openBack(id); }
      if (act === "back-terminal") { openBack(id, true); }
      if (act === "open-terminal") {
        /* The button is put to sleep while the terminal opens, so focus
           waits on the arrow beside it, as after a choice in the menu. */
        var arrow = button.dataset.el === "main" ? button.parentNode.querySelector('[data-act="ways"]') : null;
        if (arrow && !arrow.hidden) { arrow.focus(); }
        run(id, act, function () { return send("POST", "/api/sessions/" + id + "/open-terminal", {}); });
      }
      if (act === "copy-attach") { copyText(w.attachCmd || ""); }
      if (act === "copy-ssh") { copyText(w.sshAttachCmd || ""); }
      if (act === "copy-resume") { copyText(w.resumeCmd || ""); }
    });
    $("#watches").addEventListener("keydown", onWaysKey);
    $("#watches").addEventListener("focusout", onWaysFocusOut);
    document.addEventListener("click", closeWaysOnClick);
    /* A scheduled task run's row has the same buttons as a Running row,
       Babysit aside, so both lists answer them the same way. */
    function onSessionAction(act, id) {
      var s = sessionById(id);
      if (!s) { return; }
      if (act === "babysit") { openBabysit(id); }
      if (act === "stop") { openStop(id); }
      if (act === "copy-attach") { copyText(s.attachCmd || ""); }
      if (act === "copy-ssh") { copyText(s.sshAttachCmd || ""); }
    }
    onAction($("#sessions"), onSessionAction);
    onAction($("#scheduled"), onSessionAction);
    function onPastAction(act, id) {
      var p = pastById(id);
      if (!p) { return; }
      if (act === "copy-cmd") { copyText(pastCommand(p)); }
      if (act === "copy-ssh") { copyText(p.sshAttachCmd || ""); }
    }
    onAction($("#past"), onPastAction);
    onAction($("#past-scheduled"), onPastAction);
    $('[data-act="copy-start"]', $("#watches-hero")).addEventListener("click", function () {
      copyText(f($("#watches-hero"), "startcmd").textContent);
    });

    $("#search").addEventListener("input", function (event) {
      state.search = event.target.value.trim().toLowerCase();
      render();
    });
    $("#clear-search").addEventListener("click", clearSearch);

    $("#toggle-activity").addEventListener("click", function () { setActivity($("#activity").hidden); });
    $("#close-activity").addEventListener("click", function () { setActivity(false); });
    $("#activity-filter").addEventListener("change", function (event) {
      state.filter = event.target.value;
      renderActivity();
    });

    $("#open-settings").addEventListener("click", openSettings);
    $("#open-about").addEventListener("click", openAbout);
    $("#about-copy-version").addEventListener("click", function () { copyText(versionReport(state.view || {})); });
    $("#about-copy-update").addEventListener("click", function () { copyText(updateCommand(((state.view || {}).env || {}).platform, updateCommands())); });
    $("#scrim").addEventListener("click", closeDrawer);
    $$('[data-close="drawer"]').forEach(function (button) { button.addEventListener("click", closeDrawer); });
    $("#set-theme-seg").addEventListener("click", onThemeButton);
    onSettingBox("#set-autostart", "autostart");
    onSettingBox("#set-open-browser", "autoOpenBrowser");
    onSettingBox("#set-auto-babysit", "autoBabysit");

    onDialog($("#dlg-babysit"), doBabysit);
    onDialog($("#dlg-start"), doStart);
    $("#open-start").addEventListener("click", openStart);
    $("#start-path").addEventListener("keydown", function (event) {
      if (event.key !== "Enter") { return; }
      event.preventDefault();
      if (!event.repeat && state.startStep === "path") { doStart(); }
    });
    onDialog($("#dlg-stop"), doStop);
    onDialog($("#dlg-quit"), doQuit);
    $("#open-quit").addEventListener("click", function () { openDialog($("#dlg-quit")); });
    onDialog($("#dlg-back"), doBack);
    $('[data-act="copy-resume"]', $("#dlg-back")).addEventListener("click", function () {
      copyText(f($("#dlg-back"), "resume").textContent);
    });

    /* Escape is closed by hand, so that it behaves the same whichever of
       a dialog or the drawer is in front and whatever the browser would
       have done with the key on its own. */
    document.addEventListener("keydown", function (event) {
      if (event.key !== "Escape") { return; }
      /* A menu whose focus went elsewhere, when its card moved or was
         drawn again, still closes with Escape. */
      if (state.openWays) { event.preventDefault(); closeWays(true); return; }
      var dialog = document.querySelector("dialog[open]");
      if (dialog) {
        event.preventDefault();
        closeDialog(dialog);
        return;
      }
      if (state.drawer) { event.preventDefault(); closeDrawer(); }
    });
  }

  /* start connects the stream before asking for anything, so nothing
     written in between is missed; what the stream has already delivered is
     then merged with the history rather than overwritten by it. */
  function start() {
    wire();
    setActivity(activityWasOpen());
    tickTimes();
    takeKey().then(function () {
      connect();
      /* A page that comes up blank with nothing said is the worst thing to
         be handed, so a refusal here is shown rather than swallowed. The
         stream may still bring a view along afterwards. */
      getJSON("/api/state").then(applyView, function (err) {
        toast(err && err.message ? err.message : statusMessage(0), true);
      });
      loadActivity();
    });
  }

  /* loadActivity asks for the history and folds it into whatever the
     stream has already delivered. */
  function loadActivity() {
    return getJSON("/api/activity?n=200").then(mergeActivity, function () { /* the stream will bring the new ones */ });
  }

  window.ccb = {
    state: state,
    render: render,
    toast: toast
  };

  start();

}());
