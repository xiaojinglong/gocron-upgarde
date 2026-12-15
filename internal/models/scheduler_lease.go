package models

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/go-xorm/xorm"
)

var ErrSchedulerLeaseHeld = errors.New("another scheduler owns the database lease")

const (
	leaseCheckInterval = 3 * time.Second
	leaseQueryTimeout  = 3 * time.Second
)

// SchedulerLease is bound to one database session and must be held until the
// scheduler has stopped accepting and running work. Loss is terminal for this
// session; callers must fully drain the old scheduler before reacquiring.
type SchedulerLease struct {
	pool       *sql.DB
	conn       *sql.Conn
	queries    schedulerLeaseQueries
	lost       chan error
	stop       chan struct{}
	monitorEnd chan struct{}
	release    sync.Once
	released   chan struct{}
	releaseErr error
}

type schedulerLeaseQueries struct {
	acquire   string
	check     string
	unlock    string
	key       any
	checkArgs []any
}

// AcquireSchedulerLease attempts immediate ownership for the configured task
// table, independently of whether migrations have created that table. ctx
// limits acquisition only; ownership persists until loss or Release.
func AcquireSchedulerLease(ctx context.Context, engine *xorm.Engine) (*SchedulerLease, error) {
	pool, err := sql.Open(engine.DriverName(), engine.DataSourceName())
	if err != nil {
		return nil, fmt.Errorf("open scheduler lease database connection: %w", err)
	}
	pool.SetMaxOpenConns(1)
	pool.SetMaxIdleConns(0)
	defer func() {
		if pool != nil {
			pool.Close()
		}
	}()
	conn, err := pool.Conn(ctx)
	if err != nil {
		return nil, fmt.Errorf("reserve scheduler lease connection: %w", err)
	}
	defer func() {
		if pool != nil {
			conn.Close()
		}
	}()
	queries, err := makeSchedulerLeaseQueries(ctx, engine, conn)
	if err != nil {
		return nil, err
	}
	var acquired bool
	if err := conn.QueryRowContext(ctx, queries.acquire, queries.key).Scan(&acquired); err != nil {
		return nil, fmt.Errorf("acquire scheduler lease: %w", err)
	}
	if !acquired {
		return nil, ErrSchedulerLeaseHeld
	}
	lease := &SchedulerLease{
		pool: pool, conn: conn, queries: queries,
		lost: make(chan error, 1), stop: make(chan struct{}),
		monitorEnd: make(chan struct{}), released: make(chan struct{}),
	}
	pool = nil // lease now owns the dedicated pool and connection
	go lease.monitor()
	return lease, nil
}

func makeSchedulerLeaseQueries(ctx context.Context, engine *xorm.Engine, conn *sql.Conn) (schedulerLeaseQueries, error) {
	table := engine.TableName(&Task{}, false)
	var database, schema string
	switch engine.DriverName() {
	case "mysql":
		var caseMode int
		if err := conn.QueryRowContext(ctx, "SELECT DATABASE(), @@lower_case_table_names").Scan(&database, &caseMode); err != nil {
			return schedulerLeaseQueries{}, fmt.Errorf("identify MySQL scheduler lease scope: %w", err)
		}
		if caseMode != 0 {
			database, table = strings.ToLower(database), strings.ToLower(table)
		}
		hash := sha256.Sum256([]byte("gocron/scheduler\x00" + database + "\x00" + table))
		key := hex.EncodeToString(hash[:]) // MySQL lock names allow up to 64 characters.
		return schedulerLeaseQueries{
			acquire: "SELECT GET_LOCK(?, 0)",
			check:   "SELECT COALESCE(IS_USED_LOCK(?) = CONNECTION_ID(), FALSE)",
			unlock:  "SELECT RELEASE_LOCK(?)", key: key, checkArgs: []any{key},
		}, nil
	case "postgres":
		if err := conn.QueryRowContext(ctx, "SELECT current_schema()").Scan(&schema); err != nil {
			return schedulerLeaseQueries{}, fmt.Errorf("identify PostgreSQL scheduler lease scope: %w", err)
		}
		// If Xorm explicitly uses a schema, use it rather than the session's
		// default schema. PostgreSQL advisory locks are database-local.
		if configured := engine.Dialect().URI().Schema; configured != "" {
			schema = configured
		}
		hash := sha256.Sum256([]byte("gocron/scheduler\x00" + schema + "\x00" + table))
		key := int64(binary.BigEndian.Uint64(hash[:8]))
		return schedulerLeaseQueries{
			acquire: "SELECT pg_try_advisory_lock($1)",
			check: `SELECT EXISTS (SELECT 1 FROM pg_locks
				WHERE locktype = 'advisory' AND pid = pg_backend_pid()
				AND classid = $1::oid AND objid = $2::oid AND objsubid = 1 AND granted)`,
			unlock: "SELECT pg_advisory_unlock($1)", key: key,
			checkArgs: []any{int64(binary.BigEndian.Uint32(hash[:4])), int64(binary.BigEndian.Uint32(hash[4:8]))},
		}, nil
	default:
		return schedulerLeaseQueries{}, fmt.Errorf("scheduler lease unsupported for database driver %q", engine.DriverName())
	}
}

// Lost reports a single terminal error. Intentional release does not send or
// close the channel; select on the service's shutdown signal as well.
func (l *SchedulerLease) Lost() <-chan error { return l.lost }

// Check verifies ownership on the original session before starting a scheduler epoch.
func (l *SchedulerLease) Check(ctx context.Context) error {
	var held bool
	if err := l.conn.QueryRowContext(ctx, l.queries.check, l.queries.checkArgs...).Scan(&held); err != nil {
		return fmt.Errorf("check scheduler lease: %w", err)
	}
	if !held {
		return errors.New("database session no longer owns the scheduler lock")
	}
	return nil
}

func (l *SchedulerLease) monitor() {
	defer close(l.monitorEnd)
	ticker := time.NewTicker(leaseCheckInterval)
	defer ticker.Stop()
	for {
		select {
		case <-l.stop:
			return
		case <-ticker.C:
			ctx, cancel := context.WithTimeout(context.Background(), leaseQueryTimeout)
			err := l.Check(ctx)
			cancel()
			if err == nil {
				continue
			}
			select {
			case <-l.stop:
			default:
				l.lost <- fmt.Errorf("scheduler lease lost: %w", err)
			}
			return
		}
	}
}

// Release stops monitoring, explicitly unlocks the session, and closes the
// dedicated connection. If ctx ends first, cleanup still runs to completion.
func (l *SchedulerLease) Release(ctx context.Context) error {
	l.release.Do(func() {
		close(l.stop)
		go func() {
			defer close(l.released)
			defer l.pool.Close()
			defer l.conn.Close()
			<-l.monitorEnd
			queryCtx, cancel := context.WithTimeout(context.Background(), leaseQueryTimeout)
			defer cancel()
			var unlocked bool
			if err := l.conn.QueryRowContext(queryCtx, l.queries.unlock, l.queries.key).Scan(&unlocked); err != nil {
				l.releaseErr = fmt.Errorf("release scheduler lease: %w", err)
			} else if !unlocked {
				l.releaseErr = errors.New("release scheduler lease: database session no longer owns the lock")
			}
		}()
	})
	select {
	case <-l.released:
		return l.releaseErr
	case <-ctx.Done():
		return ctx.Err()
	}
}
