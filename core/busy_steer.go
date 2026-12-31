package core

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"
)

// busySteerAckTimeout bounds how long a message waits for the agent to confirm it.
const busySteerAckTimeout = 30 * time.Second

// SetBusyMessageMode chooses what happens to a message that arrives while a
// turn is running: "steer" adds it to that turn, anything else queues it.
func (e *Engine) SetBusyMessageMode(mode string) {
	e.busyMessageSteer.Store(strings.EqualFold(strings.TrimSpace(mode), "steer"))
}

// steerBusyMessage hands the message to the running turn. False means the
// agent did not get it and the caller should queue it as usual.
func (e *Engine) steerBusyMessage(p Platform, msg *Message, session *Session, sessions *SessionManager, interactiveKey string) bool {
	if !e.busyMessageSteer.Load() {
		return false
	}
	e.interactiveMu.Lock()
	state := e.interactiveStates[interactiveKey]
	e.interactiveMu.Unlock()
	if state == nil {
		return false
	}
	state.mu.Lock()
	sender, ok := state.agentSession.(BusySteerSender)
	// A muted job discards its output, and with it the answer to this message.
	_, muted := state.platform.(*mutePlatform)
	ok = ok && state.steerable && !state.stopped && !muted && state.pending == nil && len(state.pendingMessages) == 0
	state.mu.Unlock()
	if !ok || !sender.SupportsBusySteer() {
		return false
	}

	ctx, cancel := context.WithTimeout(e.ctx, busySteerAckTimeout)
	defer cancel()
	prompt := e.buildSenderPrompt(msg.Content, msg.UserID, msg.UserName, msg.Platform, msg.SessionKey, msg.ChannelKey)
	_, err := sender.SendBusySteer(ctx, prompt, msg.MessageID, msg.Images, msg.Files)
	var rejected *SteerNotAcceptedError
	if errors.As(err, &rejected) {
		slog.Info("message did not join the running turn; queueing it", "session", msg.SessionKey, "reason", err)
		return false
	}

	e.noteUserMessageAccepted(interactiveKey, msg.UserMessageTimeMs)
	session.TouchUserActivity()
	session.AddHistory("user", msg.Content)
	sessions.Save()
	runMessageAccepted(msg)
	if err != nil {
		// The agent may have it, so sending it again could run it twice.
		slog.Warn("message sent to the running turn, but not confirmed", "session", msg.SessionKey, "error", err)
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgSteerDeliveryUnknown))
		return true
	}
	slog.Info("message joined the running turn", "session", msg.SessionKey, "msg_id", msg.MessageID)
	e.reply(p, msg.ReplyCtx, e.i18n.T(MsgSteerQueued))
	return true
}
