// @vitest-environment node
import { describe, expect, it, vi } from "vitest";
import type { ApiClient } from "../api/client";
import { AppConfigSchema } from "../api/schemas";
import { oidcExchange, oidcStartUrl } from "./api";
import { oidcAuthConfigStore } from "./config";

function fakeClient(response: unknown) {
  const request = vi.fn().mockResolvedValue(response);
  return { client: { request } as unknown as ApiClient, request };
}

describe("oidcExchange", () => {
  it("posts the code and state and returns the session", async () => {
    const { client, request } = fakeClient({
      token: "jwt",
      user: { id: "u1", email: "a@example.com", name: "A" },
    });
    const res = await oidcExchange(client, "the-code", "the-state");
    expect(request).toHaveBeenCalledWith("/auth/oidc/exchange", {
      method: "POST",
      body: JSON.stringify({ code: "the-code", state: "the-state" }),
    });
    expect(res.token).toBe("jwt");
    expect(res.user.id).toBe("u1");
  });

  it("throws on a malformed success body instead of inventing a session", async () => {
    const { client } = fakeClient({ user: { id: "u1" } });
    await expect(oidcExchange(client, "c", "s")).rejects.toThrow(/Malformed response/);
  });

  it("does not put the response body in its error", async () => {
    const { client } = fakeClient({ token: "", secret: "leaked-token-value" });
    const err = await oidcExchange(client, "c", "s").catch((e: Error) => e);
    expect(String(err)).not.toContain("leaked-token-value");
  });
});

describe("oidcStartUrl", () => {
  it("joins the API base and the start path", () => {
    expect(oidcStartUrl({ getBaseUrl: () => "" })).toBe("/auth/oidc/start");
    expect(oidcStartUrl({ getBaseUrl: () => "https://api.example.test/" })).toBe(
      "https://api.example.test/auth/oidc/start",
    );
  });
});

describe("oidcAuthConfigStore", () => {
  it("only turns on for an explicit true", () => {
    const { setOIDCLogin } = oidcAuthConfigStore.getState();
    for (const value of [undefined, "true", 1, null, {}]) {
      setOIDCLogin(value, "Authentik");
      expect(oidcAuthConfigStore.getState().oidcLoginEnabled).toBe(false);
    }
    setOIDCLogin(true, "Authentik");
    expect(oidcAuthConfigStore.getState().oidcLoginEnabled).toBe(true);
    expect(oidcAuthConfigStore.getState().oidcLoginLabel).toBe("Authentik");
    setOIDCLogin(undefined, undefined);
    expect(oidcAuthConfigStore.getState().oidcLoginEnabled).toBe(false);
  });

  it("falls back to the default label and caps its length", () => {
    const { setOIDCLogin } = oidcAuthConfigStore.getState();
    for (const label of [undefined, "", "   ", 42, null]) {
      setOIDCLogin(true, label);
      expect(oidcAuthConfigStore.getState().oidcLoginLabel).toBe("SSO");
    }
    setOIDCLogin(true, "x".repeat(200));
    expect(oidcAuthConfigStore.getState().oidcLoginLabel).toHaveLength(64);
  });
});

describe("AppConfigSchema OIDC fields", () => {
  it("defaults to off when the server omits them", () => {
    const parsed = AppConfigSchema.parse({ cdn_domain: "" });
    expect(parsed.oidc_login_enabled).toBe(false);
    expect(parsed.oidc_login_label).toBeUndefined();
  });

  it("coerces malformed values instead of trusting them", () => {
    const parsed = AppConfigSchema.parse({
      cdn_domain: "",
      oidc_login_enabled: "yes",
      oidc_login_label: 7,
    });
    expect(parsed.oidc_login_enabled).toBe(false);
    expect(parsed.oidc_login_label).toBeUndefined();
  });

  it("carries a genuine configuration through", () => {
    const parsed = AppConfigSchema.parse({
      cdn_domain: "",
      oidc_login_enabled: true,
      oidc_login_label: "Authentik",
    });
    expect(parsed.oidc_login_enabled).toBe(true);
    expect(parsed.oidc_login_label).toBe("Authentik");
  });
});
