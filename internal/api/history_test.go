package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"wgui/internal/config"
	"wgui/internal/store"
)

func thisHourMS() int64 { n := time.Now().UnixMilli(); return n - n%3_600_000 }

func total(xs []int64) (n int64) {
	for _, x := range xs {
		n += x
	}
	return
}

type seriesBody struct {
	Start, Step int64
	TX, RX      []int64
}

// syncWith plays a node reporting its hours.
func (f *fixture) syncWith(nodeID string, history []store.PeerTrafficRow) SyncResponse {
	f.t.Helper()
	secret, _ := f.store.SyncSecret()
	body := mustJSON(f.t, SyncRequest{
		ServerID: nodeID, Name: nodeID, TakenAt: time.Now().UnixMilli(), History: history,
	})
	rec := f.asNodeBody(secret, http.MethodPost, "/api/sync", body)
	if rec.Code != http.StatusOK {
		f.t.Fatalf("sync: %d %s", rec.Code, rec.Body.String())
	}
	var out SyncResponse
	f.decode(rec, &out)
	return out
}

func (f *fixture) asNodeBody(secret, method, target, body string) *httptest.ResponseRecorder {
	f.t.Helper()
	return f.asNode(secret, "", method, target, body)
}

// A node's hours are kept with the master's own, and the master tells the node
// how far it has got so the node knows what is left to send.
func TestTheMasterKeepsWhatANodeReportsAndSaysHowFarItHasGot(t *testing.T) {
	f := newFixture(t)
	f.peer("admin", "adm", "10.0.0.2/32", config.RoleAdmin, nil)
	f.peer("amy", "amy", "10.0.0.3/32", config.RoleUser, nil)
	h := thisHourMS()

	// A node that has said nothing yet is at 0, and is told so: that it is
	// being asked for history at all is what tells it the master wants any.
	first := f.syncWith("far", nil)
	if first.HistoryFrom == nil || *first.HistoryFrom != 0 {
		t.Fatalf("historyFrom = %v, want it present and 0", first.HistoryFrom)
	}

	rows := []store.PeerTrafficRow{
		{PeerID: "amy", Hour: h - 3_600_000, TX: 30, RX: 3},
		{PeerID: "amy", Hour: h, TX: 20, RX: 2},
	}
	for i := 0; i < 2; i++ { // repeated
		got := f.syncWith("far", rows)
		if got.HistoryFrom == nil || *got.HistoryFrom != h {
			t.Errorf("historyFrom = %v, want the newest hour merged (%d)", got.HistoryFrom, h)
		}
	}
	// Alongside what the master carried itself.
	if err := f.store.ApplyUsageDeltas([]store.UsageDelta{{PeerID: "amy", TX: 100}}); err != nil {
		t.Fatal(err)
	}

	var s seriesBody
	f.decode(f.as("10.0.0.2", http.MethodGet, "/api/peers/amy/traffic?window=day", ""), &s)
	if len(s.TX) != 24 || total(s.TX) != 150 || total(s.RX) != 5 {
		t.Errorf("amy's day = %d buckets, %d down, %d up; want 24, 150 and 5", len(s.TX), total(s.TX), total(s.RX))
	}
}

func TestAPeersGraphIsOnlyForWhoMaySeeThePeer(t *testing.T) {
	f := newFixture(t)
	f.peer("admin", "adm", "10.0.0.2/32", config.RoleAdmin, nil)
	f.peer("amy", "amy", "10.0.0.3/32", config.RoleUser, nil)
	f.peer("ben", "ben", "10.0.0.4/32", config.RoleUser, nil)
	if err := f.store.ApplyUsageDeltas([]store.UsageDelta{{PeerID: "amy", TX: 7}, {PeerID: "ben", TX: 9}}); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		who, path string
		want      int
	}{
		{"10.0.0.3", "/api/peers/amy/traffic?window=week", http.StatusOK},       // her own
		{"10.0.0.3", "/api/peers/ben/traffic?window=week", http.StatusNotFound}, // someone else's
		{"10.0.0.2", "/api/peers/ben/traffic?window=week", http.StatusOK},       // an admin sees all
		{"10.0.0.2", "/api/peers/nobody/traffic?window=week", http.StatusNotFound},
		{"10.0.0.3", "/api/peers/amy/traffic?window=hour", http.StatusBadRequest}, // history is hourly
		{"10.0.0.3", "/api/peers/amy/traffic?window=year", http.StatusBadRequest},
		{"10.0.0.3", "/api/peers/amy/traffic", http.StatusOK}, // a day, unless asked otherwise
	} {
		if rec := f.as(tc.who, http.MethodGet, tc.path, ""); rec.Code != tc.want {
			t.Errorf("%s as %s = %d, want %d", tc.path, tc.who, rec.Code, tc.want)
		}
	}
	var s seriesBody
	f.decode(f.as("10.0.0.3", http.MethodGet, "/api/peers/amy/traffic?window=month", ""), &s)
	if len(s.TX) != 120 || total(s.TX) != 7 {
		t.Errorf("amy's month = %d buckets totalling %d, want 120 and her own 7", len(s.TX), total(s.TX))
	}
}

// What a node's operator asks of a peer's graph is answered by the master, which
// holds every server's hours, as whoever asked.
func TestANodeAsksItsMasterForAPeersGraph(t *testing.T) {
	f := newFixture(t)
	f.peer("c", "c", "10.0.0.3/32", config.RoleUser, nil)
	master := &fakeMaster{}
	f.srv.SetForwarder(master)
	f.srv.cfg.Master.URL = "https://master.example.com"

	f.as("10.0.0.3", http.MethodGet, "/api/peers/c/traffic?window=week", "")
	if got, want := strings.Join(master.requests, "|"), "GET /api/peers/c/traffic?window=week as c"; got != want {
		t.Errorf("master received %q, want %q", got, want)
	}
	if master.syncs != 0 {
		t.Errorf("a read made the node sync %d times", master.syncs)
	}
}

func TestTheServersGraphIsTheAdminsAndIsThisServers(t *testing.T) {
	f := newFixture(t)
	f.peer("admin", "adm", "10.0.0.2/32", config.RoleAdmin, nil)
	f.peer("amy", "amy", "10.0.0.3/32", config.RoleUser, nil)
	if err := f.store.ApplyUsageDeltas([]store.UsageDelta{{PeerID: "amy", TX: 70, RX: 7}}); err != nil {
		t.Fatal(err)
	}

	if rec := f.as("10.0.0.3", http.MethodGet, "/api/traffic?window=day", ""); rec.Code != http.StatusForbidden {
		t.Errorf("a customer was answered %d", rec.Code)
	}
	if rec := f.as("10.0.0.2", http.MethodGet, "/api/traffic?window=year", ""); rec.Code != http.StatusBadRequest {
		t.Errorf("an unknown window was answered %d", rec.Code)
	}
	for window, buckets := range map[string]int{"hour": 60, "day": 96, "week": 168, "month": 120} {
		var s seriesBody
		f.decode(f.as("10.0.0.2", http.MethodGet, "/api/traffic?window="+window, ""), &s)
		if len(s.TX) != buckets || total(s.TX) != 70 || total(s.RX) != 7 {
			t.Errorf("%s = %d buckets, %d down, %d up; want %d, 70 and 7", window, len(s.TX), total(s.TX), total(s.RX), buckets)
		}
	}

	// A node's own graph is its own: it is not carried to the master.
	master := &fakeMaster{}
	f.srv.SetForwarder(master)
	f.srv.cfg.Master.URL = "https://master.example.com"
	f.as("10.0.0.2", http.MethodGet, "/api/traffic?window=day", "")
	if len(master.requests) != 0 {
		t.Errorf("master received %v, want nothing", master.requests)
	}
}
