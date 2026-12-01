package telegram

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"

	"wgui/internal/config"
	"wgui/internal/store"
)

// A button says which subscription and which place it is for: loc:<who>:<where>.
// A subscription's id is a public key, far too long for the 64 bytes Telegram
// allows, so it is named by a short digest of it; the bot finds it again among the
// subscriptions connected to the chat the button was pressed in, and nowhere else.
const tapPrefix = "loc:"

func peerRef(peerID string) string {
	sum := sha256.Sum256([]byte(peerID))
	return hex.EncodeToString(sum[:4])
}

// locationButtons is the choices for one subscription: the default first, then
// the operator's locations in their order, the current one ticked.
func locationButtons(p store.ChatPeer, loc config.LocationSettings) [][]button {
	ref := peerRef(p.ID)
	row := func(key, label string) []button {
		if p.Location == key || (key == store.DefaultChoice && !isLocation(loc, p.Location)) {
			label = "✓ " + label
		}
		return []button{{Text: label, Data: tapPrefix + ref + ":" + key}}
	}

	rows := [][]button{row(store.DefaultChoice, loc.DefaultLabel)}
	for _, it := range loc.Items {
		rows = append(rows, row(it.Key, it.Label))
	}
	return rows
}

// isLocation reports whether key is one of the operator's locations. A peer that
// never chose, chose the default, or chose a place since removed is in the default.
func isLocation(loc config.LocationSettings, key string) bool {
	_, ok := loc.Find(key)
	return ok
}

// offerLocations sends each subscription connected to the chat a message with its
// choices under it. Each has its own address and so its own way out, which is why
// a customer with a phone and a laptop gets two.
func (b *Bot) offerLocations(ctx context.Context, c *client, chatID int64) {
	settings := b.opt.Settings()
	msgs, loc := settings.Telegram.Messages, settings.Locations
	if len(loc.Items) == 0 {
		b.reply(ctx, c, chatID, msgs.LocationNone)
		return
	}

	peers, err := b.opt.Store.ChatPeers(chatID)
	if err != nil {
		b.opt.Log.Error("listing a chat's subscriptions failed", "error", err)
		return
	}
	if len(peers) == 0 {
		b.reply(ctx, c, chatID, msgs.ListEmpty)
		return
	}
	for _, p := range peers {
		text := render(msgs.Location, map[string]string{"name": p.Name, "location": loc.Label(p.Location)})
		if err := c.sendKeyboard(ctx, chatID, text, locationButtons(p, loc)); err != nil && ctx.Err() == nil {
			b.opt.Log.Warn("replying on telegram failed", "error", describe(err))
		}
	}
}

// handleTap acts on a button being pressed.
func (b *Bot) handleTap(ctx context.Context, c *client, q *callbackQuery) {
	answer := func(text string) {
		if err := c.answerCallback(ctx, q.ID, text); err != nil && ctx.Err() == nil {
			b.opt.Log.Warn("answering a button failed", "error", describe(err))
		}
	}
	// Only a private chat is ever spoken to, and only this bot's own buttons mean
	// anything. Either way the tap is acknowledged, so it stops spinning.
	if q.Message == nil || q.Message.Chat.Type != "private" || !strings.HasPrefix(q.Data, tapPrefix) {
		answer("")
		return
	}
	ref, key, ok := strings.Cut(strings.TrimPrefix(q.Data, tapPrefix), ":")
	if !ok {
		answer("")
		return
	}

	chatID := q.Message.Chat.ID
	settings := b.opt.Settings()
	msgs, loc := settings.Telegram.Messages, settings.Locations

	peers, err := b.opt.Store.ChatPeers(chatID)
	if err != nil {
		b.opt.Log.Error("listing a chat's subscriptions failed", "error", err)
		answer("")
		return
	}
	var peer *store.ChatPeer
	for i := range peers {
		if peerRef(peers[i].ID) == ref {
			peer = &peers[i]
			break
		}
	}
	// The subscription is not one of this chat's — or no longer is — so there is
	// nothing to change and nothing to say about it.
	if peer == nil {
		answer(msgs.Invalid)
		return
	}
	if key != store.DefaultChoice && !isLocation(loc, key) {
		answer(msgs.LocationGone)
		return
	}

	if peer.Location != key {
		if err := b.opt.Store.SetPeerLocation(peer.ID, key); err != nil {
			b.opt.Log.Error("saving a location failed", "error", err)
			answer("")
			return
		}
		peer.Location = key
		b.opt.Log.Info("location chosen", "peer", peer.Name, "location", loc.Label(key), "via", "telegram")
		if b.opt.LocationChanged != nil {
			b.opt.LocationChanged()
		}
	}
	answer(render(msgs.LocationChanged, map[string]string{"name": peer.Name, "location": loc.Label(key)}))

	// Show where it is now, on the message the button was on. Telegram refuses to
	// edit a message into what it already says, which is what tapping the current
	// place does, and that is nothing to report.
	text := render(msgs.Location, map[string]string{"name": peer.Name, "location": loc.Label(key)})
	if err := c.editKeyboard(ctx, chatID, q.Message.MessageID, text, locationButtons(*peer, loc)); err != nil && ctx.Err() == nil {
		var apiErr *APIError
		if !(errors.As(err, &apiErr) && strings.Contains(apiErr.Description, "not modified")) {
			b.opt.Log.Warn("editing a message failed", "error", describe(err))
		}
	}
}
