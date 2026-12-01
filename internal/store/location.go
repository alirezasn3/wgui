package store

import (
	"encoding/json"
	"net"
	"time"
)

// DefaultChoice is what a peer's location is when it chose to use none of the
// locations. It is distinct from "" — never having chosen — because choosing the
// default is an instruction to take the peer out of every list, and not choosing
// is a promise to leave it alone.
const DefaultChoice = "default"

// SetPeerLocation records where a peer's traffic should leave from: the key of a
// location, or DefaultChoice. Whether the key means anything is for the caller to
// have checked against the settings.
func (s *Store) SetPeerLocation(peerID, location string) error {
	res, err := s.db.Exec(`UPDATE peers SET location = ?, updated_at = ? WHERE id = ?`,
		location, time.Now().UnixMilli(), peerID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ManagedPeer is a peer that has chosen a location, and so is wgui's to place.
type ManagedPeer struct {
	ID   string
	Name string
	// Address is the peer's tunnel address on its own, with no prefix length:
	// that is what goes in an address list.
	Address  string
	Location string
}

// ManagedLocations lists the peers that have chosen a location. A peer that never
// has is left out on purpose: it may sit in a list because an operator put it
// there, and wgui has no business moving it.
func (s *Store) ManagedLocations() ([]ManagedPeer, error) {
	rows, err := s.db.Query(`SELECT id, name, allowed_ips, location FROM peers WHERE location <> '' ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []ManagedPeer
	for rows.Next() {
		var m ManagedPeer
		var cidr string
		if err := rows.Scan(&m.ID, &m.Name, &cidr, &m.Location); err != nil {
			return nil, err
		}
		ip, _, err := net.ParseCIDR(cidr)
		if err != nil {
			continue // not an address a list can hold
		}
		m.Address = ip.String()
		out = append(out, m)
	}
	return out, rows.Err()
}

// locationConnectionKey holds how this server reaches the router whose address
// lists it keeps. It is among the secrets: the token is one, and the whole of it
// belongs to this server — another server may sit in front of another router —
// so it is never returned by the API as a setting or copied to a node.
const locationConnectionKey = "location_connection"

// LocationConnection is how to reach a mini-net-man.
type LocationConnection struct {
	URL   string `json:"url"`
	Token string `json:"token"`
	// Insecure accepts any certificate, for a panel serving a self-signed one.
	Insecure bool `json:"insecure"`
}

// LocationConnection returns the connection, or nil if none has been set up.
func (s *Store) LocationConnection() (*LocationConnection, error) {
	raw, ok, err := s.Secret(locationConnectionKey)
	if err != nil || !ok {
		return nil, err
	}
	var c LocationConnection
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, err
	}
	return &c, nil
}

// SetLocationConnection stores the connection.
func (s *Store) SetLocationConnection(c LocationConnection) error {
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return s.PutSecret(locationConnectionKey, raw)
}

// DeleteLocationConnection forgets the connection.
func (s *Store) DeleteLocationConnection() error { return s.DeleteSecret(locationConnectionKey) }
