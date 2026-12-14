// Fork of mouse9527/multica: OIDC login (M-881). Upstream has no such
// endpoints; they exist only when the server sets MULTICA_OIDC_ENABLED (see
// docs/oidc-login.md).
import { z, type ZodType } from "zod";
import type { ApiClient, LoginResponse } from "../api/client";
import { UserSchema } from "../api/schemas";

/** Backend path that starts the sign-in: a browser navigation, not a fetch. */
export const OIDC_START_PATH = "/auth/oidc/start";

/** Web page the provider redirects back to (MULTICA_OIDC_REDIRECT_URI). */
export const OIDC_CALLBACK_PATH = "/login/oidc";

const OIDCLoginResponseSchema: ZodType = z.object({
  token: z.string().min(1),
  user: UserSchema,
});

/** URL the browser navigates to so the server can redirect to the provider. */
export function oidcStartUrl(client: Pick<ApiClient, "getBaseUrl">): string {
  const base = client.getBaseUrl().replace(/\/+$/, "");
  return `${base}${OIDC_START_PATH}`;
}

/**
 * POST /auth/oidc/exchange with the code and state the provider sent back.
 * Same response and cookies as the other sign-ins. A malformed success body
 * throws: there is no safe session to fall back to.
 */
export async function oidcExchange(
  client: ApiClient,
  code: string,
  state: string,
): Promise<LoginResponse> {
  const raw = await client.request("/auth/oidc/exchange", {
    method: "POST",
    body: JSON.stringify({ code, state }),
  });
  // safeParse instead of parseWithFallback: its warning logs the received
  // body, and this one carries a session token.
  const parsed = OIDCLoginResponseSchema.safeParse(raw);
  if (!parsed.success) {
    throw new Error("Malformed response from POST /auth/oidc/exchange");
  }
  return parsed.data as LoginResponse;
}
