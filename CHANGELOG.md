# Changelog

Each version's section becomes its release notes on GitHub, and is what a
running panel shows an admin before installing the update. Newest first;
`make release` refuses a tag that has no section here.

## v2.8.1

### Changed

- **The dashboard's location table counts peers, not who is connected.** *Connected
  by location* is now *Peers by location*: how many peers chose each place, with a bar
  for its share of all of them. It no longer says how many of them are online.

### Fixed

- **The graph in a peer's page no longer jumps.** It was asking the server for the
  graph again every second, with the page's own refresh, and blanking for a moment
  each time. It now loads when it is opened or its window is changed, and refreshes
  every 30 seconds.

### Upgrading

Nothing to do: the database is unchanged.

## v2.8.0

### Added

- **Traffic over time on the dashboard.** A graph of what this server carried, over
  the last hour, 24 hours, 7 days or 30 days, with download and upload stacked. It is
  drawn from the minute buckets the dashboard's figures already use, so it is this
  server's own and Reset clears it. Pointing at a bar shows its time and amounts.
- **A traffic graph for each peer.** On a peer's page (so a customer sees their
  own), what it carried through **every server** over 24 hours, 7 days or 30 days,
  by the hour. It is recorded as the traffic happens, not worked out from usage, so
  resetting a peer's or group's usage leaves it alone; deleting the peer removes it.
  A month and a day is kept.
- **Across a fleet, the graph is the whole fleet's.** Nodes report their hours to
  the master as they sync, a day at a time from where the master has got to, so a
  node that was away catches up gradually. A node's panel asks the master for a
  peer's graph, so it shows an error rather than a partial graph while the master is
  unreachable. Anyone who may see a peer may see its graph.

### Notes

- History starts at this update. Nothing earlier was recorded, so a peer's month fills
  in over the following month. The database gains a table for it (about 750,000
  rows for a month of a thousand active peers) and is migrated on start.
- A master and its nodes can be updated in either order. A node updated first sends
  nothing until its master has been updated; a master updated first shows only its
  own hours for a node that has not been.
- Each sync of a node sends the current hour for its active peers again, so a node
  with many active peers sends somewhat more per sync than before.

### Upgrading

Nothing to do beyond updating. The in-panel updater backs up the database first as
usual; an older binary will not open the migrated database, so go back by restoring
that backup.

## v2.7.0

### Added

- **Filter peers by location.** With locations set up, a *Location* picker in the
  Peers filter bar narrows the list to one place, or to the default. The default is
  everyone not in one of the places that exist: peers that never chose, chose the
  default, or chose a place that has since been removed. It combines with the other
  filters, sorting and paging, and is kept in the URL
  (`/peers?location=<key>` or `?location=default`) like they are. It is not shown
  until there is a location to choose.

### Upgrading

Nothing to do: the database is unchanged.

## v2.6.0

### Added

- **Sort peers by location.** With locations set up, the Peers table has a
  *Location* column you can sort on. It sorts by the names customers see, the
  default's among them and ignoring case, and peers in the same place by name.
  Renaming a place moves it in the order; nobody has to choose again. Like Handshake
  it is hidden on narrow screens, and the sort can be bookmarked
  (`/peers?sort=location`).
- **Who is connected to which location.** The dashboard has a *Connected by
  location* section: for each place, how many of its peers are connected now,
  anywhere in the fleet, of how many chose it, and its share of everyone connected.
  The default comes first and the rest in the order you put them in. It counts what
  peers chose in wgui, so a peer you put in a list by hand and that never chose is
  counted under the default. It is not shown until there is a location to choose.

### Upgrading

Nothing to do: the database is unchanged, and nothing appears until locations are set
up under Settings → Locations.

## v2.5.0

### Added

- **Message everyone.** Under Settings → Telegram bot, write a message and send it
  from the bot to every customer who has connected a subscription: for an outage, a
  new server, a price. The page shows how many chats it will reach, asks you to
  confirm, and shows progress while it is sent in the background. A customer with
  several subscriptions is one chat and gets it once. It stays inside Telegram's
  rate limit, waits as long as Telegram asks and then sends the message it was on,
  disconnects anyone who has blocked the bot, and stops with a reason, rather than
  grinding through the list, if Telegram cannot be reached or refuses the token.
  Plain text up to 4000 characters; what was said is not written to the log.
- **Locations.** Customers can choose where their traffic leaves from. It works
  through [mini-net-man](https://github.com/alirezasn3/mini-net-man), which routes
  a client by the address list it is in. Under Settings → Locations you label the
  default (no list), add places with the name customers see and the name of their
  address list, and give each server its router: mini-net-man's address and an API
  token. The connection is tested before it is saved, and the token is never shown
  again. List names are checked against mini-net-man's own rule and refused with the
  reason, not changed.
- **Customers choose** from a *Location* box on their own peer page, or by sending
  `/location` to the bot, which answers with a button for each place for each of
  their subscriptions. Admins, and resellers for their own customers, can choose for
  a peer too. Four new messages under *What the bot says* are the wording of
  `/location`.
- **wgui keeps the router in line, and touches only its own.** It adds and removes
  entries for a single client address in your location lists, and entries it made
  itself (their comment begins `wgui:`). Hand-made entries, networks, ranges,
  domains, other lists, and the entries of a customer who has never chosen are left
  alone. Choosing the default takes the peer out of every location list; a place you
  later remove counts as the default. An unreachable router loses nothing: the
  choice is kept and retried, and Settings says what is wrong. The lists are also
  checked every ten minutes in case someone changed them by hand.
- The choice replicates to nodes like the rest of a peer, and each server updates its
  own router, so one mini-net-man for the whole fleet and one per server both work.

### Notes

- Each pass reads the router's whole address-list table. With very large blocklists
  that is a lot to read, though it only happens on a change and every ten minutes.
- A read-only token passes the connection test but cannot change lists; Settings
  reports it on the first change. Create the token with write access.
- mini-net-man answers only the addresses in its *Allowed client IPs*: add each
  wgui server's.
- Whether a client's existing connections move to the new location depends on your
  mini-net-man rules, not on wgui.
- The progress of a broadcast is kept in memory: restarting the master while one is
  being sent drops the rest of it.

### Upgrading

The database gains a column for each peer's choice and is migrated on start;
a backup is kept by the in-panel updater as usual. Update the master first, then the
nodes. Nothing changes for customers until you set up Locations: no router is
configured, so no list is touched.

## v2.4.0

### Added

- **`/list` as a table.** Telegram added rich messages in June 2026, which can hold
  a table. Switch on *Send /list as a table* under Settings → Telegram bot and a
  group's members go in a two-column table (name, used) under the group's figures,
  with a divider between subscriptions, in one message instead of several. The
  column headings are two more messages you can write in your customers' language,
  and the message is sent right-to-left when your wording is.
- **It is off by default, and falls back safely.** What an older Telegram app shows
  for a rich message is not documented, so try it on your own phone first. If
  Telegram refuses one, the plain list is sent instead, and a list too large for
  one rich message goes as plain text from the start. Names are escaped, and not
  turned into mentions, hashtags or links; the cost is that a link in the `/list`
  message is not tappable when it is a table.

### Changed

- **`/list` shows a group's whole figures, and every member.** A member used to see
  how much its own phone had used next to how much the group had left. It now sees
  what the group has spent in all, what it has left and when it ends, and under that
  a line for each member of the group — including members on other chats — with
  what each has used, adding up to the group's total. Members of one group on the
  same chat are listed once, with their names together. A member now sees the names
  and use of everyone in its group.
- A group with more members than fit in one message is carried over between
  members, never through one.

### Upgrading

Nothing to do: the database is unchanged, and the new settings keep their defaults
on a server whose settings were saved by an earlier version, so tables stay off
until you turn them on. Only the master runs the bot, so update it first.

## v2.3.0

### Added

- **Telegram warnings.** A bot, run by wgui itself, that messages a customer
  before their data or time runs out. Make a bot with @BotFather and paste its
  token into Settings → Telegram bot; wgui checks it with Telegram before keeping
  it, and the token is never shown again or copied to nodes. An admin connects a
  subscription from its page with **Get link**: the customer opens the link in
  Telegram, once, within seven days.
- **Two warnings, each sent once per situation.** One when a subscription has
  this many days left (1 by default), one when it has this much data left (1 GiB
  by default); 0 turns either off. Renewing, resetting usage or reconnecting a
  chat arms them again, and a restart does not repeat what was sent. Peers that
  are already cut off or switched off by hand are not warned, and a group's
  members are warned about the group's limits.
- **`/list`.** A customer can ask the bot where each of their subscriptions
  stands: what they have used, what is left, and when it ends. For a group
  member, used is their own share and left is what the group has left.
- **Wording you control.** Everything the bot says — the confirmation, the
  answer to a bad link, its help, both warnings and both halves of `/list` — is
  plain text with `{placeholders}`, in whatever language your customers read.
- Disconnecting is open to whoever may change a peer, and to the customer for
  their own; a customer who blocks the bot is disconnected automatically.

### Changed

- **Distributors get Peers and Groups only.** The dashboard, and the server pages
  an admin uses, are no longer offered to them, and typing one of their addresses
  goes to Peers. Customers still get just their own page.
- Only admins can make a Telegram link, since it decides whose phone a
  subscription's warnings reach.

### Upgrading

The database upgrades itself on start. Nothing changes until a bot token is set,
and the bot runs on the master only, so update the master first; nodes need
nothing from it and carry Telegram requests to the master on their own. The
master must be able to reach `api.telegram.org` (`HTTPS_PROXY` is honoured).

If you used the old wgui Telegram bot with the same token, stop it first:
Telegram lets only one program read a bot's messages. Connections made through
the old bot are not carried over; each subscription needs a new link.

## v2.2.0

### Added

- **Peers by owner.** The Peers page has an *Owner* picker next to the status,
  group and role filters, listing everyone who owns a peer with how many, plus
  *No owner* for peers nobody is responsible for. Clicking a name in the Owner
  column picks that owner too, and the choice is kept in the link. Admins only;
  a distributor's list is already everything it owns.
- **Sort by owner.** Sorting on the Owner column groups each owner's peers
  together, owners in name order and unowned peers last.

## v2.1.0

### Added

- **Updates from the panel.** Settings has an Updates section listing every
  release newer than the one running, with its changelog, and an Install button.
  The new binary is checked against the release's published checksums and run
  once to prove it works on this machine before anything changes; then the
  database is backed up to `wgui.db.before-<version>`, the running binary is kept
  as `wgui.previous`, and wgui restarts into the new version. Connected peers
  stay connected.
- **Update notices.** Each server checks for new releases shortly after starting
  and every six hours after that. Admins see a banner when one is out, which can
  be dismissed until the next release.

### Upgrading

This is the first version that can update itself, so getting to it is still
done by hand: replace the binary and restart, as described in the README. Every
update after this one can be installed from the panel. Each server updates
itself, so update the master and each node from its own panel.

## v2.0.0

The rewrite: one Go binary with an embedded SQLite database replaces the
MongoDB-backed version. See the README for everything it does, and for
migrating from the old version with `--import-peers` and `--import-groups`.
