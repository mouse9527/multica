import { describe, it, expect, vi, afterAll, beforeEach } from "vitest";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { SupportedLocale } from "@multica/core/i18n";
import { I18nProvider } from "@multica/core/i18n/react";
import { configStore } from "@multica/core/config";
import { RESOURCES } from "@multica/views/locales";
import { ApiError } from "@multica/core/api";
import { saveOIDCLoginMetadata } from "@/features/auth/oidc-login";

const {
  mockReplace,
  mockRouter,
  mockSearchParams,
  mockLoginWithOIDC,
  mockOIDCExchange,
  mockCompleteTwoFactor,
  mockVerifyTwoFactorLogin,
  mockListWorkspaces,
  mockListMyInvitations,
  mockQueryClient,
} = vi.hoisted(() => {
  const mockReplace = vi.fn();
  return {
    mockReplace,
    mockRouter: { replace: mockReplace, push: vi.fn() },
    mockSearchParams: new URLSearchParams(),
    mockLoginWithOIDC: vi.fn(),
    mockOIDCExchange: vi.fn(),
    mockCompleteTwoFactor: vi.fn(),
    mockVerifyTwoFactorLogin: vi.fn(),
    mockListWorkspaces: vi.fn(),
    mockListMyInvitations: vi.fn(),
    mockQueryClient: { setQueryData: vi.fn() },
  };
});

vi.mock("@multica/core/logger", async () => {
  const actual = await vi.importActual<typeof import("@multica/core/logger")>("@multica/core/logger");
  return {
    ...actual,
    createLogger: () => ({ debug: vi.fn(), info: vi.fn(), warn: vi.fn(), error: vi.fn() }),
  };
});

vi.mock("next/navigation", () => ({
  useRouter: () => mockRouter,
  useSearchParams: () => mockSearchParams,
}));

vi.mock("@tanstack/react-query", () => ({
  useQueryClient: () => mockQueryClient,
}));

vi.mock("@multica/core/auth", async () => {
  const actual = await vi.importActual<typeof import("@multica/core/auth")>("@multica/core/auth");
  return {
    ...actual,
    useAuthStore: (selector: (s: unknown) => unknown) =>
      selector({ loginWithOIDC: mockLoginWithOIDC, completeTwoFactor: mockCompleteTwoFactor }),
  };
});

vi.mock("@multica/core/oidcauth", async () => {
  const actual = await vi.importActual<typeof import("@multica/core/oidcauth")>("@multica/core/oidcauth");
  return { ...actual, oidcExchange: mockOIDCExchange };
});

vi.mock("@multica/core/workspace/queries", () => ({
  workspaceKeys: {
    list: () => ["workspaces"],
    myInvitations: () => ["invitations", "mine"],
  },
}));

vi.mock("@multica/core/api", async () => {
  const actual = await vi.importActual<typeof import("@multica/core/api")>("@multica/core/api");
  return {
    ...actual,
    api: {
      getBaseUrl: () => "",
      listWorkspaces: mockListWorkspaces,
      listMyInvitations: mockListMyInvitations,
      verifyTwoFactorLogin: mockVerifyTwoFactorLogin,
    },
  };
});

import OIDCCallbackPage from "./page";

const user = (onboarded: boolean) => ({
  id: "user-1",
  name: "Test",
  email: "oidc-user@example.com",
  avatar_url: null,
  onboarded_at: onboarded ? "2026-01-01T00:00:00Z" : null,
  created_at: "2026-01-01T00:00:00Z",
  updated_at: "2026-01-01T00:00:00Z",
});

function renderPage(locale: SupportedLocale = "en") {
  return render(
    <I18nProvider locale={locale} resources={RESOURCES}>
      <OIDCCallbackPage />
    </I18nProvider>,
  );
}

describe("OIDC callback page", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    window.sessionStorage.clear();
    for (const key of Array.from(mockSearchParams.keys())) mockSearchParams.delete(key);
    configStore.setState({ configStatus: "ready", allowPrivateCliCallback: false });
    mockListWorkspaces.mockResolvedValue([]);
    mockListMyInvitations.mockResolvedValue([]);
  });

  it("exchanges the code once and lands on the saved next path", async () => {
    mockSearchParams.set("code", "the-code");
    mockSearchParams.set("state", "the-state");
    saveOIDCLoginMetadata({ next: "/invite/abc" });
    mockLoginWithOIDC.mockResolvedValue(user(true));

    const { rerender } = renderPage();
    rerender(
      <I18nProvider locale="en" resources={RESOURCES}>
        <OIDCCallbackPage />
      </I18nProvider>,
    );

    await waitFor(() => expect(mockReplace).toHaveBeenCalledWith("/invite/abc"));
    expect(mockLoginWithOIDC).toHaveBeenCalledTimes(1);
    expect(mockLoginWithOIDC).toHaveBeenCalledWith("the-code", "the-state");
    expect(window.sessionStorage.getItem("multica_oidc_login")).toBeNull();
  });

  it("falls back to the post-auth destination without saved metadata", async () => {
    mockSearchParams.set("code", "the-code");
    mockSearchParams.set("state", "the-state");
    mockLoginWithOIDC.mockResolvedValue(user(false));

    renderPage();

    await waitFor(() => expect(mockReplace).toHaveBeenCalledWith("/onboarding"));
  });

  it("shows the translated reason when the server refuses the sign-in", async () => {
    mockSearchParams.set("code", "the-code");
    mockSearchParams.set("state", "the-state");
    mockLoginWithOIDC.mockRejectedValue(
      new ApiError("English fallback", 403, "Forbidden", { code: "oidc_email_unverified" }),
    );

    renderPage("zh-Hans");

    expect(await screen.findByText("身份提供方没有确认此账号的邮箱已验证。")).toBeInTheDocument();
    expect(screen.queryByText("English fallback")).not.toBeInTheDocument();
  });

  it("explains an account bound to another provider user", async () => {
    mockSearchParams.set("code", "the-code");
    mockSearchParams.set("state", "the-state");
    mockLoginWithOIDC.mockRejectedValue(
      new ApiError("English fallback", 403, "Forbidden", { code: "oidc_identity_conflict" }),
    );

    renderPage("zh-Hans");

    expect(
      await screen.findByText("此账号已绑定身份提供方的另一个用户。请联系管理员。"),
    ).toBeInTheDocument();
    expect(screen.queryByText("English fallback")).not.toBeInTheDocument();
  });

  it("asks to start again when the state does not match", async () => {
    mockSearchParams.set("code", "the-code");
    mockSearchParams.set("state", "the-state");
    mockLoginWithOIDC.mockRejectedValue(
      new ApiError("stale", 400, "Bad Request", { code: "oidc_state_invalid" }),
    );

    renderPage();

    expect(
      await screen.findByText(
        "The sign-in expired or was started in another tab. Start again from the sign-in page.",
      ),
    ).toBeInTheDocument();
  });

  it("reports a provider error without calling the server", async () => {
    mockSearchParams.set("error", "access_denied");

    renderPage();

    expect(await screen.findByText("Access denied")).toBeInTheDocument();
    expect(mockLoginWithOIDC).not.toHaveBeenCalled();
  });

  it("reports a missing code", async () => {
    mockSearchParams.set("state", "the-state");

    renderPage();

    expect(await screen.findByText("Missing authorization code")).toBeInTheDocument();
    expect(mockLoginWithOIDC).not.toHaveBeenCalled();
  });

  it("asks before handing the token to a CLI callback", async () => {
    mockSearchParams.set("code", "the-code");
    mockSearchParams.set("state", "the-state");
    saveOIDCLoginMetadata({ cliCallback: "http://localhost:9876/callback", cliState: "cli-state" });
    mockOIDCExchange.mockResolvedValue({ token: "jwt", user: user(true) });

    renderPage();

    expect(await screen.findByText("Authorize CLI")).toBeInTheDocument();
    expect(screen.getByText("Allow the CLI to access Multica as oidc-user@example.com")).toBeInTheDocument();
    expect(mockOIDCExchange).toHaveBeenCalledTimes(1);
    expect(mockLoginWithOIDC).not.toHaveBeenCalled();
  });

  describe("two-step verification", () => {
    // input-otp leaves short selection-sync timers behind; let the last
    // test's fire before the jsdom environment is torn down.
    afterAll(() => new Promise<void>((resolve) => setTimeout(resolve, 100)));

    const twoFactorRequired = () =>
      new ApiError("two-step verification required", 403, "Forbidden", {
        error: "two-step verification required",
        code: "two_factor_required",
        challenge: "challenge-1",
        methods: ["totp", "recovery_code"],
        expires_in: 600,
      });

    async function enterAuthenticatorCode() {
      expect(await screen.findByText("Two-step verification")).toBeInTheDocument();
      await userEvent.setup().type(screen.getByLabelText("Authenticator code"), "654321");
    }

    beforeEach(() => {
      mockSearchParams.set("code", "the-code");
      mockSearchParams.set("state", "the-state");
    });

    it("answers the second step, then goes where it was headed", async () => {
      saveOIDCLoginMetadata({ next: "/invite/abc" });
      mockLoginWithOIDC.mockRejectedValue(twoFactorRequired());
      mockCompleteTwoFactor.mockResolvedValue(user(true));

      renderPage();
      expect(await screen.findByText("Two-step verification")).toBeInTheDocument();
      expect(mockListWorkspaces).not.toHaveBeenCalled();
      expect(mockReplace).not.toHaveBeenCalled();

      await enterAuthenticatorCode();
      await waitFor(() => expect(mockReplace).toHaveBeenCalledWith("/invite/abc"));
      expect(mockCompleteTwoFactor).toHaveBeenCalledWith("challenge-1", {
        method: "totp",
        code: "654321",
      });
      expect(mockLoginWithOIDC).toHaveBeenCalledTimes(1);
    });

    it("answers it before the CLI callback is confirmed", async () => {
      saveOIDCLoginMetadata({ cliCallback: "http://localhost:9876/callback", cliState: "cli-state" });
      mockOIDCExchange.mockRejectedValue(twoFactorRequired());
      mockVerifyTwoFactorLogin.mockResolvedValue({ token: "jwt", user: user(true) });

      renderPage();
      await enterAuthenticatorCode();

      expect(await screen.findByText("Authorize CLI")).toBeInTheDocument();
      expect(mockVerifyTwoFactorLogin).toHaveBeenCalledWith({
        challenge: "challenge-1",
        method: "totp",
        code: "654321",
      });
      expect(mockCompleteTwoFactor).not.toHaveBeenCalled();
    });

    it("starts over with the same destination when the challenge has expired", async () => {
      saveOIDCLoginMetadata({ next: "/invite/abc" });
      mockLoginWithOIDC.mockRejectedValue(twoFactorRequired());
      mockCompleteTwoFactor.mockRejectedValue(
        new ApiError("challenge expired", 400, "Bad Request", { code: "two_factor_challenge_expired" }),
      );

      renderPage();
      await enterAuthenticatorCode();

      expect(await screen.findByText("Verification timed out. Sign in again.")).toBeInTheDocument();
      expect(screen.getByRole("link", { name: "Back to sign in" })).toHaveAttribute(
        "href",
        "/login?next=%2Finvite%2Fabc",
      );
      expect(mockReplace).not.toHaveBeenCalled();
    });
  });
});
