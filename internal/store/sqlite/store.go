// Package sqlite is the durable store implementation. It deliberately
// serializes writers and starts them with BEGIN IMMEDIATE: SQLite then gives a
// command one clear read-modify-write boundary rather than intermittent busy
// failures or lost updates.
package sqlite

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/smithsps/ddbm-unified/internal/domain"
	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

type Store struct {
	db        *sql.DB
	writeMu   sync.Mutex
	resetHour int
}

func Open(ctx context.Context, dsn string) (*Store, error) {
	if dsn == "" {
		return nil, errors.New("sqlite store: empty data source")
	}
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	db, err := sql.Open("sqlite", dsn+sep+"_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(8)
	db.SetMaxIdleConns(8)
	s := &Store{db: db, resetHour: domain.DefaultResetHour}
	if err := s.Migrate(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// SetResetHour configures the UTC hour the economy day turns over. It must be
// called before the store serves traffic: changing it later re-windows every
// daily and weekly limit.
func (s *Store) SetResetHour(hour int) error {
	if hour < 0 || hour > 23 {
		return errors.New("sqlite store: daily reset hour must be between 0 and 23")
	}
	s.resetHour = hour
	return nil
}

// ResetHour is the configured UTC turnover hour.
func (s *Store) ResetHour() int { return s.resetHour }

func (s *Store) Close() error { return s.db.Close() }
func (s *Store) DB() *sql.DB  { return s.db }

func (s *Store) Migrate(ctx context.Context) error {
	entries, err := migrationFiles.ReadDir("migrations")
	if err != nil {
		return err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, e := range entries {
		version := e.Name()
		var n int
		err = s.db.QueryRowContext(ctx, "SELECT count(*) FROM schema_migrations WHERE version=?", version).Scan(&n)
		if err != nil && !errors.Is(err, sql.ErrNoRows) && !isNoTable(err) {
			return err
		}
		if n != 0 {
			continue
		}
		body, readErr := migrationFiles.ReadFile("migrations/" + version)
		if readErr != nil {
			return readErr
		}
		s.writeMu.Lock()
		conn, beginErr := s.db.Conn(ctx)
		if beginErr == nil {
			_, beginErr = conn.ExecContext(ctx, "BEGIN IMMEDIATE")
		}
		if beginErr == nil {
			_, beginErr = conn.ExecContext(ctx, string(body))
		}
		if beginErr == nil {
			_, beginErr = conn.ExecContext(ctx, "INSERT INTO schema_migrations(version,applied_at) VALUES(?,?)", version, now(time.Now()))
		}
		if conn != nil {
			if beginErr != nil {
				_, _ = conn.ExecContext(ctx, "ROLLBACK")
			} else {
				_, beginErr = conn.ExecContext(ctx, "COMMIT")
			}
			conn.Close()
		}
		s.writeMu.Unlock()
		if beginErr != nil {
			return fmt.Errorf("migration %s: %w", version, beginErr)
		}
	}
	return nil
}
func isNoTable(err error) bool {
	return err != nil && (strings.Contains(err.Error(), "no such table") || strings.Contains(err.Error(), "no such schema"))
}

// WithImmediateTx is exposed for rare cross-repository operations. Callback
// must only use the supplied connection, not s.db.
func (s *Store) WithImmediateTx(ctx context.Context, fn func(*sql.Conn) error) (err error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	c, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer c.Close()
	if _, err = c.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_, _ = c.ExecContext(context.Background(), "ROLLBACK")
		} else {
			_, err = c.ExecContext(ctx, "COMMIT")
		}
	}()
	err = fn(c)
	return err
}

func now(t time.Time) string       { return t.UTC().Format(time.RFC3339Nano) }
func parseTime(s string) time.Time { t, _ := time.Parse(time.RFC3339Nano, s); return t }

// CheckSchema backs /healthz: the database is only ready when the connection
// works and migrations have been applied.
func (s *Store) CheckSchema(ctx context.Context) error {
	var n int
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM schema_migrations").Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return domain.ErrNotFound
	}
	// count(*) always returns a row: an empty market table is healthy.
	return s.db.QueryRowContext(ctx, "SELECT count(*) FROM markets").Scan(&n)
}
