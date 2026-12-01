package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"wgui/internal/location"
	"wgui/internal/store"

	"github.com/labstack/echo/v4"
)

// LocationManager is what keeps this server's router in line with the choices, as
// far as the API is concerned.
type LocationManager interface {
	Kick()
	Status() location.Status
	SetConnection(ctx context.Context, c store.LocationConnection) (location.Status, error)
	RemoveConnection() (location.Status, error)
}

// SetLocations gives the API the manager for this server's router.
func (s *Server) SetLocations(m LocationManager) { s.locations = m }

func (s *Server) kickLocations() {
	if s.locations != nil {
		s.locations.Kick()
	}
}

type locationView struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	// List is the router's address list, which only an admin has any use for.
	List string `json:"list,omitempty"`
}

// getLocations is what a customer can choose between, and what the default is
// called. Everyone may read it; the list names are the admin's business.
func (s *Server) getLocations(c echo.Context) error {
	loc := s.Settings().Locations
	admin := caller(c).IsAdmin()

	items := make([]locationView, 0, len(loc.Items))
	for _, it := range loc.Items {
		v := locationView{Key: it.Key, Label: it.Label}
		if admin {
			v.List = it.List
		}
		items = append(items, v)
	}
	return c.JSON(http.StatusOK, echo.Map{
		"defaultKey":   store.DefaultChoice,
		"defaultLabel": loc.DefaultLabel,
		"locations":    items,
	})
}

// locationCounts is how many of the caller's peers are in each location and how
// many of those are connected: the default first, then the others in the order
// the operator put them in. A peer that never chose, chose the default, or chose
// a location that has since been removed is in the default. Nothing is counted
// when there are no locations to choose between.
func (s *Server) locationCounts(scope store.Scope) []locationCount {
	loc := s.Settings().Locations
	if len(loc.Items) == 0 {
		return nil
	}
	raw, err := s.store.CountByLocation(scope, nowMS())
	if err != nil {
		s.log.Error("counting peers by location failed", "error", err)
		return nil
	}

	out := make([]locationCount, 0, len(loc.Items)+1)
	out = append(out, locationCount{Key: store.DefaultChoice, Label: loc.DefaultLabel})
	index := map[string]int{}
	for _, it := range loc.Items {
		index[it.Key] = len(out)
		out = append(out, locationCount{Key: it.Key, Label: it.Label})
	}
	for key, n := range raw {
		i, ok := index[key]
		if !ok {
			i = 0
		}
		out[i].Peers += n.Peers
		out[i].Online += n.Online
	}
	return out
}

type peerLocationRequest struct {
	Location string `json:"location"`
}

// putPeerLocation chooses where a peer's traffic leaves from. Whoever may change
// the peer may, and so may the peer itself: choosing where your own traffic goes
// changes nothing about the peer but that.
func (s *Server) putPeerLocation(c echo.Context) error {
	peer, cl, err := s.loadPeer(c)
	if err != nil {
		return err
	}
	if !s.canModifyPeer(cl, peer) && peer.ID != cl.PeerID {
		return forbidden(c)
	}

	var req peerLocationRequest
	if err := c.Bind(&req); err != nil {
		return badRequest(c, "malformed request body")
	}
	key := strings.TrimSpace(req.Location)
	loc := s.Settings().Locations
	if _, ok := loc.Find(key); !ok && key != store.DefaultChoice {
		return badRequest(c, "that location is not on offer")
	}

	if err := s.store.SetPeerLocation(peer.ID, key); err != nil {
		return s.internalError(c, "saving the location", err)
	}
	s.log.Info("location chosen", "peer", peer.Name, "location", loc.Label(key), "by", cl.Name)
	s.kickLocations()
	return c.JSON(http.StatusOK, echo.Map{"location": key})
}

// getLocationConnection reports how this server's router is doing. The token is
// not in it, and nothing returns it.
func (s *Server) getLocationConnection(c echo.Context) error {
	if !caller(c).IsAdmin() {
		return forbidden(c)
	}
	if s.locations == nil {
		return fail(c, http.StatusServiceUnavailable, "this server cannot manage address lists")
	}
	return c.JSON(http.StatusOK, s.locations.Status())
}

type locationConnectionRequest struct {
	URL      string `json:"url"`
	Token    string `json:"token"`
	Insecure bool   `json:"insecure"`
}

// putLocationConnection sets how this server reaches its router, after checking
// that it does. The token is only ever written.
func (s *Server) putLocationConnection(c echo.Context) error {
	cl := caller(c)
	if !cl.IsAdmin() {
		return forbidden(c)
	}
	if s.locations == nil {
		return fail(c, http.StatusServiceUnavailable, "this server cannot manage address lists")
	}
	var req locationConnectionRequest
	if err := c.Bind(&req); err != nil {
		return badRequest(c, "malformed request body")
	}

	status, err := s.locations.SetConnection(c.Request().Context(),
		store.LocationConnection{URL: req.URL, Token: req.Token, Insecure: req.Insecure})
	var router *location.RouterError
	switch {
	case errors.Is(err, location.ErrBadAddress), errors.Is(err, location.ErrNoToken):
		return badRequest(c, "%s", err.Error())
	case errors.As(err, &router):
		return fail(c, http.StatusBadGateway, "%s", router.Msg)
	case err != nil:
		return s.internalError(c, "saving the router connection", err)
	}
	s.log.Info("router connection set", "router", status.URL, "by", cl.Name)
	return c.JSON(http.StatusOK, status)
}

func (s *Server) deleteLocationConnection(c echo.Context) error {
	cl := caller(c)
	if !cl.IsAdmin() {
		return forbidden(c)
	}
	if s.locations == nil {
		return fail(c, http.StatusServiceUnavailable, "this server cannot manage address lists")
	}
	status, err := s.locations.RemoveConnection()
	if err != nil {
		return s.internalError(c, "removing the router connection", err)
	}
	s.log.Info("router connection removed", "by", cl.Name)
	return c.JSON(http.StatusOK, status)
}

// applyLocations asks for the router to be brought in line now rather than at the
// next scheduled check, for an admin who has just changed something over there.
func (s *Server) applyLocations(c echo.Context) error {
	if !caller(c).IsAdmin() {
		return forbidden(c)
	}
	if s.locations == nil {
		return fail(c, http.StatusServiceUnavailable, "this server cannot manage address lists")
	}
	s.locations.Kick()
	return c.JSON(http.StatusAccepted, s.locations.Status())
}
