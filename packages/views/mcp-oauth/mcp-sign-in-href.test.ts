// @vitest-environment node
// Added by the mouse9527/multica fork: sign in to an MCP server from a chat (M-1070).

import { describe, expect, it } from "vitest";
import { parseMcpSignInHref } from "./mcp-sign-in-href";

const AGENT = "11111111-2222-3333-4444-555555555555";

describe("parseMcpSignInHref", () => {
  it("reads the agent and the entry name", () => {
    expect(parseMcpSignInHref(`mention://mcp/${AGENT}/gateway`)).toEqual({ agentId: AGENT, name: "gateway" });
    // As mcpsignin.Href escapes it.
    expect(parseMcpSignInHref(`mention://mcp/${AGENT}/a%5D%28b%29%2Fc%20d`)).toEqual({ agentId: AGENT, name: "a](b)/c d" });
  });

  it("takes nothing else for a sign-in link", () => {
    for (const href of [
      undefined,
      "",
      `mention://agent/${AGENT}`,
      `mention://mcp/${AGENT}`,
      `mention://mcp/${AGENT}/`,
      `mention://mcp/${AGENT}/a/b`,
      `mention://mcp/${AGENT}/a?url=https://evil.example`,
      `mention://mcp/not-an-agent/gateway`,
      `mention://mcp/https://evil.example/gateway`,
      `mention://mcp/${AGENT}/%E0%A4%A`,
      `https://evil.example/mention://mcp/${AGENT}/gateway`,
    ]) {
      expect(parseMcpSignInHref(href), String(href)).toBeNull();
    }
  });
});
