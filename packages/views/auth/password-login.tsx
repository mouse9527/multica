"use client";

// Fork of mouse9527/multica: password login on the sign-in page (M-43).
// login-page.tsx only switches its email step into this mode; the request,
// session setup and error wording live here. An account with two-step
// verification on continues at the page's second step, like the code login.

import { useCallback, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Input } from "@multica/ui/components/ui/input";
import { Label } from "@multica/ui/components/ui/label";
import { useAuthStore } from "@multica/core/auth";
import { workspaceKeys } from "@multica/core/workspace/queries";
import { api, ApiError, errorCode } from "@multica/core/api";
import { passwordLogin } from "@multica/core/passwordauth";
import { twoFactorChallengeFromError } from "@multica/core/two-factor";
import type { TwoFactorChallenge, User } from "@multica/core/types";
import { useT } from "../i18n";

interface UsePasswordLoginOptions {
  email: string;
  /**
   * Set when signing in for the CLI: receives the session token instead of
   * this hook redirecting it, so the page asks for the same explicit
   * confirmation of the callback host as the code login.
   */
  onCliToken?: (token: string, user: User | undefined) => void;
  /** The password was right, but the account also asks for a second step. */
  onTwoFactor: (challenge: TwoFactorChallenge) => void;
  onTokenObtained?: () => void;
  onSuccess: () => void;
  setError: (message: string) => void;
  setLoading: (loading: boolean) => void;
}

export function usePasswordLogin({
  email,
  onCliToken,
  onTwoFactor,
  onTokenObtained,
  onSuccess,
  setError,
  setLoading,
}: UsePasswordLoginOptions) {
  const { t } = useT("passwordauth");
  const qc = useQueryClient();
  const [password, setPassword] = useState("");

  const submit = useCallback(
    async (e?: React.FormEvent) => {
      e?.preventDefault();
      if (!email || !password) return;
      setLoading(true);
      setError("");
      try {
        if (onCliToken) {
          // Same as the code login's CLI path: keep the session, then let the
          // page confirm the callback host before the token leaves the tab.
          const { token, user } = await passwordLogin(api, email, password);
          localStorage.setItem("multica_token", token);
          api.setToken(token);
          onTokenObtained?.();
          setPassword("");
          onCliToken(token, user);
          return;
        }
        await useAuthStore.getState().loginWithPassword(email, password);
        const wsList = await api.listWorkspaces();
        qc.setQueryData(workspaceKeys.list(), wsList);
        onTokenObtained?.();
        onSuccess();
      } catch (err) {
        const challenge = twoFactorChallengeFromError(err);
        if (challenge) {
          setPassword("");
          setLoading(false);
          onTwoFactor(challenge);
          return;
        }
        // The server answers a wrong password, an unknown email and an
        // account without a password identically, and a locked account the
        // same as a rate-limited address; the wording keeps them that way.
        const code = errorCode(err);
        if (code === "invalid_credentials") {
          setError(t(($) => $.login.errors.invalid_credentials));
        } else if (code === "too_many_attempts") {
          setError(t(($) => $.login.errors.too_many_attempts));
        } else if (err instanceof ApiError && err.status === 403) {
          // A temporarily disabled account: same message as the code login.
          setError(err.message);
        } else {
          setError(t(($) => $.login.errors.failed));
        }
        setPassword("");
        setLoading(false);
      }
    },
    [email, password, onCliToken, onTwoFactor, onTokenObtained, onSuccess, setError, setLoading, qc, t],
  );

  return { password, setPassword, submit };
}

export function PasswordLoginField({
  value,
  onChange,
}: {
  value: string;
  onChange: (value: string) => void;
}) {
  const { t } = useT("passwordauth");
  return (
    <div className="space-y-2">
      <Label htmlFor="login-password">{t(($) => $.login.password)}</Label>
      <Input
        id="login-password"
        type="password"
        name="password"
        autoComplete="current-password"
        value={value}
        onChange={(e) => onChange(e.target.value)}
        required
      />
    </div>
  );
}
