package config

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

// DefaultLocationKey is what a peer's location is set to when it has chosen to
// use the default: no address list at all. It cannot be the key of a location
// an operator defines. A peer that has never chosen has "" instead, which means
// wgui leaves it alone — anything an operator did by hand stays as it was.
const DefaultLocationKey = "default"

const (
	maxLocations   = 20
	maxLabelRunes  = 40
	defaultLabel   = "Default"
	maxCommentName = 80
)

// A list name is what mini-net-man accepts: a letter first, then letters, digits
// and _ - . , at most 24 characters. Refusing anything else here means a typo is
// caught when it is typed, not when a customer's change silently fails.
var (
	listNamePattern    = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]{0,23}$`)
	locationKeyPattern = regexp.MustCompile(`^[a-z0-9]{1,16}$`)
)

// Location is a place a customer's traffic can leave from: what they are shown,
// and the mini-net-man address list their address is put in to send it there.
type Location struct {
	// Key identifies the location for good. A peer's choice is stored by it, so
	// renaming a location or moving it to another list does not lose anyone's
	// choice. Assigned when the location is added; never shown.
	Key   string `json:"key"`
	Label string `json:"label"`
	List  string `json:"list"`
}

// LocationSettings are the places customers can choose between, and what to call
// the one they are in when they have chosen none.
type LocationSettings struct {
	DefaultLabel string     `json:"defaultLabel"`
	Items        []Location `json:"items"`
}

// Normalize trims what was typed and gives the default a name. It repairs only
// what cannot be wrong: whether a list name is valid is Validate's to say, because
// quietly dropping a location would take its customers' choice with it.
func (l *LocationSettings) Normalize() {
	l.DefaultLabel = clipRunes(strings.TrimSpace(l.DefaultLabel), maxLabelRunes)
	if l.DefaultLabel == "" {
		l.DefaultLabel = defaultLabel
	}
	if l.Items == nil {
		l.Items = []Location{}
	}
	for i := range l.Items {
		l.Items[i].Key = strings.TrimSpace(l.Items[i].Key)
		l.Items[i].Label = strings.TrimSpace(l.Items[i].Label)
		l.Items[i].List = strings.TrimSpace(l.Items[i].List)
	}
}

// AssignKeys gives every location that has none a new one.
func (l *LocationSettings) AssignKeys() error {
	used := map[string]bool{DefaultLocationKey: true}
	for _, it := range l.Items {
		used[it.Key] = true
	}
	for i := range l.Items {
		for l.Items[i].Key == "" {
			raw := make([]byte, 4)
			if _, err := rand.Read(raw); err != nil {
				return err
			}
			if key := hex.EncodeToString(raw); !used[key] {
				l.Items[i].Key = key
				used[key] = true
			}
		}
	}
	return nil
}

// Validate says what is wrong with the locations, in words for the person who
// typed them, or nil.
func (l LocationSettings) Validate() error {
	if len(l.Items) > maxLocations {
		return fmt.Errorf("at most %d locations", maxLocations)
	}
	labels := map[string]bool{strings.ToLower(l.DefaultLabel): true}
	lists := map[string]bool{}
	keys := map[string]bool{}
	for i, it := range l.Items {
		name := it.Label
		if name == "" {
			name = fmt.Sprintf("number %d", i+1)
		}
		switch {
		case it.Label == "":
			return fmt.Errorf("location %s has no name for customers to see", name)
		case utf8.RuneCountInString(it.Label) > maxLabelRunes:
			return fmt.Errorf("location %q: a name can be at most %d characters", it.Label, maxLabelRunes)
		case labels[strings.ToLower(it.Label)]:
			return fmt.Errorf("location %q: two locations, or one and the default, have the same name", it.Label)
		case !listNamePattern.MatchString(it.List):
			return fmt.Errorf("location %q: the list name %q must start with a letter and use only letters, digits and _ - . (at most 24 characters)", it.Label, it.List)
		case lists[strings.ToLower(it.List)]:
			return fmt.Errorf("location %q: the list %q is used by another location", it.Label, it.List)
		case !locationKeyPattern.MatchString(it.Key) || it.Key == DefaultLocationKey:
			return fmt.Errorf("location %q has no valid key", it.Label)
		case keys[it.Key]:
			return fmt.Errorf("location %q repeats another's key", it.Label)
		}
		labels[strings.ToLower(it.Label)] = true
		lists[strings.ToLower(it.List)] = true
		keys[it.Key] = true
	}
	return nil
}

// Find returns the location with the key, if there is one.
func (l LocationSettings) Find(key string) (Location, bool) {
	for _, it := range l.Items {
		if it.Key == key {
			return it, true
		}
	}
	return Location{}, false
}

// Label is what to call the location a key stands for. A peer that never chose,
// chose the default, or chose a location that has since been removed is in the
// default one.
func (l LocationSettings) Label(key string) string {
	if it, ok := l.Find(key); ok {
		return it.Label
	}
	return l.DefaultLabel
}

// CommentName is a peer's name as it goes in an address list's comment, cut so a
// very long one cannot be refused for its length.
func CommentName(name string) string {
	return clipRunes(strings.Join(strings.Fields(name), " "), maxCommentName)
}

func clipRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// SortOrder is every location's key, the default's included, in the order of
// what they are called, ignoring case. It is what a list of peers is sorted by
// when it is sorted by location.
func (l LocationSettings) SortOrder() []string {
	type named struct{ key, label string }
	all := []named{{DefaultLocationKey, strings.ToLower(l.DefaultLabel)}}
	for _, it := range l.Items {
		all = append(all, named{it.Key, strings.ToLower(it.Label)})
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].label < all[j].label })
	keys := make([]string, len(all))
	for i, n := range all {
		keys[i] = n.key
	}
	return keys
}

// Keys are the keys of the locations that exist, not counting the default.
func (l LocationSettings) Keys() []string {
	keys := make([]string, len(l.Items))
	for i, it := range l.Items {
		keys[i] = it.Key
	}
	return keys
}
