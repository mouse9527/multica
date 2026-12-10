/**
 * @vitest-environment jsdom
 */
// Added by the mouse9527/multica fork: personal default landing page (M-752).
// jsdom rather than node: the store mirrors the choice into `document.cookie`
// and persists through localStorage, both of which node would skip.
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Workspace } from "../types";
import { defaultStorage } from "../platform/storage";
import { LANDING_PAGE_COOKIE } from "./landing-page";
import {
  getLandingPage,
  landingPathFor,
  useLandingPageStore,
} from "./landing-page-store";
import { resolvePostAuthDestination } from "./resolve";

const STORAGE_KEY = "multica_landing_page";

function cookieValue(): string | null {
  const entry = document.cookie
    .split("; ")
    .find((part) => part.startsWith(`${LANDING_PAGE_COOKIE}=`));
  return entry ? entry.slice(LANDING_PAGE_COOKIE.length + 1) : null;
}

/** What another tab or window does: write the shared storage, then notify. */
function writeFromAnotherTab(page: string | null) {
  if (page === null) localStorage.removeItem(STORAGE_KEY);
  else localStorage.setItem(STORAGE_KEY, JSON.stringify({ state: { page }, version: 0 }));
}

function deliverStorageEvent(key: string | null = STORAGE_KEY) {
  window.dispatchEvent(new StorageEvent("storage", { key }));
}

function clearCookie() {
  document.cookie = `${LANDING_PAGE_COOKIE}=; path=/; max-age=0`;
}

afterEach(() => {
  vi.restoreAllMocks();
  useLandingPageStore.getState().setPage("issues");
  localStorage.removeItem(STORAGE_KEY);
  clearCookie();
});

describe("useLandingPageStore", () => {
  it("starts on issues and writes no cookie", () => {
    expect(getLandingPage()).toBe("issues");
    expect(landingPathFor("acme")).toBe("/acme/issues");
    expect(cookieValue()).toBeNull();
  });

  it("choosing chat persists it, mirrors it into the cookie and moves the landing path", () => {
    useLandingPageStore.getState().setPage("chat");

    expect(getLandingPage()).toBe("chat");
    expect(landingPathFor("acme")).toBe("/acme/chat");
    expect(JSON.parse(localStorage.getItem(STORAGE_KEY) ?? "{}").state.page).toBe("chat");
    expect(cookieValue()).toBe("chat");
  });

  it("switching back to issues restores the path and removes the cookie", () => {
    useLandingPageStore.getState().setPage("chat");
    useLandingPageStore.getState().setPage("issues");

    expect(landingPathFor("acme")).toBe("/acme/issues");
    expect(cookieValue()).toBeNull();
  });

  it("re-issues a missing cookie from the stored choice on load", async () => {
    localStorage.setItem(STORAGE_KEY, JSON.stringify({ state: { page: "chat" }, version: 0 }));
    clearCookie();

    await useLandingPageStore.persist.rehydrate();

    expect(getLandingPage()).toBe("chat");
    expect(cookieValue()).toBe("chat");
  });

  it("drops a stale cookie when nothing is stored", async () => {
    document.cookie = `${LANDING_PAGE_COOKIE}=chat; path=/`;

    await useLandingPageStore.persist.rehydrate();

    expect(getLandingPage()).toBe("issues");
    expect(cookieValue()).toBeNull();
  });

  it("treats an unknown stored value as issues", async () => {
    localStorage.setItem(STORAGE_KEY, JSON.stringify({ state: { page: "inbox" }, version: 0 }));

    await useLandingPageStore.persist.rehydrate();

    expect(getLandingPage()).toBe("issues");
    expect(landingPathFor("acme")).toBe("/acme/issues");
  });

  describe("a change made in another tab or window", () => {
    it("applies to the next landing here before any storage event arrives", () => {
      writeFromAnotherTab("chat");

      expect(useLandingPageStore.getState().page).toBe("issues");
      expect(getLandingPage()).toBe("chat");
      expect(landingPathFor("acme")).toBe("/acme/chat");

      writeFromAnotherTab("issues");
      expect(landingPathFor("acme")).toBe("/acme/issues");
    });

    it("updates this document's store when the storage event arrives, and back again", () => {
      writeFromAnotherTab("chat");
      deliverStorageEvent();
      expect(useLandingPageStore.getState().page).toBe("chat");

      writeFromAnotherTab("issues");
      deliverStorageEvent();
      expect(useLandingPageStore.getState().page).toBe("issues");
      expect(landingPathFor("acme")).toBe("/acme/issues");
    });

    it("falls back to issues when another tab clears storage", () => {
      useLandingPageStore.getState().setPage("chat");

      localStorage.clear();
      deliverStorageEvent(null);

      expect(useLandingPageStore.getState().page).toBe("issues");
      expect(landingPathFor("acme")).toBe("/acme/issues");
    });

    it("ignores storage events for other keys", () => {
      useLandingPageStore.getState().setPage("chat");
      localStorage.setItem(STORAGE_KEY, JSON.stringify({ state: { page: "issues" }, version: 0 }));

      deliverStorageEvent("some_other_key");

      expect(useLandingPageStore.getState().page).toBe("chat");
    });
  });

  describe("when the browser blocks site storage or cookies", () => {
    const denied = () => {
      throw new DOMException("The operation is insecure.", "SecurityError");
    };

    it("resolves the issues landing instead of throwing when storage cannot be read", () => {
      vi.spyOn(defaultStorage, "getItem").mockImplementation(denied);
      const acme = { id: "id-acme", slug: "acme" } as Workspace;

      expect(getLandingPage()).toBe("issues");
      expect(landingPathFor("acme")).toBe("/acme/issues");
      // The OAuth callback and sign-in pages resolve their destination here.
      expect(resolvePostAuthDestination([acme], true)).toBe("/acme/issues");
    });

    it("still records the choice when the cookie cannot be written", () => {
      Object.defineProperty(document, "cookie", {
        configurable: true,
        get: () => "",
        set: denied,
      });
      try {
        expect(() => useLandingPageStore.getState().setPage("chat")).not.toThrow();
        expect(getLandingPage()).toBe("chat");
        expect(landingPathFor("acme")).toBe("/acme/chat");
      } finally {
        // Drop the own property so the prototype's real accessor is back.
        delete (document as { cookie?: string }).cookie;
      }
    });
  });
});
