package web

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/gateway"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/platform/webpush"
)

type fakeHub struct{ sess *gateway.HandoffSession }

func (f fakeHub) SessionFor(uuid.UUID) (*gateway.HandoffSession, bool) {
	return f.sess, f.sess != nil
}

type memPushStore struct {
	subs map[uuid.UUID][]webpush.Subscription
}

func (m *memPushStore) Upsert(_ context.Context, userID uuid.UUID, sub webpush.Subscription) error {
	m.subs[userID] = append(m.subs[userID], sub)
	return nil
}

func (m *memPushStore) Delete(_ context.Context, userID uuid.UUID, endpoint string) error {
	var kept []webpush.Subscription
	for _, s := range m.subs[userID] {
		if s.Endpoint != endpoint {
			kept = append(kept, s)
		}
	}
	m.subs[userID] = kept
	return nil
}

func (m *memPushStore) DeleteEndpoint(_ context.Context, _ string) error {
	return nil
}

func (m *memPushStore) ByUser(_ context.Context, userID uuid.UUID) ([]webpush.Subscription, error) {
	return m.subs[userID], nil
}

func TestPushEndpoints(t *testing.T) {
	store := &memPushStore{subs: make(map[uuid.UUID][]webpush.Subscription)}
	srv := &Server{
		PushStore:      store,
		VAPIDPublicKey: "test-vapid-public-key-base64",
	}
	mux := http.NewServeMux()
	srv.Register(mux)

	// GET /push/key
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/push/key", nil)
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("GET /push/key: got %d, want %d", rec.Code, http.StatusOK)
	}
	var keyResp map[string]string
	_ = json.Unmarshal(rec.Body.Bytes(), &keyResp)
	if keyResp["publicKey"] != "test-vapid-public-key-base64" {
		t.Errorf("expected public key in response, got: %v", keyResp)
	}

	// GET /sw.js
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/sw.js", nil)
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /sw.js: got %d, want %d", rec.Code, http.StatusOK)
	}
	if rec.Header().Get("Service-Worker-Allowed") != "/" {
		t.Errorf("expected Service-Worker-Allowed: /, got %s", rec.Header().Get("Service-Worker-Allowed"))
	}
	if !strings.Contains(rec.Body.String(), "showNotification") {
		t.Error("sw.js content missing showNotification")
	}

	// POST /push/subscribe requires auth
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/push/subscribe", strings.NewReader(`{"endpoint":"https://push.example.com/1","keys":{"p256dh":"k","auth":"a"}}`))
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 Unauthorized without user, got %d", rec.Code)
	}

	// POST /push/subscribe with user
	u := &identity.User{ID: uuid.New(), DisplayName: "Alice"}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/push/subscribe", strings.NewReader(`{"endpoint":"https://push.example.com/1","keys":{"p256dh":"k","auth":"a"}}`))
	srv.pushSubscribe(rec, req, u)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected 204 NoContent, got %d", rec.Code)
	}
	if len(store.subs[u.ID]) != 1 {
		t.Fatalf("expected 1 subscription stored, got %d", len(store.subs[u.ID]))
	}

	// DELETE /push/subscribe with user
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodDelete, "/push/subscribe", strings.NewReader(`{"endpoint":"https://push.example.com/1"}`))
	srv.pushUnsubscribe(rec, req, u)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected 204 NoContent, got %d", rec.Code)
	}
	if len(store.subs[u.ID]) != 0 {
		t.Fatalf("expected subscription deleted, got %d", len(store.subs[u.ID]))
	}
}

// liveServer serves the live view socket of one application in the given state.
func liveServer(t *testing.T, state application.State, sess *gateway.HandoffSession, logs io.Writer,
	qs ...application.Question,
) (*identity.User, string) {
	t.Helper()
	u := &identity.User{ID: uuid.New(), DisplayName: "Max"}
	appID := uuid.New()
	st := &fakeAppStore{userID: u.ID, app: application.App{ID: appID, JobID: 42, State: state, Version: 1}, qs: qs}
	srv := &Server{Apps: application.NewService(st), Handoffs: fakeHub{sess: sess},
		Logger: slog.New(slog.NewTextHandler(logs, nil))}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /applications/{id}/screen", func(w http.ResponseWriter, r *http.Request) {
		srv.screenWebSocket(w, r, u)
	})
	hs := httptest.NewServer(mux)
	t.Cleanup(hs.Close)
	return u, "ws" + strings.TrimPrefix(hs.URL, "http") + "/applications/" + appID.String() + "/screen"
}

func dialLive(ctx context.Context, t *testing.T, url string) *websocket.Conn {
	t.Helper()
	ws, _, err := websocket.Dial(ctx, url, &websocket.DialOptions{Subprotocols: []string{"getafjob-screencast"}})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = ws.CloseNow() })
	return ws
}

// readStatus reads messages until a status message arrives and returns its interactive flag.
func readStatus(ctx context.Context, t *testing.T, ws *websocket.Conn) bool {
	t.Helper()
	return readScreenStatus(ctx, t, ws).Interactive
}

func readScreenStatus(ctx context.Context, t *testing.T, ws *websocket.Conn) screenStatus {
	t.Helper()
	for {
		typ, data, err := ws.Read(ctx)
		if err != nil {
			t.Fatalf("read status: %v", err)
		}
		if typ == websocket.MessageText {
			var st screenStatus
			if err := json.Unmarshal(data, &st); err != nil || st.Type != "status" {
				t.Fatalf("status = %s, %v", data, err)
			}
			return st
		}
	}
}

func readFrame(ctx context.Context, t *testing.T, ws *websocket.Conn) []byte {
	t.Helper()
	for {
		typ, data, err := ws.Read(ctx)
		if err != nil {
			t.Fatalf("read frame: %v", err)
		}
		if typ == websocket.MessageBinary {
			return data
		}
	}
}

func TestScreenWebSocketStreamsToEveryViewer(t *testing.T) {
	sess := gateway.NewHandoffSession(uuid.Nil)
	_, url := liveServer(t, application.Running, sess, io.Discard)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	a, b := dialLive(ctx, t, url), dialLive(ctx, t, url)
	if readStatus(ctx, t, a) || readStatus(ctx, t, b) {
		t.Fatal("a running run must be view only")
	}
	frame := []byte{0xff, 0xd8, 0xff, 0xd9}
	sess.Publish(frame)
	if !bytes.Equal(readFrame(ctx, t, a), frame) || !bytes.Equal(readFrame(ctx, t, b), frame) {
		t.Fatal("both viewers must get the frame")
	}
}

// Field questions are answered on the answer form; the status tells the live view so it links there.
func TestScreenWebSocketNamesOpenFieldQuestions(t *testing.T) {
	sess := gateway.NewHandoffSession(uuid.Nil)
	sess.MarkWaiting()
	_, url := liveServer(t, application.NeedsInput, sess, io.Discard,
		application.Question{Kind: application.QuestionField, Label: "Privacy consent", Input: "checkbox"})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if st := readScreenStatus(ctx, t, dialLive(ctx, t, url)); !st.Interactive || !st.Answers {
		t.Fatalf("status = %+v, want interactive with answers", st)
	}

	sess = gateway.NewHandoffSession(uuid.Nil)
	sess.MarkWaiting()
	_, url = liveServer(t, application.NeedsInput, sess, io.Discard, application.Question{Kind: "captcha", Label: "captcha"})
	if st := readScreenStatus(ctx, t, dialLive(ctx, t, url)); !st.Interactive || st.Answers {
		t.Fatalf("captcha status = %+v, want interactive without answers", st)
	}
}

func TestScreenWebSocketPassesInputOnlyWhileTheRunWaits(t *testing.T) {
	var logs bytes.Buffer
	sess := gateway.NewHandoffSession(uuid.Nil)
	_, url := liveServer(t, application.NeedsInput, sess, &logs)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ws := dialLive(ctx, t, url)
	_ = readStatus(ctx, t, ws)

	click := []byte(`{"type":"mouse","action":"mousePressed","x":120,"y":240,"button":"left","clickCount":1}`)
	if err := ws.Write(ctx, websocket.MessageText, click); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	select {
	case ev := <-sess.Input:
		t.Fatalf("input while the runner does not wait: %+v", ev)
	default:
	}

	sess.MarkWaiting()
	if !readStatus(ctx, t, ws) {
		t.Fatal("status must turn interactive")
	}
	key := []byte(`{"type":"key","action":"keyDown","key":"s","code":"KeyS","text":"secret-code-123","windowsVirtualKeyCode":83}`)
	for _, m := range [][]byte{key, click} {
		if err := ws.Write(ctx, websocket.MessageText, m); err != nil {
			t.Fatal(err)
		}
	}
	if ev := <-sess.Input; ev.GetKey().GetText() != "secret-code-123" {
		t.Fatalf("key = %+v", ev)
	}
	if ev := <-sess.Input; ev.GetMouse().GetX() != 120 || ev.GetMouse().GetY() != 240 {
		t.Fatalf("mouse = %+v", ev)
	}
	if strings.Contains(logs.String(), "secret-code-123") {
		t.Fatalf("input leaked to logs: %s", logs.String())
	}
}

func TestScreenWebSocketClosesForFinishedRuns(t *testing.T) {
	_, url := liveServer(t, application.Confirmed, nil, io.Discard)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ws := dialLive(ctx, t, url)
	_, _, err := ws.Read(ctx)
	if websocket.CloseStatus(err) != screenNotLive {
		t.Fatalf("close = %v, want %d", err, screenNotLive)
	}
}
