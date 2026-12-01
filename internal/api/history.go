package api

import (
	"net/http"

	"wgui/internal/store"

	"github.com/labstack/echo/v4"
)

// getTraffic is what this server carried, for the dashboard's graph. It is this
// server's own: a node's is its own, not the fleet's.
func (s *Server) getTraffic(c echo.Context) error {
	if !caller(c).IsAdmin() {
		return forbidden(c)
	}
	name := c.QueryParam("window")
	if name == "" {
		name = "day"
	}
	w, ok := store.ServerSeriesWindow(name)
	if !ok {
		return badRequest(c, "window must be hour, day, week or month")
	}
	series, err := s.store.TrafficSeries(nowMS(), w)
	if err != nil {
		return s.internalError(c, "reading traffic", err)
	}
	return c.JSON(http.StatusOK, series)
}

// getPeerTraffic is what a peer carried through every server, by the hour.
// Whoever may see the peer may see this.
func (s *Server) getPeerTraffic(c echo.Context) error {
	peer, _, err := s.loadPeer(c)
	if err != nil {
		return err
	}
	name := c.QueryParam("window")
	if name == "" {
		name = "day"
	}
	w, ok := store.PeerSeriesWindow(name)
	if !ok {
		return badRequest(c, "window must be day, week or month")
	}
	series, err := s.store.PeerTrafficSeries(peer.ID, nowMS(), w)
	if err != nil {
		return s.internalError(c, "reading a peer's traffic", err)
	}
	return c.JSON(http.StatusOK, series)
}
