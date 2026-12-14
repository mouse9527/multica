// @vitest-environment node

import { describe, expect, it } from "vitest";
import { ApiError } from "@multica/core/api";
import { oidcCallbackErrorFrom } from "./oidc-callback-error";

describe("oidcCallbackErrorFrom", () => {
  it.each([
    ["account_disabled", "account_disabled"],
    ["signup_prohibited", "signup_prohibited"],
    ["email_not_allowed", "email_not_allowed"],
    ["oidc_state_invalid", "state_invalid"],
    ["oidc_email_unverified", "email_unverified"],
    ["oidc_identity_conflict", "identity_conflict"],
    ["account_deleted", "account_deleted"],
    ["oauth_code_invalid", "code_invalid"],
  ] as const)("maps the %s code to the %s kind", (code, kind) => {
    const err = new ApiError("English fallback", 403, "Forbidden", { code });
    expect(oidcCallbackErrorFrom(err)).toEqual({ kind });
  });

  it("keeps an actionable message from an uncoded 4xx", () => {
    const err = new ApiError("code and state are required", 400, "Bad Request");
    expect(oidcCallbackErrorFrom(err)).toEqual({ kind: "raw", text: "code and state are required" });
  });

  it("never turns a provider or server failure into a specific diagnosis", () => {
    const err = new ApiError("sign-in with the identity provider failed", 502, "Bad Gateway", {
      code: "oidc_email_unverified",
    });
    expect(oidcCallbackErrorFrom(err)).toEqual({ kind: "login_failed" });
    expect(oidcCallbackErrorFrom(new Error("network"))).toEqual({ kind: "login_failed" });
  });
});
