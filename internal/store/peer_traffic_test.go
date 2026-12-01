package store

import (
	"testing"
	"time"
)

// thisHour is the start of the hour the test is running in.
func thisHour() int64 { n := time.Now().UnixMilli(); return n - n%hourMS }

func trafficPeer(t *testing.T, s *Store, id string) {
	t.Helper()
	mustPeer(t, s, &Peer{ID: id, Name: id, AllowedIPs: "10.0.0." + id + "/32"})
}

func seriesOf(t *testing.T, s *Store, peer string, window string) Series {
	t.Helper()
	w, ok := PeerSeriesWindow(window)
	if !ok {
		t.Fatalf("no peer window %q", window)
	}
	out, err := s.PeerTrafficSeries(peer, time.Now().UnixMilli(), w)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func sum(xs []int64) (n int64) {
	for _, x := range xs {
		n += x
	}
	return
}

// Each peer's traffic is kept by the hour it crossed the device in.
func TestEachPeersTrafficIsRecordedByTheHour(t *testing.T) {
	s := newTestStore(t)
	trafficPeer(t, s, "a")
	trafficPeer(t, s, "b")
	h := thisHour()

	at := func(hoursAgo int64, minute int64) int64 { return h - hoursAgo*hourMS + minute*60_000 }
	for _, step := range []struct {
		at     int64
		deltas []UsageDelta
	}{
		{at(2, 5), []UsageDelta{{PeerID: "a", TX: 100, RX: 10}, {PeerID: "b", TX: 7}}},
		{at(2, 50), []UsageDelta{{PeerID: "a", TX: 50, RX: 5}}}, // same hour: adds up
		{at(1, 1), []UsageDelta{{PeerID: "a", TX: 1000, RX: 100}}},
		{at(0, 0), []UsageDelta{{PeerID: "a"}, {PeerID: "b", LastHandshakeAt: 1}}}, // nothing carried: nothing kept
	} {
		if err := s.applyUsageDeltasAt(step.deltas, step.at); err != nil {
			t.Fatal(err)
		}
	}

	got := seriesOf(t, s, "a", "day")
	n := len(got.TX)
	if n != 24 || got.Step != hourMS || got.Start != h-23*hourMS {
		t.Fatalf("series = start %d step %d with %d buckets, want the last 24 hours ending in this one", got.Start, got.Step, n)
	}
	if got.TX[n-3] != 150 || got.RX[n-3] != 15 || got.TX[n-2] != 1000 || got.RX[n-2] != 100 || got.TX[n-1] != 0 {
		t.Errorf("a's last hours = %v / %v, want 150, 1000, 0 down", got.TX[n-3:], got.RX[n-3:])
	}
	if sum(got.TX) != 1150 || sum(got.RX) != 115 {
		t.Errorf("a's total = %d / %d", sum(got.TX), sum(got.RX))
	}
	if b := seriesOf(t, s, "b", "day"); sum(b.TX) != 7 || sum(b.RX) != 0 {
		t.Errorf("b's total = %d / %d, want only its own 7", sum(b.TX), sum(b.RX))
	}
	if rows, _ := s.PeerTrafficSince(0, 100); len(rows) != 3 {
		t.Errorf("%d rows are kept, want one per peer per hour that carried something (3)", len(rows))
	}
}

// A delta for a peer that has since been deleted is dropped rather than failing
// the whole flush, and deleting a peer takes its history with it.
func TestDeletedPeersLeaveNoHistoryAndCostOthersNothing(t *testing.T) {
	s := newTestStore(t)
	trafficPeer(t, s, "a")
	trafficPeer(t, s, "b")
	at := thisHour() + 60_000
	if err := s.applyUsageDeltasAt([]UsageDelta{{PeerID: "ghost", TX: 5}, {PeerID: "a", TX: 100}, {PeerID: "b", TX: 9}}, at); err != nil {
		t.Fatalf("a stale delta failed the flush: %v", err)
	}
	if got := seriesOf(t, s, "a", "day"); sum(got.TX) != 100 {
		t.Errorf("a = %d, want 100", sum(got.TX))
	}
	if _, err := s.DeletePeers([]string{"a"}); err != nil {
		t.Fatal(err)
	}
	rows, _ := s.PeerTrafficSince(0, 100)
	if len(rows) != 1 || rows[0].PeerID != "b" {
		t.Errorf("rows after deleting a = %+v, want only b's", rows)
	}
}

// Resetting what a peer has used is about its allowance. What it carried did
// happen, and stays on the graph.
func TestResettingUsageDoesNotEraseWhatHappened(t *testing.T) {
	s := newTestStore(t)
	trafficPeer(t, s, "a")
	if err := s.applyUsageDeltasAt([]UsageDelta{{PeerID: "a", TX: 500}}, thisHour()+1); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdatePeers([]string{"a"}, PeerPatch{ResetUsage: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.ResetTraffic(); err != nil {
		t.Fatal(err)
	}
	if got := seriesOf(t, s, "a", "day"); sum(got.TX) != 500 {
		t.Errorf("after resets a = %d, want its 500 still there", sum(got.TX))
	}
}

func TestOnlyAMonthIsKept(t *testing.T) {
	s := newTestStore(t)
	trafficPeer(t, s, "a")
	h := thisHour()
	old := h - 40*24*hourMS
	if err := s.applyUsageDeltasAt([]UsageDelta{{PeerID: "a", TX: 1}}, old+1); err != nil {
		t.Fatal(err)
	}
	if rows, _ := s.PeerTrafficSince(0, 100); len(rows) != 1 {
		t.Fatalf("rows = %d, want the old one to be there until something newer arrives", len(rows))
	}
	if err := s.applyUsageDeltasAt([]UsageDelta{{PeerID: "a", TX: 2}}, h+1); err != nil {
		t.Fatal(err)
	}
	rows, _ := s.PeerTrafficSince(0, 100)
	if len(rows) != 1 || rows[0].TX != 2 {
		t.Errorf("rows = %+v, want only the recent one", rows)
	}
}

func TestSeriesWindowsHaveTheShapesTheScreenDraws(t *testing.T) {
	for name, want := range map[string]struct {
		step    time.Duration
		buckets int
	}{
		"day": {time.Hour, 24}, "week": {time.Hour, 168}, "month": {6 * time.Hour, 120},
	} {
		w, ok := PeerSeriesWindow(name)
		if !ok || w.Step != want.step || w.Buckets != want.buckets {
			t.Errorf("peer %s = %+v (%v), want %v x %d", name, w, ok, want.step, want.buckets)
		}
	}
	for name, want := range map[string]struct {
		step    time.Duration
		buckets int
	}{
		"hour": {time.Minute, 60}, "day": {15 * time.Minute, 96}, "week": {time.Hour, 168}, "month": {6 * time.Hour, 120},
	} {
		w, ok := ServerSeriesWindow(name)
		if !ok || w.Step != want.step || w.Buckets != want.buckets {
			t.Errorf("server %s = %+v (%v), want %v x %d", name, w, ok, want.step, want.buckets)
		}
	}
	if _, ok := PeerSeriesWindow("hour"); ok {
		t.Error("a peer's history is hourly, so it has no 'hour' window")
	}
	if _, ok := ServerSeriesWindow("year"); ok {
		t.Error("an unknown window was accepted")
	}
}

// A coarser step sums the hours inside it, and the month ends in the bucket that
// contains now.
func TestAMonthIsSummedIntoSixHourBuckets(t *testing.T) {
	s := newTestStore(t)
	trafficPeer(t, s, "a")
	h := thisHour()
	for i, tx := range []int64{1, 2, 4} { // three consecutive hours ago, two hours apart in the day
		if err := s.applyUsageDeltasAt([]UsageDelta{{PeerID: "a", TX: tx}}, h-int64(i)*hourMS+1); err != nil {
			t.Fatal(err)
		}
	}
	got := seriesOf(t, s, "a", "month")
	if len(got.TX) != 120 || got.Step != 6*hourMS {
		t.Fatalf("%d buckets of %d", len(got.TX), got.Step)
	}
	if sum(got.TX) != 7 {
		t.Errorf("total = %d, want 7", sum(got.TX))
	}
	last := got.Start + int64(len(got.TX))*got.Step
	if now := time.Now().UnixMilli(); last <= now || last-got.Step > now {
		t.Errorf("the last bucket ends at %d, want it to contain now (%d)", last, now)
	}
}

// What a node reports is whole hours of its own, merged by value: a report that
// is repeated, late or out of order changes nothing.
func TestAnotherServersHoursAreMergedByValue(t *testing.T) {
	s := newTestStore(t)
	trafficPeer(t, s, "a")
	h := thisHour()
	if err := s.applyUsageDeltasAt([]UsageDelta{{PeerID: "a", TX: 100}}, h+1); err != nil {
		t.Fatal(err)
	}

	rows := []PeerTrafficRow{{PeerID: "a", Hour: h - hourMS, TX: 30, RX: 3}, {PeerID: "a", Hour: h, TX: 20, RX: 2}}
	for i := 0; i < 3; i++ { // the same report again and again
		if err := s.MergePeerTraffic("far", rows); err != nil {
			t.Fatal(err)
		}
	}
	got := seriesOf(t, s, "a", "day")
	n := len(got.TX)
	if got.TX[n-1] != 120 || got.TX[n-2] != 30 || got.RX[n-1] != 2 {
		t.Errorf("merged = %v / %v, want this server's 100 plus the node's 20 now, and its 30 before", got.TX[n-2:], got.RX[n-2:])
	}

	// The node's later, larger count for the same hour replaces its earlier one.
	if err := s.MergePeerTraffic("far", []PeerTrafficRow{{PeerID: "a", Hour: h, TX: 25, RX: 2}}); err != nil {
		t.Fatal(err)
	}
	if got := seriesOf(t, s, "a", "day"); got.TX[23] != 125 {
		t.Errorf("after a later report = %d, want 125", got.TX[23])
	}
	// And this server's own is never touched by anyone else's.
	if rows, _ := s.PeerTrafficSince(0, 100); len(rows) != 1 || rows[0].TX != 100 {
		t.Errorf("this server's own rows = %+v", rows)
	}

	if w, _ := s.PeerTrafficWatermark("far"); w != h {
		t.Errorf("watermark = %d, want the newest hour merged (%d)", w, h)
	}
	if w, _ := s.PeerTrafficWatermark("never-heard-of"); w != 0 {
		t.Errorf("watermark of a server never heard from = %d, want 0", w)
	}
}

func TestMergingRefusesWhatCannotBeTrue(t *testing.T) {
	s := newTestStore(t)
	trafficPeer(t, s, "a")
	h := thisHour()
	if err := s.MergePeerTraffic(s.ServerID(), []PeerTrafficRow{{PeerID: "a", Hour: h, TX: 1}}); err == nil {
		t.Error("a server was given its own history as another's")
	}
	if err := s.MergePeerTraffic("", nil); err == nil {
		t.Error("history with no server was accepted")
	}
	if err := s.MergePeerTraffic("far", []PeerTrafficRow{
		{PeerID: "ghost", Hour: h, TX: 1},            // not a peer here
		{PeerID: "a", Hour: h - 45*24*hourMS, TX: 1}, // older than anything kept
		{PeerID: "a", Hour: h + 3*24*hourMS, TX: 1},  // in the future
		{PeerID: "a", Hour: h - hourMS, TX: -5},      // not a count
		{PeerID: "a", Hour: h + 12345, TX: 8},        // not on an hour: put on the one it is in
	}); err != nil {
		t.Fatalf("one bad row failed the rest: %v", err)
	}
	got := seriesOf(t, s, "a", "day")
	if sum(got.TX) != 8 || got.TX[23] != 8 {
		t.Errorf("kept %v, want only the row that could be true, on its hour", got.TX)
	}
	// Stored on the hour it falls in, which is what the watermark is read from.
	if w, _ := s.PeerTrafficWatermark("far"); w != h {
		t.Errorf("watermark = %d, want the hour %d the stray row was put on", w, h)
	}
}

// What a node still has to send is the hours after the last one the master has,
// a few at a time, skipping the hours nothing happened in.
func TestWhatANodeStillOwesTheMaster(t *testing.T) {
	s := newTestStore(t)
	trafficPeer(t, s, "a")
	trafficPeer(t, s, "b")
	h := thisHour()
	for _, c := range []struct {
		hoursAgo int64
		peer     string
	}{{200, "a"}, {200, "b"}, {199, "a"}, {100, "a"}, {50, "a"}, {50, "b"}, {0, "a"}} {
		if err := s.applyUsageDeltasAt([]UsageDelta{{PeerID: c.peer, TX: c.hoursAgo + 1}}, h-c.hoursAgo*hourMS+1); err != nil {
			t.Fatal(err)
		}
	}
	hoursOf := func(rows []PeerTrafficRow) (out []int64) {
		seen := map[int64]bool{}
		for _, r := range rows {
			if !seen[r.Hour] {
				seen[r.Hour] = true
				out = append(out, (h-r.Hour)/hourMS)
			}
		}
		return
	}

	rows, err := s.PeerTrafficSince(0, 3)
	if err != nil {
		t.Fatal(err)
	}
	// The first three hours that carried anything, both peers' rows in each.
	if got := hoursOf(rows); len(got) != 3 || got[0] != 200 || got[1] != 199 || got[2] != 100 || len(rows) != 4 {
		t.Errorf("first batch = hours ago %v in %d rows, want 200, 199, 100 in 4", got, len(rows))
	}
	// Asking from the newest hour the master has gives that hour again — it may
	// have been partial — and the ones after, skipping the quiet hours between.
	rows, _ = s.PeerTrafficSince(h-100*hourMS, 2)
	if got := hoursOf(rows); len(got) != 2 || got[0] != 100 || got[1] != 50 {
		t.Errorf("next batch = hours ago %v, want 100, 50", got)
	}
	rows, _ = s.PeerTrafficSince(h, 10)
	if got := hoursOf(rows); len(got) != 1 || got[0] != 0 {
		t.Errorf("caught up = hours ago %v, want only this hour", got)
	}
	if rows, _ := s.PeerTrafficSince(h+hourMS, 10); len(rows) != 0 {
		t.Errorf("past the end = %d rows", len(rows))
	}
}

// The server's own graph is built from the minutes it recorded.
func TestTheServersGraphComesFromItsMinutes(t *testing.T) {
	s := newTestStore(t)
	trafficPeer(t, s, "a")
	now := time.Now().UnixMilli()
	minute := now - now%60_000
	for _, c := range []struct {
		agoMin int64
		tx, rx int64
	}{{0, 10, 1}, {1, 20, 2}, {16, 400, 40}, {60 * 5, 8000, 800}} {
		if err := s.applyUsageDeltasAt([]UsageDelta{{PeerID: "a", TX: c.tx, RX: c.rx}}, minute-c.agoMin*60_000+1); err != nil {
			t.Fatal(err)
		}
	}

	hour, _ := ServerSeriesWindow("hour")
	got, err := s.TrafficSeries(now, hour)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.TX) != 60 || got.Step != 60_000 || got.TX[59] != 10 || got.TX[58] != 20 || sum(got.TX) != 430 {
		t.Errorf("hour = %d buckets, last two %v, total %d; want 60 minutes ending now, 430 in all", len(got.TX), got.TX[58:], sum(got.TX))
	}
	day, _ := ServerSeriesWindow("day")
	got, _ = s.TrafficSeries(now, day)
	if len(got.TX) != 96 || got.Step != 15*60_000 || sum(got.TX) != 8430 || sum(got.RX) != 843 {
		t.Errorf("day = %d buckets totalling %d / %d, want 96 totalling 8430 / 843", len(got.TX), sum(got.TX), sum(got.RX))
	}
}
