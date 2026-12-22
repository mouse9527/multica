// Added by the mouse9527/multica fork: workspace chat iteration thresholds (M-425).
//
// The workspace settings section for the automatic chat iteration thresholds:
// one number for Super Agent chats, one for other chats. Empty means the
// server's threshold. While `chat_iterate_v1` is off it renders nothing, so
// the settings page is as upstream.

import { useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { api } from "@multica/core/api";
import {
  CHAT_ITERATE_FLAG,
  CHAT_ITERATE_THRESHOLD_MAX,
  CHAT_ITERATE_THRESHOLD_MIN,
  type ChatIterateThresholdKind,
  isValidChatIterateThreshold,
  parseChatIterateThresholdInput,
  readChatIterateThreshold,
  withChatIterateThreshold,
} from "@multica/core/chat-iterate";
import { useFeatureEnabled } from "@multica/core/config";
import { useCurrentWorkspace } from "@multica/core/paths";
import type { Workspace } from "@multica/core/types";
import { isImeComposing } from "@multica/core/utils";
import { workspaceKeys, workspaceListOptions } from "@multica/core/workspace/queries";
import { Button } from "@multica/ui/components/ui/button";
import { Input } from "@multica/ui/components/ui/input";
import { useLocale, useT } from "../i18n";
import { SettingsCard, SettingsRow, SettingsSection } from "../settings/components/settings-layout";

const KINDS: ChatIterateThresholdKind[] = ["superAgent", "chat"];

export function ChatIterateThresholdSection({ canManage }: { canManage: boolean }) {
  const enabled = useFeatureEnabled(CHAT_ITERATE_FLAG, false);
  if (!enabled) return null;
  return <ThresholdSection canManage={canManage} />;
}

function ThresholdSection({ canManage }: { canManage: boolean }) {
  const { t } = useT("router");
  const workspace = useCurrentWorkspace();
  const qc = useQueryClient();
  const [saving, setSaving] = useState(false);
  if (!workspace) return null;

  // The PATCH replaces every setting, so start from the server's current
  // settings rather than a possibly stale cache, and change only one key.
  async function save(kind: ChatIterateThresholdKind, value: number | null): Promise<boolean> {
    if (!workspace) return false;
    setSaving(true);
    try {
      const list = await qc.fetchQuery({ ...workspaceListOptions(), staleTime: 0 });
      const latest = list.find((ws) => ws.id === workspace.id) ?? workspace;
      const updated = await api.updateWorkspace(workspace.id, {
        settings: withChatIterateThreshold(latest.settings, kind, value),
      });
      qc.setQueryData(workspaceKeys.list(), (old: Workspace[] | undefined) =>
        old?.map((ws) => (ws.id === updated.id ? updated : ws)),
      );
      return true;
    } catch (e) {
      toast.error(t(($) => $.iterate_settings.failed, { error: e instanceof Error ? e.message : String(e) }));
      return false;
    } finally {
      setSaving(false);
    }
  }

  return (
    <SettingsSection
      anchor="chat-iteration"
      title={t(($) => $.iterate_settings.title)}
      description={t(($) => $.iterate_settings.description)}
    >
      <SettingsCard>
        {KINDS.map((kind) => {
          const stored = readChatIterateThreshold(workspace.settings, kind);
          return (
            <ThresholdRow
              key={`${kind}:${stored ?? ""}`}
              kind={kind}
              stored={stored}
              disabled={!canManage || saving}
              onSave={(value) => save(kind, value)}
            />
          );
        })}
      </SettingsCard>
    </SettingsSection>
  );
}

function ThresholdRow({
  kind,
  stored,
  disabled,
  onSave,
}: {
  kind: ChatIterateThresholdKind;
  stored: number | null;
  disabled: boolean;
  onSave: (value: number | null) => Promise<boolean>;
}) {
  const { t } = useT("router");
  const locale = useLocale();
  const [draft, setDraft] = useState(stored === null ? "" : String(stored));
  const [invalid, setInvalid] = useState(false);
  const label = kind === "superAgent" ? t(($) => $.iterate_settings.super_agent) : t(($) => $.iterate_settings.chat);
  const range = {
    min: new Intl.NumberFormat(locale).format(CHAT_ITERATE_THRESHOLD_MIN),
    max: new Intl.NumberFormat(locale).format(CHAT_ITERATE_THRESHOLD_MAX),
  };

  function commit() {
    // A field disabled while a save is in flight may still report a blur;
    // that save already carries the change.
    if (disabled) return;
    const value = parseChatIterateThresholdInput(draft);
    if (value !== null && !isValidChatIterateThreshold(value)) {
      setInvalid(true);
      return;
    }
    setInvalid(false);
    if (value === stored) return;
    void onSave(value);
  }

  async function reset() {
    setDraft("");
    setInvalid(false);
    // On success the row remounts with the new stored value; on failure the
    // field shows the value that is still stored.
    if (!(await onSave(null))) setDraft(stored === null ? "" : String(stored));
  }

  return (
    <SettingsRow
      label={label}
      description={
        invalid ? (
          <span role="alert" className="text-destructive">
            {t(($) => $.iterate_settings.invalid, range)}
          </span>
        ) : (
          t(($) => $.iterate_settings.hint, range)
        )
      }
      size="select-wide"
    >
      <div className="flex items-center gap-2">
        <Input
          type="text"
          inputMode="numeric"
          autoComplete="off"
          aria-label={label}
          aria-invalid={invalid || undefined}
          placeholder={t(($) => $.iterate_settings.placeholder)}
          value={draft}
          disabled={disabled}
          onChange={(event) => {
            setDraft(event.target.value);
            setInvalid(false);
          }}
          onBlur={commit}
          onKeyDown={(event) => {
            if (isImeComposing(event)) return;
            if (event.key === "Enter") commit();
          }}
          className="tabular-nums"
        />
        <Button
          type="button"
          variant="outline"
          size="sm"
          disabled={disabled || stored === null}
          // Keep focus in the field so its blur does not save the typed
          // value before the reset.
          onMouseDown={(event) => event.preventDefault()}
          onClick={() => void reset()}
        >
          {t(($) => $.iterate_settings.reset)}
        </Button>
      </div>
    </SettingsRow>
  );
}
