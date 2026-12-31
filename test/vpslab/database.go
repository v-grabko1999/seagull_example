package main

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// The statement counters come from each PostgreSQL instance. Do not infer
// read distribution merely from the number of standbys that started.
type dbStats struct {
	Standby                           bool
	Reads, Writes, Rows, AccessChecks int
	ReadMS, AppendMS, AccessMS        float64
}

func inspect(ctx context.Context, dir string, previous map[string]dbStats, r *result) (map[string]dbStats, error) {
	names, err := replicas(dir)
	if err != nil {
		return nil, err
	}
	stats := make(map[string]dbStats)
	for i, host := range append([]string{"192.0.2.2"}, names...) {
		dsn, err := dsnFor(dir, host)
		if err != nil {
			return nil, err
		}
		db, err := sql.Open("postgres", dsn)
		if err != nil {
			return nil, err
		}
		item, err := inspectDB(ctx, db, host, i > 0, previous[host], r)
		db.Close()
		if err != nil {
			return nil, fmt.Errorf("postgres %s: %w", host, err)
		}
		stats[host] = item
	}
	return stats, nil
}

func inspectDB(ctx context.Context, db *sql.DB, host string, standby bool, before dbStats, r *result) (dbStats, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var addr string
	var v dbStats
	err := db.QueryRowContext(ctx, `SELECT host(inet_server_addr()), pg_is_in_recovery(),
   coalesce(sum(calls) FILTER (WHERE query LIKE 'SELECT %id,author,operation_id,body,sent_at FROM room_messages%'),0),
   coalesce(sum(calls) FILTER (WHERE query LIKE 'SELECT * FROM append_message(%'),0),
   coalesce(sum(calls) FILTER (WHERE query LIKE 'SELECT EXISTS(SELECT %FROM active_grants%'),0),
   coalesce(sum(total_exec_time) FILTER (WHERE query LIKE 'SELECT %id,author,operation_id,body,sent_at FROM room_messages%'),0),
   coalesce(sum(total_exec_time) FILTER (WHERE query LIKE 'SELECT * FROM append_message(%'),0),
   coalesce(sum(total_exec_time) FILTER (WHERE query LIKE 'SELECT EXISTS(SELECT %FROM active_grants%'),0)
   FROM pg_stat_statements WHERE userid=current_user::regrole`).Scan(&addr, &v.Standby, &v.Reads, &v.Writes, &v.AccessChecks, &v.ReadMS, &v.AppendMS, &v.AccessMS)
	if err != nil {
		return v, err
	}
	if addr != host || v.Standby != standby {
		return v, fmt.Errorf("unexpected database %s, standby=%t", addr, v.Standby)
	}
	if r == nil {
		return v, nil
	}
	v.Reads -= before.Reads
	v.AccessChecks -= before.AccessChecks
	v.AppendMS -= before.AppendMS
	v.AccessMS -= before.AccessMS
	v.ReadMS -= before.ReadMS
	writes := r.Operations
	if r.Workload == "history" {
		writes = 0
	}
	v.Writes -= before.Writes
	if v.Reads < 0 || (standby && v.Writes != 0) || (!standby && v.Writes != writes) {
		return v, fmt.Errorf("unexpected query counters %+v for %d messages", v, writes)
	}
	for {
		var distinct int
		if err = db.QueryRowContext(ctx, "SELECT count(*), count(DISTINCT operation_id) FROM room_messages WHERE operation_id LIKE $1", r.Run+"-%").Scan(&v.Rows, &distinct); err != nil {
			return v, err
		}
		if distinct == writes && v.Rows == writes {
			break
		}
		if !standby || v.Rows >= writes {
			return v, fmt.Errorf("got %d rows, %d operations, want %d", v.Rows, distinct, writes)
		}
		select {
		case <-time.After(20 * time.Millisecond):
		case <-ctx.Done():
			return v, fmt.Errorf("replica applied %d/%d: %w", v.Rows, writes, ctx.Err())
		}
	}
	if !standby {
		r.Rows = v.Rows
	}
	return v, nil
}
