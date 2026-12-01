package location

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"

	"wgui/internal/config"
	"wgui/internal/store"
)

// ErrNoToken is what SetConnection says when there is no token to use: none given,
// and none stored from before.
var ErrNoToken = errors.New("enter the token: make one in mini-net-man under Settings → API tokens")

// Status is how this server's connection to its router is doing.
type Status struct {
	Configured bool   `json:"configured"`
	URL        string `json:"url"`
	Insecure   bool   `json:"insecure"`
	// Healthy is whether the last pass succeeded; Error, if not, says what went
	// wrong in words for whoever has to fix it.
	Healthy  bool   `json:"healthy"`
	LastOKAt int64  `json:"lastOkAt"`
	Error    string `json:"error,omitempty"`
	// Peers is how many peers have chosen a location, which are the ones it keeps
	// in place.
	Peers int `json:"peers"`
}

// Options wires a Manager to the server it runs in.
type Options struct {
	Store    *store.Store
	Log      *slog.Logger
	Settings func() config.Settings

	// Debounce is how long to let changes settle before acting on them.
	// VerifyEvery is how often to check the router still matches, since nothing
	// else says if someone changed its lists. RetryBase and MaxBackoff pace the
	// retries after a failure.
	Debounce    time.Duration
	VerifyEvery time.Duration
	RetryBase   time.Duration
	MaxBackoff  time.Duration
}

// Manager keeps one router's address lists in line with the peers' choices. Every
// wgui server runs one: each has its own router, or none, and a peer's choice
// reaches all of them by being replicated with the rest of the peers.
type Manager struct {
	opt  Options
	kick chan struct{}

	mu       sync.Mutex
	healthy  bool
	lastOK   int64
	lastErr  string
	peers    int
	reported string // the last error that was logged, so a retry loop does not flood the log
}

func New(opt Options) *Manager {
	if opt.Log == nil {
		opt.Log = slog.New(slog.DiscardHandler)
	}
	if opt.Debounce == 0 {
		opt.Debounce = time.Second
	}
	if opt.VerifyEvery == 0 {
		// Reading every list on a router can be heavy when it holds blocklists, and
		// nothing changes here without a Kick, so this is only a safety net.
		opt.VerifyEvery = 10 * time.Minute
	}
	if opt.RetryBase == 0 {
		opt.RetryBase = 2 * time.Second
	}
	if opt.MaxBackoff == 0 {
		opt.MaxBackoff = 2 * time.Minute
	}
	return &Manager{opt: opt, kick: make(chan struct{}, 1)}
}

// Kick asks for a pass soon. Several in quick succession are one pass.
func (m *Manager) Kick() {
	select {
	case m.kick <- struct{}{}:
	default:
	}
}

// Status reports how the connection is doing.
func (m *Manager) Status() Status {
	st := Status{}
	if c, _ := m.opt.Store.LocationConnection(); c != nil {
		st.Configured, st.URL, st.Insecure = true, c.URL, c.Insecure
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if st.Configured {
		st.Healthy, st.LastOKAt, st.Error, st.Peers = m.healthy, m.lastOK, m.lastErr, m.peers
	}
	return st
}

// Run keeps the router in line until ctx is cancelled.
func (m *Manager) Run(ctx context.Context) {
	timer := time.NewTimer(m.opt.Debounce) // a first pass, shortly after starting
	defer timer.Stop()
	backoff := m.opt.RetryBase

	for {
		select {
		case <-ctx.Done():
			return
		case <-m.kick:
			if !m.settle(ctx) {
				return
			}
		case <-timer.C:
		}

		next := m.opt.VerifyEvery
		if err := m.reconcile(ctx); err != nil && ctx.Err() == nil {
			next = backoff
			backoff = min(backoff*2, m.opt.MaxBackoff)
		} else {
			backoff = m.opt.RetryBase
		}
		timer.Reset(next)
	}
}

// settle waits until no further kick has come for the debounce time.
func (m *Manager) settle(ctx context.Context) bool {
	t := time.NewTimer(m.opt.Debounce)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return false
		case <-m.kick:
			t.Reset(m.opt.Debounce)
		case <-t.C:
			return true
		}
	}
}

// reconcile makes the router match the choices, once.
func (m *Manager) reconcile(ctx context.Context) error {
	conn, err := m.opt.Store.LocationConnection()
	if err != nil {
		return m.fail(err)
	}
	if conn == nil {
		m.mu.Lock()
		m.healthy, m.lastErr, m.peers = false, "", 0
		m.mu.Unlock()
		return nil
	}

	locations := m.opt.Settings().Locations
	peers, err := m.opt.Store.ManagedLocations()
	if err != nil {
		return m.fail(err)
	}

	locLists := map[string]bool{}
	for _, l := range locations.Items {
		locLists[l.List] = true
	}
	want := map[string]desire{}
	for _, p := range peers {
		d := desire{name: config.CommentName(p.Name)}
		// A choice of something that has since been removed is the default: out of
		// every list, rather than left routed to a place no longer on offer.
		if l, ok := locations.Find(p.Location); ok {
			d.list = l.List
		}
		want[p.Address] = d
	}

	r := newRouter(*conn)
	entries, err := r.entries(ctx)
	if err != nil {
		return m.fail(err)
	}
	remove, add := plan(entries, want, locLists)

	// Out of the old list before into the new: a failure half way leaves a peer
	// somewhere, not in two places whose rules would disagree about it.
	if len(remove) > 0 {
		if err := r.remove(ctx, remove); err != nil {
			return m.fail(err)
		}
	}
	for _, a := range add {
		if err := r.add(ctx, a); err != nil {
			return m.fail(err)
		}
	}
	if len(remove) > 0 || len(add) > 0 {
		m.opt.Log.Info("address lists brought in line with the locations customers chose",
			"added", len(add), "removed", len(remove))
	}

	m.mu.Lock()
	m.healthy, m.lastOK, m.lastErr, m.peers, m.reported = true, time.Now().UnixMilli(), "", len(peers), ""
	m.mu.Unlock()
	return nil
}

func (m *Manager) fail(err error) error {
	msg := err.Error()
	m.mu.Lock()
	m.healthy, m.lastErr = false, msg
	first := m.reported != msg
	m.reported = msg
	m.mu.Unlock()
	if first {
		m.opt.Log.Warn("could not bring the address lists in line", "error", msg)
	}
	return err
}

// SetConnection checks that the router answers to this address and token and, if
// it does, keeps them. A token left empty keeps the one already stored, so the
// address can be changed without retyping it. A connection that does not work is
// not stored: a typo is heard about now, not found later as lists that never change.
func (m *Manager) SetConnection(ctx context.Context, c store.LocationConnection) (Status, error) {
	url, err := ParseURL(c.URL)
	if err != nil {
		return Status{}, err
	}
	c.URL = url
	c.Token = strings.TrimSpace(c.Token)
	if c.Token == "" {
		existing, err := m.opt.Store.LocationConnection()
		if err != nil {
			return Status{}, err
		}
		if existing == nil {
			return Status{}, ErrNoToken
		}
		c.Token = existing.Token
	}

	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if _, err := newRouter(c).entries(ctx); err != nil {
		return Status{}, err
	}
	if err := m.opt.Store.SetLocationConnection(c); err != nil {
		return Status{}, err
	}
	m.mu.Lock()
	m.healthy, m.lastErr, m.reported = false, "", ""
	m.mu.Unlock()
	m.Kick()
	return m.Status(), nil
}

// RemoveConnection forgets the router. Entries already made are left where they
// are: with no way to reach the router there is no way to take them out.
func (m *Manager) RemoveConnection() (Status, error) {
	if err := m.opt.Store.DeleteLocationConnection(); err != nil {
		return Status{}, err
	}
	m.mu.Lock()
	m.healthy, m.lastErr, m.peers, m.reported = false, "", 0, ""
	m.mu.Unlock()
	return m.Status(), nil
}
