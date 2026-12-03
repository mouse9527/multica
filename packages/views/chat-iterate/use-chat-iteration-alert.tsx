// Added by the mouse9527/multica fork: tell the owner where an iterated chat went (M-473).
//
// When a chat is iterated automatically, the server raises a reply alert for
// the new chat that names the chat it came from and why. That alert becomes a
// system notification only while the app is in the background; in the
// foreground the owner would see just an unread mark. This hook shows the same
// alert in the app as a toast that opens the new chat. FloatingChat, which every
// dashboard layout mounts, calls it ahead of its own visibility gates.

import { useCallback, useRef } from "react";
import { toast } from "sonner";
import { parseChatIterationAlert } from "@multica/core/chat-iterate";
import { useWorkspacePaths } from "@multica/core/paths";
import { useWSEvent } from "@multica/core/realtime";
import { useNavigation } from "../navigation";
import { useT } from "../i18n";

/** How long the in-app notice stays, so a glance away does not miss it. */
export const CHAT_ITERATION_TOAST_MS = 20_000;

export function useChatIterationAlert() {
  const { t } = useT("router");
  const { push } = useNavigation();
  const wsPaths = useWorkspacePaths();
  const seen = useRef(new Set<string>());
  const handle = useCallback(
    (payload: unknown, _actorId?: string, actorType?: string) => {
      const alert = parseChatIterationAlert(payload);
      // A member-triggered iteration is the owner's own "Continue in a new
      // chat", which already opens the new chat and says so.
      if (!alert || actorType === "member") return;
      const key = alert.messageId || alert.sessionId;
      if (seen.current.has(key)) return;
      seen.current.add(key);
      toast.info(t(($) => $.iterate.alert_title, { title: alert.title }), {
        description: alert.body,
        duration: CHAT_ITERATION_TOAST_MS,
        action: {
          label: t(($) => $.iterate.open_new),
          onClick: () => push(`${wsPaths.chat()}?session=${encodeURIComponent(alert.sessionId)}`),
        },
      });
    },
    [t, push, wsPaths],
  );
  useWSEvent("chat:reply_notification", handle);
}
