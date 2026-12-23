package crypto

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/1xxn/getafjob/internal/platform/db"
)

func systemAAD(name string) []byte { return []byte("getafjob/v1/system/" + name) }

// SystemSecret returns a secret of KeySize bytes the instance made for itself, creating it on first use. All roles
// get the same one. It is wrapped with the master key; after a rotation the first read wraps it again. A secret whose
// master key is gone is made anew, so use it only for what can start over.
func (e *Envelope) SystemSecret(ctx context.Context, name string, create func() ([]byte, error)) (secret []byte, err error) {
	err = db.InSystemTx(ctx, e.pool, func(tx pgx.Tx) error {
		// One caller at a time, so that two roles starting together agree on one secret.
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('system_secret:' || $1, 0))", name); err != nil {
			return err
		}
		var id string
		var wrapped []byte
		err := tx.QueryRow(ctx, "SELECT master_key_id, wrapped FROM system_secrets WHERE name = $1", name).Scan(&id, &wrapped)
		switch {
		case err == nil:
			if secret, err = e.ring.unwrap(id, wrapped, systemAAD(name)); err == nil && id == e.ring.CurrentID() {
				return nil
			}
		case !errors.Is(err, pgx.ErrNoRows):
			return err
		}
		if secret == nil {
			if secret, err = create(); err != nil {
				return err
			}
			if len(secret) != KeySize {
				return fmt.Errorf("system secret %s: %d bytes, want %d", name, len(secret), KeySize)
			}
		}
		if id, wrapped, err = e.ring.wrap(secret, systemAAD(name)); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO system_secrets (name, master_key_id, wrapped, created_at) VALUES ($1, $2, $3, $4)
			ON CONFLICT (name) DO UPDATE SET master_key_id = EXCLUDED.master_key_id, wrapped = EXCLUDED.wrapped`, name, id, wrapped, e.now())
		return err
	})
	return secret, err
}
