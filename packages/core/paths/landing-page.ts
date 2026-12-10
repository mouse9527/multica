// Added by the mouse9527/multica fork: personal default landing page (M-752).
import { paths } from "./paths";

/**
 * The page a workspace opens on: after sign-in, from the site root, and when
 * a workspace is opened from a switcher. Each value is also the route segment
 * it lands on, so the server-side proxy builds the URL from it directly.
 *
 * This module is pure (no store, no storage) so `apps/web/proxy.ts` can read
 * the cookie value through it on the server. The device-local store lives in
 * `landing-page-store.ts`.
 */
export type LandingPage = "issues" | "chat";

/** What every client lands on until the user picks otherwise. */
export const DEFAULT_LANDING_PAGE: LandingPage = "issues";

/**
 * Mirror of the stored preference for the Next.js proxy, which cannot read
 * localStorage. Only written while the choice differs from the default, so a
 * user who never changes it carries no extra cookie.
 */
export const LANDING_PAGE_COOKIE = "multica_landing_page";

/** Anything unknown (missing cookie, stale value) falls back to the default. */
export function parseLandingPage(value: unknown): LandingPage {
  return value === "chat" ? "chat" : DEFAULT_LANDING_PAGE;
}

/** The landing URL of workspace `slug` for the given preference. */
export function workspaceLandingPath(slug: string, page: LandingPage): string {
  const ws = paths.workspace(slug);
  return page === "chat" ? ws.chat() : ws.issues();
}
