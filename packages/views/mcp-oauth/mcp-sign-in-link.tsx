"use client";

// Added by the mouse9527/multica fork: sign in to an MCP server from a chat (M-1070).

import { createContext, useContext, useEffect, useState, type ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { ApiError } from "@multica/core/api";
import { useFeatureEnabled } from "@multica/core/config";
import {
  MCP_OAUTH_FLAG,
  agentMcpOAuthStatusOptions,
  mcpOAuthConnectionState,
  useConnectAgentMcpOAuth,
  type McpOAuthAgentEntry,
  type McpOAuthAgentList,
} from "@multica/core/mcp-oauth";
import { useCurrentWorkspace } from "@multica/core/paths";
import { AlertCircle, CheckCircle2, Loader2 } from "@multica/ui/icons";
import { Button } from "@multica/ui/components/ui/button";
import { useT } from "../i18n";
import { McpOAuthEndpointsDialog, mcpOAuthEndpointHosts, useMcpOAuthActions } from "./mcp-oauth-connection";
import type { McpSignInTarget } from "./mcp-sign-in-href";

/** How often a sign-in going on in another window is looked for, and for how long (server: mcpoauth.PendingTTL). */
const WAITING_POLL_MS = 3_000;
const WAITING_LIMIT_MS = 10 * 60_000;

const McpSignInButtonsContext = createContext(false);

/** Shows the MCP sign-in links inside it as buttons. Only the chat does; elsewhere they are text. */
export function McpSignInButtons({ children }: { children: ReactNode }) {
  return <McpSignInButtonsContext.Provider value>{children}</McpSignInButtonsContext.Provider>;
}

/**
 * An MCP sign-in link in rendered Markdown. `children` is the label its
 * author wrote: all that shows outside a chat, or with mcp_oauth_v1 off.
 */
export function McpSignInLink({ target, children }: { target: McpSignInTarget; children?: ReactNode }) {
  const buttons = useContext(McpSignInButtonsContext);
  return buttons ? <McpSignInButton target={target}>{children}</McpSignInButton> : <>{children}</>;
}

function McpSignInButton({ target, children }: { target: McpSignInTarget; children?: ReactNode }) {
  const available = useFeatureEnabled(MCP_OAUTH_FLAG, false);
  const wsId = useCurrentWorkspace()?.id;
  if (!available || !wsId) return <>{children}</>;
  return <McpSignInRow key={`${wsId}/${target.agentId}/${target.name}`} wsId={wsId} {...target} />;
}

function findEntry(list: McpOAuthAgentList | undefined, name: string) {
  return list?.servers.find((server) => server.name === name);
}

function isConnected(entry: McpOAuthAgentEntry | undefined): boolean {
  return !!entry && !entry.problem && mcpOAuthConnectionState(entry.connection) === "connected";
}

/**
 * The state of the agent owner's connection to one entry, as the server has
 * it now, and the button that signs in through the same connect the settings
 * use. The message only names the entry: it cannot say what the state is,
 * where the button leads, or who may press it.
 */
function McpSignInRow({ wsId, agentId, name }: { wsId: string } & McpSignInTarget) {
  const { t } = useT("mcpoauth");
  // When the sign-in page was last opened in another window, or null.
  const [openedAt, setOpenedAt] = useState<number | null>(null);
  const [failure, setFailure] = useState<string | null>(null);
  const [confirming, setConfirming] = useState(false);
  const waiting = openedAt !== null;
  const list = useQuery({
    ...agentMcpOAuthStatusOptions(wsId, agentId),
    refetchInterval: (query) => (waiting && !isConnected(findEntry(query.state.data, name)) ? WAITING_POLL_MS : false),
  });
  const connect = useConnectAgentMcpOAuth(wsId, agentId);
  const actions = useMcpOAuthActions();
  const entry = findEntry(list.data, name);

  useEffect(() => {
    if (openedAt === null) return;
    const timer = setTimeout(() => setOpenedAt(null), WAITING_LIMIT_MS);
    return () => clearTimeout(timer);
  }, [openedAt]);

  const signIn = () => {
    setFailure(null);
    actions.connect(
      "entry",
      async (returnTo) => {
        // Signed in from another tab or device since this was read: nothing to do.
        if (isConnected(findEntry((await list.refetch()).data, name))) return null;
        return connect.mutateAsync({ name, returnTo });
      },
      { onOpened: () => setOpenedAt(Date.now()), onFailed: setFailure },
    );
  };

  let icon = <AlertCircle className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />;
  let title: string = name;
  let hint: string | null = null;
  let action: ReactNode = null;

  if (list.isPending) {
    icon = <Loader2 className="size-4 shrink-0 animate-spin text-muted-foreground motion-reduce:animate-none" aria-hidden="true" />;
    hint = t(($) => $.chat.checking);
  } else if (!list.data) {
    if (list.error instanceof ApiError && list.error.status === 403) {
      hint = t(($) => $.owner_only);
    } else {
      hint = t(($) => $.chat.check_failed);
      action = (
        <Button
          type="button"
          size="sm"
          variant="outline"
          className="max-md:min-h-11"
          disabled={list.isFetching}
          onClick={() => void list.refetch()}
        >
          {t(($) => $.chat.check_again)}
        </Button>
      );
    }
  } else if (!entry) {
    hint = t(($) => $.chat.gone);
  } else if (entry.problem) {
    hint = t(($) => $.status.invalid);
  } else if (isConnected(entry)) {
    icon = <CheckCircle2 className="size-4 shrink-0 text-success" aria-hidden="true" />;
    title = t(($) => $.chat.connected, { name });
  } else {
    const expired = mcpOAuthConnectionState(entry.connection) === "needs_reconnect";
    icon = <AlertCircle className="size-4 shrink-0 text-destructive" aria-hidden="true" />;
    title = expired ? t(($) => $.chat.needs_sign_in_again, { name }) : t(($) => $.chat.needs_sign_in, { name });
    if (!list.data.can_connect) {
      hint = t(($) => $.owner_only);
    } else {
      const pending = actions.pending !== null;
      const hosts = mcpOAuthEndpointHosts(entry);
      if (failure !== null) {
        hint = [t(($) => $.chat.open_failed), failure].filter(Boolean).join(" ");
      } else if (waiting) {
        hint = t(($) => $.chat.waiting);
      }
      action = (
        <>
          <Button
            type="button"
            size="sm"
            className="max-md:min-h-11"
            disabled={pending}
            aria-busy={pending || undefined}
            aria-label={expired ? t(($) => $.chat.sign_in_again_aria, { name }) : t(($) => $.chat.sign_in_aria, { name })}
            onClick={() => (hosts ? setConfirming(true) : signIn())}
          >
            {pending && <Loader2 className="animate-spin motion-reduce:animate-none" aria-hidden="true" />}
            {expired ? t(($) => $.chat.sign_in_again) : t(($) => $.chat.sign_in)}
          </Button>
          <McpOAuthEndpointsDialog
            name={name}
            hosts={hosts}
            open={confirming}
            onOpenChange={setConfirming}
            onContinue={signIn}
          />
        </>
      );
    }
  }

  // Spans, not divs: a link sits inside a Markdown paragraph.
  return (
    <span
      data-testid="mcp-sign-in"
      className="my-1 flex w-full max-w-md flex-wrap items-center gap-x-3 gap-y-2 rounded-lg border bg-background px-3 py-2 text-body"
      onClick={(event) => event.stopPropagation()}
    >
      {icon}
      <span className="min-w-0 flex-1 basis-40" role="status">
        <span className="block break-words">{title}</span>
        {hint ? <span className="block break-words text-caption text-muted-foreground">{hint}</span> : null}
      </span>
      {action}
    </span>
  );
}
