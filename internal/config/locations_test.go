package config

import (
	"strings"
	"testing"
)

// loc makes a location with a valid key derived from its list name.
func loc(label, list string) Location {
	key := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, strings.ToLower(list))
	return Location{Key: key, Label: label, List: list}
}

func TestLocationsAreRefusedNotRepaired(t *testing.T) {
	for name, tc := range map[string]struct {
		items []Location
		want  string // a word the message must say
	}{
		"no name":            {[]Location{{Key: "a1", Label: "", List: "usa"}}, "no name"},
		"list with a space":  {[]Location{loc("USA", "usa list")}, "list name"},
		"list starts digit":  {[]Location{loc("USA", "1usa")}, "list name"},
		"list too long":      {[]Location{loc("USA", strings.Repeat("a", 25))}, "list name"},
		"list in persian":    {[]Location{loc("USA", "آمریکا")}, "list name"},
		"same list twice":    {[]Location{loc("USA", "usa"), loc("America", "USA")}, "another location"},
		"same name twice":    {[]Location{loc("USA", "usa"), loc("usa", "us2")}, "same name"},
		"named like default": {[]Location{loc("DEFAULT", "usa")}, "same name"},
		"reserved key":       {[]Location{{Key: "default", Label: "USA", List: "usa"}}, "key"},
		"missing key":        {[]Location{{Label: "USA", List: "usa"}}, "key"},
		"repeated key":       {[]Location{{Key: "a1", Label: "USA", List: "usa"}, {Key: "a1", Label: "UK", List: "uk"}}, "key"},
		"too many":           {manyLocations(21), "at most"},
	} {
		s := LocationSettings{DefaultLabel: "default", Items: tc.items}
		err := s.Validate()
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want an error mentioning %q", name, err, tc.want)
		}
	}

	good := LocationSettings{DefaultLabel: "Germany", Items: []Location{loc("USA", "usa"), loc("آمریکا", "us-2"), loc("UK", "United.Kingdom_1")}}
	if err := good.Validate(); err != nil {
		t.Errorf("a valid set was refused: %v", err)
	}
}

func manyLocations(n int) []Location {
	var out []Location
	for i := 0; i < n; i++ {
		out = append(out, Location{Key: strings.Repeat("a", 1) + string(rune('a'+i)), Label: strings.Repeat("L", 1) + string(rune('a'+i)), List: "l" + string(rune('a'+i))})
	}
	return out
}

func TestNormalizingLocationsTrimsAndNamesTheDefault(t *testing.T) {
	l := LocationSettings{DefaultLabel: "   ", Items: []Location{{Key: " ab ", Label: "  USA  ", List: " usa "}}}
	l.Normalize()
	if l.DefaultLabel != "Default" || l.Items[0] != (Location{Key: "ab", Label: "USA", List: "usa"}) {
		t.Errorf("normalized = %+v", l)
	}
	var nilItems LocationSettings
	nilItems.Normalize()
	if nilItems.Items == nil {
		t.Error("no locations should be an empty list, which is what the panel's JSON needs")
	}
	long := LocationSettings{DefaultLabel: strings.Repeat("س", 100)}
	long.Normalize()
	if n := len([]rune(long.DefaultLabel)); n != 40 {
		t.Errorf("default label has %d characters, want it cut to 40 by characters, not bytes", n)
	}
}

func TestAddedLocationsGetKeysThatNeverCollide(t *testing.T) {
	l := LocationSettings{DefaultLabel: "d", Items: []Location{{Key: "keep", Label: "A", List: "a"}, {Label: "B", List: "b"}, {Label: "C", List: "c"}}}
	if err := l.AssignKeys(); err != nil {
		t.Fatal(err)
	}
	if l.Items[0].Key != "keep" {
		t.Error("an existing key was replaced, which would lose everyone's choice of that location")
	}
	if err := l.Validate(); err != nil {
		t.Errorf("assigned keys do not validate: %v", err)
	}
}

func TestWhatALocationIsCalled(t *testing.T) {
	l := LocationSettings{DefaultLabel: "Germany", Items: []Location{{Key: "ab", Label: "USA", List: "usa"}}}
	for key, want := range map[string]string{
		"ab": "USA", "": "Germany", DefaultLocationKey: "Germany",
		"removed": "Germany", // chose a location that has since been taken away
	} {
		if got := l.Label(key); got != want {
			t.Errorf("Label(%q) = %q, want %q", key, got, want)
		}
	}
	if CommentName("  Sara   phone \n 2 ") != "Sara phone 2" || len([]rune(CommentName(strings.Repeat("س", 500)))) != 80 {
		t.Error("a name in a comment is not collapsed to one line and cut by characters")
	}
}

// What an operator defined is policy, so a node follows its master's.
func TestANodeFollowsTheMastersLocations(t *testing.T) {
	master := DefaultSettings()
	master.Locations = LocationSettings{DefaultLabel: "Germany", Items: []Location{{Key: "ab", Label: "USA", List: "usa"}}}
	node := DefaultSettings()
	node.PublicAddress = "node.example.com"

	adopted := node.AdoptShared(master)
	if adopted.Locations.DefaultLabel != "Germany" || len(adopted.Locations.Items) != 1 || adopted.PublicAddress != "node.example.com" {
		t.Errorf("adopted = %+v", adopted.Locations)
	}
}

// A sort by location is by what customers read, the default's name among them.
func TestLocationsSortByWhatTheyAreCalled(t *testing.T) {
	l := LocationSettings{DefaultLabel: "germany", Items: []Location{
		{Key: "k1", Label: "USA", List: "usa"}, {Key: "k2", Label: "Austria", List: "at"},
		{Key: "k3", Label: "آمریکا", List: "us2"}, {Key: "k4", Label: "UK", List: "uk"},
	}}
	got := strings.Join(l.SortOrder(), " ")
	// Case does not matter, and Persian comes after Latin as its code points do.
	if want := "k2 " + DefaultLocationKey + " k4 k1 k3"; got != want {
		t.Errorf("order = %q, want %q", got, want)
	}
	if only := (LocationSettings{DefaultLabel: "x"}).SortOrder(); len(only) != 1 || only[0] != DefaultLocationKey {
		t.Errorf("with no locations the order is %v, want just the default", only)
	}
}
