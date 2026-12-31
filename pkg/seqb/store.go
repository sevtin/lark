package seqb

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"strings"

	"gorm.io/gorm"
)

//go:embed schema.sql
var schema string

// MaxSeq is the largest integer represented exactly by Redis Lua.
const MaxSeq int64 = 1<<53 - 1

var ErrExhausted = errors.New("sequence exhausted")

type store struct {
	db        *gorm.DB
	namespace string
}

func validateDB(db *gorm.DB) error {
	if db == nil || db.Dialector == nil || db.Statement == nil {
		return errors.New("MySQL *gorm.DB is required")
	}
	if db.Error != nil {
		return db.Error
	}
	if db.Dialector.Name() != "mysql" || db.DryRun {
		return errors.New("seq requires a live MySQL GORM handle")
	}
	if _, ok := db.Statement.ConnPool.(gorm.TxCommitter); ok {
		return errors.New("pass a root *gorm.DB, not a transaction: seq must commit independently")
	}
	return nil
}

// Migrate creates seq tables with idempotent MySQL DDL. Call during
// provisioning; New does not perform DDL or change the caller's connection pool.
func Migrate(ctx context.Context, db *gorm.DB) error {
	if err := validateDB(db); err != nil {
		return err
	}
	// MySQL DDL commits implicitly. IF NOT EXISTS makes concurrent
	// provisioning safe without pretending the DDL is transactional.
	for _, statement := range strings.Split(schema, ";") {
		if strings.TrimSpace(statement) == "" {
			continue
		}
		if err := db.WithContext(ctx).Exec(statement).Error; err != nil {
			return err
		}
	}
	return nil
}

func newStore(ctx context.Context, db *gorm.DB, cfg Config) (*store, error) {
	// Reset inherited query scopes while retaining caller-owned dependencies.
	db = db.Session(&gorm.Session{NewDB: true})
	err := transaction(ctx, db, func(tx *gorm.DB) error {
		return tx.Exec(`INSERT INTO seq_namespaces(namespace, mode, block_size)
			VALUES (?, ?, ?) ON DUPLICATE KEY UPDATE namespace=namespace`, cfg.Namespace, cfg.Mode, cfg.BlockSize).Error
	})
	if err != nil {
		return nil, err
	}
	var durable int
	if err := db.WithContext(ctx).Raw("SELECT @@GLOBAL.innodb_flush_log_at_trx_commit").Row().Scan(&durable); err != nil {
		return nil, err
	}
	if durable != 1 {
		return nil, errors.New("seq requires innodb_flush_log_at_trx_commit=1")
	}
	var mode string
	var blockSize int64
	err = db.WithContext(ctx).Raw(`SELECT mode, block_size FROM seq_namespaces WHERE namespace=?`, cfg.Namespace).Row().Scan(&mode, &blockSize)
	if err != nil {
		return nil, err
	}
	if mode != cfg.Mode || blockSize != cfg.BlockSize {
		return nil, fmt.Errorf("namespace configuration mismatch: registered mode=%s block=%d, requested mode=%s block=%d", mode, blockSize, cfg.Mode, cfg.BlockSize)
	}
	return &store{db: db, namespace: cfg.Namespace}, nil
}

// The caller provides a root primary handle. Every reservation commits in
// its own transaction and never changes caller-owned connection settings.
func transaction(ctx context.Context, db *gorm.DB, fn func(*gorm.DB) error) error {
	return db.WithContext(ctx).Transaction(fn)
}

// reserve returns only after MySQL commits. An uncertain commit is never reused.
func (s *store) reserve(ctx context.Context, id string, count int64) (int64, error) {
	return s.reserveAfter(ctx, id, count, 0)
}

// Reserve strictly above both the durable watermark and the requested floor.
// The counter row lock ensures max(high, floor) never lowers another allocator's state.
func (s *store) reserveAfter(ctx context.Context, id string, count, floor int64) (int64, error) {
	r, err := s.reserveRangeAfter(ctx, id, count, floor, false)
	return r.End, err
}

// A final segment may be shorter than BlockSize. Determine its actual size
// while holding the durable counter lock, including advances by other instances.
func (s *store) reserveSegmentAfter(ctx context.Context, id string, count, floor int64) (Range, error) {
	return s.reserveRangeAfter(ctx, id, count, floor, true)
}

func (s *store) reserveRangeAfter(ctx context.Context, id string, count, floor int64, partial bool) (Range, error) {
	var result Range
	err := transaction(ctx, s.db, func(tx *gorm.DB) error {
		if err := tx.Exec(`INSERT INTO seq_counters(namespace, conv_id, high_watermark)
   VALUES (?, ?, 0) ON DUPLICATE KEY UPDATE namespace=namespace`, s.namespace, id).Error; err != nil {
			return err
		}
		var high int64
		if err := tx.Raw(`SELECT high_watermark FROM seq_counters
   WHERE namespace=? AND conv_id=? FOR UPDATE`, s.namespace, id).Row().Scan(&high); err != nil {
			return err
		}
		base := max(high, floor)
		size := count
		if size > MaxSeq-base {
			if !partial || base == MaxSeq {
				return ErrExhausted
			}
			size = MaxSeq - base
		}
		result = Range{Start: base + 1, End: base + size}
		return tx.Exec(`UPDATE seq_counters SET high_watermark=?,updated_at=CURRENT_TIMESTAMP(6)
   WHERE namespace=? AND conv_id=?`, result.End, s.namespace, id).Error
	})
	return result, err
}

func (s *store) watermark(ctx context.Context, id string) (int64, error) {
	var high int64
	err := s.db.WithContext(ctx).Raw(`SELECT high_watermark FROM seq_counters
		WHERE namespace=? AND conv_id=?`, s.namespace, id).Row().Scan(&high)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return high, err
}
