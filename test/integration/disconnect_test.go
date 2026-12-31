package integration

import (
	"context"
	"database/sql"
	"errors"
	"github.com/v-grabko1999/seagull_example/internal/modules/room"
	"testing"
	"time"

	"github.com/v-grabko1999/seagull_example/internal/storages/db_sql"
)

// A different process can hold SQLite's single write lock past busy_timeout.
// Even when the disconnect DELETE cannot run, its grant must age out, and
// the gateway must eventually reclaim the row without a server restart.
func TestDisconnectedGrantWhileWriterBusy(t *testing.T) {
	if testing.Short() {
		t.Skip("holds SQLite's writer lock past busy_timeout")
	}
	verifyClusterCleanup(t)
	d := newDemoCluster(t, true)
	c := d.dial(t, "Nazar", nil)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	check, err := dbsql.OpenNode(ctx, d.db)
	if err != nil {
		t.Fatal(err)
	}
	defer check.Close()
	raw, err := sql.Open("sqlite", d.db)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	conn, err := raw.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err = conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	defer conn.ExecContext(context.Background(), "ROLLBACK")
	var id string
	if err = conn.QueryRowContext(ctx, "SELECT id FROM active_grants").Scan(&id); err != nil {
		t.Fatal(err)
	}
	c.Close()
	select {
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	case <-time.After(6250 * time.Millisecond):
	}
	var n int
	if err := conn.QueryRowContext(ctx, "SELECT count(*) FROM active_grants WHERE id=?", id).Scan(&n); err != nil || n != 1 {
		t.Fatal("fixture did not retain the stale grant", n, err)
	}
	if active, err := check.Active(ctx, id, "Nazar"); err != nil || active {
		t.Fatal("disconnected grant active", active, err)
	}
	if peers, err := check.Online(ctx, "other"); err != nil || len(peers) != 0 {
		t.Fatal("disconnected peer listed", len(peers), err)
	}
	if _, err = conn.ExecContext(ctx, "ROLLBACK"); err != nil {
		t.Fatal(err)
	}
	if _, _, err = check.AddMessage(ctx, id, "Nazar", "late", "stale"); !errors.Is(err, room.ErrInactiveGrant) {
		t.Fatal("grant could still mutate state", err)
	}
	for {
		if err = conn.QueryRowContext(ctx, "SELECT count(*) FROM active_grants WHERE id=?", id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("stale grant not removed")
		case <-time.After(25 * time.Millisecond):
		}
	}
}
