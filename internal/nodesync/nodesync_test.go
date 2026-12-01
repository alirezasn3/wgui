package nodesync

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"wgui/internal/api"
	"wgui/internal/store"
)

// The transport errors a node hits are accurate and unhelpful: they say what
// the standard library saw, not which end of the pair is misconfigured. Each of
// these is a misconfiguration an operator can actually make, so each gets a
// sentence about what to change.
func TestDiagnoseNamesWhatToChange(t *testing.T) {
	for _, tc := range []struct{ err, want string }{
		{"http: server gave HTTP response to HTTPS client", "not speaking TLS"},
		{"x509: certificate signed by unknown authority", "fingerprint"},
		{"the master's certificate does not match the pinned fingerprint", "has changed"},
		{"x509: certificate is valid for man.example.com, not panel.example.com", "different name"},
		{"master answered 401 Unauthorized: the sync secret is missing or wrong", "secret"},
		{"dial tcp: connection refused", "not reachable"},
	} {
		got := diagnose(errors.New(tc.err))
		if got == "" {
			t.Errorf("no hint for %q", tc.err)
			continue
		}
		if !strings.Contains(got, tc.want) {
			t.Errorf("hint for %q was %q, want it to mention %q", tc.err, got, tc.want)
		}
	}

	if got := diagnose(errors.New("something nobody predicted")); got != "" {
		t.Errorf("invented a hint for an unknown error: %q", got)
	}
}

// A proxy in front of the master that redirects — to add a trailing slash, to
// move www to the apex, to send http to https — silently breaks sync rather
// than failing it: the standard library answers a 301, 302 or 303 by reissuing
// the request as a bodyless GET, which the master refuses as a browser request
// from outside the tunnel. The node must refuse the redirect instead, and say
// so, rather than leaving the master to report a puzzle.
func TestSyncRefusesToFollowRedirects(t *testing.T) {
	var got []string
	master := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Method+" "+r.URL.Path)
		if r.URL.Path == "/api/sync" {
			http.Redirect(w, r, "/api/sync/", http.StatusMovedPermanently)
			return
		}
		w.Write([]byte(`{}`))
	}))
	defer master.Close()

	c := &Client{http: &http.Client{CheckRedirect: refuseRedirect}}
	req, err := http.NewRequest(http.MethodPost, master.URL+"/api/sync", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	res, err := c.http.Do(req)
	if err == nil {
		res.Body.Close()
		t.Fatalf("followed the redirect and reached %v", got)
	}
	if !errors.Is(err, errRedirected) {
		t.Fatalf("error was %v, want it to wrap errRedirected", err)
	}
	if len(got) != 1 || got[0] != "POST /api/sync" {
		t.Fatalf("master saw %v, want only the original POST", got)
	}
	if hint := diagnose(err); !strings.Contains(hint, "redirect") {
		t.Fatalf("hint was %q, want it to name the redirect", hint)
	}
}

// A name can resolve to more than one machine, and a network in the way can
// answer in the master's place. Both look the same in the error the standard
// library raises, so the failure has to name the address that actually
// answered — without it an operator cannot tell which end to look at.
func TestSyncFailureNamesTheAddressThatAnswered(t *testing.T) {
	// A master that speaks cleartext where TLS is expected: what a stray
	// second A record, or a middlebox injecting a page, looks like from here.
	impostor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("blocked"))
	}))
	defer impostor.Close()

	c := &Client{http: &http.Client{CheckRedirect: refuseRedirect}}
	req, err := http.NewRequest(http.MethodPost,
		strings.Replace(impostor.URL, "http://", "https://", 1)+"/api/sync", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	req, remote := watchConn(req)
	res, err := c.http.Do(req)
	if err == nil {
		res.Body.Close()
		t.Fatal("a cleartext answer to an HTTPS request was accepted")
	}

	got := withRemote(err, remote).Error()
	want := strings.TrimPrefix(impostor.URL, "http://")
	if !strings.Contains(got, want) {
		t.Errorf("error was %q, want it to name %q", got, want)
	}
	if !errors.Is(withRemote(err, remote), err) {
		t.Error("wrapping lost the original error")
	}
	if hint := diagnose(withRemote(err, remote)); !strings.Contains(hint, "not speaking TLS") {
		t.Errorf("hint was %q", hint)
	}

	// Nothing to name when the connection was never made: the error says that
	// on its own, and an empty address would only add noise.
	if got := withRemote(err, nil); got.Error() != err.Error() {
		t.Errorf("added an address that was never known: %v", got)
	}
}

// A fake master that records what the node sent and answers as told.
type fakeMaster struct {
	mu       sync.Mutex
	requests []api.SyncRequest
	// historyFrom is what to answer; nil answers as a master that does not know
	// of history does.
	historyFrom *int64
	// peers are what the master says the node should be serving, as a real
	// master does: a node drops any peer its master does not list.
	peers []*store.Peer
}

func (m *fakeMaster) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var req api.SyncRequest
	_ = json.NewDecoder(r.Body).Decode(&req)
	m.mu.Lock()
	m.requests = append(m.requests, req)
	from := m.historyFrom
	peers := m.peers
	m.mu.Unlock()
	_ = json.NewEncoder(w).Encode(api.SyncResponse{ServerID: "the-master", Name: "master", HistoryFrom: from, Peers: peers})
}

func (m *fakeMaster) sent(i int) []store.PeerTrafficRow {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.requests[i].History
}

func nodeWithHistory(t *testing.T, hours int) (*Client, int64) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "node.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.CreatePeer(&store.Peer{ID: "a", Name: "a", PublicKey: "a", AllowedIPs: "10.0.0.2/32"}); err != nil {
		t.Fatal(err)
	}
	const hour = int64(3_600_000)
	base := time.Now().UnixMilli()
	base -= base % hour
	for i := 0; i < hours; i++ { // one row an hour, oldest first
		if _, err := st.DB().Exec(`INSERT INTO peer_traffic (peer_id, server_id, hour, tx, rx) VALUES ('a', ?, ?, 1, 1)`,
			st.ServerID(), base-int64(hours-1-i)*hour); err != nil {
			t.Fatal(err)
		}
	}
	return &Client{
		store: st, log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		secret: "s", name: func() string { return "node" },
	}, base - int64(hours-1)*hour
}

func (c *Client) againstMaster(t *testing.T, m *fakeMaster) {
	t.Helper()
	srv := httptest.NewServer(m)
	t.Cleanup(srv.Close)
	c.url, c.http = srv.URL, srv.Client()
	p, err := c.store.GetPeer("a", time.Now().UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	m.peers = []*store.Peer{p}
	m.mu.Unlock()
}

// A node sends history only once its master has shown it wants some, and then a
// few hours at a time from where the master has got to.
func TestANodeSendsHistoryOnlyWhenAskedAndFromWhereTheMasterHasGot(t *testing.T) {
	c, oldest := nodeWithHistory(t, 40)
	m := &fakeMaster{}
	zero := int64(0)
	m.historyFrom = &zero
	c.againstMaster(t, m)
	ctx := context.Background()

	if err := c.sync(ctx); err != nil {
		t.Fatal(err)
	}
	if got := m.sent(0); len(got) != 0 {
		t.Errorf("the first sync sent %d rows, want none until the master has asked", len(got))
	}

	if err := c.sync(ctx); err != nil {
		t.Fatal(err)
	}
	got := m.sent(1)
	if len(got) != historyBatchHours || got[0].Hour != oldest {
		t.Fatalf("second sync sent %d rows from %d, want %d from the oldest (%d)", len(got), got[0].Hour, historyBatchHours, oldest)
	}

	// The master has the first batch's newest hour now: the next one starts there.
	next := got[len(got)-1].Hour
	m.mu.Lock()
	m.historyFrom = &next
	m.mu.Unlock()
	if err := c.sync(ctx); err != nil { // learns where the master is
		t.Fatal(err)
	}
	if err := c.sync(ctx); err != nil {
		t.Fatal(err)
	}
	got = m.sent(3)
	if len(got) == 0 || got[0].Hour != next {
		t.Errorf("fourth sync starts at %v, want the hour the master had (%d), repeated", got, next)
	}
	if len(got) > historyBatchHours {
		t.Errorf("sent %d hours at once", len(got))
	}
}

func TestANodeSendsNoHistoryToAMasterThatDoesNotKnowOfIt(t *testing.T) {
	c, _ := nodeWithHistory(t, 5)
	m := &fakeMaster{} // answers without historyFrom
	c.againstMaster(t, m)
	for i := 0; i < 3; i++ {
		if err := c.sync(context.Background()); err != nil {
			t.Fatal(err)
		}
		if got := m.sent(i); len(got) != 0 {
			t.Errorf("sync %d sent %d rows to a master that never asked", i, len(got))
		}
	}
}
