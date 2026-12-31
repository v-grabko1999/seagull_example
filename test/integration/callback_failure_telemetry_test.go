package integration

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/v-grabko1999/seagull-rpc/channel/seagull"
	"github.com/v-grabko1999/seagull-rpc/client"
	"github.com/v-grabko1999/seagull-rpc/dev"
	"github.com/v-grabko1999/seagull-rpc/rpc"
	rpcserver "github.com/v-grabko1999/seagull-rpc/server"
	"github.com/v-grabko1999/seagull_example/contracts"
	api "github.com/v-grabko1999/seagull_example/internal/generated/clients/testkit"
	"github.com/v-grabko1999/seagull_example/internal/server"
	"github.com/v-grabko1999/seagull_example/test/testkit"
)

func TestCallbackFailureWithoutClientTelemetry(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	viewer, err := dev.Start(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer viewer.Close()
	sessions := make(chan *rpcserver.Session, 2)
	d := startClusterContext(t, viewer.Context(), server.Options{Local: true, OnSession: func(s *rpcserver.Session) {
		sessions <- s
	}})
	pub, err := testkit.Identity(d.url)
	if err != nil {
		t.Fatal(err)
	}
	receiver, err := client.New(seagull.NewClient(seagull.ClientConfig{URL: "ws" + strings.TrimPrefix(d.url, "http") + "/rpc", Upgrade: seagull.WS, SignPub: pub, KeyID: "seagull"}))
	if err != nil {
		t.Fatal(err)
	}
	defer receiver.Close()
	callbacks := rpc.NewRegistry()
	invoked := make(chan struct{}, 1)
	const privateError = "callback-private-diagnostic-8fdb"
	rpc.Bind(callbacks, "Inbox.Receive", func(_ rpc.Request, _ *contracts.InboxRequest, _ *contracts.Empty) error {
		invoked <- struct{}{}
		return errors.New(privateError)
	})
	// ctx has no telemetry provider: this endpoint returns an ordinary error
	// with no ErrorID, even though the server has a local inspector.
	if err := receiver.Start(ctx, client.Config{Registry: callbacks}); err != nil {
		t.Fatal(err)
	}
	rawID := receiver.Session().ID()
	remote := waitForServerSession(t, sessions, rawID)
	typed := api.New(receiver)
	const password = "callback-private-password"
	credentials := contracts.Credentials{Login: "CallbackReceiver", Password: password}
	var profile contracts.Profile
	if err := typed.Accounts().Register(&contracts.RegisterRequest{Credentials: credentials}, &profile); err != nil {
		t.Fatal(err)
	}
	if err := typed.Accounts().Login(&contracts.LoginRequest{Credentials: credentials}, &profile); err != nil {
		t.Fatal(err)
	}
	userID, role := remote.Endpoint().Meta().PrincipalID, string(remote.GetRole())
	if len(userID) != 32 || role == "" {
		t.Fatal("receiver identity missing")
	}
	sum := sha256.Sum256([]byte("seagull.session\x00" + rawID))
	wantSession := hex.EncodeToString(sum[:16])
	sender, err := testkit.DialTransportContext(viewer.Context(), d.url, nil, "ws")
	if err != nil {
		t.Fatal(err)
	}
	defer sender.Close()
	if _, err := sender.Enter("CallbackSender", password, true); err != nil {
		t.Fatal(err)
	}
	const body = "callback-private-body"
	if _, err := sender.PostWithID(body, "callback-operation"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-invoked:
	case <-ctx.Done():
		t.Fatal("callback was not invoked")
	}
	read := func(path string, out any) {
		t.Helper()
		res, err := http.Get(viewer.URL() + path)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != http.StatusOK {
			t.Fatalf("%s: %s %v", path, res.Status, err)
		}
		for _, secret := range []string{privateError, password, body, rawID, profile.Ticket} {
			if secret != "" && bytes.Contains(data, []byte(secret)) {
				t.Fatalf("private data exposed by %s", path)
			}
		}
		if err := json.Unmarshal(data, out); err != nil {
			t.Fatal(err)
		}
	}
	type row struct{ ErrorID, SessionID, UserID, Role, Method, TraceID, SpanID string }
	deadline := time.Now().Add(8 * time.Second)
	var stable time.Time
	for {
		var logs []row
		read("/api/logs", &logs)
		var match row
		count := 0
		for _, entry := range logs {
			if entry.Method == "Inbox.Receive" && entry.SessionID == wantSession && entry.ErrorID != "" {
				match = entry
				count++
			}
		}
		if count > 1 {
			t.Fatal("duplicate callback error logs")
		}
		if count == 1 {
			if match.UserID != userID || match.Role != role || len(match.ErrorID) != 32 || len(match.TraceID) != 32 || len(match.SpanID) != 16 {
				t.Fatalf("callback log missing identity or trace: %+v", match)
			}
			var detail struct {
				Spans []struct{ ID, ErrorID, Method, SessionID string }
			}
			read("/api/traces/"+match.TraceID, &detail)
			linked := false
			for _, span := range detail.Spans {
				if span.ID == match.SpanID && span.ErrorID == match.ErrorID && span.Method == "Inbox.Receive" && span.SessionID == wantSession {
					linked = true
				}
			}
			if linked {
				if stable.IsZero() {
					stable = time.Now()
				} else if time.Since(stable) >= 250*time.Millisecond {
					break
				}
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("missing correlated callback failure: logs=%d", count)
		}
		time.Sleep(25 * time.Millisecond)
	}
}
