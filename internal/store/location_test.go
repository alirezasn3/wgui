package store

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Peers on a database from before locations existed must come through with the
// choice they effectively had: none, which wgui leaves alone.
func TestMigrationAddsLocationsWithoutChoosingAnyone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v9.db")
	db, err := sql.Open("sqlite", fmt.Sprintf("file:%s?_pragma=foreign_keys(1)", url.PathEscape(path)))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 9; i++ {
		if _, err := db.Exec(migrations[i]); err != nil {
			t.Fatalf("migration %d: %v", i, err)
		}
	}
	if _, err := db.Exec("PRAGMA user_version = 9"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO peers (id, name, public_key, allowed_ips, created_at, updated_at)
	                      VALUES ('a', 'a', 'a', '10.0.0.2/32', 1, 1)`); err != nil {
		t.Fatal(err)
	}
	db.Close()

	s, err := Open(path)
	if err != nil {
		t.Fatalf("migrate: %v", err)
	}
	defer s.Close()
	p, err := s.GetPeer("a", time.Now().UnixMilli())
	if err != nil || p.Location != "" {
		t.Errorf("peer = %+v (%v), want it to have chosen no location", p, err)
	}
	if managed, _ := s.ManagedLocations(); len(managed) != 0 {
		t.Errorf("managed = %+v, want nobody", managed)
	}
}

func TestAPeersLocationIsStoredAndListed(t *testing.T) {
	s := newTestStore(t)
	now := time.Now().UnixMilli()
	mustPeer(t, s, &Peer{ID: "a", Name: "a", AllowedIPs: "10.0.0.2/32"})

	if err := s.SetPeerLocation("a", "ab12"); err != nil {
		t.Fatal(err)
	}
	if p, _ := s.GetPeer("a", now); p.Location != "ab12" {
		t.Errorf("GetPeer location = %q", p.Location)
	}
	list, _, _ := s.ListPeers(PeerFilter{Scope: adminScope(), Now: now})
	if len(list) != 1 || list[0].Location != "ab12" {
		t.Errorf("ListPeers = %+v, want the location carried", list)
	}
	if byIP, _ := s.GetPeerByAllowedIP("10.0.0.2/32", now); byIP == nil || byIP.Location != "ab12" {
		t.Errorf("GetPeerByAllowedIP = %+v", byIP)
	}
	if err := s.SetPeerLocation("nobody", "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a peer that does not exist: %v, want ErrNotFound", err)
	}
}

// What a customer chose on any server is chosen everywhere: the master holds it
// and every node is given it with the rest of the peers.
func TestALocationChoiceReplicatesToNodes(t *testing.T) {
	master, node := newTestStore(t), newTestStore(t)
	mustPeer(t, master, &Peer{ID: "a", Name: "a", AllowedIPs: "10.0.0.2/32"})
	sync := func() {
		t.Helper()
		defs, err := master.AllDefinitions(time.Now().UnixMilli())
		if err != nil {
			t.Fatal(err)
		}
		if err := node.ApplyDefinitions(defs); err != nil {
			t.Fatal(err)
		}
	}

	sync()
	if p, _ := node.GetPeer("a", time.Now().UnixMilli()); p.Location != "" {
		t.Fatalf("node location = %q before anyone chose", p.Location)
	}
	if err := master.SetPeerLocation("a", "ab12"); err != nil {
		t.Fatal(err)
	}
	sync()
	if p, _ := node.GetPeer("a", time.Now().UnixMilli()); p.Location != "ab12" {
		t.Errorf("node location = %q, want the master's choice", p.Location)
	}
	if err := master.SetPeerLocation("a", "default"); err != nil {
		t.Fatal(err)
	}
	sync()
	if p, _ := node.GetPeer("a", time.Now().UnixMilli()); p.Location != "default" {
		t.Errorf("node location = %q after choosing the default", p.Location)
	}
}

// Only a peer that has chosen is wgui's to place: one that never has may be in a
// list because the operator put it there, and stays exactly where it is.
func TestOnlyPeersThatChoseAreManaged(t *testing.T) {
	s := newTestStore(t)
	mustPeer(t, s, &Peer{ID: "never", Name: "never", AllowedIPs: "10.0.0.2/32"})
	mustPeer(t, s, &Peer{ID: "usa", Name: "Sara phone", AllowedIPs: "10.0.0.3/32"})
	mustPeer(t, s, &Peer{ID: "dflt", Name: "dflt", AllowedIPs: "10.0.0.4/32"})
	s.SetPeerLocation("usa", "ab12")
	s.SetPeerLocation("dflt", DefaultChoice)

	got, err := s.ManagedLocations()
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]ManagedPeer{}
	for _, m := range got {
		by[m.ID] = m
	}
	if len(by) != 2 || by["usa"] != (ManagedPeer{ID: "usa", Name: "Sara phone", Address: "10.0.0.3", Location: "ab12"}) ||
		by["dflt"].Location != DefaultChoice || by["dflt"].Address != "10.0.0.4" {
		t.Errorf("managed = %+v, want the two that chose, with their bare addresses", by)
	}
}

func TestTheRoutersConnectionIsASecretKeptOnThisServer(t *testing.T) {
	s := newTestStore(t)
	if c, err := s.LocationConnection(); err != nil || c != nil {
		t.Fatalf("a fresh database has %+v (%v)", c, err)
	}
	if err := s.SetLocationConnection(LocationConnection{URL: "http://127.0.0.1:8080", Token: "mnm_secret", Insecure: true}); err != nil {
		t.Fatal(err)
	}
	c, err := s.LocationConnection()
	if err != nil || c == nil || c.URL != "http://127.0.0.1:8080" || c.Token != "mnm_secret" || !c.Insecure {
		t.Fatalf("connection = %+v (%v)", c, err)
	}

	// Settings are returned by the API and copied to nodes; neither may hold it.
	settings, _ := s.LoadSettings()
	if contains(mustMarshal(t, settings), "mnm_secret") {
		t.Error("the token is in the settings")
	}
	rows, _ := s.DB().Query(`SELECT value FROM settings`)
	defer rows.Close()
	for rows.Next() {
		var v string
		rows.Scan(&v)
		if contains(v, "mnm_secret") {
			t.Error("the token is in the settings table")
		}
	}

	if err := s.DeleteLocationConnection(); err != nil {
		t.Fatal(err)
	}
	if c, _ := s.LocationConnection(); c != nil {
		t.Errorf("connection after deleting = %+v", c)
	}
}

// A peer in a location that was removed, one that never chose and one that chose
// the default are all, as far as anyone can tell, in the default location, and
// sort together.
func TestPeersSortByLocationInTheOrderTheCallerGives(t *testing.T) {
	s := newTestStore(t)
	now := time.Now().UnixMilli()
	for _, p := range []struct{ id, name, loc string }{
		{"a", "alice", "usa1"}, {"b", "bob", ""}, {"c", "carol", "uk01"},
		{"d", "dave", "usa1"}, {"e", "erin", "gone"}, {"f", "frank", "default"},
	} {
		mustPeer(t, s, &Peer{ID: p.id, Name: p.name, AllowedIPs: "10.0.0." + p.id + "/32"})
		if p.loc != "" {
			if err := s.SetPeerLocation(p.id, p.loc); err != nil {
				t.Fatal(err)
			}
		}
	}
	names := func(desc bool) string {
		t.Helper()
		list, _, err := s.ListPeers(PeerFilter{
			Scope: adminScope(), Now: now, Sort: "location", Desc: desc,
			// UK, then the default, then USA.
			LocationOrder: []string{"uk01", DefaultChoice, "usa1"},
		})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, p := range list {
			out = append(out, p.Name)
		}
		return strings.Join(out, " ")
	}
	// Within a location, by name, whichever way the sort runs.
	if got, want := names(false), "carol bob erin frank alice dave"; got != want {
		t.Errorf("ascending = %q, want %q", got, want)
	}
	if got, want := names(true), "alice dave bob erin frank carol"; got != want {
		t.Errorf("descending = %q, want %q", got, want)
	}

	// With no order given there is nothing to sort by, and the peers still come
	// back, by name.
	list, _, err := s.ListPeers(PeerFilter{Scope: adminScope(), Now: now, Sort: "location"})
	if err != nil || len(list) != 6 || list[0].Name != "alice" {
		t.Errorf("no order given: %d peers %v (%v), want all six, by name", len(list), list, err)
	}

	// With no locations set up the order is just the default, which every peer
	// is in, and the peers come back by name.
	list, _, err = s.ListPeers(PeerFilter{
		Scope: adminScope(), Now: now, Sort: "location", LocationOrder: []string{DefaultChoice},
	})
	if err != nil || len(list) != 6 || list[0].Name != "alice" {
		t.Errorf("only the default: %d peers %v (%v), want all six, by name", len(list), list, err)
	}

	// Paging goes through the same order.
	page, total, err := s.ListPeers(PeerFilter{
		Scope: adminScope(), Now: now, Sort: "location", PageSize: 2, Page: 2,
		LocationOrder: []string{"uk01", DefaultChoice, "usa1"},
	})
	if err != nil || total != 6 || len(page) != 2 || page[0].Name != "erin" || page[1].Name != "frank" {
		t.Errorf("page 2 = %v of %d (%v)", page, total, err)
	}
}

func TestSortingByLocationIsAcceptedByTheAPI(t *testing.T) {
	for _, f := range SortableFields() {
		if f == "location" {
			return
		}
	}
	t.Error("location is not among the sort fields")
}

func TestCountingPeersByLocation(t *testing.T) {
	s := newTestStore(t)
	now := time.Now().UnixMilli()
	for _, p := range []struct{ id, loc string }{
		{"a", "usa1"}, {"b", "usa1"}, {"c", "usa1"}, {"d", ""}, {"e", "uk01"}, {"f", "default"},
	} {
		mustPeer(t, s, &Peer{ID: p.id, Name: p.id, AllowedIPs: "10.0.0." + p.id + "/32"})
		if p.loc != "" {
			if err := s.SetPeerLocation(p.id, p.loc); err != nil {
				t.Fatal(err)
			}
		}
	}
	// a, d and f are connected to this server and b to another; c and e are not.
	if err := s.ApplyUsageDeltas([]UsageDelta{
		{PeerID: "a", TX: 1, LastHandshakeAt: now - 1_000},
		{PeerID: "d", TX: 1, LastHandshakeAt: now - 1_000},
		{PeerID: "f", TX: 1, LastHandshakeAt: now - 1_000},
		{PeerID: "c", TX: 1, LastHandshakeAt: now - 20*60_000},
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.ReplaceServerUsage("far", now, []ServerUsage{{PeerID: "b", TX: 1, LastHandshakeAt: now - 1_000}}); err != nil {
		t.Fatal(err)
	}

	got, err := s.CountByLocation(adminScope(), now)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]LocationCount{
		"usa1":    {Peers: 3, Online: 2}, // connected anywhere in the fleet counts
		"":        {Peers: 1, Online: 1},
		"uk01":    {Peers: 1},
		"default": {Peers: 1, Online: 1},
	}
	if len(got) != len(want) {
		t.Fatalf("counts = %+v, want %+v", got, want)
	}
	for k, w := range want {
		if got[k] != w {
			t.Errorf("%q = %+v, want %+v", k, got[k], w)
		}
	}

	// Within the caller's scope, as every other count is.
	scoped, err := s.CountByLocation(Scope{PeerID: "a", Role: "user"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if n := scoped["usa1"].Peers; n != 1 || len(scoped) != 1 {
		t.Errorf("a customer's counts = %+v, want only its own peer", scoped)
	}
}

// "default" is not a key anyone stores as such: it is everyone who is not in one
// of the places that exist, whether they chose it, never chose, or chose a place
// that has since been removed.
func TestFilteringPeersByLocation(t *testing.T) {
	s := newTestStore(t)
	now := time.Now().UnixMilli()
	for _, p := range []struct{ id, name, loc string }{
		{"a", "alice", "usa1"}, {"b", "bob", ""}, {"c", "carol", "uk01"},
		{"d", "dave", "usa1"}, {"e", "erin", "gone"}, {"f", "frank", "default"},
	} {
		mustPeer(t, s, &Peer{ID: p.id, Name: p.name, AllowedIPs: "10.0.0." + p.id + "/32"})
		if p.loc != "" {
			if err := s.SetPeerLocation(p.id, p.loc); err != nil {
				t.Fatal(err)
			}
		}
	}
	names := func(f PeerFilter) string {
		t.Helper()
		f.Scope, f.Now = adminScope(), now
		list, total, err := s.ListPeers(f)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, p := range list {
			out = append(out, p.Name)
		}
		if f.PageSize == 0 && total != len(out) {
			t.Errorf("total = %d for %d peers", total, len(out))
		}
		return strings.Join(out, " ")
	}
	exist := []string{"usa1", "uk01"}

	for name, tc := range map[string]struct {
		filter PeerFilter
		want   string
	}{
		"a place":              {PeerFilter{Location: "usa1", LocationKeys: exist}, "alice dave"},
		"another":              {PeerFilter{Location: "uk01", LocationKeys: exist}, "carol"},
		"the default":          {PeerFilter{Location: DefaultChoice, LocationKeys: exist}, "bob erin frank"},
		"a place that is gone": {PeerFilter{Location: "nowhere", LocationKeys: exist}, ""},
		"no filter":            {PeerFilter{LocationKeys: exist}, "alice bob carol dave erin frank"},
		// Without any places everyone is in the default.
		"default, no places": {PeerFilter{Location: DefaultChoice}, "alice bob carol dave erin frank"},
		// It combines with the other filters, and with sorting and paging.
		"with a search":     {PeerFilter{Location: "usa1", LocationKeys: exist, Search: "dav"}, "dave"},
		"sorted and sliced": {PeerFilter{Location: DefaultChoice, LocationKeys: exist, Sort: "location", LocationOrder: []string{"uk01", DefaultChoice, "usa1"}, Desc: true, PageSize: 2, Page: 2}, "frank"},
	} {
		if got := names(tc.filter); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}
