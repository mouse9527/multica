// Added by the mouse9527/multica fork: Router page settings (M-105).

import { useMemo } from "react";
import { useFeatureEnabled } from "@multica/core/config";
import { ROUTER_CHAT_FLAG } from "@multica/core/router";
import { Waves } from "@multica/ui/icons";
import { useT } from "../i18n";

/**
 * The settings page's Routers entry; none while `router_chat` is off. The page
 * itself is rendered by settings-page.tsx, so ⌘K search can read this entry
 * without loading it.
 */
export function useRouterSettingsTabs() {
  const { t } = useT("router");
  const enabled = useFeatureEnabled(ROUTER_CHAT_FLAG, false);
  return useMemo(
    () => (enabled ? [{ value: "routers", label: t(($) => $.list.tab), icon: Waves }] : []),
    [enabled, t],
  );
}
