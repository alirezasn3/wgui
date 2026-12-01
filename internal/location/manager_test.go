package location

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"wgui/internal/config"
	"wgui/internal/store"
)

const testToken = "mnm_0123456789abcdef0123456789abcdef"

// fakeRouter is mini-net-man's address-list API as its documentation describes
// it: bearer-token auth, GET and POST on /api/address-lists, bulk delete by id,
// duplicates refused, 404 when none of the ids to delete exist.
type fakeRouter struct {
	*httptest.Server
	mu       sync.Mutex
	token    string
	readOnly bool
	down     bool
	entries  []entry
	nextID   int
	calls    []string
	redirect string // answer every request with a redirect here
}

func newFakeRouter(t *testing.T) *fakeRouter {
	t.Helper()
	r := &fakeRouter{token: testToken}
	r.Server = httptest.NewServer(http.HandlerFunc(r.serve))
	t.Cleanup(r.Close)
	return r
}

func (r *fakeRouter) serve(w http.ResponseWriter, req *http.Request) {
	r.mu.Lock()
	defer r.mu.Unlock()
	reply := func(code int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(v)
	}
	fail := func(code int, msg string) { reply(code, map[string]string{"error": msg}) }

	if r.redirect != "" {
		http.Redirect(w, req, r.redirect, http.StatusFound)
		return
	}
	if r.down {
		fail(http.StatusServiceUnavailable, "the kernel refused")
		return
	}
	if req.Header.Get("Authorization") != "Bearer "+r.token {
		fail(http.StatusUnauthorized, "invalid API token")
		return
	}

	switch {
	case req.Method == http.MethodGet && req.URL.Path == "/api/address-lists":
		r.calls = append(r.calls, "GET")
		reply(http.StatusOK, append([]entry{}, r.entries...))

	case req.Method == http.MethodPost && req.URL.Path == "/api/address-lists":
		if r.readOnly {
			fail(http.StatusForbidden, "this token is read-only")
			return
		}
		var e entry
		if err := json.NewDecoder(req.Body).Decode(&e); err != nil || e.List == "" || e.Address == "" {
			fail(http.StatusBadRequest, "list and address are required")
			return
		}
		for _, have := range r.entries {
			if have.List == e.List && have.Address == e.Address {
				fail(http.StatusBadRequest, "address list "+e.List+": "+e.Address+" is already there")
				return
			}
		}
		r.nextID++
		e.ID = fmt.Sprintf("%08x", r.nextID)
		r.entries = append(r.entries, e)
		r.calls = append(r.calls, fmt.Sprintf("POST %s %s %s", e.List, e.Address, e.Comment))
		reply(http.StatusOK, map[string]any{"id": e.ID, "issues": []any{}})

	case req.Method == http.MethodPost && req.URL.Path == "/api/address-lists/delete":
		if r.readOnly {
			fail(http.StatusForbidden, "this token is read-only")
			return
		}
		var body struct {
			IDs []string `json:"ids"`
		}
		json.NewDecoder(req.Body).Decode(&body)
		gone := map[string]bool{}
		for _, id := range body.IDs {
			gone[id] = true
		}
		var keep []entry
		removed := 0
		for _, e := range r.entries {
			if gone[e.ID] {
				removed++
			} else {
				keep = append(keep, e)
			}
		}
		r.calls = append(r.calls, "DELETE "+strings.Join(body.IDs, ","))
		if removed == 0 {
			fail(http.StatusNotFound, "no such item")
			return
		}
		r.entries = keep
		reply(http.StatusOK, map[string]any{"removed": removed, "issues": []any{}})

	default:
		fail(http.StatusNotFound, "not found")
	}
}

func (r *fakeRouter) seed(entries ...entry) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, e := range entries {
		r.nextID++
		if e.ID == "" {
			e.ID = fmt.Sprintf("%08x", r.nextID)
		}
		r.entries = append(r.entries, e)
	}
}

func (r *fakeRouter) snapshot() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, e := range r.entries {
		out = append(out, e.List+" "+e.Address+" "+e.Comment)
	}
	return out
}

func (r *fakeRouter) callLog() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.calls...)
}

func (r *fakeRouter) forgetCalls() {
	r.mu.Lock()
	r.calls = nil
	r.mu.Unlock()
}

type fixture struct {
	t        *testing.T
	st       *store.Store
	router   *fakeRouter
	mgr      *Manager
	settings config.Settings
	logs     *strings.Builder
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })

	f := &fixture{t: t, st: st, router: newFakeRouter(t), settings: config.DefaultSettings(), logs: &strings.Builder{}}
	f.settings.Locations = config.LocationSettings{
		DefaultLabel: "Germany",
		Items: []config.Location{
			{Key: "k1", Label: "USA", List: "usa"},
			{Key: "k2", Label: "UK", List: "uk"},
		},
	}
	f.mgr = New(Options{
		Store:       st,
		Log:         slog.New(slog.NewTextHandler(f.logs, nil)),
		Settings:    func() config.Settings { return f.settings },
		Debounce:    20 * time.Millisecond,
		VerifyEvery: time.Hour,
		RetryBase:   20 * time.Millisecond,
		MaxBackoff:  80 * time.Millisecond,
	})
	return f
}

func (f *fixture) connect() {
	f.t.Helper()
	if err := f.st.SetLocationConnection(store.LocationConnection{URL: f.router.URL, Token: testToken}); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) peer(id, name, ip, location string) {
	f.t.Helper()
	if err := f.st.CreatePeer(&store.Peer{ID: id, Name: name, Role: "user", PublicKey: id, AllowedIPs: ip + "/32"}); err != nil {
		f.t.Fatal(err)
	}
	if location != "" {
		if err := f.st.SetPeerLocation(id, location); err != nil {
			f.t.Fatal(err)
		}
	}
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestReconcilingBringsTheRouterInLineWithTheChoices(t *testing.T) {
	f := newFixture(t)
	f.connect()
	f.peer("a", "Sara phone", "10.0.0.2", "k1")           // chose USA, but is in UK by hand
	f.peer("b", "Omid tv", "10.0.0.3", "k2")              // chose UK, is in no list
	f.peer("c", "Quiet", "10.0.0.4", store.DefaultChoice) // chose the default, is in USA from before
	f.peer("d", "Never chose", "10.0.0.5", "")            // never chose, is in USA by hand
	f.router.seed(
		entry{List: "uk", Address: "10.0.0.2", Comment: "by hand"},
		entry{List: "usa", Address: "10.0.0.4", Comment: "wgui: Quiet"},
		entry{List: "usa", Address: "10.0.0.5", Comment: "by hand"},
		entry{List: "blocklist", Address: "10.0.0.2", Comment: "blocked"},
		entry{List: "usa", Address: "198.51.100.0/24"},
	)

	if err := f.mgr.reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(f.router.snapshot(), "|")
	for _, want := range []string{
		"usa 10.0.0.2 wgui: Sara phone", // moved in
		"uk 10.0.0.3 wgui: Omid tv",     // added
		"usa 10.0.0.5 by hand",          // never chose: untouched
		"blocklist 10.0.0.2 blocked",    // not a location list: untouched
		"usa 198.51.100.0/24 ",          // a network, not a peer: untouched
	} {
		if !strings.Contains(got, want) {
			t.Errorf("router lacks %q; has %s", want, got)
		}
	}
	for _, gone := range []string{"uk 10.0.0.2", "usa 10.0.0.4"} {
		if strings.Contains(got, gone) {
			t.Errorf("router still has %q; has %s", gone, got)
		}
	}

	// Taken out first, then put in: a peer is never in two places at once, and a
	// failure half way leaves it somewhere rather than in both.
	log := f.router.callLog()
	firstPost, lastDelete := -1, -1
	for i, c := range log {
		if strings.HasPrefix(c, "POST") && firstPost < 0 {
			firstPost = i
		}
		if strings.HasPrefix(c, "DELETE") {
			lastDelete = i
		}
	}
	if len(log) == 0 || log[0] != "GET" || lastDelete < 0 || firstPost < 0 || lastDelete > firstPost {
		t.Errorf("calls = %v, want a read, then the removals, then the additions", log)
	}
	if st := f.mgr.Status(); !st.Healthy || st.Peers != 3 || st.Error != "" || st.LastOKAt == 0 {
		t.Errorf("status = %+v, want healthy and managing the 3 peers that chose", st)
	}
}

func TestARouterAlreadyInLineIsOnlyRead(t *testing.T) {
	f := newFixture(t)
	f.connect()
	f.peer("a", "Sara phone", "10.0.0.2", "k1")
	if err := f.mgr.reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	f.router.forgetCalls()

	if err := f.mgr.reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if log := f.router.callLog(); len(log) != 1 || log[0] != "GET" {
		t.Errorf("calls = %v, want a single read: nothing to change, so nothing written", log)
	}
}

func TestNothingIsDoneWithoutAConnection(t *testing.T) {
	f := newFixture(t)
	f.peer("a", "a", "10.0.0.2", "k1")
	if err := f.mgr.reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if st := f.mgr.Status(); st.Configured || st.Healthy || st.Error != "" {
		t.Errorf("status = %+v, want it unconfigured and not complaining", st)
	}
	if log := f.router.callLog(); len(log) != 0 {
		t.Errorf("calls = %v", log)
	}
}

func TestAnUnreachableRouterIsReportedAndRecoveredFrom(t *testing.T) {
	f := newFixture(t)
	f.connect()
	f.peer("a", "a", "10.0.0.2", "k1")

	f.router.mu.Lock()
	f.router.down = true
	f.router.mu.Unlock()
	if err := f.mgr.reconcile(context.Background()); err == nil {
		t.Fatal("a router that answers 503 reconciled without error")
	}
	st := f.mgr.Status()
	if st.Healthy || !strings.Contains(st.Error, "kernel refused") {
		t.Errorf("status = %+v, want it unhealthy with what the router said", st)
	}

	f.router.mu.Lock()
	f.router.down = false
	f.router.mu.Unlock()
	if err := f.mgr.reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if st := f.mgr.Status(); !st.Healthy || st.Error != "" {
		t.Errorf("status after recovery = %+v", st)
	}

	// Not there at all: the message says where to look.
	dead := httptest.NewServer(http.NotFoundHandler())
	dead.Close()
	f.st.SetLocationConnection(store.LocationConnection{URL: dead.URL, Token: testToken})
	if err := f.mgr.reconcile(context.Background()); err == nil || !strings.Contains(f.mgr.Status().Error, "Could not reach") {
		t.Errorf("a router that is not there: %v / %q, want it to say it could not be reached", err, f.mgr.Status().Error)
	}
}

func TestAWrongTokenIsNamedAndNeverRepeated(t *testing.T) {
	f := newFixture(t)
	f.st.SetLocationConnection(store.LocationConnection{URL: f.router.URL, Token: "mnm_wrong_wrong_wrong_wrong_wrong_xx"})
	f.peer("a", "a", "10.0.0.2", "k1")

	err := f.mgr.reconcile(context.Background())
	if err == nil || !strings.Contains(err.Error(), "token") {
		t.Fatalf("a wrong token: %v, want it to name the token", err)
	}
	for what, text := range map[string]string{"error": err.Error(), "status": f.mgr.Status().Error, "log": f.logs.String()} {
		if strings.Contains(text, "wrong_wrong") || strings.Contains(text, testToken) {
			t.Errorf("the %s repeats a token: %s", what, text)
		}
	}
}

func TestAReadOnlyTokenIsExplained(t *testing.T) {
	f := newFixture(t)
	f.connect()
	f.router.readOnly = true
	f.peer("a", "a", "10.0.0.2", "k1")

	err := f.mgr.reconcile(context.Background())
	if err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Errorf("a read-only token: %v, want it to say so, since it can read the lists and not change them", err)
	}
}

// The token travels in a header, and a redirect is where headers go wrong: a
// router that answers with one must not be followed anywhere the token would go.
func TestARedirectIsNotFollowedWithTheToken(t *testing.T) {
	var other []string
	var mu sync.Mutex
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		other = append(other, r.Header.Get("Authorization"))
		mu.Unlock()
	}))
	defer elsewhere.Close()

	f := newFixture(t)
	f.connect()
	f.router.redirect = elsewhere.URL + "/api/address-lists"
	f.peer("a", "a", "10.0.0.2", "k1")

	err := f.mgr.reconcile(context.Background())
	if err == nil || !strings.Contains(err.Error(), "redirect") {
		t.Errorf("a redirect: %v, want it to be reported as one", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(other) != 0 {
		t.Errorf("the token was sent to a redirect's target: %v", other)
	}
}

func TestAConnectionIsCheckedBeforeItIsKept(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	// A token the router refuses is not kept.
	if _, err := f.mgr.SetConnection(ctx, store.LocationConnection{URL: f.router.URL, Token: "mnm_nope_nope_nope_nope_nope_nope"}); err == nil ||
		!strings.Contains(err.Error(), "token") {
		t.Errorf("a refused token: %v", err)
	}
	if c, _ := f.st.LocationConnection(); c != nil {
		t.Errorf("a connection the router refused was stored: %+v", c)
	}

	st, err := f.mgr.SetConnection(ctx, store.LocationConnection{URL: f.router.URL + "/", Token: " " + testToken + " "})
	if err != nil || !st.Configured || st.URL != f.router.URL {
		t.Fatalf("a good connection: %+v, %v", st, err)
	}
	if c, _ := f.st.LocationConnection(); c == nil || c.Token != testToken || c.URL != f.router.URL {
		t.Errorf("stored = %+v, want the token trimmed and the URL without its trailing slash", c)
	}

	// Changing the address without retyping the token keeps the one there is.
	other := newFakeRouter(t)
	other.token = testToken
	if _, err := f.mgr.SetConnection(ctx, store.LocationConnection{URL: other.URL}); err != nil {
		t.Errorf("a new address with no token: %v, want the existing token reused", err)
	}
	if c, _ := f.st.LocationConnection(); c.URL != other.URL || c.Token != testToken {
		t.Errorf("stored = %+v", c)
	}
	f.mgr.RemoveConnection()
	if _, err := f.mgr.SetConnection(ctx, store.LocationConnection{URL: f.router.URL}); err == nil {
		t.Error("a first connection with no token was accepted")
	}

	// What is not a router's address.
	for _, bad := range []string{"", "ftp://127.0.0.1", "127.0.0.1:8080", "http://", "http://user:pw@127.0.0.1:8080", "http://127.0.0.1:8080/?x=1", "http://127.0.0.1:8080/#f"} {
		if _, err := f.mgr.SetConnection(ctx, store.LocationConnection{URL: bad, Token: testToken}); err == nil {
			t.Errorf("%q was accepted as an address", bad)
		}
	}
}

func TestAKickIsActedOnOnceThingsHaveSettled(t *testing.T) {
	f := newFixture(t)
	f.connect()
	f.peer("a", "a", "10.0.0.2", "k1")
	f.peer("b", "b", "10.0.0.3", "")

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { f.mgr.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })

	eventually(t, "the first pass", func() bool { return strings.Contains(strings.Join(f.router.snapshot(), "|"), "usa 10.0.0.2") })
	f.router.forgetCalls()

	// Several changes in quick succession are one pass, not several.
	f.st.SetPeerLocation("b", "k2")
	f.mgr.Kick()
	f.st.SetPeerLocation("b", "k1")
	f.mgr.Kick()
	f.mgr.Kick()
	eventually(t, "the change", func() bool { return strings.Contains(strings.Join(f.router.snapshot(), "|"), "usa 10.0.0.3") })
	time.Sleep(100 * time.Millisecond)
	if reads := countPrefix(f.router.callLog(), "GET"); reads != 1 {
		t.Errorf("%d reads for three kicks, want them gathered into one pass", reads)
	}
	if strings.Contains(strings.Join(f.router.snapshot(), "|"), "uk 10.0.0.3") {
		t.Error("an intermediate choice reached the router")
	}
}

func countPrefix(list []string, prefix string) int {
	n := 0
	for _, s := range list {
		if strings.HasPrefix(s, prefix) {
			n++
		}
	}
	return n
}

// A router that is down when someone chooses is not a lost choice: it is tried
// again, and the choice lands when the router is back, with nobody asking twice.
func TestAFailedPassIsRetriedByItself(t *testing.T) {
	f := newFixture(t)
	f.connect()
	f.peer("a", "a", "10.0.0.2", "k1")
	f.router.mu.Lock()
	f.router.down = true
	f.router.mu.Unlock()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { f.mgr.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })

	eventually(t, "the failure to be seen", func() bool { return !f.mgr.Status().Healthy && f.mgr.Status().Error != "" })
	f.router.mu.Lock()
	f.router.down = false
	f.router.mu.Unlock()
	eventually(t, "the retry to land the choice", func() bool { return strings.Contains(strings.Join(f.router.snapshot(), "|"), "usa 10.0.0.2") })
	eventually(t, "the status to recover", func() bool { return f.mgr.Status().Healthy })
}

// A removed location is still a choice somebody made. Treating it as the default
// takes their address out of its old list, rather than leaving it routed to a
// place the panel no longer offers.
func TestARemovedLocationFallsBackToTheDefault(t *testing.T) {
	f := newFixture(t)
	f.connect()
	f.peer("a", "a", "10.0.0.2", "k1")
	if err := f.mgr.reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(f.router.snapshot(), "|"), "usa 10.0.0.2") {
		t.Fatal("setup: not in usa")
	}

	// The operator also had this peer in another list by hand.
	f.router.seed(entry{List: "uk", Address: "10.0.0.2", Comment: "by hand"})

	f.settings.Locations.Items = f.settings.Locations.Items[1:] // USA is gone
	if err := f.mgr.reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	// Its choice no longer means anything, so it is the default: out of the
	// removed location's list, and out of the others too.
	if got := strings.Join(f.router.snapshot(), "|"); strings.Contains(got, "usa") || strings.Contains(got, "10.0.0.2") {
		t.Errorf("router = %s, want the peer out of every list", got)
	}
}

var _ = net.JoinHostPort
var _ io.Reader
