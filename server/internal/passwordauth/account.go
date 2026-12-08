// Added by the mouse9527/multica fork (M-644): account deletion.

package passwordauth

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgconn"
)

// Execer is what DeleteAccountData needs: a pool or a transaction.
type Execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// DeleteAccountData removes the password of a deleted account. Upstream's
// account deletion keeps the "user" row as a tombstone, so nothing else
// removes it; deleting it is safe to repeat.
func DeleteAccountData(ctx context.Context, q Execer, userID any) error {
	if _, err := q.Exec(ctx, `DELETE FROM user_credential WHERE user_id = $1`, userID); err != nil {
		return fmt.Errorf("passwordauth: delete credential: %w", err)
	}
	return nil
}
