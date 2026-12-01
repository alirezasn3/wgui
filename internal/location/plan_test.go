package location

import (
	"reflect"
	"sort"
	"testing"
)

// The plan is the part that can do harm: it decides which of an operator's
// address-list entries get deleted. So what it may touch is spelled out case by
// case, and everything else is checked to be left alone.
func TestWhatThePlanMayTouch(t *testing.T) {
	locLists := map[string]bool{"usa": true, "uk": true}
	ours := "wgui: Sara phone"

	for name, tc := range map[string]struct {
		entries []entry
		want    map[string]desire
		remove  []string
		add     []addition
	}{
		"a peer that chose a place is added to it": {
			want: map[string]desire{"10.0.0.5": {list: "usa", name: "Sara phone"}},
			add:  []addition{{"usa", "10.0.0.5", ours}},
		},
		"already there: nothing to do": {
			entries: []entry{{ID: "1", List: "usa", Address: "10.0.0.5", Comment: ours}},
			want:    map[string]desire{"10.0.0.5": {list: "usa", name: "Sara phone"}},
		},
		"already there, put there by hand: also nothing to do, and left as it is": {
			entries: []entry{{ID: "1", List: "usa", Address: "10.0.0.5"}},
			want:    map[string]desire{"10.0.0.5": {list: "usa", name: "Sara phone"}},
		},
		"moving takes it out of the old list and puts it in the new": {
			entries: []entry{{ID: "1", List: "uk", Address: "10.0.0.5", Comment: ours}},
			want:    map[string]desire{"10.0.0.5": {list: "usa", name: "Sara phone"}},
			remove:  []string{"1"},
			add:     []addition{{"usa", "10.0.0.5", ours}},
		},
		"moving also takes it out of a list an operator put it in by hand": {
			entries: []entry{{ID: "1", List: "uk", Address: "10.0.0.5", Comment: "mine"}},
			want:    map[string]desire{"10.0.0.5": {list: "usa", name: "Sara phone"}},
			remove:  []string{"1"},
			add:     []addition{{"usa", "10.0.0.5", ours}},
		},
		"choosing the default takes it out of every location list, marked or not": {
			entries: []entry{
				{ID: "1", List: "usa", Address: "10.0.0.5", Comment: ours},
				{ID: "2", List: "uk", Address: "10.0.0.5/32"},
			},
			want:   map[string]desire{"10.0.0.5": {list: "", name: "Sara phone"}},
			remove: []string{"1", "2"},
		},
		"a peer that never chose is not touched, even if it is in a list by hand": {
			entries: []entry{{ID: "1", List: "usa", Address: "10.0.0.9", Comment: "added by hand"}},
			want:    map[string]desire{"10.0.0.5": {list: "usa", name: "Sara phone"}},
			add:     []addition{{"usa", "10.0.0.5", ours}},
		},
		"but an entry wgui made for a peer that no longer chooses is removed": {
			entries: []entry{{ID: "1", List: "usa", Address: "10.0.0.9", Comment: "wgui: gone"}},
			remove:  []string{"1"},
		},
		"an entry wgui made in a list that is no longer a location is removed (renamed or deleted)": {
			entries: []entry{{ID: "1", List: "old-usa", Address: "10.0.0.5", Comment: ours}},
			want:    map[string]desire{"10.0.0.5": {list: "usa", name: "Sara phone"}},
			remove:  []string{"1"},
			add:     []addition{{"usa", "10.0.0.5", ours}},
		},
		"an operator's own entry in a list that is not a location is never touched": {
			entries: []entry{
				{ID: "1", List: "blocklist", Address: "10.0.0.5", Comment: "blocked by hand"},
				{ID: "2", List: "blocklist", Address: "10.0.0.0/8"},
			},
			want: map[string]desire{"10.0.0.5": {list: "usa", name: "Sara phone"}},
			add:  []addition{{"usa", "10.0.0.5", ours}},
		},
		"ranges, networks and names in a location list are not peers, and stay": {
			entries: []entry{
				{ID: "1", List: "usa", Address: "10.0.0.0/24"},
				{ID: "2", List: "usa", Address: "10.0.0.5-10.0.0.9"},
				{ID: "3", List: "usa", Address: "example.com"},
				{ID: "4", List: "usa", Address: "10.0.0.5/31"},
			},
			want: map[string]desire{"10.0.0.5": {list: "uk", name: "Sara phone"}},
			add:  []addition{{"uk", "10.0.0.5", ours}},
		},
		"a peer's address written as a /32 counts as the peer": {
			entries: []entry{{ID: "1", List: "usa", Address: "10.0.0.5/32", Comment: ours}},
			want:    map[string]desire{"10.0.0.5": {list: "usa", name: "Sara phone"}},
		},
		"nothing chosen, nothing in any list: nothing to do": {},
	} {
		remove, add := plan(tc.entries, tc.want, locLists)
		sort.Strings(remove)
		if !reflect.DeepEqual(remove, tc.remove) && !(len(remove) == 0 && len(tc.remove) == 0) {
			t.Errorf("%s:\n remove %v, want %v", name, remove, tc.remove)
		}
		if !reflect.DeepEqual(add, tc.add) && !(len(add) == 0 && len(tc.add) == 0) {
			t.Errorf("%s:\n add %v, want %v", name, add, tc.add)
		}
	}
}

func TestEveryPeerIsAddedOnceInAStableOrder(t *testing.T) {
	want := map[string]desire{
		"10.0.0.7": {list: "usa", name: "c"}, "10.0.0.2": {list: "uk", name: "a"}, "10.0.0.5": {list: "usa", name: "b"},
	}
	_, add := plan(nil, want, map[string]bool{"usa": true, "uk": true})
	var got []string
	for _, a := range add {
		got = append(got, a.address)
	}
	if !reflect.DeepEqual(got, []string{"10.0.0.2", "10.0.0.5", "10.0.0.7"}) {
		t.Errorf("order = %v, want it sorted so a retry does the same thing", got)
	}
}

func TestOnlyASingleAddressIsAPeer(t *testing.T) {
	for in, want := range map[string]string{
		"10.0.0.5": "10.0.0.5", "10.0.0.5/32": "10.0.0.5", "::1": "::1", "fd00::5/128": "fd00::5",
		"10.0.0.5/24": "", "10.0.0.5-10.0.0.9": "", "example.com": "", "": "", "10.0.0.256": "",
	} {
		got, ok := singleIP(in)
		if got != want || ok != (want != "") {
			t.Errorf("singleIP(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
}
