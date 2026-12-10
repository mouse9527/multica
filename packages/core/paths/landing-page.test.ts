// @vitest-environment node
// Added by the mouse9527/multica fork: personal default landing page (M-752).
import { describe, expect, it } from "vitest";
import {
  DEFAULT_LANDING_PAGE,
  parseLandingPage,
  workspaceLandingPath,
} from "./landing-page";
import { paths } from "./paths";

describe("parseLandingPage", () => {
  it("defaults to issues", () => {
    expect(DEFAULT_LANDING_PAGE).toBe("issues");
  });

  it.each([undefined, null, "", "issues", "inbox", "CHAT", 1])(
    "reads %j as issues",
    (value) => {
      expect(parseLandingPage(value)).toBe("issues");
    },
  );

  it("reads chat as chat", () => {
    expect(parseLandingPage("chat")).toBe("chat");
  });
});

describe("workspaceLandingPath", () => {
  it("lands on the workspace's issues list by default", () => {
    expect(workspaceLandingPath("acme", "issues")).toBe(paths.workspace("acme").issues());
    expect(workspaceLandingPath("acme", "issues")).toBe("/acme/issues");
  });

  it("lands on the workspace's chat when chosen", () => {
    expect(workspaceLandingPath("acme", "chat")).toBe(paths.workspace("acme").chat());
    expect(workspaceLandingPath("acme", "chat")).toBe("/acme/chat");
  });
});
