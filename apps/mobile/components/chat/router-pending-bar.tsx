/**
 * Added by the mouse9527/multica fork: a Super Agent chat's pending events (M-659).
 *
 * Above the chat composer: how many events are waiting to be sent to the
 * Super Agent and when they go out, the list on tap, and "Send now". Mirror
 * of `packages/views/router/router-chat-pending.tsx`; the same server answer
 * decides visibility, so a chat that is not a Super Agent chat (or a server
 * without them) renders nothing. Feedback after "Send now" uses a native
 * alert, as mobile has no toast for it.
 */
import { useEffect, useState } from "react";
import { Alert, Pressable, View } from "react-native";
import { Ionicons } from "@expo/vector-icons";
import { router } from "expo-router";
import type { RouterChatPending, RouterChatPendingEvent } from "@multica/core/router";
import { routerPendingSecondsLeft } from "@multica/core/router/pending-helpers";
import { Button } from "@/components/ui/button";
import { Text } from "@/components/ui/text";
import { useRouterChatPending, useSendRouterChatPending } from "@/data/queries/router-pending";
import { useWorkspaceStore } from "@/data/workspace-store";
import { useT } from "@/lib/i18n";
import { useIssueStatuses } from "@/lib/use-issue-statuses";

export function RouterPendingBar({ sessionId }: { sessionId: string | null }) {
  const { data } = useRouterChatPending(sessionId);
  if (!sessionId || !data || data.count === 0) return null;
  return <PendingPanel key={sessionId} sessionId={sessionId} pending={data} />;
}

/** Ticks every second while on, for the countdown. */
function useNow(on: boolean): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!on) return;
    // The first tick comes right away, from a timer like the rest: the clock
    // may have stood still while the countdown was off.
    const tick = () => setNow(Date.now());
    const first = setTimeout(tick, 0);
    const id = setInterval(tick, 1_000);
    return () => {
      clearTimeout(first);
      clearInterval(id);
    };
  }, [on]);
  return now;
}

function PendingPanel({ sessionId, pending }: { sessionId: string; pending: RouterChatPending }) {
  const { t } = useT("chat");
  const [open, setOpen] = useState(false);
  const counting = !pending.blocked && pending.estimated_at !== null;
  const now = useNow(counting);
  const send = useSendRouterChatPending(sessionId);

  const seconds = routerPendingSecondsLeft(pending, now);
  const when = pending.blocked
    ? t("router_pending.blocked")
    : seconds === null || seconds === 0
      ? t("router_pending.soon")
      : t("router_pending.eta", { seconds });

  const sendNow = () => {
    send.mutateAsync().then(
      (res) => {
        if (res.dispatched === 0 && res.pending.count > 0 && res.pending.blocked) {
          Alert.alert(t("router_pending.blocked_title"), t("router_pending.blocked_body"));
        }
      },
      (e: unknown) =>
        Alert.alert(t("router_pending.failed_title"), e instanceof Error ? e.message : String(e)),
    );
  };

  const more = pending.count - pending.events.length;
  return (
    <View className="mx-3 mb-1.5 rounded-md bg-muted px-2.5 py-1.5">
      <View className="flex-row items-center gap-2">
        <Pressable
          className="flex-1 flex-row items-center gap-1.5 active:opacity-70"
          onPress={() => setOpen((v) => !v)}
          accessibilityRole="button"
          accessibilityState={{ expanded: open }}
          accessibilityLabel={t("router_pending.toggle")}
          hitSlop={6}
        >
          <Ionicons name={open ? "chevron-down" : "chevron-forward"} size={14} color="#71717a" />
          <Ionicons name="hourglass-outline" size={14} color="#71717a" />
          <Text className="flex-1 text-xs text-muted-foreground" numberOfLines={1}>
            <Text className="text-xs font-medium text-foreground">
              {t("router_pending.summary", { n: pending.count })}
            </Text>
            {" · "}
            {when}
          </Text>
        </Pressable>
        <Button
          variant="outline"
          size="sm"
          disabled={send.isPending}
          onPress={sendNow}
          accessibilityState={{ busy: send.isPending }}
        >
          <Text>{send.isPending ? t("router_pending.sending") : t("router_pending.send_now")}</Text>
        </Button>
      </View>
      {open ? (
        <View className="mt-1.5 gap-1 border-t border-border pt-1.5">
          {pending.events.map((ev) => (
            <PendingRow key={ev.id} event={ev} />
          ))}
          {more > 0 ? (
            <Text className="text-xs text-muted-foreground">{t("router_pending.more", { n: more })}</Text>
          ) : null}
        </View>
      ) : null}
    </View>
  );
}

/** "moved it to In review", "assigned it to Dev": what the event did. */
function useActionLabel() {
  const { t } = useT("chat");
  const { labelOf } = useIssueStatuses();
  return (ev: RouterChatPendingEvent): string => {
    switch (ev.kind) {
      case "issue_created":
        return t("router_pending.action.issue_created");
      case "status_changed":
        return t("router_pending.action.status_changed", { status: labelOf(ev.to_status) });
      case "assignee_changed":
        return ev.to_assignee_id
          ? t("router_pending.action.assignee_changed", {
              name: ev.to_assignee_name || t("router_pending.someone"),
            })
          : t("router_pending.action.unassigned");
      case "comment_created":
        return t("router_pending.action.comment_created");
      case "task_failed":
        return t("router_pending.action.task_failed");
      default:
        return t("router_pending.action.other");
    }
  };
}

function PendingRow({ event }: { event: RouterChatPendingEvent }) {
  const { t } = useT("chat");
  const workspace = useWorkspaceStore((s) => s.currentWorkspaceSlug);
  const action = useActionLabel()(event);
  const actor = event.actor_name || t("router_pending.someone");
  const openIssue = () => {
    if (!workspace || !event.issue_id) return;
    router.push({ pathname: "/[workspace]/issue/[id]", params: { workspace, id: event.issue_id } });
  };
  return (
    <Pressable
      className="flex-row items-center active:opacity-70"
      onPress={openIssue}
      disabled={!event.issue_id}
      accessibilityRole="link"
    >
      <Text className="flex-1 text-xs text-muted-foreground" numberOfLines={1}>
        {event.issue_identifier ? (
          <Text className="text-xs font-medium text-foreground">{event.issue_identifier}</Text>
        ) : null}
        {event.issue_identifier ? " · " : ""}
        {actor}
        {" · "}
        {action}
      </Text>
    </Pressable>
  );
}
