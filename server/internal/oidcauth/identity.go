// Added by the mouse9527/multica fork: OIDC sign-in bound to the provider's
// user id (M-891).

package oidcauth

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
)

// ErrIdentityConflict means a binding cannot be written: the account is
// already bound to another subject of the same issuer, or the identity was
// bound to another account in the meantime.
var ErrIdentityConflict = errors.New("oidcauth: the account is bound to another identity of this provider")

// ErrUserDeleted means the user to bind is gone or was deleted (account
// deletion tombstones the row) before the binding could be written.
var ErrUserDeleted = errors.New("oidcauth: the account was deleted")

// lockUserSQL takes the user row FOR SHARE. Account deletion takes it FOR
// UPDATE before it tombstones the account, so the two serialize: a binding
// written first is removed by the deletion cleanup afterwards, and a binding
// attempted after the tombstone sees deleted_at and is refused.
const lockUserSQL = `SELECT deleted_at IS NOT NULL FROM "user" WHERE id = $1 FOR SHARE`

// Querier is what the binding store needs: a pool or a transaction.
type Querier interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// BoundUser returns the user the identity (issuer, subject) is bound to.
// found is false when the identity has no binding yet.
func BoundUser(ctx context.Context, q Querier, issuer, subject string) (userID pgtype.UUID, found bool, err error) {
	err = q.QueryRow(ctx,
		`SELECT user_id FROM user_oidc_identity WHERE issuer = $1 AND subject = $2`,
		issuer, subject).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return pgtype.UUID{}, false, nil
	}
	if err != nil {
		return pgtype.UUID{}, false, fmt.Errorf("oidcauth: look up binding: %w", err)
	}
	return userID, true, nil
}

// Bind records that the identity (issuer, subject) is userID. Binding an
// identity again to the same user is a no-op. It returns ErrIdentityConflict
// when the user already has another subject at this issuer, or the identity
// belongs to another user; both cases are decided by the table's unique keys,
// so concurrent sign-ins cannot bind twice. It returns ErrUserDeleted when the
// user is deleted or being deleted.
//
// q must be the transaction that found or created the user: the row lock Bind
// takes holds off account deletion until that transaction ends.
func Bind(ctx context.Context, q Querier, issuer, subject string, userID pgtype.UUID) error {
	var deleted bool
	err := q.QueryRow(ctx, lockUserSQL, userID).Scan(&deleted)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && deleted) {
		return ErrUserDeleted
	}
	if err != nil {
		return fmt.Errorf("oidcauth: lock user: %w", err)
	}

	tag, err := q.Exec(ctx, `
		INSERT INTO user_oidc_identity (issuer, subject, user_id)
		VALUES ($1, $2, $3)
		ON CONFLICT DO NOTHING`, issuer, subject, userID)
	if err != nil {
		return fmt.Errorf("oidcauth: bind identity: %w", err)
	}
	if tag.RowsAffected() == 1 {
		return nil
	}
	bound, found, err := BoundUser(ctx, q, issuer, subject)
	if err != nil {
		return err
	}
	if found && bound == userID {
		return nil
	}
	return ErrIdentityConflict
}

// Execer is what DeleteAccountData needs: a pool or a transaction.
type Execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// DeleteAccountData removes the OIDC bindings of a deleted account, so the
// provider user can sign up again. Upstream's account deletion keeps the
// "user" row as a tombstone, so nothing else removes them; deleting them is
// safe to repeat.
func DeleteAccountData(ctx context.Context, q Execer, userID any) error {
	if _, err := q.Exec(ctx, `DELETE FROM user_oidc_identity WHERE user_id = $1`, userID); err != nil {
		return fmt.Errorf("oidcauth: delete bindings: %w", err)
	}
	return nil
}
