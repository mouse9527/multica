/**
 * E2E (mouse9527/multica fork, M-360): reading history in a chat keeps the
 * reader where they are, and a reader at the bottom keeps following.
 *
 * Real Virtuoso in a real browser, which the jsdom suites cannot give. The
 * history cases come down to row height estimates: before it has measured
 * anything, Virtuoso renders the first loaded message alone and takes its
 * height as the estimate for every row it has not measured. When that message
 * is long — an iterated chat's carryover, a long report — every older row is
 * estimated thousands of pixels tall, and measuring one shrinks the list by
 * more than a reader near the bottom is from it.
 */
import "./env";
import { test, expect, type Locator, type Page } from "@playwright/test";
import pg from "pg";
import { createTestApi, loginAsDefault } from "./helpers";
import type { TestApiClient } from "./fixtures";

const DATABASE_URL =
  process.env.DATABASE_URL ?? "postgres://multica:multica@localhost:5432/multica?sslmode=disable";
const API_BASE =
  process.env.NEXT_PUBLIC_API_URL || `http://localhost:${process.env.PORT || "8080"}`;

const LONG_PARAGRAPH = "A long paragraph that wraps across several lines of the chat column. ";
/** Several screens of text: 80 paragraphs of about three lines each. */
const LONG_TEXT = Array.from({ length: 80 }, (_, i) => `Paragraph ${i + 1}. ${LONG_PARAGRAPH.repeat(4)}`).join("\n\n");

interface Seed {
  content: string;
  kind?: string;
}

/** Screen offset of a chat row inside the list's scroller. */
async function rowOffset(page: Page, key: string): Promise<number | null> {
  return page.evaluate((k) => {
    const row = Array.from(document.querySelectorAll<HTMLElement>("[data-chat-row-key]")).find(
      (el) => el.dataset.chatRowKey === k,
    );
    const scroller = row?.closest<HTMLElement>("[data-tab-scroll-root]");
    if (!row || !scroller) return null;
    return row.getBoundingClientRect().top - scroller.getBoundingClientRect().top;
  }, key);
}

function distanceFromBottom(list: Locator): Promise<number> {
  return list.evaluate((el) => el.scrollHeight - el.scrollTop - el.clientHeight);
}

/**
 * Wheels up from the bottom until near the top, checking after every step
 * that the reader was not pulled back toward the bottom. A row measured a few
 * pixels off its estimate may nudge the distance; being pulled back is a drop
 * of thousands, all the way to the bottom.
 */
async function wheelUpThroughHistory(page: Page, list: Locator) {
  const box = (await list.boundingBox())!;
  await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
  let farthest = await distanceFromBottom(list);
  for (let step = 0; step < 80; step++) {
    await page.mouse.wheel(0, -300);
    await page.waitForTimeout(80);
    const distance = await distanceFromBottom(list);
    expect(distance, `step ${step}: ${distance}px from the bottom, was ${farthest}px`).toBeGreaterThanOrEqual(farthest - 300);
    farthest = Math.max(farthest, distance);
    if (await list.evaluate((el) => el.scrollTop < 50)) break;
  }
  return farthest;
}

test.describe("Chat history scrolling", () => {
  let api: TestApiClient;
  let pgClient: pg.Client;
  let sessionId: string | null = null;
  let agentId: string | null = null;
  let runtimeId: string | null = null;
  let slug = "";

  test.beforeEach(async () => {
    api = await createTestApi();
    pgClient = new pg.Client(DATABASE_URL);
    await pgClient.connect();
  });

  test.afterEach(async () => {
    try {
      if (sessionId) await pgClient.query(`DELETE FROM agent_task_queue WHERE chat_session_id = $1`, [sessionId]);
      if (sessionId) await pgClient.query(`DELETE FROM chat_message WHERE chat_session_id = $1`, [sessionId]);
      if (sessionId) await pgClient.query(`DELETE FROM chat_session WHERE id = $1`, [sessionId]);
      if (agentId) await pgClient.query(`DELETE FROM agent WHERE id = $1`, [agentId]);
      if (runtimeId) await pgClient.query(`DELETE FROM agent_runtime WHERE id = $1`, [runtimeId]);
    } finally {
      await pgClient.end();
      sessionId = null;
      agentId = null;
      runtimeId = null;
      await api.cleanup();
    }
  });

  /**
   * Seeds a chat with these messages, oldest first (alternating assistant and
   * user unless the kind says otherwise), opens it, and waits until the list
   * has landed at the newest message. Returns the scroller and the message ids.
   */
  async function openSeededChat(page: Page, seeds: Seed[]) {
    await page.setViewportSize({ width: 1280, height: 800 });
    slug = await loginAsDefault(page);

    const ws = (await api.getWorkspaces()).find((w) => w.slug === slug)!;
    const user = await pgClient.query(`SELECT id FROM "user" WHERE email = $1 LIMIT 1`, [api.getEmail()]);
    const userId = user.rows[0].id as string;
    runtimeId = (
      await pgClient.query(
        `INSERT INTO agent_runtime (workspace_id, daemon_id, name, runtime_mode, provider, status, device_info, metadata, last_seen_at)
         VALUES ($1, NULL, $2, 'cloud', 'e2e_chat_runtime', 'online', 'E2E chat runtime', '{}'::jsonb, now())
         RETURNING id`,
        [ws.id, `e2e history runtime ${Date.now()}`],
      )
    ).rows[0].id as string;
    agentId = (
      await pgClient.query(
        `INSERT INTO agent (workspace_id, name, description, runtime_mode, runtime_config, runtime_id, visibility, max_concurrent_tasks, owner_id)
         VALUES ($1, $2, '', 'cloud', '{}'::jsonb, $3, 'workspace', 1, $4)
         RETURNING id`,
        [ws.id, `E2E History Agent ${Date.now()}`, runtimeId, userId],
      )
    ).rows[0].id as string;
    sessionId = (
      await pgClient.query(
        `INSERT INTO chat_session (workspace_id, agent_id, creator_id, title, status, explicitly_created_at)
         VALUES ($1, $2, $3, 'E2E History Scroll', 'active', now())
         RETURNING id`,
        [ws.id, agentId, userId],
      )
    ).rows[0].id as string;
    // RETURNING only sees chat_message's own columns, so the order comes back
    // through created_at, which is one second apart per message.
    const inserted = await pgClient.query<{ id: string; created_at: Date }>(
      `INSERT INTO chat_message (chat_session_id, role, content, message_kind, created_at)
       SELECT $1,
              CASE WHEN c.kind <> 'message' OR c.n % 2 = 1 THEN 'assistant' ELSE 'user' END,
              c.content,
              c.kind,
              now() - ((100000 - c.n) * interval '1 second')
       FROM unnest($2::text[], $3::text[]) WITH ORDINALITY AS c(content, kind, n)
       RETURNING id::text, created_at`,
      [sessionId, seeds.map((s) => s.content), seeds.map((s) => s.kind ?? "message")],
    );
    expect(inserted.rows).toHaveLength(seeds.length);
    const ids = inserted.rows
      .sort((a, b) => a.created_at.getTime() - b.created_at.getTime())
      .map((r) => r.id);

    await page.goto(`/${slug}/chat?session=${sessionId}`, { waitUntil: "domcontentloaded" });
    // The innermost scroll root around the rows is the chat list's own scroller.
    const list = page
      .locator("[data-tab-scroll-root]", { has: page.locator("[data-chat-row-key]") })
      .last();
    await expect(list).toBeVisible({ timeout: 30_000 });
    await expect(list).not.toHaveClass(/\binvisible\b/, { timeout: 15_000 });
    await page.waitForTimeout(500);
    expect(await distanceFromBottom(list)).toBeLessThanOrEqual(2);
    return { list, ids };
  }

  const shortMessages = (count: number, label: string): Seed[] =>
    Array.from({ length: count }, (_, i) => ({ content: `${label} ${i + 1}` }));

  test("an iterated chat's carryover does not pull a reader scrolling up back to the bottom", async ({ page }) => {
    test.setTimeout(120_000);
    // What an iterated chat looks like: the carryover opens it, the rest is
    // ordinary conversation.
    const carryover = `[Carried-over context]\nContinued from an earlier chat.\n\n${LONG_TEXT}`;
    const { list } = await openSeededChat(page, [
      { content: carryover, kind: "chat_iteration" },
      ...shortMessages(40, "Message"),
    ]);
    const farthest = await wheelUpThroughHistory(page, list);
    expect(farthest).toBeGreaterThan(1_000);
  });

  test("a long oldest message does not pull a reader scrolling up back to the bottom", async ({ page }) => {
    test.setTimeout(120_000);
    const { list } = await openSeededChat(page, [{ content: LONG_TEXT }, ...shortMessages(40, "Message")]);
    const farthest = await wheelUpThroughHistory(page, list);
    expect(farthest).toBeGreaterThan(3_000);
  });

  test("the row being read stays put when an older page loaded at the top settles", async ({ page }) => {
    test.setTimeout(120_000);
    // The newest page (50 messages) opens with a long one, so on the old code
    // the older page's one-line rows are estimated far taller than they are.
    const older = shortMessages(30, "Older message");
    const newer: Seed[] = [{ content: `Newer message 1\n\n${LONG_TEXT}` }, ...shortMessages(49, "Newer message")];
    const { list, ids } = await openSeededChat(page, [...older, ...newer]);
    const firstNewer = ids[older.length]!;

    const olderPage = page.waitForResponse(
      (res) => res.url().includes(`/api/chat/sessions/${sessionId}/messages`) && res.url().includes("before_id="),
    );
    // The reader drags the scrollbar to the top: the button stays down until the
    // list has scrolled.
    await list.evaluate(async (el) => {
      el.dispatchEvent(new MouseEvent("mousedown", { bubbles: true }));
      el.scrollTop = 0;
      await new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)));
      window.dispatchEvent(new MouseEvent("mouseup"));
    });
    const before = await rowOffset(page, firstNewer);
    expect(before).not.toBeNull();

    await olderPage;
    // Rows are measured a little after they land; give it well past that.
    await page.waitForTimeout(1_500);

    const after = await rowOffset(page, firstNewer);
    expect(after, `the row was at ${before}px and is at ${after}px`).not.toBeNull();
    expect(Math.abs(after! - before!), `the row was at ${before}px and is at ${after}px`).toBeLessThanOrEqual(2);
  });

  test("a reader at the bottom keeps following when a message arrives", async ({ page }) => {
    test.setTimeout(120_000);
    const { list } = await openSeededChat(page, shortMessages(30, "Message"));
    const heightBefore = await list.evaluate((el) => el.scrollHeight);

    const res = await fetch(`${API_BASE}/api/chat/sessions/${sessionId}/messages`, {
      method: "POST",
      headers: {
        Authorization: `Bearer ${api.getToken()}`,
        "Content-Type": "application/json",
        "X-Workspace-Slug": slug,
      },
      body: JSON.stringify({ content: `Follow me\n\n${LONG_PARAGRAPH.repeat(6)}` }),
    });
    expect(res.status).toBe(201);

    await expect(list.getByText("Follow me")).toBeVisible({ timeout: 15_000 });
    await page.waitForTimeout(1_000);
    expect(await list.evaluate((el) => el.scrollHeight)).toBeGreaterThan(heightBefore);
    expect(await distanceFromBottom(list)).toBeLessThanOrEqual(2);
  });
});
