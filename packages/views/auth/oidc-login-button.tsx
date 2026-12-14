"use client";

// Added by the mouse9527/multica fork: OIDC login (M-881).
import { Button } from "@multica/ui/components/ui/button";
import { KeyRound } from "@multica/ui/icons";
import { useT } from "../i18n";

export interface OIDCLoginButtonProps {
  /** Provider name the operator configured (MULTICA_OIDC_BUTTON_LABEL). */
  label: string;
  onClick: () => void;
  disabled?: boolean;
}

export function OIDCLoginButton({ label, onClick, disabled }: OIDCLoginButtonProps) {
  const { t } = useT("oidcauth");
  return (
    <Button
      type="button"
      variant="outline"
      className="w-full"
      size="lg"
      onClick={onClick}
      disabled={disabled}
    >
      <KeyRound className="mr-2 h-4 w-4" />
      {t(($) => $.login.button, { provider: label })}
    </Button>
  );
}
