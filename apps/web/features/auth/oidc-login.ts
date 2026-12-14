// Added by the mouse9527/multica fork: OIDC login (M-881).
//
// The server keeps the protocol state (state, nonce, PKCE verifier) in its
// own cookie. Where to land afterwards stays in this tab: a `next` path, or
// the CLI callback being authorized. It is read once on /login/oidc.
import { api } from "@multica/core/api";
import { sanitizeNextUrl } from "@multica/core/auth";
import { oidcStartUrl } from "@multica/core/oidcauth";

const STORAGE_KEY = "multica_oidc_login";
// Matches the server's transaction lifetime; older metadata is ignored.
const METADATA_TTL_MS = 10 * 60 * 1000;

export interface OIDCLoginMetadata {
  next?: string;
  cliCallback?: string;
  cliState?: string;
}

interface StoredMetadata extends OIDCLoginMetadata {
  savedAt: number;
}

function optionalString(value: unknown): string | undefined {
  return typeof value === "string" && value !== "" ? value : undefined;
}

export function saveOIDCLoginMetadata(meta: OIDCLoginMetadata): void {
  const stored: StoredMetadata = { ...meta, savedAt: Date.now() };
  try {
    sessionStorage.setItem(STORAGE_KEY, JSON.stringify(stored));
  } catch {
    // Storage unavailable: the sign-in still works and lands on the default page.
  }
}

/** Returns and forgets the saved metadata; empty when missing or stale. */
export function takeOIDCLoginMetadata(now = Date.now()): OIDCLoginMetadata {
  let raw: string | null = null;
  try {
    raw = sessionStorage.getItem(STORAGE_KEY);
    sessionStorage.removeItem(STORAGE_KEY);
  } catch {
    return {};
  }
  if (!raw) return {};
  let parsed: unknown;
  try {
    parsed = JSON.parse(raw);
  } catch {
    return {};
  }
  if (!parsed || typeof parsed !== "object") return {};
  const stored = parsed as Record<string, unknown>;
  if (typeof stored.savedAt !== "number" || now - stored.savedAt > METADATA_TTL_MS) {
    return {};
  }
  const next = sanitizeNextUrl(optionalString(stored.next) ?? null) ?? undefined;
  const cliCallback = optionalString(stored.cliCallback);
  const cliState = cliCallback ? optionalString(stored.cliState) : undefined;
  return {
    ...(next ? { next } : {}),
    ...(cliCallback ? { cliCallback } : {}),
    ...(cliState ? { cliState } : {}),
  };
}

/** Saves where to land, then hands the tab to the server's start endpoint. */
export function startOIDCLogin(meta: OIDCLoginMetadata): void {
  saveOIDCLoginMetadata(meta);
  window.location.assign(oidcStartUrl(api));
}
