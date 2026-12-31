package integration

import (
	"bytes"
	"context"
	"log/slog"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	rpcserver "github.com/v-grabko1999/seagull-rpc/server"
	"github.com/v-grabko1999/seagull-rpc/telemetry"
	"github.com/v-grabko1999/seagull_example/internal/server"
	"github.com/v-grabko1999/seagull_example/test/testkit"
)

type observedProvider struct {
	starts, ends, errors, counts atomic.Int64
	log                          *slog.Logger
}

func (p *observedProvider) Telemetry(name string) telemetry.Telemetry {
	if name != "Chat" {
		return telemetry.FromContext(context.Background()).Telemetry(name)
	}
	return p
}
func (p *observedProvider) Logger(name string) telemetry.Logger { return p.log }
func (p *observedProvider) Start(ctx context.Context, name string, _ ...slog.Attr) (context.Context, telemetry.Span) {
	if name == "room.Add" {
		p.starts.Add(1)
	}
	return ctx, p
}
func (p *observedProvider) Capture(context.Context) telemetry.Origin      { return nil }
func (p *observedProvider) Record(context.Context, telemetry.Measurement) {}
func (p *observedProvider) Counter(string) telemetry.Counter              { return p }
func (p *observedProvider) Add(_ context.Context, n int64)                { p.counts.Add(n) }
func (p *observedProvider) Error(error)                                   { p.errors.Add(1) }
func (p *observedProvider) End()                                          { p.ends.Add(1) }
func TestGeneratedServiceTelemetry(t *testing.T) {
	var logs bytes.Buffer
	p := &observedProvider{log: slog.New(slog.NewJSONHandler(&logs, nil))}
	ctx := telemetry.WithProvider(t.Context(), p)
	h, _, stop, err := server.Start(ctx, nil, filepath.Join(t.TempDir(), "chat.db"), server.Options{Local: true, Dir: filepath.Join(t.TempDir(), "nodes")})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	host := httptest.NewServer(h)
	defer host.Close()
	c, err := testkit.DialTransportContext(ctx, host.URL, nil, "ws")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err = c.Enter("TelemetryUser", "example-password", true); err != nil {
		t.Fatal(err)
	}
	if _, err = c.PostWithID("private message contents", "operation-one"); err != nil {
		t.Fatal(err)
	}
	if p.starts.Load() != 1 || p.ends.Load() != 1 || p.counts.Load() != 1 || p.errors.Load() != 0 {
		t.Fatalf("telemetry starts=%d ends=%d counts=%d errors=%d", p.starts.Load(), p.ends.Load(), p.counts.Load(), p.errors.Load())
	}
	if bytes.Contains(logs.Bytes(), []byte("private message contents")) || bytes.Contains(logs.Bytes(), []byte("TelemetryUser")) {
		t.Fatal("log contains user data")
	}
}

// Client.Start can return before the server invokes OnSession.
func waitForServerSession(t *testing.T, sessions <-chan *rpcserver.Session, wantID string) *rpcserver.Session {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	select {
	case session := <-sessions:
		if session.ID() != wantID {
			t.Fatalf("server published session %q, want %q", session.ID(), wantID)
		}
		return session
	case <-ctx.Done():
		t.Fatalf("server did not publish session %q: %v", wantID, ctx.Err())
		return nil
	}
}

func TestAuthenticatedSessionUsesStableOpaqueIdentity(t *testing.T) {
	sessions := make(chan *rpcserver.Session, 2)
	h, _, stop, err := server.Start(t.Context(), nil, filepath.Join(t.TempDir(), "chat.db"), server.Options{Local: true, Dir: filepath.Join(t.TempDir(), "nodes"), OnSession: func(s *rpcserver.Session) { sessions <- s }})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	host := httptest.NewServer(h)
	defer host.Close()
	c, err := testkit.DialTransportContext(t.Context(), host.URL, nil, "ws")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	remote := waitForServerSession(t, sessions, c.Conn.Session().ID())
	if remote.Endpoint().Meta().PrincipalID != "" {
		t.Fatal("guest has identity")
	}
	if _, err = c.Enter("IdentityUser", "example-password", true); err != nil {
		t.Fatal(err)
	}
	if remote.GetRole() != "member" || c.Conn.GetRole() != "member" {
		t.Fatal("activated role was not replicated")
	}
	first := remote.Endpoint().Meta().PrincipalID
	if len(first) != 32 || first == "identityuser" || first == "IdentityUser" {
		t.Fatalf("invalid opaque identity %q", first)
	}
	if c.Conn.Session().Endpoint().Meta().PrincipalID != "" {
		t.Fatal("identity was replicated to client")
	}
	if err = c.Logout(false); err != nil {
		t.Fatal(err)
	}
	if remote.Endpoint().Meta().PrincipalID != "" {
		t.Fatal("logout did not clear identity")
	}
	if remote.GetRole() != "" {
		t.Fatal("retired session retained an active role")
	}
	oldID := remote.ID()
	remote = waitForServerSession(t, sessions, c.Conn.Session().ID())
	if remote.ID() == oldID || remote.Endpoint().Meta().PrincipalID != "" {
		t.Fatal("replacement did not start with a fresh guest session")
	}
	if remote.GetRole() != "guest" || c.Conn.GetRole() != "guest" {
		t.Fatal("logout did not restore the default role")
	}
	if _, err = c.Enter("IdentityUser", "example-password", false); err != nil {
		t.Fatal(err)
	}
	if got := remote.Endpoint().Meta().PrincipalID; got != first {
		t.Fatalf("identity changed: %q != %q", got, first)
	}
}
