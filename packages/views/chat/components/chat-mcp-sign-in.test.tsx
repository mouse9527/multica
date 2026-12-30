// Added by the mouse9527/multica fork: sign in to an MCP server from a chat (M-1070).
//
// The link an agent writes becomes a button in a chat message, and stays text
// in the same renderer anywhere else (comments, to-dos).

import type { ReactElement, ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { render, screen } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { ApiClient, setApiInstance } from "@multica/core/api";
import { configStore } from "@multica/core/config";
import { I18nProvider } from "@multica/core/i18n/react";
import type { ChatMessage } from "@multica/core/types";
import enChat from "../../locales/en/chat.json";
import enMcpOAuth from "../../locales/en/mcpoauth.json";
import { NavigationProvider } from "../../navigation/context";
import type { NavigationAdapter } from "../../navigation/types";
import { RichContent } from "../../rich-content";
import { ChatMessageList } from "./chat-message-list";

// As in chat-message-list.test.tsx: the real list renders no rows in jsdom.
vi.mock("./chat-virtual-list", () => ({
  ChatVirtualList: ({ data, itemContent }: { data: unknown[]; itemContent: (i: number, item: unknown) => ReactElement }) => (
    <div>
      {data.map((item, i) => (
        <div key={i}>{itemContent(i, item)}</div>
      ))}
    </div>
  ),
}));

vi.mock("@multica/core/paths", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@multica/core/paths")>()),
  useCurrentWorkspace: () => ({ id: "ws-1", slug: "acme" }),
}));

const AGENT = "11111111-2222-3333-4444-555555555555";
const CONTENT = `The phone tools are missing.\n\n[gateway needs signing in again](mention://mcp/${AGENT}/gateway)\n\nI will go on after that.`;

const navigation = {
  pathname: "/acme/chat",
  searchParams: new URLSearchParams(),
  hash: "",
  push: vi.fn(),
  replace: vi.fn(),
  back: vi.fn(),
  getShareableUrl: (path: string) => path,
} satisfies NavigationAdapter;

function Shell({ children }: { children: ReactNode }) {
  return (
    <I18nProvider locale="en" resources={{ en: { chat: enChat, mcpoauth: enMcpOAuth } }}>
      <QueryClientProvider client={new QueryClient()}>
        <NavigationProvider value={navigation}>{children}</NavigationProvider>
      </QueryClientProvider>
    </I18nProvider>
  );
}

const message = {
  id: "answer",
  chat_session_id: "session-1",
  role: "assistant",
  content: CONTENT,
  task_id: null,
  created_at: "2026-12-23T00:00:00Z",
} as ChatMessage;

beforeEach(() => {
  configStore.getState().setFeatureFlags({ mcp_oauth_v1: true });
  setApiInstance(new ApiClient("https://api.example.test"));
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string) =>
      url.endsWith("/mcp-oauth")
        ? Response.json({
            servers: [{ name: "gateway", source: "workspace", connection: { status: "needs_reconnect", connected_at: "x" } }],
            can_connect: true,
          })
        : Response.json([]),
    ),
  );
});
afterEach(() => vi.unstubAllGlobals());

describe("an MCP sign-in link", () => {
  it("is a button in a chat message", async () => {
    render(<ChatMessageList messages={[message]} pendingTask={null} availability="online" />, { wrapper: Shell });
    expect(await screen.findByRole("button", { name: "Sign in to gateway again" })).toBeInTheDocument();
    expect(screen.getByText("I will go on after that.")).toBeInTheDocument();
  });

  it("is text in any other rendered content", () => {
    render(<RichContent content={CONTENT} />, { wrapper: Shell });
    expect(screen.getByText("gateway needs signing in again")).toBeInTheDocument();
    expect(screen.queryByTestId("mcp-sign-in")).toBeNull();
    expect(screen.queryByRole("link")).toBeNull();
  });
});
