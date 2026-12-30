// Added by the mouse9527/multica fork: OIDC login (M-881).
// Modified for the mouse9527/multica fork: identity conflict and deleted account (M-891), two-step verification.
import { ApiError, clientErrorMessage, errorCode } from "@multica/core/api";

export type OIDCCallbackError =
  | {
      kind:
        | "invalid_cli_callback"
        | "missing_code"
        | "access_denied"
        | "login_failed"
        | "account_disabled"
        | "signup_prohibited"
        | "email_not_allowed"
        | "state_invalid"
        | "email_unverified"
        | "identity_conflict"
        | "account_deleted"
        | "code_invalid"
        | "two_factor_expired";
    }
  | { kind: "raw"; text: string };

export function oidcCallbackErrorFrom(err: unknown): OIDCCallbackError {
  // An actionable code is meaningful only on a client error. A provider or
  // internal failure must not turn into a specific user diagnosis.
  if (!(err instanceof ApiError) || err.status < 400 || err.status >= 500) {
    return { kind: "login_failed" };
  }

  switch (errorCode(err)) {
    case "account_disabled":
      return { kind: "account_disabled" };
    case "signup_prohibited":
      return { kind: "signup_prohibited" };
    case "email_not_allowed":
      return { kind: "email_not_allowed" };
    case "oidc_state_invalid":
      return { kind: "state_invalid" };
    case "oidc_email_unverified":
      return { kind: "email_unverified" };
    case "oidc_identity_conflict":
      return { kind: "identity_conflict" };
    case "account_deleted":
      return { kind: "account_deleted" };
    case "oauth_code_invalid":
      return { kind: "code_invalid" };
    default:
      break;
  }

  const clientMessage = clientErrorMessage(err);
  return clientMessage
    ? { kind: "raw", text: clientMessage }
    : { kind: "login_failed" };
}
