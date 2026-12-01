// Package location keeps a router's address lists in line with where customers
// have chosen their traffic should leave from.
//
// The router is mini-net-man, which routes by address list: a client whose
// address is in the "usa" list is sent out through the USA server, and one in no
// list through the default. Choosing a location is therefore nothing more than
// being in one list and out of the others, and this package makes that so.
package location

import (
	"net"
	"sort"
	"strings"
)

// marker begins the comment of every entry this package adds. It is how it knows,
// later, which entries are its own to remove: an operator's hand-made entries
// carry whatever comment they carry, and are only ever touched when the peer they
// are for has itself asked for something else.
const marker = "wgui:"

// entry is one row of mini-net-man's address lists.
type entry struct {
	ID       string `json:"id,omitempty"`
	List     string `json:"list"`
	Address  string `json:"address"`
	Comment  string `json:"comment,omitempty"`
	Disabled bool   `json:"disabled,omitempty"`
}

// addition is an entry to be made.
type addition struct{ list, address, comment string }

// desire is where one peer's address should be: the list a location names, or ""
// for none of them.
type desire struct{ list, name string }

func (e entry) ours() bool { return strings.HasPrefix(e.Comment, marker) }

// singleIP returns the address if text is exactly one: a bare address, or one
// written with a /32 (or /128). A network, a range or a name is not a peer.
func singleIP(text string) (string, bool) {
	if ip := net.ParseIP(text); ip != nil {
		return ip.String(), true
	}
	if ip, n, err := net.ParseCIDR(text); err == nil {
		if ones, bits := n.Mask.Size(); ones == bits {
			return ip.String(), true
		}
	}
	return "", false
}

// plan works out what to remove and what to add. want is keyed by address and
// holds every peer that has chosen; locLists names the lists that are locations.
//
// It touches only two kinds of entry. One is an entry for the address of a peer
// that has chosen, in a location list, that is not the list it chose: that peer
// is being moved, and being left in the old list as well would send its traffic
// two ways. The other is an entry this package made that no longer stands for
// anything — the peer chose again, or stopped choosing, or was deleted, or the
// list is no longer a location. Everything else is the operator's, and stays.
func plan(entries []entry, want map[string]desire, locLists map[string]bool) (remove []string, add []addition) {
	placed := map[string]bool{}
	for _, e := range entries {
		ip, single := singleIP(e.Address)
		d, chosen := want[ip]

		if single && chosen && locLists[e.List] {
			if e.List == d.list {
				placed[ip] = true
			} else {
				remove = append(remove, e.ID)
			}
			continue
		}
		if e.ours() {
			remove = append(remove, e.ID)
		}
	}

	for ip, d := range want {
		if d.list != "" && !placed[ip] {
			add = append(add, addition{list: d.list, address: ip, comment: marker + " " + d.name})
		}
	}
	// A retry should do what the first attempt did, in the same order.
	sort.Slice(add, func(i, j int) bool { return add[i].address < add[j].address })
	return remove, add
}
