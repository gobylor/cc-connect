package core

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

type steerSession struct {
	*queuingAgentSession
	steered []string
	images  int
	result  SteerResult
	err     error
}

func (s *steerSession) SupportsBusySteer() bool { return true }

func (s *steerSession) SendBusySteer(_ context.Context, text, _ string, images []ImageAttachment, _ []FileAttachment) (SteerResult, error) {
	s.sendMu.Lock()
	defer s.sendMu.Unlock()
	s.steered = append(s.steered, text)
	s.images += len(images)
	return s.result, s.err
}

func (s *steerSession) steeredTexts() []string {
	s.sendMu.Lock()
	defer s.sendMu.Unlock()
	return append([]string(nil), s.steered...)
}

const steerKey = "test:ch:user1"

// startSteerTurn sends "first" and returns while its turn is running.
func startSteerTurn(t *testing.T, mode string) (*Engine, *stubPlatformEngine, *steerSession) {
	t.Helper()
	p := &stubPlatformEngine{n: "test"}
	s := &steerSession{queuingAgentSession: newQueuingSession("steer"), result: SteerResult{Disposition: SteerQueued}}
	e := NewEngine("test", &controllableAgent{nextSession: s}, []Platform{p}, "", LangEnglish)
	e.SetBusyMessageMode(mode)
	t.Cleanup(func() {
		e.cancel()
		waitForSessionIdle(t, e.sessions.GetOrCreateActive(steerKey))
	})
	e.handleMessage(p, &Message{SessionKey: steerKey, UserID: "user1", MessageID: "m1", Content: "first", ReplyCtx: "c1"})
	waitForQueuedSends(t, s.queuingAgentSession, 1)
	deadline := time.Now().Add(2 * time.Second)
	for !steerState(e).steerableNow() {
		if time.Now().After(deadline) {
			t.Fatal("the turn never became steerable")
		}
		time.Sleep(5 * time.Millisecond)
	}
	return e, p, s
}

func steerState(e *Engine) *interactiveState {
	e.interactiveMu.Lock()
	defer e.interactiveMu.Unlock()
	return e.interactiveStates[steerKey]
}

func (s *interactiveState) steerableNow() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.steerable
}

func queuedTexts(e *Engine) []string {
	st := steerState(e)
	st.mu.Lock()
	defer st.mu.Unlock()
	var out []string
	for _, q := range st.pendingMessages {
		out = append(out, q.content)
	}
	return out
}

func second(images ...ImageAttachment) *Message {
	return &Message{SessionKey: steerKey, UserID: "user1", MessageID: "m2", Content: "second", ReplyCtx: "c2", Images: images}
}

func TestBusySteer_JoinsTheRunningTurn(t *testing.T) {
	e, p, s := startSteerTurn(t, " Steer ")
	accepted := 0
	msg := second(ImageAttachment{MimeType: "image/png", Data: []byte("x")})
	msg.OnAccepted = func() { accepted++ }
	e.handleMessage(p, msg)

	if got := s.steeredTexts(); len(got) != 1 || !strings.Contains(got[0], "second") || s.images != 1 {
		t.Fatalf("steered %q with %d images, want the second message with its image", got, s.images)
	}
	if q := queuedTexts(e); len(q) != 0 {
		t.Fatalf("queued %q, want nothing: it would be answered twice", q)
	}
	if accepted != 1 {
		t.Fatalf("accepted callback ran %d times, want 1", accepted)
	}
	if sent := strings.Join(p.getSent(), "\n"); !strings.Contains(sent, e.i18n.T(MsgSteerQueued)) || strings.Contains(sent, e.i18n.T(MsgMessageQueued)) {
		t.Fatalf("replies = %q", sent)
	}

	s.events <- Event{Type: EventResult, Content: "both done", Done: true}
	session := e.sessions.GetOrCreateActive(steerKey)
	waitForSessionIdle(t, session)
	var history []string
	for _, h := range session.GetHistory(0) {
		history = append(history, h.Role+":"+h.Content)
	}
	if got := strings.Join(history, "|"); got != "user:first|user:second|assistant:both done" {
		t.Fatalf("history = %s", got)
	}
}

func TestBusySteer_QueuesWhenItCannotJoin(t *testing.T) {
	rejected := &SteerNotAcceptedError{Err: errors.New("no turn is running")}
	for name, tc := range map[string]struct {
		mode    string
		prepare func(e *Engine, s *steerSession)
		msg     *Message
		tried   int
	}{
		"default mode": {mode: ""},
		"rejected":     {mode: "steer", tried: 1, prepare: func(_ *Engine, s *steerSession) { s.err = rejected }},
		"compressing": {mode: "steer", prepare: func(e *Engine, _ *steerSession) {
			st := steerState(e)
			st.mu.Lock()
			st.steerable = false
			st.mu.Unlock()
		}},
		"muted job": {mode: "steer", prepare: func(e *Engine, _ *steerSession) {
			st := steerState(e)
			st.mu.Lock()
			st.platform = &mutePlatform{Platform: st.platform}
			st.mu.Unlock()
		}},
		"image while a question is open": {mode: "steer", msg: &Message{SessionKey: steerKey, UserID: "user1", MessageID: "m2", ReplyCtx: "c2", Images: []ImageAttachment{{Data: []byte("x")}}}, prepare: func(e *Engine, _ *steerSession) {
			st := steerState(e)
			st.mu.Lock()
			st.pending = &pendingPermission{Questions: []UserQuestion{{Question: "which?"}}, Resolved: make(chan struct{})}
			st.mu.Unlock()
		}},
		"behind a queued message": {mode: "steer", prepare: func(e *Engine, _ *steerSession) {
			st := steerState(e)
			st.mu.Lock()
			st.pendingMessages = append(st.pendingMessages, queuedMessage{content: "earlier", platform: st.platform})
			st.mu.Unlock()
		}},
	} {
		t.Run(name, func(t *testing.T) {
			e, p, s := startSteerTurn(t, tc.mode)
			if tc.prepare != nil {
				tc.prepare(e, s)
			}
			msg := tc.msg
			if msg == nil {
				msg = second()
			}
			e.handleMessage(p, msg)
			if got := len(s.steeredTexts()); got != tc.tried {
				t.Fatalf("tried to steer %d times, want %d", got, tc.tried)
			}
			if q := queuedTexts(e); len(q) == 0 || q[len(q)-1] != msg.Content {
				t.Fatalf("queue = %q, want the second message last", q)
			}
		})
	}
}

// The agent may have read it: sending it again could run it twice.
func TestBusySteer_UnconfirmedIsReportedNotReplayed(t *testing.T) {
	e, p, s := startSteerTurn(t, "steer")
	s.result, s.err = SteerResult{Disposition: SteerUnconfirmed}, errors.New("no record")
	e.handleMessage(p, second())
	if q := queuedTexts(e); len(q) != 0 {
		t.Fatalf("queued %q, want nothing", q)
	}
	if sent := strings.Join(p.getSent(), "\n"); !strings.Contains(sent, e.i18n.T(MsgSteerDeliveryUnknown)) {
		t.Fatalf("replies = %q", sent)
	}
}

func TestBusySteer_NotSteerableOnceTheTurnEnded(t *testing.T) {
	e, _, s := startSteerTurn(t, "steer")
	st := steerState(e)
	s.events <- Event{Type: EventResult, Content: "done", Done: true}
	waitForSessionIdle(t, e.sessions.GetOrCreateActive(steerKey))
	if st.steerableNow() {
		t.Fatal("still steerable after the turn ended")
	}
}
