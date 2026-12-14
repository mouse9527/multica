// Fork of mouse9527/multica: OIDC login (M-881).
import { createStore } from "zustand/vanilla";
import { useStore } from "zustand";
import { useShallow } from "zustand/react/shallow";

export const OIDC_DEFAULT_LABEL = "SSO";
const OIDC_LABEL_MAX_CHARS = 64;

interface OIDCAuthConfigState {
  // Mirrors `oidc_login_enabled` / `oidc_login_label` from /api/config. The
  // server omits both while the switch is off, and upstream servers never
  // send them, so anything but an explicit `true` keeps the button hidden.
  oidcLoginEnabled: boolean;
  oidcLoginLabel: string;
  setOIDCLogin: (enabled?: unknown, label?: unknown) => void;
}

function normalizeLabel(label: unknown): string {
  if (typeof label !== "string") return OIDC_DEFAULT_LABEL;
  const trimmed = label.trim();
  if (!trimmed) return OIDC_DEFAULT_LABEL;
  return Array.from(trimmed).slice(0, OIDC_LABEL_MAX_CHARS).join("");
}

export const oidcAuthConfigStore = createStore<OIDCAuthConfigState>((set) => ({
  oidcLoginEnabled: false,
  oidcLoginLabel: OIDC_DEFAULT_LABEL,
  setOIDCLogin: (enabled, label) =>
    set({ oidcLoginEnabled: enabled === true, oidcLoginLabel: normalizeLabel(label) }),
}));

export interface OIDCLoginConfig {
  enabled: boolean;
  label: string;
}

export function useOIDCLoginConfig(): OIDCLoginConfig {
  return useStore(
    oidcAuthConfigStore,
    useShallow((state) => ({ enabled: state.oidcLoginEnabled, label: state.oidcLoginLabel })),
  );
}
