import { describe, expect, it, vi } from "vitest";
import { render } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { I18nProvider } from "@multica/core/i18n/react";
import { chatKeys } from "@multica/core/chat/queries";
import type { ChatMessage, ChatPendingTask, TaskMessagePayload } from "@multica/core/types";
import enChat from "../../locales/en/chat.json";
import { ChatMessageList } from "./chat-message-list";
import { CHAT_ROW_ESTIMATED_HEIGHT_PX } from "./row-height-estimate";

// mouse9527/multica fork (M-360). Virtuoso keeps a reader's viewport only while
// every row keeps its absolute index (`firstItemIndex + position`); these tests
// pin that invariant through the real component for the data changes a chat
// sees while the reader is up in its history. Real Virtuoso renders no rows in
// jsdom, so the stub lists each row's key with its absolute index.
vi.mock("react-virtuoso", () => ({
  Virtuoso: ({
    data,
    firstItemIndex = 0,
    computeItemKey,
    defaultItemHeight,
  }: {
    data: unknown[];
    firstItemIndex?: number;
    computeItemKey: (i: number, item: unknown) => string;
    defaultItemHeight?: number;
  }) => (
    <div data-default-item-height={defaultItemHeight}>
      {data.map((item, i) => (
        <div
          key={computeItemKey(i, item)}
          data-row-key={computeItemKey(i, item)}
          data-row-index={firstItemIndex + i}
        />
      ))}
    </div>
  ),
}));

const TEST_RESOURCES = { en: { chat: enChat } };
const BASE = 1_000_000;
const LIVE_TASK_ID = "6af44cbe-80ab-4dfe-b07d-bd3cfd588f4d";

function msg(
  id: string,
  over: Partial<Omit<ChatMessage, "message_kind">> & { message_kind?: string } = {},
): ChatMessage {
  return {
    id,
    chat_session_id: "session-1",
    role: "user",
    content: id,
    task_id: null,
    created_at: "2026-11-30T00:00:00Z",
    message_kind: "message",
    ...over,
  } as ChatMessage;
}

/** A Router batch turn whose reply was silent: two messages, one rendered row. */
function silentBatch(n: number, taskId = `batch-task-${n}`): ChatMessage[] {
  return [
    msg(`batch-${n}`, { message_kind: "router_batch", task_id: taskId }),
    msg(`silent-${n}`, { role: "assistant", message_kind: "no_response", task_id: taskId }),
  ];
}

function renderList(initial: {
  messages: ChatMessage[];
  firstItemIndex: number;
  pendingTask?: ChatPendingTask | null;
}) {
  const qc = new QueryClient();
  const ui = (props: typeof initial) => (
    <I18nProvider locale="en" resources={TEST_RESOURCES}>
      <QueryClientProvider client={qc}>
        <ChatMessageList
          messages={props.messages}
          firstItemIndex={props.firstItemIndex}
          pendingTask={props.pendingTask ?? null}
          availability={undefined}
        />
      </QueryClientProvider>
    </I18nProvider>
  );
  const view = render(ui(initial));
  return {
    qc,
    rerender: (next: typeof initial) => view.rerender(ui(next)),
    /** Absolute Virtuoso index of every rendered row, by row key. */
    indices: () =>
      Object.fromEntries(
        Array.from(view.container.querySelectorAll("[data-row-key]")).map((row) => [
          row.getAttribute("data-row-key"),
          Number(row.getAttribute("data-row-index")),
        ]),
      ),
  };
}

function range(from: number, to: number): ChatMessage[] {
  const out: ChatMessage[] = [];
  for (let i = from; i <= to; i++) out.push(msg(`m${i}`));
  return out;
}

function expectSharedRowsKeptTheirIndex(
  before: Record<string, number>,
  after: Record<string, number>,
) {
  const shared = Object.keys(before).filter((key) => key in after);
  expect(shared.length).toBeGreaterThan(0);
  for (const key of shared) expect({ key, index: after[key] }).toEqual({ key, index: before[key] });
}

describe("ChatMessageList row indices while reading history (M-360)", () => {
  // Without it Virtuoso estimates every unmeasured row at the first row it
  // measures — the newest message — and scrolling up through rows that turn
  // out shorter clamps the reader back to the bottom (row-height-estimate.ts).
  it("gives Virtuoso a small fixed estimate for rows it has not measured", () => {
    const { container } = render(
      <I18nProvider locale="en" resources={TEST_RESOURCES}>
        <QueryClientProvider client={new QueryClient()}>
          <ChatMessageList messages={range(1, 3)} pendingTask={null} availability={undefined} />
        </QueryClientProvider>
      </I18nProvider>,
    );
    expect(container.querySelector("[data-default-item-height]")).toHaveAttribute(
      "data-default-item-height",
      String(CHAT_ROW_ESTIMATED_HEIGHT_PX),
    );
    expect(CHAT_ROW_ESTIMATED_HEIGHT_PX).toBeLessThanOrEqual(120);
  });

  it("opens at the index the caller gives", () => {
    const list = renderList({ messages: range(1, 3), firstItemIndex: BASE - 10 });
    expect(list.indices()).toEqual({ m1: BASE - 10, m2: BASE - 9, m3: BASE - 8 });
  });

  it("keeps every row's index when a refetch slides the newest page window", () => {
    // The newest page holds m1..m10; two new messages arrive and the refetched
    // page holds m3..m12 — same size, so the caller's index does not move.
    const list = renderList({ messages: range(1, 10), firstItemIndex: BASE });
    const before = list.indices();

    list.rerender({ messages: range(3, 12), firstItemIndex: BASE });

    const after = list.indices();
    expectSharedRowsKeptTheirIndex(before, after);
    expect(after.m11).toBe(before.m10! + 1);
  });

  it("keeps every row's index when an older page with hidden rows is prepended", () => {
    const newest = range(10, 15);
    const list = renderList({ messages: newest, firstItemIndex: BASE });
    const before = list.indices();

    // An older page of 6 messages: two silent batch turns (one row each) and
    // two plain messages, so 6 raw messages render as 4 rows. The caller
    // lowers its index by the raw count.
    const olderPage = [...silentBatch(1), msg("m8"), ...silentBatch(2), msg("m9")];
    list.rerender({ messages: [...olderPage, ...newest], firstItemIndex: BASE - olderPage.length });

    const after = list.indices();
    expectSharedRowsKeptTheirIndex(before, after);
    expect(after["batch-1"]).toBe(before.m10! - 4);
  });

  it("keeps every row's index when a new message, a run and a silent batch arrive", () => {
    const list = renderList({ messages: range(1, 8), firstItemIndex: BASE });
    const before = list.indices();

    // A Router batch starts a run: its input lands, the live row streams.
    const batch = silentBatch(3, LIVE_TASK_ID);
    list.qc.setQueryData<TaskMessagePayload[]>(chatKeys.taskMessages(LIVE_TASK_ID), [
      { task_id: LIVE_TASK_ID, seq: 0, type: "text", content: "Looking" } as TaskMessagePayload,
    ]);
    list.rerender({
      messages: [...range(1, 8), msg("m9"), batch[0]!],
      firstItemIndex: BASE,
      pendingTask: { task_id: LIVE_TASK_ID, status: "running" },
    });
    expectSharedRowsKeptTheirIndex(before, list.indices());

    // The run ends silently and the refetched page drops the oldest two.
    list.rerender({ messages: [...range(3, 8), msg("m9"), ...batch], firstItemIndex: BASE });
    expectSharedRowsKeptTheirIndex(before, list.indices());
  });
});
