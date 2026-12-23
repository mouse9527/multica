// @vitest-environment jsdom
// Added by the mouse9527/multica fork: sign in to an MCP server from a chat (M-1070).

import { afterEach, describe, expect, it, vi } from "vitest";
import { openExternal } from "./open-external";

const URL = "https://auth.example.com/authorize";

function withDesktop(open: () => Promise<void>) {
  (window as unknown as { desktopAPI?: unknown }).desktopAPI = { openExternal: open };
}

afterEach(() => {
  delete (window as unknown as { desktopAPI?: unknown }).desktopAPI;
});

describe("openExternal on desktop", () => {
  it("passes on the main process's refusal, so a caller can say so", async () => {
    withDesktop(() => Promise.reject(new Error("no browser")));
    await expect(openExternal(URL, { webTarget: "same-tab" })).rejects.toThrow("no browser");
  });

  it("resolves once the browser was opened", async () => {
    const open = vi.fn().mockResolvedValue(undefined);
    withDesktop(open);
    await openExternal(URL);
    expect(open).toHaveBeenCalledWith(URL);
  });
});
