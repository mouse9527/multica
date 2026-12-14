import { beforeEach, describe, expect, it } from "vitest";
import { saveOIDCLoginMetadata, takeOIDCLoginMetadata } from "./oidc-login";

const KEY = "multica_oidc_login";

describe("OIDC login metadata", () => {
  beforeEach(() => {
    window.sessionStorage.clear();
  });

  it("round-trips once", () => {
    saveOIDCLoginMetadata({
      next: "/invite/abc",
      cliCallback: "http://localhost:9876/callback",
      cliState: "cli-state",
    });
    expect(takeOIDCLoginMetadata()).toEqual({
      next: "/invite/abc",
      cliCallback: "http://localhost:9876/callback",
      cliState: "cli-state",
    });
    expect(takeOIDCLoginMetadata()).toEqual({});
  });

  it("is empty when nothing was saved", () => {
    expect(takeOIDCLoginMetadata()).toEqual({});
  });

  it("ignores stale metadata", () => {
    saveOIDCLoginMetadata({ next: "/invite/abc" });
    expect(takeOIDCLoginMetadata(Date.now() + 11 * 60 * 1000)).toEqual({});
  });

  it("drops an off-origin next and malformed fields", () => {
    window.sessionStorage.setItem(
      KEY,
      JSON.stringify({ next: "https://evil.example", cliCallback: 42, savedAt: Date.now() }),
    );
    expect(takeOIDCLoginMetadata()).toEqual({});

    window.sessionStorage.setItem(KEY, "not json");
    expect(takeOIDCLoginMetadata()).toEqual({});
  });

  it("keeps a CLI state only together with its callback", () => {
    window.sessionStorage.setItem(KEY, JSON.stringify({ cliState: "orphan", savedAt: Date.now() }));
    expect(takeOIDCLoginMetadata()).toEqual({});
  });
});
