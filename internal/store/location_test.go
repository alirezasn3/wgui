package store

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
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
