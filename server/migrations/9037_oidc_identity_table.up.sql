-- Added by the mouse9527/multica fork: OIDC sign-in bound to the provider's user id (M-891).
--
-- One new table; no existing table is altered. A row says that the OIDC
-- identity (issuer, subject), the iss and sub of a verified ID Token, is the
-- Multica user user_id. The first OIDC sign-in of an identity finds the
-- account by its verified email and writes the row; later sign-ins of that
-- identity read the row only, so an email changed at the provider does not
-- move the sign-in to another account.
--
-- (issuer, subject) is the primary key; 9038 adds the unique index that
-- allows one subject per user and issuer. No foreign key (repo rule):
-- account deletion removes a user's rows (oidcauth.DeleteAccountData).
--
-- As in 9004, the DDL runs through EXECUTE inside a DO block so sqlc, which
-- reads this directory as its schema, does not see the table: the oidcauth
-- package uses hand-written SQL only, so the shared
-- pkg/db/generated/models.go stays as upstream has it.

DO $oidc_identity$
BEGIN
    EXECUTE $ddl$
    CREATE TABLE IF NOT EXISTS user_oidc_identity (
        issuer     TEXT NOT NULL CHECK (issuer <> ''),
        subject    TEXT NOT NULL CHECK (subject <> ''),
        user_id    UUID NOT NULL,
        created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
        PRIMARY KEY (issuer, subject)
    )
    $ddl$;
END
$oidc_identity$;
