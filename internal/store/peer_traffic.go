package store

import (
	"database/sql"
	"errors"
	"time"
)

const (
	hourMS = int64(time.Hour / time.Millisecond)
	// keepPeerTrafficFor is a month and a day, so a window of a month is whole
	// at either end.
	keepPeerTrafficFor = 31 * 24 * time.Hour
	// futureSlack is how far ahead of this server's clock another server's hour
	// may be before it is taken for a mistake.
	futureSlack = 24 * time.Hour
)

// PeerTrafficRow is what one peer carried through one server in one hour.
type PeerTrafficRow struct {
	PeerID string `json:"peerId"`
	Hour   int64  `json:"hour"`
	TX     int64  `json:"tx"`
	RX     int64  `json:"rx"`
}

// SeriesWindow is the span a graph covers: this many buckets of this step,
// the last of which is the one that contains now.
type SeriesWindow struct {
	Step    time.Duration
	Buckets int
}

// Series is a graph's data: Buckets[i] covers [Start+i*Step, Start+(i+1)*Step),
// every bucket present, nothing carried being 0. TX is what went to the peers
// and RX what came from them.
type Series struct {
	Start int64   `json:"start"`
	Step  int64   `json:"step"`
	TX    []int64 `json:"tx"`
	RX    []int64 `json:"rx"`
}

// peerWindows are the spans a peer's graph offers. History is hourly, so an hour
// is the finest step and there is no "last hour" to draw.
var peerWindows = map[string]SeriesWindow{
	"day":   {time.Hour, 24},
	"week":  {time.Hour, 168},
	"month": {6 * time.Hour, 120},
}

// serverWindows are the spans the server's own graph offers, from the minutes
// it records.
var serverWindows = map[string]SeriesWindow{
	"hour":  {time.Minute, 60},
	"day":   {15 * time.Minute, 96},
	"week":  {time.Hour, 168},
	"month": {6 * time.Hour, 120},
}

// PeerSeriesWindow is the span a peer's graph covers for a window's name.
func PeerSeriesWindow(name string) (SeriesWindow, bool) { w, ok := peerWindows[name]; return w, ok }

// ServerSeriesWindow is the span the server's graph covers for a window's name.
func ServerSeriesWindow(name string) (SeriesWindow, bool) { w, ok := serverWindows[name]; return w, ok }

// span works out where a window starts, as of now.
func (w SeriesWindow) span(now int64) (start, step, end int64) {
	step = w.Step.Milliseconds()
	end = now - now%step + step
	return end - int64(w.Buckets)*step, step, end
}

func newSeries(start, step int64, buckets int) Series {
	return Series{Start: start, Step: step, TX: make([]int64, buckets), RX: make([]int64, buckets)}
}

// recordPeerTraffic adds what a peer carried to its hour. A peer that no longer
// exists is not recorded, as in the totals, so one stale delta cannot fail the
// flush it arrives in.
func recordPeerTraffic(tx execer, serverID, peerID string, at, sent, received int64) error {
	_, err := tx.Exec(`
	    INSERT INTO peer_traffic (peer_id, server_id, hour, tx, rx)
	    SELECT id, ?, ?, ?, ? FROM peers WHERE id = ?
	    ON CONFLICT (peer_id, server_id, hour) DO UPDATE SET
	        tx = tx + excluded.tx, rx = rx + excluded.rx`,
		serverID, at-at%hourMS, sent, received, peerID)
	return err
}

// execer is what a transaction and a prepared statement's owner both are.
type execer interface {
	Exec(query string, args ...any) (sql.Result, error)
}

// PeerTrafficSince is what this server carried that its master may not have: the
// next few hours, starting at from, that carried anything. Starting at the
// newest hour the master has repeats it, which is wanted: it may have been
// partial when it was sent.
func (s *Store) PeerTrafficSince(from int64, hours int) ([]PeerTrafficRow, error) {
	rows, err := s.db.Query(`
	    SELECT peer_id, hour, tx, rx FROM peer_traffic
	    WHERE server_id = ? AND hour IN (
	        SELECT DISTINCT hour FROM peer_traffic
	        WHERE server_id = ? AND hour >= ? ORDER BY hour LIMIT ?)
	    ORDER BY hour, peer_id`, s.serverID, s.serverID, from, hours)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PeerTrafficRow
	for rows.Next() {
		var r PeerTrafficRow
		if err := rows.Scan(&r.PeerID, &r.Hour, &r.TX, &r.RX); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// MergePeerTraffic takes another server's hours as that server's record, by
// value. A row that cannot be true — a peer that is not here, a time older than
// anything kept or well in the future, a negative count — is left out rather than
// failing the rest, and one not on the hour goes on the hour it is in.
func (s *Store) MergePeerTraffic(serverID string, rows []PeerTrafficRow) error {
	if serverID == "" || serverID == s.serverID {
		return errors.New("a server may only be given another server's history")
	}
	at := now()
	oldest := at - keepPeerTrafficFor.Milliseconds()
	newest := at + futureSlack.Milliseconds()

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	stmt, err := tx.Prepare(`
	    INSERT INTO peer_traffic (peer_id, server_id, hour, tx, rx)
	    SELECT id, ?, ?, ?, ? FROM peers WHERE id = ?
	    ON CONFLICT (peer_id, server_id, hour) DO UPDATE SET tx = excluded.tx, rx = excluded.rx`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for _, r := range rows {
		if r.TX < 0 || r.RX < 0 || r.Hour < oldest || r.Hour > newest {
			continue
		}
		if _, err := stmt.Exec(serverID, r.Hour-r.Hour%hourMS, r.TX, r.RX, r.PeerID); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`DELETE FROM peer_traffic WHERE hour < ?`, oldest); err != nil {
		return err
	}
	return tx.Commit()
}

// PeerTrafficWatermark is the newest hour held for a server, 0 if none.
func (s *Store) PeerTrafficWatermark(serverID string) (int64, error) {
	var h int64
	err := s.db.QueryRow(
		`SELECT COALESCE(MAX(hour), 0) FROM peer_traffic WHERE server_id = ?`, serverID).Scan(&h)
	return h, err
}

// PeerTrafficSeries is what a peer carried through every server in the fleet,
// as far as this one knows, over a window ending now.
func (s *Store) PeerTrafficSeries(peerID string, now int64, w SeriesWindow) (Series, error) {
	start, step, end := w.span(now)
	out := newSeries(start, step, w.Buckets)
	rows, err := s.db.Query(`
	    SELECT (hour - ?) / ?, SUM(tx), SUM(rx) FROM peer_traffic
	    WHERE peer_id = ? AND hour >= ? AND hour < ? GROUP BY 1`,
		start, step, peerID, start, end)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	return out, fillSeries(rows, &out)
}

// TrafficSeries is what this server carried over a window ending now, from the
// minutes it records.
func (s *Store) TrafficSeries(now int64, w SeriesWindow) (Series, error) {
	start, step, end := w.span(now)
	out := newSeries(start, step, w.Buckets)
	rows, err := s.db.Query(`
	    SELECT (minute - ?) / ?, SUM(tx), SUM(rx) FROM traffic
	    WHERE minute >= ? AND minute < ? GROUP BY 1`,
		start, step, start, end)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	return out, fillSeries(rows, &out)
}

type bucketRows interface {
	Next() bool
	Scan(dest ...any) error
	Err() error
}

func fillSeries(rows bucketRows, out *Series) error {
	for rows.Next() {
		var i, tx, rx int64
		if err := rows.Scan(&i, &tx, &rx); err != nil {
			return err
		}
		if i >= 0 && int(i) < len(out.TX) {
			out.TX[i], out.RX[i] = tx, rx
		}
	}
	return rows.Err()
}
