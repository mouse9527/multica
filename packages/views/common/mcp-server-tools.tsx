"use client";

// Added by the mouse9527/multica fork: list the tools of an MCP server for the MCP pages (M-1096).

import type { ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { mcpServerToolsOptions, type McpServerToolsEntry } from "@multica/core/workspace/mcp-server-tools";
import { AnimatedHeight } from "@multica/ui/components/ui/animated-height";
import { Button } from "@multica/ui/components/ui/button";
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@multica/ui/components/ui/collapsible";
import { ChevronRight, RefreshCw } from "@multica/ui/icons";
import { cn } from "@multica/ui/lib/utils";
import { useT } from "../i18n";

/** The codes the server gives for a list it could not read (mcpTools* in handler/mcp_tools.go). */
const PROBLEMS = [
  "local_server",
  "unsupported_transport",
  "invalid_config",
  "address_not_allowed",
  "not_connected",
  "needs_reconnect",
  "owner_only",
  "sign_in_unavailable",
  "sign_in_refused",
  "unauthorized",
  "unreachable",
  "too_large",
  "bad_response",
] as const;

/**
 * "View tools" on an MCP server's row: the last child of a wrapping flex row,
 * on a line of its own under the name. The list is read when it is opened.
 * `entry` is null for a server that is configured on the runtime's machine,
 * which only that machine can reach.
 */
export function McpServerTools({ name, entry }: { name: string; entry: McpServerToolsEntry | null }) {
  const { t } = useT("mcpoauth");
  return (
    <Collapsible className="order-1 min-w-0 basis-full pl-12">
      <CollapsibleTrigger
        aria-label={t(($) => $.tools.view_aria, { name })}
        className="group inline-flex cursor-pointer items-center gap-1 rounded-sm py-1 text-caption text-muted-foreground transition-colors hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
      >
        <ChevronRight
          aria-hidden="true"
          className="size-3.5 shrink-0 transition-transform duration-[180ms] ease-ui-out group-aria-expanded:rotate-90 motion-reduce:transition-none"
        />
        {t(($) => $.tools.view)}
      </CollapsibleTrigger>
      <CollapsibleContent>
        {entry ? (
          <McpToolList entry={entry} />
        ) : (
          <p className="py-1 text-caption text-muted-foreground">{t(($) => $.tools.problem.runtime_config)}</p>
        )}
      </CollapsibleContent>
    </Collapsible>
  );
}

/**
 * The OAuth connection on such a row. On a phone it gets a line of its own,
 * above the tools: next to the name it would leave the name no room.
 */
export function McpConnectionSlot({ children }: { children: ReactNode }) {
  return (
    <div className="max-sm:order-1 max-sm:basis-full max-sm:pl-12 max-sm:empty:hidden sm:contents">{children}</div>
  );
}

function McpToolList({ entry }: { entry: McpServerToolsEntry }) {
  const { t } = useT("mcpoauth");
  const { data, isPending, isError, isFetching, refetch } = useQuery(mcpServerToolsOptions(entry));
  const problem = isError ? "unknown" : (data?.problem ?? "");
  const tools = problem ? [] : (data?.tools ?? []);

  const summary = () => {
    if (isPending) return t(($) => $.tools.loading);
    if (problem) return t(($) => $.tools.problem[PROBLEMS.find((known) => known === problem) ?? "unknown"]);
    if (tools.length === 0) return t(($) => $.tools.empty);
    const count = t(($) => $.tools.count, { count: tools.length });
    return data?.own_sign_in ? `${count} · ${t(($) => $.tools.own_sign_in)}` : count;
  };

  return (
    <AnimatedHeight contentClassName="space-y-1 pb-1">
      <div className="flex items-center gap-2">
        <p role="status" className="min-w-0 flex-1 text-caption text-muted-foreground">
          {summary()}
        </p>
        <Button type="button" variant="ghost" size="sm" disabled={isFetching} onClick={() => void refetch()}>
          <RefreshCw aria-hidden="true" className={cn(isFetching && "animate-spin motion-reduce:animate-none")} />
          {t(($) => $.tools.refresh)}
        </Button>
      </div>
      {tools.length > 0 ? (
        <ul className="max-h-96 divide-y divide-surface-border overflow-y-auto rounded-md border border-surface-border">
          {/* The server's own text, and nothing keeps its names unique. */}
          {tools.map((tool, index) => (
            <li key={index} className="px-3 py-2 text-caption">
              {tool.name_withheld ? (
                <p className="italic">{t(($) => $.tools.name_withheld)}</p>
              ) : (
                <p className="break-all font-mono">{tool.name}</p>
              )}
              {tool.description_withheld ? (
                <p className="mt-0.5 italic text-muted-foreground">{t(($) => $.tools.description_withheld)}</p>
              ) : tool.description ? (
                <p className="mt-0.5 whitespace-pre-line break-words text-muted-foreground">{tool.description}</p>
              ) : null}
            </li>
          ))}
        </ul>
      ) : null}
    </AnimatedHeight>
  );
}
