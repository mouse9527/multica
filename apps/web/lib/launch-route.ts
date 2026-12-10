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

export interface LaunchCookies {
  hasSession: boolean;
  lastSlug: string | undefined;
  /** Raw `multica_landing_page` cookie value. */
  landingPage: string | undefined;
}

/**
 * The redirect target for a launch, or null when `pathname` is not the launch
 * path. A signed-in session lands on its last workspace's default page, the
 * same route the logged-in site root uses. Without a session, or with no
 * known workspace yet, `/login` resolves the right destination itself
 * (pending invitations, no workspace yet) and replaces to it.
 */
export function launchRedirectPath(pathname: string, cookies: LaunchCookies): string | null {
  if (pathname !== LAUNCH_PATH && pathname !== `${LAUNCH_PATH}/`) return null;
  if (!cookies.hasSession || !cookies.lastSlug) return "/login";
  return `/${cookies.lastSlug}/${parseLandingPage(cookies.landingPage)}`;
}
