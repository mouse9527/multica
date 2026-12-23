// @vitest-environment jsdom
// Added by the mouse9527/multica fork: sign in to an MCP server from a chat (M-1070).
//
// These run against the real API client and queries, with only the server and
// the platform's way of opening a page faked.

import type { ReactElement } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider, focusManager } from "@tanstack/react-query";
import { ApiClient, setApiInstance } from "@multica/core/api";
import { configStore } from "@multica/core/config";
import { I18nProvider } from "@multica/core/i18n/react";
import enMcpOAuth from "../locales/en/mcpoauth.json";
import { NavigationProvider } from "../navigation/context";
import type { NavigationAdapter } from "../navigation/types";
import { readMcpOAuthReturn } from "./mcp-oauth-return";
import { McpSignInButtons, McpSignInLink } from "./mcp-sign-in-link";

const platform = vi.hoisted(() => ({ desktop: false, openExternal: vi.fn() }));

vi.mock("../platform", () => ({
  openExternal: platform.openExternal,
  isDesktopShell: () => platform.desktop,
}));

vi.mock("@multica/core/paths", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@multica/core/paths")>()),
  useCurrentWorkspace: () => ({ id: "ws-1", slug: "acme" }),
}));

const AGENT = "11111111-2222-3333-4444-555555555555";
const LIST = `https://api.example.test/api/agents/${AGENT}/mcp-oauth`;
const LOGIN = "https://auth.example.com/authorize?state=x";

const entry = (over: Record<string, unknown> = {}) => ({
  name: "gateway",
  source: "workspace",
  shared: true,
  connection: { status: "needs_reconnect", connected_at: "x", last_error: "refresh_rejected" },
  ...over,
});
const connected = { connection: { status: "connected", connected_at: "x" } };

/** What the server answers now; tests change it as the state changes. */
const server = {
  list: () => Response.json({}) as Response,
  connect: () => Response.json({}) as Response,
};
let requests: { method: string; url: string; body: unknown }[] = [];
const connects = () => requests.filter((request) => request.method === "POST");

function serveEntry(over: Record<string, unknown> = {}, canConnect = true) {
  server.list = () => Response.json({ servers: [entry(over)], can_connect: canConnect });
}

const navigation = {
  pathname: "/acme/chat",
  searchParams: new URLSearchParams("session=s1"),
  hash: "",
  push: vi.fn(),
  replace: vi.fn(),
  back: vi.fn(),
  getShareableUrl: (path: string) => path,
} satisfies NavigationAdapter;

function show(ui: ReactElement) {
  const client = new QueryClient({ defaultOptions: { queries: { retryDelay: 0 } } });
  return render(
    <I18nProvider locale="en" resources={{ en: { mcpoauth: enMcpOAuth } }}>
      <QueryClientProvider client={client}>
        <NavigationProvider value={navigation}>{ui}</NavigationProvider>
      </QueryClientProvider>
    </I18nProvider>,
  );
}

const link = <McpSignInLink target={{ agentId: AGENT, name: "gateway" }}>gateway needs signing in again</McpSignInLink>;
const showInChat = () => show(<McpSignInButtons>{link}</McpSignInButtons>);
const signInButton = () => screen.findByRole("button", { name: "Sign in to gateway again" });

beforeEach(() => {
  vi.clearAllMocks();
  window.sessionStorage.clear();
  platform.desktop = false;
  requests = [];
  configStore.getState().setFeatureFlags({ mcp_oauth_v1: true });
  setApiInstance(new ApiClient("https://api.example.test"));
  serveEntry();
  server.connect = () => Response.json({ authorization_url: LOGIN });
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit = {}) => {
      const method = init.method ?? "GET";
      requests.push({ method, url, body: init.body ? JSON.parse(String(init.body)) : undefined });
      return method === "POST" ? server.connect() : server.list();
    }),
  );
});

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
  focusManager.setFocused(undefined);
});

describe("McpSignInLink in a chat", () => {
  it("shows the lost sign-in and starts the settings' connect from here", async () => {
    showInChat();
    await userEvent.click(await signInButton());
    expect(screen.getByText("gateway needs signing in again")).toBeInTheDocument();
    await waitFor(() => expect(platform.openExternal).toHaveBeenCalledWith(LOGIN, { webTarget: "same-tab" }));
    expect(connects()).toEqual([
      {
        method: "POST",
        url: `${LIST}/gateway/connect`,
        body: { return_to: "/acme/chat?session=s1", confirmed_hosts: { authorization: "", token: "" } },
      },
    ]);
    // Where a failed sign-in leads back to.
    expect(readMcpOAuthReturn()).toBe("/acme/chat?session=s1");
  });

  it("asks for a first sign-in when there never was one", async () => {
    serveEntry({ connection: null });
    showInChat();
    expect(await screen.findByText("gateway needs signing in")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Sign in to gateway" })).toBeEnabled();
  });

  it("shows an old message as connected once the server says so", async () => {
    serveEntry(connected);
    showInChat();
    expect(await screen.findByText("gateway is connected")).toBeInTheDocument();
    expect(screen.queryByRole("button")).toBeNull();
  });

  it("follows a sign-in made elsewhere when the page is looked at again", async () => {
    focusManager.setFocused(false);
    showInChat();
    await signInButton();
    serveEntry(connected);
    act(() => focusManager.setFocused(true));
    expect(await screen.findByText("gateway is connected")).toBeInTheDocument();
  });

  it("does not send anyone to sign in twice", async () => {
    showInChat();
    const button = await signInButton();
    serveEntry(connected);
    await userEvent.click(button);
    expect(await screen.findByText("gateway is connected")).toBeInTheDocument();
    expect(connects()).toEqual([]);
    expect(platform.openExternal).not.toHaveBeenCalled();
  });

  it("says when the sign-in page could not be opened, and can be pressed again", async () => {
    server.connect = () =>
      Response.json({ error: "could not discover the server's OAuth configuration", code: "mcp_oauth_upstream" }, { status: 502 });
    showInChat();
    await userEvent.click(await signInButton());
    expect(await screen.findByText("The sign-in page could not be opened. Try again.")).toBeInTheDocument();
    expect(platform.openExternal).not.toHaveBeenCalled();

    server.connect = () => Response.json({ authorization_url: LOGIN });
    await userEvent.click(await signInButton());
    await waitFor(() => expect(platform.openExternal).toHaveBeenCalledTimes(1));
    expect(screen.queryByText(/could not be opened/)).toBeNull();
  });

  it("starts nothing while the state cannot be checked", async () => {
    showInChat();
    const button = await signInButton();
    // The connect itself would work; only the state is unknown.
    server.list = () => Response.json({ error: "x" }, { status: 500 });
    await userEvent.click(button);
    expect(await screen.findByText("The connection could not be checked. Try again.")).toBeInTheDocument();
    expect(connects()).toEqual([]);
    expect(platform.openExternal).not.toHaveBeenCalled();
    expect(await signInButton()).toBeEnabled();

    // Signed in elsewhere in the meantime: the next press finds out.
    serveEntry(connected);
    await userEvent.click(await signInButton());
    expect(await screen.findByText("gateway is connected")).toBeInTheDocument();
    expect(connects()).toEqual([]);
  });

  it("starts nothing when the press finds the entry gone or no longer theirs", async () => {
    showInChat();
    const button = await signInButton();
    server.list = () => Response.json({ error: "insufficient permissions" }, { status: 403 });
    await userEvent.click(button);
    expect(await screen.findByText("Only the agent's owner can connect it.")).toBeInTheDocument();
    expect(screen.queryByRole("button")).toBeNull();
    expect(connects()).toEqual([]);
  });

  it("says when the desktop could not open the browser, and can be pressed again", async () => {
    platform.desktop = true;
    platform.openExternal.mockRejectedValueOnce(new Error("Error invoking remote method 'shell:openExternal'"));
    showInChat();
    await userEvent.click(await signInButton());
    expect(await screen.findByText("The sign-in page could not be opened. Try again.")).toBeInTheDocument();
    expect(screen.queryByText(/Finish signing in in your browser/)).toBeNull();

    platform.openExternal.mockResolvedValueOnce(undefined);
    await userEvent.click(await signInButton());
    expect(await screen.findByText(/Finish signing in in your browser/)).toBeInTheDocument();
    expect(screen.queryByText(/could not be opened/)).toBeNull();
  });

  // An installed web app can show the sign-in page in a browser of its own:
  // this page is not left, and nothing tells it that the sign-in was
  // cancelled there. A page restored by the browser's Back is in the same state.
  it("can be pressed again on the web when the page stayed and the sign-in was cancelled", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    showInChat();
    fireEvent.click(await signInButton());
    await waitFor(() => expect(platform.openExternal).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(screen.getByRole("button", { name: "Sign in to gateway again" })).toBeEnabled());

    // Cancelled there: the server still says it needs signing in.
    await act(async () => void (await vi.advanceTimersByTimeAsync(3_100)));
    expect(await signInButton()).toBeEnabled();
    fireEvent.click(await signInButton());
    await waitFor(() => expect(platform.openExternal).toHaveBeenCalledTimes(2));
    expect(connects()).toHaveLength(2);

    // This time it goes through, and the page finds out by itself.
    serveEntry(connected);
    await act(async () => void (await vi.advanceTimersByTimeAsync(3_100)));
    expect(await screen.findByText("gateway is connected")).toBeInTheDocument();
  });

  it("waits on desktop for the browser, and can be pressed again if it was cancelled there", async () => {
    platform.desktop = true;
    vi.useFakeTimers({ shouldAdvanceTime: true });
    showInChat();
    fireEvent.click(await signInButton());
    expect(await screen.findByText(/Finish signing in in your browser/)).toBeInTheDocument();
    expect(await signInButton()).toBeEnabled();
    expect(readMcpOAuthReturn()).toBe("");

    serveEntry(connected);
    await act(async () => void (await vi.advanceTimersByTimeAsync(3_100)));
    expect(await screen.findByText("gateway is connected")).toBeInTheDocument();
    // Connected: no more polling.
    const read = requests.length;
    await act(async () => void (await vi.advanceTimersByTimeAsync(10_000)));
    expect(requests).toHaveLength(read);
  });

  it("offers no button to someone who may not sign in", async () => {
    // A workspace admin sees the state.
    serveEntry({}, false);
    const admin = showInChat();
    expect(await screen.findByText("gateway needs signing in again")).toBeInTheDocument();
    expect(screen.getByText("Only the agent's owner can connect it.")).toBeInTheDocument();
    expect(screen.queryByRole("button")).toBeNull();
    admin.unmount();

    // A plain member is refused by the server, once.
    requests = [];
    server.list = () => Response.json({ error: "insufficient permissions" }, { status: 403 });
    showInChat();
    expect(await screen.findByText("Only the agent's owner can connect it.")).toBeInTheDocument();
    expect(screen.queryByRole("button")).toBeNull();
    expect(requests).toHaveLength(1);
  });

  it("offers nothing for an entry or an agent this workspace does not have", async () => {
    server.list = () => Response.json({ servers: [entry({ name: "other" })], can_connect: true });
    const gone = showInChat();
    expect(await screen.findByText(/no longer exists or is not in this workspace/)).toBeInTheDocument();
    expect(screen.queryByRole("button")).toBeNull();
    gone.unmount();

    server.list = () => Response.json({ error: "agent not found" }, { status: 404 });
    showInChat();
    expect(await screen.findByText(/no longer exists or is not in this workspace/)).toBeInTheDocument();
    expect(screen.queryByRole("button")).toBeNull();
  });

  it("checks again after the state could not be read", async () => {
    server.list = () => Response.json({ error: "x" }, { status: 500 });
    showInChat();
    const again = await screen.findByRole("button", { name: "Check again" });
    serveEntry(connected);
    await userEvent.click(again);
    expect(await screen.findByText("gateway is connected")).toBeInTheDocument();
  });

  it("does not offer to sign in to an entry with invalid settings", async () => {
    serveEntry({ problem: "the URL must be HTTPS" });
    showInChat();
    expect(await screen.findByText("Invalid OAuth settings")).toBeInTheDocument();
    expect(screen.queryByRole("button")).toBeNull();
  });

  it("confirms endpoints set by hand first, as the settings do", async () => {
    serveEntry({ authorization_host: "login.example.com", token_host: "api.example.com" });
    showInChat();
    await userEvent.click(await signInButton());
    expect(await screen.findByText("login.example.com")).toBeInTheDocument();
    expect(connects()).toEqual([]);
    await userEvent.click(screen.getByRole("button", { name: "Continue" }));
    await waitFor(() => expect(platform.openExternal).toHaveBeenCalledTimes(1));
  });

  it("asks about endpoints set by hand after the message was read, and again when they change", async () => {
    showInChat();
    const button = await signInButton();
    serveEntry({ authorization_host: "login.example.com", token_host: "api.example.com" });
    await userEvent.click(button);
    expect(await screen.findByText("login.example.com")).toBeInTheDocument();

    // Changed again while the question is open: what was agreed to is gone.
    serveEntry({ authorization_host: "login.example.com", token_host: "other.example.com" });
    await userEvent.click(screen.getByRole("button", { name: "Continue" }));
    expect(await screen.findByText("other.example.com")).toBeInTheDocument();
    expect(connects()).toEqual([]);

    await userEvent.click(screen.getByRole("button", { name: "Continue" }));
    await waitFor(() => expect(connects()).toHaveLength(1));
  });

  it.each([
    ["none were shown", {}],
    ["others were agreed to", { authorization_host: "login.example.com", token_host: "api.example.com" }],
  ])("opens nothing when the entry gets other hosts between the check and the connect, and %s", async (_, before) => {
    serveEntry(before);
    // As the server does: it starts only from the hosts the entry has then.
    const hosts = { authorization: "new.example.com", token: "new-api.example.com" };
    let changed = false;
    server.connect = () => {
      const { confirmed_hosts: confirmed } = connects().at(-1)!.body as { confirmed_hosts: typeof hosts };
      if (!changed) {
        changed = true;
        serveEntry({ authorization_host: hosts.authorization, token_host: hosts.token });
      }
      return confirmed.authorization === hosts.authorization && confirmed.token === hosts.token
        ? Response.json({ authorization_url: LOGIN })
        : Response.json({ error: "x", code: "mcp_oauth_hosts_changed" }, { status: 409 });
    };
    showInChat();
    await userEvent.click(await signInButton());
    if ("token_host" in before) await userEvent.click(await screen.findByRole("button", { name: "Continue" }));

    expect(await screen.findByText("new.example.com")).toBeInTheDocument();
    expect(connects()).toHaveLength(1);
    expect(platform.openExternal).not.toHaveBeenCalled();

    await userEvent.click(screen.getByRole("button", { name: "Continue" }));
    await waitFor(() => expect(platform.openExternal).toHaveBeenCalledTimes(1));
    expect(connects().at(-1)?.body).toMatchObject({ confirmed_hosts: hosts });
  });
});

describe("McpSignInLink as text", () => {
  it("is its label outside a chat", () => {
    const { container } = show(link);
    expect(container).toHaveTextContent(/^gateway needs signing in again$/);
    expect(screen.queryByTestId("mcp-sign-in")).toBeNull();
    expect(requests).toEqual([]);
  });

  it("is its label with OAuth MCP off", () => {
    configStore.getState().setFeatureFlags({});
    const { container } = showInChat();
    expect(container).toHaveTextContent(/^gateway needs signing in again$/);
    expect(screen.queryByTestId("mcp-sign-in")).toBeNull();
    expect(requests).toEqual([]);
  });
});
