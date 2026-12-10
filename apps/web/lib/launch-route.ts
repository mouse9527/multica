// Added by the mouse9527/multica fork: installed web app launch path (M-754).
import { parseLandingPage } from "@multica/core/paths/landing-page";

/**
 * Where the installed web app starts. The manifest cannot know a workspace
 * slug or the device's default page, so it launches here and the proxy picks
 * the route from the session cookies.
 *
 * `dashboard` is a reserved slug (server/internal/handler/reserved_slugs.json),
 * so no workspace route can sit behind it, and it is not a marketing page, so
 * the official marketing hosts do not keep it on the public site the way they
 * keep `/`.
 */
export const LAUNCH_PATH = "/dashboard";

/**
 * The manifest's previous start URL. Some platforms (iOS among them) keep the
 * start URL an icon was added with, so icons installed before the change still
 * launch here. The app itself never links to the bare path: in-app Inbox links
 * carry the workspace slug, and the manifest's Inbox shortcut carries a query.
 */
export const LEGACY_LAUNCH_PATH = "/inbox";

export interface LaunchCookies {
  hasSession: boolean;
  lastSlug: string | undefined;
  /** Raw `multica_landing_page` cookie value. */
  landingPage: string | undefined;
}

/**
 * The redirect target for a launch, or null when the request is not one.
 *
 * - The launch path: a signed-in session lands on its last workspace's default
 *   page, the same route the logged-in site root uses. Without a session, or
 *   with no known workspace yet, `/login` resolves the right destination
 *   itself (pending invitations, no workspace yet) and replaces to it.
 * - The bare legacy launch path, for a signed-in session with a known
 *   workspace: the same default-page route, so an old icon opens Issues or
 *   Chat like a new one. A query or a deeper path is not a launch and returns
 *   null, keeping the legacy `/inbox` redirect; so does a request without a
 *   session or workspace, which that redirect already sends to `/login`.
 */
export function launchRedirectPath(
  pathname: string,
  search: string,
  cookies: LaunchCookies,
): string | null {
  const page = parseLandingPage(cookies.landingPage);
  if (pathname === LAUNCH_PATH || pathname === `${LAUNCH_PATH}/`) {
    if (!cookies.hasSession || !cookies.lastSlug) return "/login";
    return `/${cookies.lastSlug}/${page}`;
  }
  if (pathname === LEGACY_LAUNCH_PATH && search === "" && cookies.hasSession && cookies.lastSlug) {
    return `/${cookies.lastSlug}/${page}`;
  }
  return null;
}
