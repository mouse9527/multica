// @vitest-environment jsdom
// Added by the mouse9527/multica fork: OAuth as an auth mode of MCP entries (M-269).
// Modified for the mouse9527/multica fork: pre-registered OAuth clients (M-295).
// Modified for the mouse9527/multica fork: extra authorization parameters (M-295 stage 3).
// Modified for the mouse9527/multica fork: fixed request headers on OAuth entries (M-820).
// Modified for the mouse9527/multica fork: idle limit of an entry (M-1063).

import type { ComponentProps, ReactNode } from "react";
import { describe, expect, it, vi } from "vitest";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { I18nProvider } from "@multica/core/i18n/react";
import enCommon from "../../../locales/en/common.json";
import enAgents from "../../../locales/en/agents.json";
import enMcpOAuth from "../../../locales/en/mcpoauth.json";
import type { ManagedMcpServer } from "./mcp-config-model";
import { McpServerDialog } from "./mcp-server-dialog";

const TEST_RESOURCES = { en: { common: enCommon, agents: enAgents, mcpoauth: enMcpOAuth } };

function Wrapper({ children }: { children: ReactNode }) {
  return (
    <I18nProvider locale="en" resources={TEST_RESOURCES}>
      {children}
    </I18nProvider>
  );
}

const OAUTH_ENTRY = {
  type: "http",
  url: "https://mcp.example.com/mcp",
  auth: { type: "oauth", scope: "mcp read" },
};

function httpServer(config: Record<string, unknown>): ManagedMcpServer {
  return { name: "gateway", config, container: "mcpServers", transport: "http", enabled: true };
}

function renderDialog(overrides: Partial<ComponentProps<typeof McpServerDialog>> = {}) {
  const onSave = vi.fn().mockResolvedValue(undefined);
  const props = {
    open: true,
    server: null,
    existingNames: new Set<string>(),
    onSave,
    onOpenChange: vi.fn(),
    ...overrides,
  };
  render(<McpServerDialog {...props} />, { wrapper: Wrapper });
  return { onSave };
}

describe("McpServerDialog authentication", () => {
  // The first thing to settle (M-269): the guided form must not drop an
  // entry's `auth` when it saves. With OAuth not offered it is an unknown
  // field the form carries through untouched, as upstream.
  it("keeps an OAuth entry's auth through the visual editor when OAuth is not offered", async () => {
    const user = userEvent.setup();
    const { onSave } = renderDialog({ server: httpServer(OAUTH_ENTRY), hideNameWhenEditing: true });

    expect(screen.queryByRole("button", { name: "OAuth 2.1" })).toBeNull();
    const url = screen.getByLabelText("Server URL");
    await user.clear(url);
    await user.type(url, "https://mcp.example.com/v2");
    await user.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() =>
      expect(onSave).toHaveBeenCalledWith("gateway", { ...OAUTH_ENTRY, url: "https://mcp.example.com/v2" }),
    );
  });

  it("opens an OAuth entry on OAuth with its scope, and saves it back without headers", async () => {
    const user = userEvent.setup();
    const { onSave } = renderDialog({
      server: httpServer(OAUTH_ENTRY),
      hideNameWhenEditing: true,
      oauthAvailable: true,
    });

    expect(screen.getByRole("button", { name: "OAuth 2.1" })).toHaveAttribute("aria-pressed", "true");
    expect(screen.getByLabelText("Scope (optional)")).toHaveValue("mcp read");
    expect(screen.getByText("Fixed request headers")).toBeTruthy();
    expect(screen.queryByLabelText("Fixed request headers: Header name 1")).toBeNull();
    await user.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => expect(onSave).toHaveBeenCalledWith("gateway", OAUTH_ENTRY));
  });

  it("creates an OAuth entry from the form", async () => {
    const user = userEvent.setup();
    const { onSave } = renderDialog({ oauthAvailable: true });

    await user.type(screen.getByLabelText("Server name"), "gateway");
    await user.click(screen.getByRole("button", { name: /^Streamable HTTP/ }));
    await user.type(screen.getByLabelText("Server URL"), "https://mcp.example.com/mcp");
    expect(screen.getByRole("button", { name: "None" })).toHaveAttribute("aria-pressed", "true");
    await user.click(screen.getByRole("button", { name: "OAuth 2.1" }));
    expect(screen.getByText("After saving, connect it from the server list.")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "Add" }));

    await waitFor(() =>
      expect(onSave).toHaveBeenCalledWith("gateway", {
        type: "http",
        url: "https://mcp.example.com/mcp",
        auth: { type: "oauth" },
      }),
    );
  });

  it("asks for an HTTPS URL before saving an OAuth entry", async () => {
    const user = userEvent.setup();
    const { onSave } = renderDialog({ oauthAvailable: true });

    await user.type(screen.getByLabelText("Server name"), "gateway");
    await user.click(screen.getByRole("button", { name: /^Streamable HTTP/ }));
    await user.type(screen.getByLabelText("Server URL"), "http://mcp.example.com/mcp");
    await user.click(screen.getByRole("button", { name: "OAuth 2.1" }));
    await user.click(screen.getByRole("button", { name: "Add" }));

    expect(await screen.findByText("OAuth needs an HTTPS URL.")).toBeTruthy();
    expect(screen.getByLabelText("Server URL")).toHaveFocus();
    expect(onSave).not.toHaveBeenCalled();
  });

  it("writes fixed headers only when they are the chosen authentication", async () => {
    const user = userEvent.setup();
    const { onSave } = renderDialog({
      server: httpServer({ type: "http", url: "https://mcp.example.com/mcp", headers: { "x-api-key": "k" } }),
      hideNameWhenEditing: true,
      oauthAvailable: true,
    });

    expect(screen.getByRole("button", { name: "Fixed headers" })).toHaveAttribute("aria-pressed", "true");
    expect(screen.getByRole("button", { name: "Add header" })).toBeTruthy();
    // None leaves the headers behind.
    await user.click(screen.getByRole("button", { name: "None" }));
    expect(screen.queryByRole("button", { name: "Add header" })).toBeNull();
    await user.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() =>
      expect(onSave).toHaveBeenCalledWith("gateway", {
        type: "http",
        url: "https://mcp.example.com/mcp",
      }),
    );
  });

  // M-820: an OAuth entry may send fixed headers next to its token; they are
  // plain settings, shown and saved as typed.
  it("keeps headers as an OAuth entry's fixed headers when switching to OAuth", async () => {
    const user = userEvent.setup();
    const { onSave } = renderDialog({
      server: httpServer({ type: "http", url: "https://mcp.example.com/mcp", headers: { "x-api-key": "k" } }),
      hideNameWhenEditing: true,
      oauthAvailable: true,
    });

    await user.click(screen.getByRole("button", { name: "OAuth 2.1" }));
    expect(screen.getByLabelText("Fixed request headers: Header name 1")).toHaveValue("x-api-key");
    expect(screen.getByLabelText("Fixed request headers: Value 1")).toHaveValue("k");
    await user.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() =>
      expect(onSave).toHaveBeenCalledWith("gateway", {
        type: "http",
        url: "https://mcp.example.com/mcp",
        headers: { "x-api-key": "k" },
        auth: { type: "oauth" },
      }),
    );
  });

  it("opens an OAuth entry's fixed headers in the form and saves edits to them", async () => {
    const user = userEvent.setup();
    const entry = { ...OAUTH_ENTRY, headers: { "X-Tenant": "acme" } };
    const { onSave } = renderDialog({ server: httpServer(entry), hideNameWhenEditing: true, oauthAvailable: true });

    expect(screen.getByRole("tab", { name: "Visual editor" })).toHaveAttribute("aria-selected", "true");
    expect(screen.getByLabelText("Fixed request headers: Header name 1")).toHaveValue("X-Tenant");
    const value = screen.getByLabelText("Fixed request headers: Value 1");
    expect(value).toHaveValue("acme");
    expect(value).not.toHaveAttribute("type", "password");
    await user.click(screen.getByRole("button", { name: "Add header" }));
    await user.type(screen.getByLabelText("Fixed request headers: Header name 2"), "X-Region");
    await user.type(screen.getByLabelText("Fixed request headers: Value 2"), "eu");
    await user.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() =>
      expect(onSave).toHaveBeenCalledWith("gateway", {
        ...OAUTH_ENTRY,
        headers: { "X-Tenant": "acme", "X-Region": "eu" },
      }),
    );
  });

  it("refuses Authorization as a fixed header of an OAuth entry", async () => {
    const user = userEvent.setup();
    const { onSave } = renderDialog({ server: httpServer(OAUTH_ENTRY), hideNameWhenEditing: true, oauthAvailable: true });

    await user.click(screen.getByRole("button", { name: "Add header" }));
    await user.type(screen.getByLabelText("Fixed request headers: Header name 1"), "authorization");
    await user.type(screen.getByLabelText("Fixed request headers: Value 1"), "Bearer k");
    await user.click(screen.getByRole("button", { name: "Save" }));

    expect(await screen.findByText("Authorization is set by OAuth. Remove this header.")).toBeTruthy();
    expect(screen.getByLabelText("Fixed request headers: Header name 1")).toHaveAttribute("aria-invalid", "true");
    expect(onSave).not.toHaveBeenCalled();
  });

  // Header names that are also Object.prototype keys are ordinary headers.
  it("saves an OAuth entry whose headers are named like object properties", async () => {
    const user = userEvent.setup();
    const entry = { ...OAUTH_ENTRY, headers: { Constructor: "c", toString: "s", __proto__x: "p", "X-Tenant": "acme" } };
    const { onSave } = renderDialog({ server: httpServer(entry), hideNameWhenEditing: true, oauthAvailable: true });

    const tenant = screen.getByLabelText("Fixed request headers: Value 4");
    await user.clear(tenant);
    await user.type(tenant, "globex");
    await user.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() =>
      expect(onSave).toHaveBeenCalledWith("gateway", {
        ...OAUTH_ENTRY,
        headers: { Constructor: "c", toString: "s", __proto__x: "p", "X-Tenant": "globex" },
      }),
    );
    expect(screen.queryByText(/is set by the MCP connection/)).toBeNull();
  });

  it("refuses a header the connection sets as a fixed header of an OAuth entry", async () => {
    const user = userEvent.setup();
    const { onSave } = renderDialog({ server: httpServer(OAUTH_ENTRY), hideNameWhenEditing: true, oauthAvailable: true });

    await user.click(screen.getByRole("button", { name: "Add header" }));
    await user.type(screen.getByLabelText("Fixed request headers: Header name 1"), "X-Tenant");
    await user.click(screen.getByRole("button", { name: "Add header" }));
    await user.type(screen.getByLabelText("Fixed request headers: Header name 2"), "host");
    await user.click(screen.getByRole("button", { name: "Save" }));

    expect(await screen.findByText("Host is set by the MCP connection. Remove this header.")).toBeTruthy();
    expect(screen.getByLabelText("Fixed request headers: Header name 1")).not.toHaveAttribute("aria-invalid");
    expect(screen.getByLabelText("Fixed request headers: Header name 2")).toHaveAttribute("aria-invalid", "true");
    expect(onSave).not.toHaveBeenCalled();
  });

  it("does not offer authentication for a command", () => {
    renderDialog({ oauthAvailable: true });
    expect(screen.queryByRole("button", { name: "OAuth 2.1" })).toBeNull();
  });
});

const PREREGISTERED_ENTRY = {
  type: "http",
  url: "https://mcp.example.com/mcp",
  auth: { type: "oauth", client_id: "pre-1", issuer: "https://auth.example.com", token_endpoint_auth_method: "client_secret_post" },
};

describe("McpServerDialog pre-registered OAuth client", () => {
  it("creates a pre-registered entry, then saves its secret on its own", async () => {
    const user = userEvent.setup();
    const calls: string[] = [];
    const onSave = vi.fn(async () => {
      calls.push("entry");
    });
    const onSaveOAuthClientSecret = vi.fn(async () => {
      calls.push("secret");
    });
    renderDialog({ oauthAvailable: true, onSave, onSaveOAuthClientSecret });

    await user.type(screen.getByLabelText("Server name"), "gateway");
    await user.click(screen.getByRole("button", { name: /^Streamable HTTP/ }));
    await user.type(screen.getByLabelText("Server URL"), "https://mcp.example.com/mcp");
    await user.click(screen.getByRole("button", { name: "OAuth 2.1" }));
    await user.click(screen.getByRole("button", { name: "Pre-registered" }));
    await user.type(screen.getByLabelText("Client ID"), "pre-1");
    await user.type(screen.getByLabelText("Issuer"), "https://auth.example.com");
    const secret = screen.getByLabelText("Client secret (optional)");
    expect(secret).toHaveAttribute("type", "password");
    await user.type(secret, "sk-typed");
    await user.click(screen.getByRole("button", { name: "client_secret_basic" }));
    await user.click(screen.getByRole("button", { name: "Add" }));

    await waitFor(() => expect(onSaveOAuthClientSecret).toHaveBeenCalledWith("gateway", "sk-typed"));
    // The secret never goes into the entry, and is saved after it.
    expect(onSave).toHaveBeenCalledWith("gateway", {
      type: "http",
      url: "https://mcp.example.com/mcp",
      auth: { type: "oauth", client_id: "pre-1", issuer: "https://auth.example.com", token_endpoint_auth_method: "client_secret_basic" },
    });
    expect(calls).toEqual(["entry", "secret"]);
  });

  it("opens a saved client without its secret and keeps the secret unless replaced", async () => {
    const user = userEvent.setup();
    const onSaveOAuthClientSecret = vi.fn().mockResolvedValue(undefined);
    const { onSave } = renderDialog({
      server: httpServer(PREREGISTERED_ENTRY),
      hideNameWhenEditing: true,
      oauthAvailable: true,
      oauthClientSecretSet: true,
      onSaveOAuthClientSecret,
    });

    expect(screen.getByRole("button", { name: "Pre-registered" })).toHaveAttribute("aria-pressed", "true");
    expect(screen.getByLabelText("Client ID")).toHaveValue("pre-1");
    expect(screen.getByLabelText("Issuer")).toHaveValue("https://auth.example.com");
    expect(screen.getByLabelText("Client secret (optional)")).toHaveValue("");
    expect(screen.getByText("A client secret is set.")).toBeTruthy();
    expect(screen.getByRole("button", { name: "client_secret_post" })).toHaveAttribute("aria-pressed", "true");
    await user.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => expect(onSave).toHaveBeenCalledWith("gateway", PREREGISTERED_ENTRY));
    expect(onSaveOAuthClientSecret).not.toHaveBeenCalled();
  });

  it("removes a stored secret when asked", async () => {
    const user = userEvent.setup();
    const onSaveOAuthClientSecret = vi.fn().mockResolvedValue(undefined);
    renderDialog({
      server: httpServer(PREREGISTERED_ENTRY),
      hideNameWhenEditing: true,
      oauthAvailable: true,
      oauthClientSecretSet: true,
      onSaveOAuthClientSecret,
    });

    await user.click(screen.getByRole("button", { name: "Remove" }));
    expect(screen.getByText("The client secret will be removed when you save.")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(onSaveOAuthClientSecret).toHaveBeenCalledWith("gateway", null));
  });

  // Review case (M-295 R1): the entry is added, its secret is not. With the
  // name now taken, saving again must retry only the secret.
  it("retries only the secret when it failed after the entry was added", async () => {
    const user = userEvent.setup();
    const onSave = vi.fn().mockResolvedValue(undefined);
    const onSaveOAuthClientSecret = vi.fn().mockRejectedValueOnce(new Error("offline")).mockResolvedValueOnce(undefined);
    const onOpenChange = vi.fn();
    const existingNames = new Set<string>();
    const view = render(
      <McpServerDialog
        open
        server={null}
        existingNames={existingNames}
        oauthAvailable
        onSave={onSave}
        onSaveOAuthClientSecret={onSaveOAuthClientSecret}
        onOpenChange={onOpenChange}
      />,
      { wrapper: Wrapper },
    );

    await user.type(screen.getByLabelText("Server name"), "gateway");
    await user.click(screen.getByRole("button", { name: /^Streamable HTTP/ }));
    await user.type(screen.getByLabelText("Server URL"), "https://mcp.example.com/mcp");
    await user.click(screen.getByRole("button", { name: "OAuth 2.1" }));
    await user.click(screen.getByRole("button", { name: "Pre-registered" }));
    await user.type(screen.getByLabelText("Client ID"), "pre-1");
    await user.type(screen.getByLabelText("Issuer"), "https://auth.example.com");
    await user.type(screen.getByLabelText("Client secret (optional)"), "sk-1");
    await user.click(screen.getByRole("button", { name: "Add" }));
    expect(await screen.findByText("The server is saved. Save again to retry the client secret.")).toBeTruthy();
    expect(onOpenChange).not.toHaveBeenCalledWith(false);

    // The list now has the entry: its name must not read as a duplicate.
    view.rerender(
      <McpServerDialog
        open
        server={null}
        existingNames={new Set(["gateway"])}
        oauthAvailable
        onSave={onSave}
        onSaveOAuthClientSecret={onSaveOAuthClientSecret}
        onOpenChange={onOpenChange}
      />,
    );
    const secret = screen.getByLabelText("Client secret (optional)");
    await user.clear(secret);
    await user.type(secret, "sk-2");
    await user.click(screen.getByRole("button", { name: "Add" }));

    await waitFor(() => expect(onOpenChange).toHaveBeenCalledWith(false));
    expect(onSave).toHaveBeenCalledTimes(1);
    expect(onSaveOAuthClientSecret).toHaveBeenLastCalledWith("gateway", "sk-2");
  });

  it("does not add an entry twice when it was changed after being added", async () => {
    const user = userEvent.setup();
    const onSave = vi.fn().mockResolvedValue(undefined);
    const onSaveOAuthClientSecret = vi.fn().mockRejectedValue(new Error("offline"));
    renderDialog({ oauthAvailable: true, onSave, onSaveOAuthClientSecret });

    await user.type(screen.getByLabelText("Server name"), "gateway");
    await user.click(screen.getByRole("button", { name: /^Streamable HTTP/ }));
    await user.type(screen.getByLabelText("Server URL"), "https://mcp.example.com/mcp");
    await user.click(screen.getByRole("button", { name: "OAuth 2.1" }));
    await user.click(screen.getByRole("button", { name: "Pre-registered" }));
    await user.type(screen.getByLabelText("Client ID"), "pre-1");
    await user.type(screen.getByLabelText("Issuer"), "https://auth.example.com");
    await user.type(screen.getByLabelText("Client secret (optional)"), "sk-1");
    await user.click(screen.getByRole("button", { name: "Add" }));
    await screen.findByText("The server is saved. Save again to retry the client secret.");

    await user.type(screen.getByLabelText("Client ID"), "-changed");
    await user.click(screen.getByRole("button", { name: "Add" }));
    expect(
      await screen.findByText("The server was already added. To change its settings, close this dialog and edit it from the list."),
    ).toBeTruthy();
    expect(onSave).toHaveBeenCalledTimes(1);
  });

  // Stage 2 (M-295): the advanced settings round-trip and are checked.
  it("opens advanced settings that are set and saves them back", async () => {
    const user = userEvent.setup();
    const entry = {
      type: "http",
      url: "https://mcp.example.com/mcp",
      auth: {
        type: "oauth",
        client_id: "pre-1",
        issuer: "https://auth.example.com",
        authorization_endpoint: "https://auth.example.com/authorize?tenant=t",
        token_endpoint: "https://auth.example.com/token",
        resource: "https://api.example.com",
        audience: "my-api",
      },
    };
    const { onSave } = renderDialog({ server: httpServer(entry), hideNameWhenEditing: true, oauthAvailable: true });

    expect(screen.getByLabelText("Authorization endpoint")).toHaveValue("https://auth.example.com/authorize?tenant=t");
    expect(screen.getByLabelText("Token endpoint")).toHaveValue("https://auth.example.com/token");
    expect(screen.getByLabelText("Resource (optional)")).toHaveValue("https://api.example.com");
    expect(screen.getByLabelText("Audience (optional)")).toHaveValue("my-api");
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(onSave).toHaveBeenCalledWith("gateway", entry));
  });

  it("sets a named issuer and an audience for automatic registration", async () => {
    const user = userEvent.setup();
    const { onSave } = renderDialog({ server: httpServer(OAUTH_ENTRY), hideNameWhenEditing: true, oauthAvailable: true });

    expect(screen.queryByLabelText("Issuer (optional)")).toBeNull();
    await user.click(screen.getByRole("button", { name: "Advanced" }));
    await user.type(await screen.findByLabelText("Issuer (optional)"), "https://auth.example.com");
    await user.type(screen.getByLabelText("Audience (optional)"), "my-api");
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(onSave).toHaveBeenCalledWith("gateway", {
        ...OAUTH_ENTRY,
        auth: { type: "oauth", scope: "mcp read", issuer: "https://auth.example.com", audience: "my-api" },
      }),
    );
  });

  // Stage 3 (M-295): the allowlisted extra parameters round-trip.
  it("edits extra authorization parameters and saves only the set ones", async () => {
    const user = userEvent.setup();
    const entry = {
      ...OAUTH_ENTRY,
      auth: { type: "oauth", scope: "mcp read", authorization_params: { prompt: "consent" } },
    };
    const { onSave } = renderDialog({ server: httpServer(entry), hideNameWhenEditing: true, oauthAvailable: true });

    expect(screen.getByLabelText("prompt")).toHaveValue("consent");
    await user.type(screen.getByLabelText("access_type"), "offline");
    await user.clear(screen.getByLabelText("prompt"));
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(onSave).toHaveBeenCalledWith("gateway", {
        ...OAUTH_ENTRY,
        auth: { type: "oauth", scope: "mcp read", authorization_params: { access_type: "offline" } },
      }),
    );
  });

  it("asks for both manual endpoints and a pre-registered client with them", async () => {
    const user = userEvent.setup();
    const { onSave } = renderDialog({ server: httpServer(OAUTH_ENTRY), hideNameWhenEditing: true, oauthAvailable: true });

    await user.click(screen.getByRole("button", { name: "Advanced" }));
    await user.type(await screen.findByLabelText("Authorization endpoint"), "https://auth.example.com/authorize");
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("Set both endpoints, or neither.")).toBeTruthy();

    await user.type(screen.getByLabelText("Token endpoint"), "https://auth.example.com/token");
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("Endpoints set by hand need a pre-registered client.")).toBeTruthy();
    expect(onSave).not.toHaveBeenCalled();
  });

  it("asks for the client ID and an HTTPS issuer", async () => {
    const user = userEvent.setup();
    const { onSave } = renderDialog({ oauthAvailable: true, onSaveOAuthClientSecret: vi.fn() });

    await user.type(screen.getByLabelText("Server name"), "gateway");
    await user.click(screen.getByRole("button", { name: /^Streamable HTTP/ }));
    await user.type(screen.getByLabelText("Server URL"), "https://mcp.example.com/mcp");
    await user.click(screen.getByRole("button", { name: "OAuth 2.1" }));
    await user.click(screen.getByRole("button", { name: "Pre-registered" }));
    await user.click(screen.getByRole("button", { name: "Add" }));
    expect(await screen.findByText("Enter the client ID.")).toBeTruthy();

    await user.type(screen.getByLabelText("Client ID"), "pre-1");
    await user.type(screen.getByLabelText("Issuer"), "http://auth.example.com");
    await user.click(screen.getByRole("button", { name: "Add" }));
    expect(await screen.findByText("Enter the issuer as an HTTPS URL.")).toBeTruthy();
    expect(onSave).not.toHaveBeenCalled();
  });

  // Since stage 2 an issuer alone is a valid setting for automatic
  // registration: switching back keeps it, shown under Advanced, where it
  // can be cleared to return to plain discovery.
  it("offers no secret field when the page cannot save one, and switches back to automatic registration", async () => {
    const user = userEvent.setup();
    const { onSave } = renderDialog({ server: httpServer(PREREGISTERED_ENTRY), hideNameWhenEditing: true, oauthAvailable: true });
    expect(screen.getByLabelText("Client ID")).toHaveValue("pre-1");
    expect(screen.queryByLabelText("Client secret (optional)")).toBeNull();

    await user.click(screen.getByRole("button", { name: "Register automatically" }));
    expect(screen.queryByLabelText("Client ID")).toBeNull();
    const issuer = await screen.findByLabelText("Issuer (optional)");
    expect(issuer).toHaveValue("https://auth.example.com");
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(onSave).toHaveBeenCalledWith("gateway", {
        type: "http",
        url: "https://mcp.example.com/mcp",
        auth: { type: "oauth", issuer: "https://auth.example.com" },
      }),
    );

    await user.clear(issuer);
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(onSave).toHaveBeenLastCalledWith("gateway", { type: "http", url: "https://mcp.example.com/mcp", auth: { type: "oauth" } }),
    );
  });
});

describe("McpServerDialog refresh token idle limit", () => {
  const LABEL = "Refresh token idle limit (hours, optional)";
  const INVALID = "Enter a number of hours from 0.5 to 8760.";

  function renderEdit(saved: number | null, save = vi.fn().mockResolvedValue(undefined)) {
    const onOpenChange = vi.fn();
    const { onSave } = renderDialog({
      server: httpServer(OAUTH_ENTRY),
      hideNameWhenEditing: true,
      oauthAvailable: true,
      oauthIdleLimit: { saved, save },
      onOpenChange,
    });
    return { onSave, onOpenChange, save };
  }

  it("is not offered where the page cannot save it", async () => {
    const user = userEvent.setup();
    renderDialog({ server: httpServer(OAUTH_ENTRY), hideNameWhenEditing: true, oauthAvailable: true });
    await user.click(screen.getByRole("button", { name: "Advanced" }));
    expect(screen.getByLabelText("Audience (optional)")).toBeTruthy();
    expect(screen.queryByLabelText(LABEL)).toBeNull();
  });

  it("opens on the saved limit and leaves it alone when untouched", async () => {
    const user = userEvent.setup();
    const { onSave, onOpenChange, save } = renderEdit(5400);
    expect(screen.getByLabelText(LABEL)).toHaveValue("1.5");
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(onOpenChange).toHaveBeenCalledWith(false));
    expect(onSave).toHaveBeenCalledWith("gateway", OAUTH_ENTRY);
    expect(save).not.toHaveBeenCalled();
  });

  it("saves a typed limit in seconds, after the entry and never in it", async () => {
    const user = userEvent.setup();
    const { onSave, save } = renderEdit(null);
    await user.click(screen.getByRole("button", { name: "Advanced" }));
    await user.type(screen.getByLabelText(LABEL), "8");
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(save).toHaveBeenCalledWith("gateway", 28800));
    expect(onSave).toHaveBeenCalledWith("gateway", OAUTH_ENTRY);
    expect(onSave.mock.invocationCallOrder[0]!).toBeLessThan(save.mock.invocationCallOrder[0]!);
  });

  it("clears the limit when the field is emptied", async () => {
    const user = userEvent.setup();
    const { save } = renderEdit(28800);
    await user.clear(screen.getByLabelText(LABEL));
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(save).toHaveBeenCalledWith("gateway", null));
  });

  it("takes a decimal comma and refuses what is not a limit", async () => {
    const user = userEvent.setup();
    const { onSave, save } = renderEdit(null);
    await user.click(screen.getByRole("button", { name: "Advanced" }));
    const field = screen.getByLabelText(LABEL);
    for (const invalid of ["0", "0.4", "-8", "8h", "8761"]) {
      await user.clear(field);
      await user.type(field, invalid);
      await user.click(screen.getByRole("button", { name: "Save" }));
      expect(await screen.findByText(INVALID)).toBeTruthy();
    }
    expect(onSave).not.toHaveBeenCalled();
    await user.clear(field);
    await user.type(field, "0,5");
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(save).toHaveBeenCalledWith("gateway", 1800));
  });

  it("retries only the limit when it failed after the entry was saved", async () => {
    const user = userEvent.setup();
    const { onSave, onOpenChange, save } = renderEdit(
      null,
      vi.fn().mockRejectedValueOnce(new Error("offline")).mockResolvedValueOnce(undefined),
    );
    await user.click(screen.getByRole("button", { name: "Advanced" }));
    await user.type(screen.getByLabelText(LABEL), "2");
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("The server is saved. Save again to retry the refresh token idle limit.")).toBeTruthy();
    expect(onOpenChange).not.toHaveBeenCalledWith(false);
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(onOpenChange).toHaveBeenCalledWith(false));
    expect(onSave).toHaveBeenCalledTimes(1);
    expect(save).toHaveBeenCalledTimes(2);
    expect(save).toHaveBeenLastCalledWith("gateway", 7200);
  });
});
