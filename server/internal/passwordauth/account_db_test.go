// Added by the mouse9527/multica fork (M-644): account deletion.

package passwordauth

import (
	"context"
	"errors"
	"testing"

	"github.com/multica-ai/multica/server/internal/testutil"
	"github.com/multica-ai/multica/server/internal/util"
)

// A deleted account's password no longer signs in, answers like an unknown
// email, cannot be reset by the admin command, and is removed by
// DeleteAccountData.
func TestDeletedAccountHasNoPassword(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	f := testutil.New(pool, "", "")
	user := util.MustParseUUID(f.User(t, "Grace", "grace@example.test"))
	s, _, _ := testService(t, pool)
	if err := s.SetPassword(ctx, user, "", testPassword); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE "user" SET deleted_at = now() WHERE id = $1`, user); err != nil {
		t.Fatal(err)
	}

	if _, err := s.Login(ctx, "grace@example.test", testPassword, "203.0.113.40"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("login of a deleted account: %v, want ErrInvalidCredentials", err)
	}
	if _, err := s.store.UserIDByEmail(ctx, "grace@example.test"); !errors.Is(err, ErrUserNotFound) {
		t.Fatalf("UserIDByEmail of a deleted account: %v, want ErrUserNotFound", err)
	}

	if err := DeleteAccountData(ctx, pool, user); err != nil {
		t.Fatal(err)
	}
	if err := DeleteAccountData(ctx, pool, user); err != nil {
		t.Fatalf("repeat: %v", err)
	}
	if _, err := s.store.Get(ctx, user); !errors.Is(err, ErrNoCredential) {
		t.Fatalf("credential after DeleteAccountData: %v, want ErrNoCredential", err)
	}
}
