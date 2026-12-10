// Added by the mouse9527/multica fork: personal default landing page (M-752).
import { create } from "zustand";
import { createJSONStorage, persist } from "zustand/middleware";
import { defaultStorage } from "../platform/storage";
import {
  DEFAULT_LANDING_PAGE,
  LANDING_PAGE_COOKIE,
  parseLandingPage,
  workspaceLandingPath,
  type LandingPage,
} from "./landing-page";

/**
 * Which page a workspace opens on for this device. A personal habit like the
 * Inbox bar, so it persists globally via `defaultStorage` (web localStorage,
 * the desktop renderer's localStorage) rather than per workspace or account.
 */
interface LandingPageStore {
  page: LandingPage;
  setPage: (page: LandingPage) => void;
}

/**
 * Keep the proxy's cookie in step with the stored choice. The default writes
 * nothing and removes a leftover cookie, so the proxy's fallback applies.
 */
function syncLandingPageCookie(page: LandingPage): void {
  if (typeof document === "undefined") return;
  const secure =
    typeof location !== "undefined" && location.protocol === "https:"
      ? "; Secure"
      : "";
  if (page === DEFAULT_LANDING_PAGE) {
    document.cookie = `${LANDING_PAGE_COOKIE}=; path=/; max-age=0; SameSite=Lax${secure}`;
    return;
  }
  const oneYear = 60 * 60 * 24 * 365;
  document.cookie = `${LANDING_PAGE_COOKIE}=${page}; path=/; max-age=${oneYear}; SameSite=Lax${secure}`;
}

export const useLandingPageStore = create<LandingPageStore>()(
  persist(
    (set) => ({
      page: DEFAULT_LANDING_PAGE,
      setPage: (page) => {
        const next = parseLandingPage(page);
        set({ page: next });
        syncLandingPageCookie(next);
      },
    }),
    {
      name: "multica_landing_page",
      storage: createJSONStorage(() => defaultStorage),
      partialize: (state) => ({ page: state.page }),
      // A stored value from another build may not be a known page.
      merge: (persisted, current) => ({
        ...current,
        page: parseLandingPage((persisted as { page?: unknown } | undefined)?.page),
      }),
      // Re-issue the cookie on every load: it expires, and a user may clear
      // cookies without clearing site storage.
      onRehydrateStorage: () => (state) => {
        if (state) syncLandingPageCookie(state.page);
      },
    },
  ),
);

/** The current choice, for non-React callers (resolvers, the tab store). */
export function getLandingPage(): LandingPage {
  return useLandingPageStore.getState().page;
}

/** Where opening workspace `slug` lands under the current choice. */
export function landingPathFor(slug: string): string {
  return workspaceLandingPath(slug, getLandingPage());
}
