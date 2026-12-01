package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"wgui/internal/config"
	"wgui/internal/location"
	"wgui/internal/store"
)

type stubRouter struct {
	mu      sync.Mutex
	kicks   int
	status  location.Status
	setErr  error
	gotConn []store.LocationConnection
	removed int
}

func (r *stubRouter) Kick() { r.mu.Lock(); r.kicks++; r.mu.Unlock() }
func (r *stubRouter) Status() location.Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.status
}
func (r *stubRouter) SetConnection(_ context.Context, c store.LocationConnection) (location.Status, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.setErr != nil {
		return location.Status{}, r.setErr
	}
	r.gotConn = append(r.gotConn, c)
	r.status = location.Status{Configured: true, URL: c.URL, Insecure: c.Insecure}
	return r.status, nil
}
func (r *stubRouter) RemoveConnection() (location.Status, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.removed++
	r.status = location.Status{}
	return r.status, nil
}
func (r *stubRouter) kickCount() int { r.mu.Lock(); defer r.mu.Unlock(); return r.kicks }

func locationFixture(t *testing.T) (*fixture, *stubRouter) {
	t.Helper()
	f := newFixture(t)
	r := &stubRouter{}
	f.srv.SetLocations(r)

	s := f.srv.Settings()
	s.Locations = config.LocationSettings{DefaultLabel: "Germany", Items: []config.Location{
		{Key: "usa1", Label: "USA", List: "usa"}, {Key: "uk01", Label: "UK", List: "uk"},
	}}
	if err := f.store.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	if err := f.srv.ReloadSettings(); err != nil {
		t.Fatal(err)
	}
	return f, r
}

func TestEveryoneSeesWhatCanBeChosenButOnlyAdminsSeeTheLists(t *testing.T) {
	f, _ := locationFixture(t)
	f.peer("admin", "adm", "10.0.0.2/32", config.RoleAdmin, nil)
	f.peer("customer", "cus", "10.0.0.3/32", config.RoleUser, nil)

	type view struct {
		DefaultKey   string
		DefaultLabel string
		Locations    []struct{ Key, Label, List string }
	}
	var admin, customer view
	f.decode(f.as("10.0.0.2", http.MethodGet, "/api/locations", ""), &admin)
	f.decode(f.as("10.0.0.3", http.MethodGet, "/api/locations", ""), &customer)

	if customer.DefaultLabel != "Germany" || customer.DefaultKey != "default" || len(customer.Locations) != 2 ||
		customer.Locations[0].Label != "USA" || customer.Locations[0].Key != "usa1" {
		t.Errorf("customer sees %+v", customer)
	}
	for _, l := range customer.Locations {
		if l.List != "" {
			t.Errorf("a customer was shown the router's list name %q", l.List)
		}
	}
	if len(admin.Locations) != 2 || admin.Locations[0].List != "usa" || admin.Locations[1].List != "uk" {
		t.Errorf("admin sees %+v, want the list names", admin.Locations)
	}
}

func TestWhoMayChooseWhoseLocation(t *testing.T) {
	f, router := locationFixture(t)
	f.peer("admin", "adm", "10.0.0.2/32", config.RoleAdmin, nil)
	f.peer("reseller", "res", "10.0.0.3/32", config.RoleDistributor, nil)
	f.peer("other-reseller", "oth", "10.0.0.4/32", config.RoleDistributor, nil)
	f.peer("mine", "mine", "10.0.0.5/32", config.RoleUser, func(p *store.Peer) { p.OwnerID = "res" })
	f.peer("theirs", "theirs", "10.0.0.6/32", config.RoleUser, func(p *store.Peer) { p.OwnerID = "oth" })
	f.peer("friend", "friend", "10.0.0.7/32", config.RoleUser, nil)
	if err := f.store.SetVisibility("friend", []string{"mine"}); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		who, peer string
		want      int
	}{
		{"10.0.0.2", "mine", http.StatusOK},         // an admin, anyone's
		{"10.0.0.3", "mine", http.StatusOK},         // a reseller, its own customer
		{"10.0.0.5", "mine", http.StatusOK},         // the customer, their own
		{"10.0.0.3", "res", http.StatusOK},          // a reseller, itself
		{"10.0.0.3", "theirs", http.StatusNotFound}, // another reseller's customer is not even visible
		{"10.0.0.5", "theirs", http.StatusNotFound}, // nor is a stranger's to a customer
		{"10.0.0.7", "mine", http.StatusForbidden},  // seeing a peer is not owning it
	} {
		before := router.kickCount()
		rec := f.as(tc.who, http.MethodPut, "/api/peers/"+tc.peer+"/location", `{"location":"usa1"}`)
		if rec.Code != tc.want {
			t.Errorf("%s choosing for %s: got %d, want %d (%s)", tc.who, tc.peer, rec.Code, tc.want, rec.Body.String())
		}
		if (router.kickCount() > before) != (tc.want == http.StatusOK) {
			t.Errorf("%s for %s: the router was kicked=%v on a %d", tc.who, tc.peer, router.kickCount() > before, rec.Code)
		}
	}
	if p, _ := f.store.GetPeer("theirs", nowMS()); p.Location != "" {
		t.Errorf("a refused request changed a peer: %q", p.Location)
	}
	if p, _ := f.store.GetPeer("mine", nowMS()); p.Location != "usa1" {
		t.Errorf("mine = %q, want the choice stored", p.Location)
	}
}

func TestOnlyALocationThatIsOnOfferCanBeChosen(t *testing.T) {
	f, _ := locationFixture(t)
	f.peer("c", "c", "10.0.0.3/32", config.RoleUser, nil)

	for _, tc := range []struct {
		body string
		want int
	}{
		{`{"location":"uk01"}`, http.StatusOK},
		{`{"location":"default"}`, http.StatusOK}, // choosing none is a choice
		{`{"location":"nowhere"}`, http.StatusBadRequest},
		{`{"location":""}`, http.StatusBadRequest}, // not choosing is not something to send
		{`{}`, http.StatusBadRequest},
		{`not json`, http.StatusBadRequest},
	} {
		if rec := f.as("10.0.0.3", http.MethodPut, "/api/peers/c/location", tc.body); rec.Code != tc.want {
			t.Errorf("%s: got %d, want %d", tc.body, rec.Code, tc.want)
		}
	}
	// The last good choice stands, and it was the default.
	if p, _ := f.store.GetPeer("c", nowMS()); p.Location != "default" {
		t.Errorf("location = %q, want the last valid choice, the default", p.Location)
	}
}

func TestLocationsInSettingsAreRefusedNotRepaired(t *testing.T) {
	f, router := locationFixture(t)
	f.peer("admin", "adm", "10.0.0.2/32", config.RoleAdmin, nil)
	f.peer("customer", "cus", "10.0.0.3/32", config.RoleUser, nil)

	put := func(locations string) (int, string) {
		s := f.srv.Settings()
		body := mustJSON(t, s)
		// Swap in the locations the test wants, leaving everything else as it is.
		body = strings.Replace(body, mustJSON(t, s.Locations), locations, 1)
		rec := f.as("10.0.0.2", http.MethodPut, "/api/settings", body)
		return rec.Code, rec.Body.String()
	}

	before := router.kickCount()
	for name, bad := range map[string]string{
		"a list with a space": `{"defaultLabel":"Germany","items":[{"key":"usa1","label":"USA","list":"usa list"}]}`,
		"the same list twice": `{"defaultLabel":"Germany","items":[{"key":"a","label":"USA","list":"usa"},{"key":"b","label":"America","list":"USA"}]}`,
		"no name":             `{"defaultLabel":"Germany","items":[{"key":"a","label":"","list":"usa"}]}`,
	} {
		if code, body := put(bad); code != http.StatusBadRequest {
			t.Errorf("%s: got %d (%s), want 400", name, code, body)
		}
	}
	if got := f.srv.Settings().Locations; len(got.Items) != 2 || got.DefaultLabel != "Germany" {
		t.Errorf("a refused save changed the locations: %+v", got)
	}
	if router.kickCount() != before {
		t.Error("a refused save kicked the router")
	}

	// A new location gets its key, an existing one keeps its own.
	code, body := put(`{"defaultLabel":"Frankfurt","items":[{"key":"usa1","label":"United States","list":"usa"},{"label":"Japan","list":"jp"}]}`)
	if code != http.StatusOK {
		t.Fatalf("a valid save: %d %s", code, body)
	}
	got := f.srv.Settings().Locations
	if got.DefaultLabel != "Frankfurt" || len(got.Items) != 2 || got.Items[0].Key != "usa1" || got.Items[0].Label != "United States" ||
		got.Items[1].Key == "" || got.Items[1].Key == "usa1" {
		t.Errorf("locations = %+v, want the old key kept and a new one made", got)
	}
	if router.kickCount() == before {
		t.Error("a save that changed the locations did not kick the router")
	}

	// And a customer cannot change any of it.
	if rec := f.as("10.0.0.3", http.MethodPut, "/api/settings", mustJSON(t, f.srv.Settings())); rec.Code != http.StatusForbidden {
		t.Errorf("a customer saving settings: %d", rec.Code)
	}
}

func TestTheRoutersConnectionIsForAdminsAndNeverEchoesTheToken(t *testing.T) {
	f, router := locationFixture(t)
	f.peer("admin", "adm", "10.0.0.2/32", config.RoleAdmin, nil)
	f.peer("reseller", "res", "10.0.0.3/32", config.RoleDistributor, nil)

	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/locations/connection", ""},
		{http.MethodPut, "/api/locations/connection", `{"url":"http://127.0.0.1:8080","token":"mnm_x"}`},
		{http.MethodDelete, "/api/locations/connection", ""},
		{http.MethodPost, "/api/locations/apply", ""},
	} {
		if rec := f.as("10.0.0.3", tc.method, tc.path, tc.body); rec.Code != http.StatusForbidden {
			t.Errorf("reseller %s %s: got %d, want 403", tc.method, tc.path, rec.Code)
		}
	}
	if len(router.gotConn) != 0 || router.removed != 0 {
		t.Fatal("a reseller's request reached the manager")
	}

	rec := f.as("10.0.0.2", http.MethodPut, "/api/locations/connection", `{"url":"https://r.example","token":"mnm_secret_secret","insecure":true}`)
	if rec.Code != http.StatusOK || len(router.gotConn) != 1 || router.gotConn[0].Token != "mnm_secret_secret" || !router.gotConn[0].Insecure {
		t.Fatalf("set: %d %s; manager got %+v", rec.Code, rec.Body.String(), router.gotConn)
	}
	for _, r := range []string{rec.Body.String(), f.as("10.0.0.2", http.MethodGet, "/api/locations/connection", "").Body.String()} {
		if strings.Contains(r, "mnm_secret_secret") || strings.Contains(strings.ToLower(r), "token") {
			t.Errorf("an answer carries the token or a field for it: %s", r)
		}
	}
	if rec := f.as("10.0.0.2", http.MethodDelete, "/api/locations/connection", ""); rec.Code != http.StatusOK || router.removed != 1 {
		t.Errorf("remove: %d, removed=%d", rec.Code, router.removed)
	}
	before := router.kickCount()
	if rec := f.as("10.0.0.2", http.MethodPost, "/api/locations/apply", ""); rec.Code != http.StatusAccepted || router.kickCount() != before+1 {
		t.Errorf("apply: %d, kicks %d -> %d", rec.Code, before, router.kickCount())
	}
}

func TestEachWayAConnectionCanBeRefusedHasItsOwnAnswer(t *testing.T) {
	f, router := locationFixture(t)
	f.peer("admin", "adm", "10.0.0.2/32", config.RoleAdmin, nil)

	for _, tc := range []struct {
		err  error
		want int
	}{
		{location.ErrBadAddress, http.StatusBadRequest},
		{location.ErrNoToken, http.StatusBadRequest},
		{&location.RouterError{Msg: "mini-net-man rejected the token."}, http.StatusBadGateway},
		{errors.New("disk full"), http.StatusInternalServerError},
	} {
		router.setErr = tc.err
		rec := f.as("10.0.0.2", http.MethodPut, "/api/locations/connection", `{"url":"http://x","token":"t"}`)
		if rec.Code != tc.want {
			t.Errorf("%v: got %d, want %d", tc.err, rec.Code, tc.want)
		}
		if tc.want == http.StatusBadGateway && !strings.Contains(rec.Body.String(), "rejected the token") {
			t.Errorf("the router's complaint was not passed on: %s", rec.Body.String())
		}
		if tc.want == http.StatusInternalServerError && strings.Contains(rec.Body.String(), "disk full") {
			t.Error("an internal failure's detail was shown")
		}
	}
}

// A choice is a write to the peer, so a node carries it to the master. The router
// connection is this node's own and goes nowhere.
func TestANodeCarriesAChoiceButKeepsItsOwnRouter(t *testing.T) {
	f, _ := locationFixture(t)
	f.peer("admin", "adm", "10.0.0.2/32", config.RoleAdmin, nil)
	f.peer("c", "c", "10.0.0.3/32", config.RoleUser, nil)
	master := &fakeMaster{}
	f.srv.SetForwarder(master)
	f.srv.cfg.Master.URL = "https://master.example.com"

	if rec := f.as("10.0.0.3", http.MethodPut, "/api/peers/c/location", `{"location":"usa1"}`); rec.Code != http.StatusOK {
		t.Errorf("choosing on a node: %d %s", rec.Code, rec.Body.String())
	}
	if p, _ := f.store.GetPeer("c", nowMS()); p.Location != "" {
		t.Errorf("a node wrote the choice itself: %q, want it left to the master", p.Location)
	}
	f.as("10.0.0.2", http.MethodGet, "/api/locations/connection", "")
	f.as("10.0.0.2", http.MethodPut, "/api/locations/connection", `{"url":"http://x","token":"t"}`)
	f.as("10.0.0.2", http.MethodGet, "/api/locations", "")

	if got := strings.Join(master.requests, "|"); got != "PUT /api/peers/c/location as c" {
		t.Errorf("master received %q, want only the choice", got)
	}
}

func (f *fixture) chose(peer, key string) {
	f.t.Helper()
	if err := f.store.SetPeerLocation(peer, key); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) peerNames(target string) string {
	f.t.Helper()
	var res struct{ Peers []struct{ Name string } }
	f.decode(f.as("10.0.0.2", http.MethodGet, target, ""), &res)
	var names []string
	for _, p := range res.Peers {
		names = append(names, p.Name)
	}
	return strings.Join(names, " ")
}

// The peers are sorted by what the locations are called: Germany (the default),
// then UK, then USA, whichever order they were added in.
func TestPeersSortByLocationByName(t *testing.T) {
	f, _ := locationFixture(t)
	f.peer("admin", "admin", "10.0.0.2/32", config.RoleAdmin, nil)
	f.peer("amy", "amy", "10.0.0.3/32", config.RoleUser, nil)
	f.peer("ben", "ben", "10.0.0.4/32", config.RoleUser, nil)
	f.peer("cat", "cat", "10.0.0.5/32", config.RoleUser, nil)
	f.peer("dan", "dan", "10.0.0.6/32", config.RoleUser, nil)
	f.chose("amy", "usa1")
	f.chose("ben", "uk01")
	f.chose("dan", "removed") // a location that no longer exists is the default

	if got, want := f.peerNames("/api/peers?sort=location"), "admin cat dan ben amy"; got != want {
		t.Errorf("ascending = %q, want %q", got, want)
	}
	if got, want := f.peerNames("/api/peers?sort=location&order=desc"), "amy ben admin cat dan"; got != want {
		t.Errorf("descending = %q, want %q", got, want)
	}
	// Renaming a location moves it in the order without anyone choosing again.
	s := f.srv.Settings()
	s.Locations.Items[1].Label = "Zimbabwe" // was UK
	if err := f.store.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	if err := f.srv.ReloadSettings(); err != nil {
		t.Fatal(err)
	}
	if got, want := f.peerNames("/api/peers?sort=location"), "admin cat dan amy ben"; got != want {
		t.Errorf("after renaming = %q, want %q", got, want)
	}
}

// The dashboard says how many peers chose each place, not how many are connected:
// being connected comes and goes, and what was chosen is what the router is told.
func TestTheDashboardCountsThePeersInEachLocation(t *testing.T) {
	f, _ := locationFixture(t)
	f.peer("admin", "admin", "10.0.0.2/32", config.RoleAdmin, nil)
	for i, name := range []string{"a", "b", "c", "d", "e"} {
		f.peer(name, name, "10.0.0."+string(rune('3'+i))+"/32", config.RoleUser, nil)
	}
	f.chose("a", "usa1")
	f.chose("b", "usa1")
	f.chose("c", "uk01")
	f.chose("d", "removed") // in the default, as far as anyone can tell
	// e never chose: also the default.
	// Who is connected makes no difference to the count.
	now := time.Now().UnixMilli()
	if err := f.store.ApplyUsageDeltas([]store.UsageDelta{
		{PeerID: "a", TX: 1, LastHandshakeAt: now - 1_000},
		{PeerID: "d", TX: 1, LastHandshakeAt: now - 1_000},
	}); err != nil {
		t.Fatal(err)
	}

	var status struct{ Locations []map[string]any }
	f.decode(f.as("10.0.0.2", http.MethodGet, "/api/status", ""), &status)
	// The default first, then the others as the operator ordered them.
	want := []struct {
		key, label string
		peers      float64
	}{
		{"default", "Germany", 3}, // the admin, d (removed location) and e (never chose)
		{"usa1", "USA", 2},
		{"uk01", "UK", 1},
	}
	if len(status.Locations) != len(want) {
		t.Fatalf("locations = %+v, want %d rows", status.Locations, len(want))
	}
	for i, w := range want {
		row := status.Locations[i]
		if row["key"] != w.key || row["label"] != w.label || row["peers"] != w.peers {
			t.Errorf("row %d = %+v, want %+v", i, row, w)
		}
		if _, there := row["online"]; there {
			t.Errorf("row %d says who is online: %+v", i, row)
		}
	}
}

func TestTheDashboardSaysNothingOfLocationsWhenThereAreNone(t *testing.T) {
	f := newFixture(t)
	f.peer("admin", "admin", "10.0.0.2/32", config.RoleAdmin, nil)
	rec := f.as("10.0.0.2", http.MethodGet, "/api/status", "")
	var status map[string]any
	f.decode(rec, &status)
	if l, present := status["locations"]; present && l != nil {
		t.Errorf("locations = %v, want none to be offered when none are set up", l)
	}
}

// With no locations to choose between, sorting by location is harmless: it is
// what a bookmarked link does after the locations are taken away.
func TestSortingByLocationWithNoLocationsStillListsThePeers(t *testing.T) {
	f := newFixture(t)
	f.peer("admin", "admin", "10.0.0.2/32", config.RoleAdmin, nil)
	f.peer("amy", "amy", "10.0.0.3/32", config.RoleUser, nil)
	if got, want := f.peerNames("/api/peers?sort=location"), "admin amy"; got != want {
		t.Errorf("peers = %q, want %q", got, want)
	}
}

func TestPeersCanBeFilteredByLocation(t *testing.T) {
	f, _ := locationFixture(t)
	f.peer("admin", "admin", "10.0.0.2/32", config.RoleAdmin, nil)
	f.peer("amy", "amy", "10.0.0.3/32", config.RoleUser, nil)
	f.peer("ben", "ben", "10.0.0.4/32", config.RoleUser, nil)
	f.peer("cat", "cat", "10.0.0.5/32", config.RoleUser, nil)
	f.peer("dan", "dan", "10.0.0.6/32", config.RoleUser, nil)
	f.chose("amy", "usa1")
	f.chose("ben", "uk01")
	f.chose("cat", "usa1")
	f.chose("dan", "removed")

	for target, want := range map[string]string{
		"/api/peers?location=usa1":                         "amy cat",
		"/api/peers?location=uk01":                         "ben",
		"/api/peers?location=default":                      "admin dan",
		"/api/peers?location=nowhere":                      "",
		"/api/peers?location=usa1&search=cat":              "cat",
		"/api/peers?location=default&sort=name&order=desc": "dan admin",
	} {
		if got := f.peerNames(target); got != want {
			t.Errorf("%s = %q, want %q", target, got, want)
		}
	}

	// The default is whoever is not in a place that exists, so taking a place
	// away moves its peers there.
	s := f.srv.Settings()
	s.Locations.Items = s.Locations.Items[1:] // the USA is removed
	if err := f.store.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	if err := f.srv.ReloadSettings(); err != nil {
		t.Fatal(err)
	}
	if got, want := f.peerNames("/api/peers?location=default"), "admin amy cat dan"; got != want {
		t.Errorf("after removing the USA, default = %q, want %q", got, want)
	}
}
