package telegram

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
)

// maxBroadcastRunes keeps a message inside Telegram's 4096-character limit with
// room to spare. Characters, not bytes: a message in Persian is not shorter for
// being written in a script that takes two bytes a letter.
const maxBroadcastRunes = 4000

// broadcastGiveUpAfter is how many sends in a row may fail without an answer from
// Telegram before the rest are not tried. Each would wait out a timeout, so a list
// of hundreds would take hours to fail one chat at a time.
const broadcastGiveUpAfter = 5

// maxRateLimitRetries is how many times one chat is retried after being told to
// slow down, before it is counted as failed and the next is tried.
const maxRateLimitRetries = 5

var (
	ErrBroadcastBusy    = errors.New("a message is already being sent; wait for it to finish")
	ErrEmptyBroadcast   = errors.New("write a message to send")
	ErrBroadcastTooLong = fmt.Errorf("a message can be at most %d characters", maxBroadcastRunes)
	ErrNobodyConnected  = errors.New("nobody is connected to the bot yet, so there is nobody to send to")
	ErrNotRunning       = errors.New("the bot is not running yet; try again in a moment")
)

// BroadcastStatus is how a message to everyone is going, or how it went.
type BroadcastStatus struct {
	// State is "idle" before any message has been sent, "sending", "done", or
	// "failed" when it stopped before reaching everyone, with Error saying why.
	State string `json:"state"`
	// Total is how many chats it is going to, and the rest how it went with them.
	// Blocked are those that had blocked the bot: they are disconnected, and are
	// not failures, since there is nothing to be done for them.
	Total      int    `json:"total"`
	Sent       int    `json:"sent"`
	Failed     int    `json:"failed"`
	Blocked    int    `json:"blocked"`
	StartedAt  int64  `json:"startedAt"`
	FinishedAt int64  `json:"finishedAt"`
	Error      string `json:"error,omitempty"`
}

// BroadcastStatus reports the broadcast under way, or the last to finish.
func (b *Bot) BroadcastStatus() BroadcastStatus {
	b.jobMu.Lock()
	defer b.jobMu.Unlock()
	st := b.job
	if st.State == "" {
		st.State = "idle"
	}
	return st
}

// StartBroadcast sends text to every chat that has a peer connected to it, one
// message each, in the background, and returns at once; BroadcastStatus follows
// it. Plain text, like everything else the bot says.
func (b *Bot) StartBroadcast(text string) (BroadcastStatus, error) {
	text = strings.TrimSpace(text)
	switch {
	case text == "":
		return BroadcastStatus{}, ErrEmptyBroadcast
	case utf8.RuneCountInString(text) > maxBroadcastRunes:
		return BroadcastStatus{}, ErrBroadcastTooLong
	}

	token, _, err := b.opt.Store.TelegramToken()
	if err != nil {
		return BroadcastStatus{}, err
	}
	if token == "" {
		return BroadcastStatus{}, ErrNotConfigured
	}
	chats, err := b.opt.Store.TelegramChats()
	if err != nil {
		return BroadcastStatus{}, err
	}
	if len(chats) == 0 {
		return BroadcastStatus{}, ErrNobodyConnected
	}

	b.mu.Lock()
	ctx := b.runCtx
	b.mu.Unlock()
	if ctx == nil || ctx.Err() != nil {
		return BroadcastStatus{}, ErrNotRunning
	}

	b.jobMu.Lock()
	if b.job.State == "sending" {
		b.jobMu.Unlock()
		return BroadcastStatus{}, ErrBroadcastBusy
	}
	b.job = BroadcastStatus{State: "sending", Total: len(chats), StartedAt: time.Now().UnixMilli()}
	started := b.job
	b.jobMu.Unlock()

	b.opt.Log.Info("sending a message to everyone", "chats", len(chats))
	go b.broadcast(ctx, newClient(b.opt.API, token, b.opt.Client), chats, text)
	return started, nil
}

// How a send to one chat ended.
type delivery int

const (
	delivered delivery = iota
	chatBlocked
	chatFailed
	noAnswer     // no answer from Telegram at all
	tokenRefused // Telegram does not know the bot
	interrupted  // the bot is shutting down
)

func (b *Bot) broadcast(ctx context.Context, c *client, chats []int64, text string) {
	silent := 0
	for _, chat := range chats {
		result, err := b.deliver(ctx, c, chat, text)

		switch result {
		case interrupted:
			b.finishBroadcast("failed", "the bot was stopped before every chat was reached")
			return
		case tokenRefused:
			b.finishBroadcast("failed", describe(err))
			return
		case delivered:
			silent = 0
			b.tally(func(s *BroadcastStatus) { s.Sent++ })
		case chatBlocked:
			silent = 0
			n, _ := b.opt.Store.UnlinkChat(chat)
			b.opt.Log.Info("telegram chat is closed, disconnecting it", "peers", n)
			b.tally(func(s *BroadcastStatus) { s.Blocked++ })
		case chatFailed:
			silent = 0
			b.opt.Log.Warn("a message to everyone did not reach a chat", "error", describe(err))
			b.tally(func(s *BroadcastStatus) { s.Failed++ })
		case noAnswer:
			silent++
			b.tally(func(s *BroadcastStatus) { s.Failed++ })
			if silent >= broadcastGiveUpAfter {
				b.finishBroadcast("failed", describe(err))
				return
			}
		}

		if !sleep(ctx, b.opt.SendGap) {
			b.finishBroadcast("failed", "the bot was stopped before every chat was reached")
			return
		}
	}
	b.finishBroadcast("done", "")
}

func (b *Bot) tally(f func(*BroadcastStatus)) {
	b.jobMu.Lock()
	f(&b.job)
	b.jobMu.Unlock()
}

func (b *Bot) finishBroadcast(state, reason string) {
	b.jobMu.Lock()
	b.job.State, b.job.Error, b.job.FinishedAt = state, reason, time.Now().UnixMilli()
	st := b.job
	b.jobMu.Unlock()
	b.opt.Log.Info("message to everyone finished", "state", state, "sent", st.Sent,
		"failed", st.Failed, "blocked", st.Blocked, "error", reason)
}

// deliver sends one message, waiting out a rate limit as often as Telegram asks.
func (b *Bot) deliver(ctx context.Context, c *client, chat int64, text string) (delivery, error) {
	for attempt := 0; ; attempt++ {
		err := c.sendMessage(ctx, chat, text)
		if err == nil {
			return delivered, nil
		}
		if ctx.Err() != nil {
			return interrupted, err
		}

		var apiErr *APIError
		if !errors.As(err, &apiErr) {
			return noAnswer, err
		}
		switch {
		case apiErr.Code == http.StatusUnauthorized:
			return tokenRefused, err
		case apiErr.blocked():
			return chatBlocked, err
		case apiErr.Code == http.StatusTooManyRequests && attempt < maxRateLimitRetries:
			if !sleep(ctx, time.Duration(min(max(apiErr.RetryAfter, 1), 30))*time.Second) {
				return interrupted, err
			}
		default:
			return chatFailed, err
		}
	}
}
