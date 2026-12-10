/**
 * @vitest-environment jsdom
 */
// Added by the mouse9527/multica fork: personal default landing page (M-752).
// jsdom rather than node: the store mirrors the choice into `document.cookie`
// and persists through localStorage, both of which node would skip.
import { afterEach, describe, expect, it } from "vitest";
import { LANDING_PAGE_COOKIE } from "./landing-page";
import {
  getLandingPage,
  landingPathFor,
  useLandingPageStore,
} from "./landing-page-store";

const STORAGE_KEY = "multica_landing_page";

function cookieValue(): string | null {
  const entry = document.cookie
    .split("; ")
    .find((part) => part.startsWith(`${LANDING_PAGE_COOKIE}=`));
  return entry ? entry.slice(LANDING_PAGE_COOKIE.length + 1) : null;
}

function clearCookie() {
  document.cookie = `${LANDING_PAGE_COOKIE}=; path=/; max-age=0`;
}

afterEach(() => {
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
});
