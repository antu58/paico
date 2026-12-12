package main

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"log"
	"time"
)

// Unlike the migration lock, this session lock lives until Core has finished
// serving. Never return its physical session to the pool with a lock held.
// Keep separate from Resource's transaction lock (4075140).
const coreLeaderKey int64 = 4075141

func acquireCoreLock(ctx context.Context, db *sql.DB) (*sql.Conn, error) {
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	for {
		var acquired bool
		err = conn.QueryRowContext(ctx, "SELECT pg_try_advisory_lock($1)", coreLeaderKey).Scan(&acquired)
		if err != nil {
			releaseCoreLock(conn)
			return nil, err
		}
		if acquired {
			return conn, nil
		}
		select {
		case <-ctx.Done():
			releaseCoreLock(conn)
			return nil, ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func releaseCoreLock(conn *sql.Conn) {
	_ = conn.Raw(func(any) error { return driver.ErrBadConn })
	_ = conn.Close()
}

func checkCoreLock(parent context.Context, conn *sql.Conn) error {
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	var held bool
	err := conn.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pg_locks WHERE pid=pg_backend_pid() AND locktype='advisory'
 AND classid=0 AND objid=$1 AND objsubid=1 AND mode='ExclusiveLock' AND granted)`, coreLeaderKey).Scan(&held)
	if err != nil {
		return err
	}
	if !held {
		return errors.New("core advisory lock lost")
	}
	return nil
}

func monitorCoreLock(ctx context.Context, conn *sql.Conn, stop context.CancelFunc) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if err := checkCoreLock(ctx, conn); err != nil {
				if ctx.Err() == nil {
					log.Printf("Core leadership lost: %v", err)
					stop()
				}
				return
			}
		}
	}
}
