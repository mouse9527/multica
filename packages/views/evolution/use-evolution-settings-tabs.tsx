// Added by the mouse9527/multica fork: the built-in Evolution agent (M-135).

import { useMemo } from "react";
import { useFeatureEnabled } from "@multica/core/config";
import { EVOLUTION_FLAG } from "@multica/core/evolution";
import { Sparkles } from "@multica/ui/icons";
import { useT } from "../i18n";

/**
 * The settings page's Evolution entry; none while `evolution_v1` is off. The
 * page itself is rendered by settings-page.tsx, so ⌘K search can read this
 * entry without loading it.
 */
export function useEvolutionSettingsTabs() {
  const { t } = useT("evolution");
  const enabled = useFeatureEnabled(EVOLUTION_FLAG, false);
  return useMemo(
    () =>
      enabled
        ? [{ value: "evolution", label: t(($) => $.tab), icon: Sparkles, adminOnly: true }]
        : [],
    [enabled, t],
  );
}
