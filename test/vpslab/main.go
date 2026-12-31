// Command vpslab runs only in the disposable KVM test network. The stock
// application does not include lab endpoints, provisioning or the SQL driver.
package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	nodeseagull "github.com/v-grabko1999/seagull-rpc/cluster/nodehost/seagull"
	api "github.com/v-grabko1999/seagull_example/internal/generated/server"
	"github.com/v-grabko1999/seagull_example/internal/modules/users"
)

const gatewayURL = "https://192.0.2.3:8787"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := execute(ctx, os.Args[1:]); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}

func execute(ctx context.Context, args []string) error {
	if len(args) < 1 {
		return errors.New("use run.sh")
	}
	if args[0] == "load" {
		return load(ctx, args[1:])
	}
	if len(args) != 3 {
		return errors.New("invalid lab role")
	}
	switch args[0] {
	case "gateway":
		return gateway(ctx, args[1])
	case "worker":
		return worker(ctx, args[2])
	case "issue", "seed":
		n, err := strconv.Atoi(args[2])
		if err != nil || n < 0 || n > 500 {
			return errors.New("invalid lab size")
		}
		if args[0] == "seed" {
			return seed(ctx, args[1], n)
		}
		a, err := nodeseagull.Open(filepath.Join(args[1], "authority"), api.NodeProfiles())
		if err != nil {
			return err
		}
		for i := range n {
			name := fmt.Sprintf("chat-%02d", i+1)
			if err = a.Issue("chat", name, filepath.Join(args[1], name+".json")); err != nil {
				return err
			}
		}
		return nil
	}
	return errors.New("unknown lab role")
}

func replicas(dir string) ([]string, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "replicas"))
	return strings.Fields(string(raw)), err
}

func connection(dir string) (string, error) { return dsnFor(dir, "192.0.2.2") }

func dsnFor(dir, host string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "db-token"))
	if err != nil {
		return "", err
	}
	return "host=" + host + " port=5432 user=lab dbname=lab sslmode=disable connect_timeout=5 password=" + strings.TrimSpace(string(raw)), nil
}
func user(i int) string                  { return fmt.Sprintf("bench%04d", i) }
func ticket(secret string, i int) string { return fmt.Sprintf("%s-%04d", secret, i) }

// The tokens are per lab and never stored in the results. The actual
// Accounts.Resume and initial Chat.History still run for every client.
func seed(ctx context.Context, dir string, n int) error {
	secret, err := os.ReadFile(filepath.Join(dir, "login-token"))
	if err != nil {
		return err
	}
	dsn, err := connection(dir)
	if err != nil {
		return err
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	expires := time.Now().Add(12 * time.Hour).Unix()
	for i := range n {
		name := user(i)
		if _, err = tx.ExecContext(ctx, "INSERT INTO profiles VALUES ($1,$1,$2)", name, []byte("resume only")); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO logins VALUES ($1,$2,$3)", users.Digest(ticket(string(secret), i)), name, expires); err != nil {
			return err
		}
	}
	// Populate the full 100-message history even on the first connection.
	if _, err = tx.ExecContext(ctx, `INSERT INTO room_messages
		SELECT i,$1,$2::text||'-'||i,$3,$4 FROM generate_series(1,100) AS i`,
		user(0), rand.Text(), body, time.Now().UnixMilli()); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE room_cursor SET last_id=100 WHERE singleton"); err != nil {
		return err
	}
	return tx.Commit()
}
