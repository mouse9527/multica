"use client";

// Added by the mouse9527/multica fork: OIDC login (M-881).
// Modified for the mouse9527/multica fork: identity conflict and deleted account (M-891).
//
// The identity provider redirects here (MULTICA_OIDC_REDIRECT_URI). The page
// posts the code and state to /auth/oidc/exchange as a same-site fetch, so
// the SameSite=Strict session cookie is set and sent like any other sign-in;
// a server-side redirect from the provider would arrive cross-site and the
// first page load would go without it.

import { Suspense, useEffect, useRef, useState } from "react";
import { useSearchParams, useRouter } from "next/navigation";
import { useQueryClient } from "@tanstack/react-query";
import { sanitizeNextUrl, useAuthStore } from "@multica/core/auth";
import { useConfigStore } from "@multica/core/config";
import { workspaceKeys } from "@multica/core/workspace/queries";
import { paths, resolvePostAuthDestination } from "@multica/core/paths";
import { api } from "@multica/core/api";
import { oidcExchange } from "@multica/core/oidcauth";
import { createLogger } from "@multica/core/logger";
import {
  CliAuthorizeCard,
  validateCliCallback,
  redirectToCliCallback,
} from "@multica/views/auth";
import {
  Card,
  CardHeader,
  CardTitle,
  CardDescription,
  CardContent,
} from "@multica/ui/components/ui/card";
import { useT } from "@multica/views/i18n";
import { Loader2 } from "@multica/ui/icons";
import { CliCallbackError } from "@/features/auth/cli-callback-error";
import { setLoggedInCookie } from "@/features/auth/auth-cookie";
import {
  takeOIDCLoginMetadata,
  type OIDCLoginMetadata,
} from "@/features/auth/oidc-login";
import { oidcCallbackErrorFrom, type OIDCCallbackError } from "./oidc-callback-error";

const authLogger = createLogger("auth.oidc");

interface PendingCliAuth {
  token: string;
  email: string;
  callbackUrl: string;
  cliState: string;
}

function OIDCCallbackContent() {
  const { t } = useT("auth");
  const { t: to } = useT("oidcauth");
  const router = useRouter();
  const searchParams = useSearchParams();
  const qc = useQueryClient();
  const loginWithOIDC = useAuthStore((s) => s.loginWithOIDC);
  const allowPrivateCliCallback = useConfigStore((s) => s.allowPrivateCliCallback);
  const configStatus = useConfigStore((s) => s.configStatus);
  const [error, setError] = useState<OIDCCallbackError | null>(null);
  const [pendingCliAuth, setPendingCliAuth] = useState<PendingCliAuth | null>(null);
  const [cliAuthorizing, setCliAuthorizing] = useState(false);
  // The code is single-use and the metadata is read once: neither may run
  // twice even if React StrictMode re-invokes mount effects.
  const startedRef = useRef(false);
  const metadataRef = useRef<OIDCLoginMetadata | null>(null);

  useEffect(() => {
    if (startedRef.current) return;

    const errorParam = searchParams.get("error");
    if (errorParam) {
      startedRef.current = true;
      authLogger.warn("OIDC provider returned an error parameter", errorParam);
      setError(errorParam === "access_denied" ? { kind: "access_denied" } : { kind: "login_failed" });
      return;
    }
    const code = searchParams.get("code");
    const state = searchParams.get("state");
    if (!code || !state) {
      startedRef.current = true;
      setError({ kind: "missing_code" });
      return;
    }

    if (metadataRef.current === null) metadataRef.current = takeOIDCLoginMetadata();
    const meta = metadataRef.current;
    const cliCallback = meta.cliCallback ?? null;

    // A private-network CLI callback is only valid once the config says so;
    // wait for it rather than reject a callback the instance allows.
    if (
      cliCallback &&
      !validateCliCallback(cliCallback, { allowPrivateIps: allowPrivateCliCallback }) &&
      (configStatus === "idle" || configStatus === "loading") &&
      validateCliCallback(cliCallback, { allowPrivateIps: true })
    ) {
      return;
    }
    startedRef.current = true;

    if (cliCallback) {
      if (!validateCliCallback(cliCallback, { allowPrivateIps: allowPrivateCliCallback })) {
        setError({ kind: "invalid_cli_callback" });
        return;
      }
      // CLI flow: sign in, then require explicit confirmation showing the
      // callback host before the token leaves the browser.
      oidcExchange(api, code, state)
        .then(({ token, user }) => {
          setPendingCliAuth({
            token,
            email: user.email,
            callbackUrl: cliCallback,
            cliState: meta.cliState ?? "",
          });
        })
        .catch((err) => {
          authLogger.error("CLI OIDC callback failed", err);
          setError(oidcCallbackErrorFrom(err));
        });
      return;
    }

    loginWithOIDC(code, state)
      .then(async (loggedInUser) => {
        const wsList = await api.listWorkspaces();
        qc.setQueryData(workspaceKeys.list(), wsList);
        const onboarded = loggedInUser.onboarded_at != null;

        const nextUrl = sanitizeNextUrl(meta.next ?? null);
        if (nextUrl) {
          router.replace(nextUrl);
          return;
        }
        if (!onboarded) {
          try {
            const invites = await api.listMyInvitations();
            if (invites.length > 0) {
              qc.setQueryData(workspaceKeys.myInvitations(), invites);
              router.replace(paths.invitations());
              return;
            }
          } catch {
            // Non-fatal: fall through to the default destination.
          }
        }
        router.replace(resolvePostAuthDestination(wsList, onboarded));
      })
      .catch((err) => {
        authLogger.error("Web OIDC callback failed", err);
        setError(oidcCallbackErrorFrom(err));
      });
  }, [searchParams, loginWithOIDC, router, qc, allowPrivateCliCallback, configStatus]);

  const errorDescription = (() => {
    if (!error) return null;
    switch (error.kind) {
      case "invalid_cli_callback":
        return null;
      case "raw":
        return error.text;
      case "missing_code":
        return t(($) => $.web.callback.missing_code);
      case "access_denied":
        return t(($) => $.web.callback.access_denied);
      case "login_failed":
        return t(($) => $.web.callback.login_failed);
      case "account_disabled":
        return t(($) => $.web.callback.account_disabled);
      case "signup_prohibited":
        return t(($) => $.web.callback.signup_prohibited);
      case "email_not_allowed":
        return t(($) => $.web.callback.email_not_allowed);
      case "state_invalid":
        return to(($) => $.callback.state_invalid);
      case "email_unverified":
        return to(($) => $.callback.email_unverified);
      case "identity_conflict":
        return to(($) => $.callback.identity_conflict);
      case "account_deleted":
        return to(($) => $.callback.account_deleted);
      case "code_invalid":
        return to(($) => $.callback.code_invalid);
    }
  })();

  if (pendingCliAuth) {
    return (
      <CliAuthorizeCard
        email={pendingCliAuth.email}
        callbackUrl={pendingCliAuth.callbackUrl}
        loading={cliAuthorizing}
        onAuthorize={() => {
          setCliAuthorizing(true);
          setLoggedInCookie();
          redirectToCliCallback(
            pendingCliAuth.callbackUrl,
            pendingCliAuth.token,
            pendingCliAuth.cliState,
          );
        }}
        secondaryLabel={t(($) => $.cli.cancel)}
        onSecondaryAction={() => {
          router.push(paths.login());
        }}
      />
    );
  }

  if (error?.kind === "invalid_cli_callback") return <CliCallbackError />;

  if (error) {
    return (
      <div className="flex min-h-screen items-center justify-center">
        <Card className="w-full max-w-sm">
          <CardHeader className="text-center">
            <CardTitle className="text-display-sm">
              {t(($) => $.web.callback.failed_title)}
            </CardTitle>
            <CardDescription>{errorDescription}</CardDescription>
          </CardHeader>
          <CardContent className="flex justify-center">
            <a href={paths.login()} className="text-primary underline-offset-4 hover:underline">
              {t(($) => $.web.callback.back_to_login)}
            </a>
          </CardContent>
        </Card>
      </div>
    );
  }

  return (
    <div className="flex min-h-screen items-center justify-center">
      <Card className="w-full max-w-sm">
        <CardHeader className="text-center">
          <CardTitle className="text-display-sm">
            {t(($) => $.web.callback.signing_in)}
          </CardTitle>
        </CardHeader>
        <CardContent className="flex justify-center">
          <Loader2 className="h-6 w-6 animate-spin motion-reduce:animate-none text-muted-foreground" />
        </CardContent>
      </Card>
    </div>
  );
}

export default function OIDCCallbackPage() {
  return (
    <Suspense fallback={null}>
      <OIDCCallbackContent />
    </Suspense>
  );
}
