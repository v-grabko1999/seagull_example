package server

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"sync"

	seagullchannel "github.com/v-grabko1999/seagull-rpc/channel/seagull"
	"github.com/v-grabko1999/seagull-rpc/channel/seagull/rotation"
	nodeseagull "github.com/v-grabko1999/seagull-rpc/cluster/nodehost/seagull"
	"github.com/v-grabko1999/seagull-rpc/rpc"
	"github.com/v-grabko1999/seagull-rpc/server"
	"github.com/v-grabko1999/seagull_example/contracts"
	serverapi "github.com/v-grabko1999/seagull_example/internal/generated/server"
	"github.com/v-grabko1999/seagull_example/internal/service"
	"github.com/v-grabko1999/seagull_example/seagull"
)

// Options lets tests compare the plain registry with the generated gateway.
// The server executable uses the profiles compiled into the application.
type Options struct {
	// A nil signer selects an ephemeral identity for isolated tests and labs.
	Signer        *rotation.Signer
	Compression   *seagullchannel.CompressionSettings
	Local, ByUser bool
	Dir           string
	OnSession     func(*server.Session)
}

// New starts a server with a private directory next to the application database.
func New(ctx context.Context, pwa http.Handler, path string) (http.Handler, func() error, error) {
	h, _, stop, err := Start(ctx, pwa, path, Options{Local: path == ":memory:", Dir: filepath.Join(filepath.Dir(path), ".seagull")})
	return h, stop, err
}

func Start(ctx context.Context, pwa http.Handler, path string, opts Options) (http.Handler, *serverapi.Application, func() error, error) {
	return StartWithFactory(ctx, pwa, service.WithDatabase("", path), opts)
}

// StartWithFactory passes the service factory to the generated application.
// It closes the factory resources on startup failure or shutdown.
func StartWithFactory(ctx context.Context, pwa http.Handler, factory *service.Factory, opts Options) (http.Handler, *serverapi.Application, func() error, error) {
	if opts.Compression == nil {
		policy, err := seagullchannel.LoadCompression(seagull.Files(), "config/chat.json")
		if err != nil {
			if factory != nil {
				err = errors.Join(err, factory.Close())
			}
			return nil, nil, nil, err
		}
		opts.Compression = &policy
	}
	app, err := serverapi.NewApplication(ctx, factory)
	if err != nil {
		return nil, nil, nil, err
	}
	signer := opts.Signer
	if signer == nil {
		_, key, err := ed25519.GenerateKey(nil)
		if err != nil {
			return nil, nil, nil, errors.Join(err, app.Close())
		}
		signer = &rotation.Signer{Key: key}
	}
	// Allow a burst from the whole 500-member demo room without waiting
	// for every network acknowledgement before scheduling the next event.
	sessions := rpc.NewSessions(512)
	registry := rpc.NewRegistry()
	if opts.Local {
		app.RegisterLocal(registry)
	} else {
		app.Register(registry)
	}
	auth := app.Accounts
	stopEvents, err := app.Chat.Watch(ctx, registry, func(origin context.Context, m contracts.Message) {
		serverapi.BroadcastInboxReceive(origin, sessions, auth.Authenticated, contracts.InboxRequest{Message: m})
	})
	if err != nil {
		return nil, nil, nil, errors.Join(err, app.Close())
	}
	release := func() error {
		stopEvents()
		return app.Close()
	}
	serverapi.AttachVirtual(registry)
	channels := seagullchannel.NewServer(seagullchannel.ServerConfig{SignPriv: signer.Key, KeyHistory: signer.History, KeyID: "seagull"})
	bus, err := server.New(nil, channels, opts.Compression.Clients)
	if err != nil {
		return nil, nil, nil, errors.Join(err, release())
	}
	err = bus.Start(ctx, server.Config{Registry: registry,
		AllowPeer: func(from, to *server.Session, method string) bool {
			return method == serverapi.DirectMessageMethod && auth.Valid(from.Endpoint()) && auth.Valid(to.Endpoint())
		},
		OnSession: func(s *server.Session) {
			sessions.Track(s.Endpoint())
			if opts.OnSession != nil {
				opts.OnSession(s)
			}
		},
		Authorize: func(ctx context.Context, _ []byte) (server.Authorization, error) {
			ctx = contracts.WithAccess(ctx, auth)
			if opts.ByUser {
				ctx = service.RouteByUser(ctx)
			}
			return server.Authorization{Context: ctx}, nil
		}})
	if err != nil {
		return nil, nil, nil, errors.Join(err, bus.Close(), release())
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /rpc", func(w http.ResponseWriter, r *http.Request) {
		scheme := "http"
		if r.TLS != nil {
			scheme = "https"
		}
		if origin := r.Header.Get("Origin"); origin != "" && origin != scheme+"://"+r.Host {
			http.Error(w, "Origin", http.StatusForbidden)
			return
		}
		channels.Handle().ServeHTTP(w, r)
	})
	if opts.Signer == nil {
		// Only lab clients discover ephemeral test keys. Release clients
		// start from their own build's pin, including on the first run.
		pub := signer.Key.Public().(ed25519.PublicKey)
		mux.HandleFunc("GET /identity", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(pub)
		})
	}
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	if pwa != nil {
		mux.Handle("GET /", pwa)
	}
	mux.HandleFunc("POST /auth/{action}", device(auth))
	stop, err := app.ServeNodes(ctx, mux, opts.Dir, nodeseagull.Server(opts.Dir, opts.Signer), opts.Compression.Nodes)
	if err != nil {
		return nil, nil, nil, errors.Join(err, bus.Close(), release())
	}
	return mux, app, sync.OnceValue(func() error {
		return errors.Join(stop(), bus.Close(), release())
	}), nil
}
