// Added by the mouse9527/multica fork: installed web app launch path (M-754).
import { describe, expect, it } from "vitest";
import { isReservedSlug } from "@multica/core/paths";
import { isLandingPath } from "./landing-locale-path";
import { LAUNCH_PATH, LEGACY_LAUNCH_PATH, launchRedirectPath } from "./launch-route";

const signedIn = { hasSession: true, lastSlug: "acme" };

describe("launchRedirectPath: launch path", () => {
  it("ignores every other path", () => {
    for (const path of ["/", "/acme/chat", "/dashboard/x", "/dashboards", "/inbox/x", "/my-issues"]) {
      expect(launchRedirectPath(path, "", { ...signedIn, landingPage: "chat" })).toBeNull();
    }
  });

  it("lands on the issues route by default", () => {
    expect(launchRedirectPath(LAUNCH_PATH, "", { ...signedIn, landingPage: undefined })).toBe(
      "/acme/issues",
    );
  });

  it("lands on the chat route when the default page is chat", () => {
    expect(launchRedirectPath(LAUNCH_PATH, "", { ...signedIn, landingPage: "chat" })).toBe(
      "/acme/chat",
    );
    expect(launchRedirectPath(`${LAUNCH_PATH}/`, "", { ...signedIn, landingPage: "chat" })).toBe(
      "/acme/chat",
    );
  });

  it.each(["issues", "inbox", "", "CHAT"])("falls back to issues for cookie %j", (value) => {
    expect(launchRedirectPath(LAUNCH_PATH, "", { ...signedIn, landingPage: value })).toBe(
      "/acme/issues",
    );
  });

  it("sends a launch without a session or a known workspace to login", () => {
    expect(
      launchRedirectPath(LAUNCH_PATH, "", { hasSession: false, lastSlug: "acme", landingPage: "chat" }),
    ).toBe("/login");
    expect(
      launchRedirectPath(LAUNCH_PATH, "", { hasSession: true, lastSlug: undefined, landingPage: "chat" }),
    ).toBe("/login");
  });

  it("uses a path no workspace or marketing page can own", () => {
    const segment = LAUNCH_PATH.slice(1);
    expect(isReservedSlug(segment)).toBe(true);
    expect(isLandingPath(LAUNCH_PATH)).toBe(false);
  });
});

describe("launchRedirectPath: icons installed with the old start URL", () => {
  it("opens the chat route when the default page is chat", () => {
    expect(launchRedirectPath(LEGACY_LAUNCH_PATH, "", { ...signedIn, landingPage: "chat" })).toBe(
      "/acme/chat",
    );
  });

  it.each([undefined, "issues", "inbox", "", "CHAT"])(
    "opens the issues route for cookie %j",
    (value) => {
      expect(launchRedirectPath(LEGACY_LAUNCH_PATH, "", { ...signedIn, landingPage: value })).toBe(
        "/acme/issues",
      );
    },
  );

  it.each([undefined, "chat"])(
    "keeps the legacy redirect for a query, such as the Inbox shortcut (cookie %j)",
    (value) => {
      expect(
        launchRedirectPath(LEGACY_LAUNCH_PATH, "?view=inbox", { ...signedIn, landingPage: value }),
      ).toBeNull();
    },
  );

  it("keeps the legacy redirect without a session or a known workspace", () => {
    expect(
      launchRedirectPath(LEGACY_LAUNCH_PATH, "", { hasSession: false, lastSlug: "acme", landingPage: "chat" }),
    ).toBeNull();
    expect(
      launchRedirectPath(LEGACY_LAUNCH_PATH, "", { hasSession: true, lastSlug: undefined, landingPage: "chat" }),
    ).toBeNull();
  });
});
