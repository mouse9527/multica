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

const STORAGE_KEY = "multica_landing_page";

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
  const oneYear = 60 * 60 * 24 * 365;
  const cookie =
    page === DEFAULT_LANDING_PAGE
      ? `${LANDING_PAGE_COOKIE}=; path=/; max-age=0; SameSite=Lax${secure}`
      : `${LANDING_PAGE_COOKIE}=${page}; path=/; max-age=${oneYear}; SameSite=Lax${secure}`;
  // A document that may not set cookies (blocked cookies, sandboxed frame)
  // throws a `SecurityError` here. The proxy then keeps its default; the
  // in-app landing still follows the stored choice.
  try {
    document.cookie = cookie;
  } catch {
    // Nothing to fall back to: the cookie is only a mirror for the proxy.
  }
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
      name: STORAGE_KEY,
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

// Other web tabs and desktop windows share this storage but hold their own
// copy of the store. A `storage` event fires in every other document of the
// origin when one of them writes the key (or clears storage: key null), so
// re-reading it keeps open settings pages and switcher links current.
if (typeof window !== "undefined") {
  window.addEventListener("storage", (event) => {
    if (event.key === STORAGE_KEY || event.key === null) {
      void useLandingPageStore.persist.rehydrate();
    }
  });
}

/**
 * The persisted choice, or null when storage holds none, cannot be parsed, or
 * cannot be read at all: a browser that blocks site storage throws a
 * `SecurityError` on access, and the sign-in callback resolves its landing
 * through here, so a failed read must fall back instead of throwing.
 */
function readStoredLandingPage(): LandingPage | null {
  try {
    const raw = defaultStorage.getItem(STORAGE_KEY);
    if (raw === null) return null;
    return parseLandingPage((JSON.parse(raw) as { state?: { page?: unknown } }).state?.page);
  } catch {
    return null;
  }
}

/**
 * The current choice, for non-React callers (resolvers, the tab store). Read
 * from storage on every call rather than from this document's store, so a
 * change made in another tab or window applies even if its `storage` event
 * has not been delivered here; nothing stored means the default. Without a
 * window (SSR, node) there is no storage to read, so the store answers.
 */
export function getLandingPage(): LandingPage {
  if (typeof window === "undefined") return useLandingPageStore.getState().page;
  return readStoredLandingPage() ?? DEFAULT_LANDING_PAGE;
}

/** Where opening workspace `slug` lands under the current choice. */
export function landingPathFor(slug: string): string {
  return workspaceLandingPath(slug, getLandingPage());
}
