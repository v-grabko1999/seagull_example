package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/v-grabko1999/seagull-rpc/appdata"
	nodeseagull "github.com/v-grabko1999/seagull-rpc/cluster/nodehost/seagull"
	"github.com/v-grabko1999/seagull-rpc/dev"
	api "github.com/v-grabko1999/seagull_example/internal/generated/server"
	"github.com/v-grabko1999/seagull_example/internal/server"
	"github.com/v-grabko1999/seagull_example/seagull"
)

func issueNode(args []string) error {
	return api.IssueNode(appdata.DefaultDir(), args, nodeseagull.Pin(seagull.LoadServerKey))
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "issue-node" {
		if err := issueNode(os.Args[2:]); err != nil {
			log.Fatal(err)
		}
		return
	}
	addr := flag.String("addr", "127.0.0.1:8787", "Local server address")
	db := flag.String("db", "", "SQLite file (defaults to the path in the embedded chat.json)")
	development := dev.Bind(flag.CommandLine)
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, development, *addr, *db); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, development *dev.Flags, addr, path string) (err error) {
	// Reserve the address before starting diagnostics, services or node authority.
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		if errors.Is(err, syscall.EADDRINUSE) {
			return fmt.Errorf("address %s is already in use. Check the running server or provide a different -addr. %w", addr, err)
		}
		return err
	}
	defer listener.Close()
	key, err := seagull.LoadServerKey()
	if err != nil {
		return err
	}
	defer clear(key.Key)
	inspector, err := development.Start(ctx)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, inspector.Close()) }()
	ctx = inspector.Context()
	h, _, closeBus, err := server.Start(ctx, ui(), path, server.Options{Dir: appdata.DefaultDir(), Signer: &key})
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, closeBus()) }()
	srv := http.Server{Addr: addr, Handler: h, ReadHeaderTimeout: 5 * time.Second}
	log.Printf("Seagull RPC · http://%s", listener.Addr())
	done := make(chan error, 1)
	go func() { done <- srv.Serve(inspector.Listener(listener)) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err := srv.Shutdown(shutdown)
		if err != nil {
			err = errors.Join(err, srv.Close())
		}
		if serveErr := <-done; !errors.Is(serveErr, http.ErrServerClosed) {
			return errors.Join(err, serveErr)
		}
		return err
	}
}
