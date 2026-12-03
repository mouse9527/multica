// Added by the mouse9527/multica fork: tell the owner where an iterated chat went (M-473).
//
// When a chat is iterated automatically, the server sends its owner a reply
// alert for the new chat that names the chat it came from and why, to every
// workspace they have open. That alert becomes a system notification only
// while the app is in the background; in the foreground the owner would see
// at most an unread mark, and none while another workspace is open. This hook
// shows the same alert in the app as a toast that opens the new chat in its
// own workspace. FloatingChat, which every dashboard layout mounts, calls it
// ahead of its own visibility gates.

import { useCallback, useRef } from "react";
import { toast } from "sonner";
import { useQueryClient } from "@tanstack/react-query";
import { parseChatIterationAlert } from "@multica/core/chat-iterate";
import { paths } from "@multica/core/paths";
import { useWSEvent } from "@multica/core/realtime";
import { workspaceListOptions } from "@multica/core/workspace/queries";
import { useNavigation } from "../navigation";
import { useT } from "../i18n";
import { chatIterationToastId } from "./follow-iterated-chat";

/** How long the in-app notice stays, so a glance away does not miss it. */
export const CHAT_ITERATION_TOAST_MS = 20_000;

export function useChatIterationAlert() {
  const { t } = useT("router");
  const { push } = useNavigation();
  const qc = useQueryClient();
  const seen = useRef(new Set<string>());
  const show = useCallback(
    async (payload: unknown, actorType?: string) => {
      const alert = parseChatIterationAlert(payload);
      // A member-triggered iteration is the owner's own "Continue in a new
      // chat", which already opens the new chat and says so.
      if (!alert || actorType === "member") return;
      const key = alert.messageId || alert.sessionId;
      if (seen.current.has(key)) return;
      seen.current.add(key);
      // The chat may live in another workspace than the one on screen: link
      // into its own. Without its slug the notice still informs, unlinked.
      let slug: string | null = null;
      try {
        const workspaces = await qc.ensureQueryData(workspaceListOptions());
        slug = workspaces?.find((w) => w.id === alert.workspaceId)?.slug ?? null;
      } catch {
        slug = null;
      }
      const target = slug ? `${paths.workspace(slug).chat()}?session=${encodeURIComponent(alert.sessionId)}` : null;
      toast.info(t(($) => $.iterate.alert_title, { title: alert.title }), {
        description: alert.body,
        duration: CHAT_ITERATION_TOAST_MS,
        // One notice per iteration: the window that follows the chat to its
        // continuation says the same thing (M-492).
        id: chatIterationToastId(alert.sessionId),
        ...(target ? { action: { label: t(($) => $.iterate.open_new), onClick: () => push(target) } } : {}),
      });
    },
    [t, push, qc],
  );
  const handle = useCallback(
    (payload: unknown, _actorId?: string, actorType?: string) => {
      void show(payload, actorType);
    },
    [show],
  );
  useWSEvent("chat:reply_notification", handle);
}
