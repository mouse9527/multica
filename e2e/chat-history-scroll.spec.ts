/**
 * E2E (mouse9527/multica fork, M-360): reading history in a chat keeps the
 * reader where they are.
 *
 * Real Virtuoso in a real browser, which the jsdom suites cannot give. Both
 * cases come down to row height estimates: rows that have not been measured
 * yet are estimated, and a wrong estimate moves the content when the row is
 * finally measured.
 */
import "./env";
import { test, expect, type Locator, type Page } from "@playwright/test";
import pg from "pg";
import { createTestApi, loginAsDefault } from "./helpers";
import type { TestApiClient } from "./fixtures";

const DATABASE_URL =
  process.env.DATABASE_URL ?? "postgres://multica:multica@localhost:5432/multica?sslmode=disable";

const LONG_PARAGRAPH = "A long paragraph that wraps across several lines of the chat column. ";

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

test.describe("Chat history scrolling", () => {
  let api: TestApiClient;
  let pgClient: pg.Client;
  let sessionId: string | null = null;
  let agentId: string | null = null;
  let runtimeId: string | null = null;

  test.beforeEach(async () => {
    api = await createTestApi();
    pgClient = new pg.Client(DATABASE_URL);
    await pgClient.connect();
  });

  test.afterEach(async () => {
    try {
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
   * Seeds a chat whose messages, oldest first, have the given contents
   * (alternating user and assistant), opens it, and waits until the list has
   * landed at the newest message. Returns the scroller and the message ids.
   */
  async function openSeededChat(page: Page, contents: string[]) {
    await page.setViewportSize({ width: 1280, height: 800 });
    const slug = await loginAsDefault(page);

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
      `INSERT INTO chat_message (chat_session_id, role, content, created_at)
       SELECT $1,
              CASE WHEN c.n % 2 = 0 THEN 'user' ELSE 'assistant' END,
              c.content,
              now() - ((100000 - c.n) * interval '1 second')
       FROM unnest($2::text[]) WITH ORDINALITY AS c(content, n)
       RETURNING id::text, created_at`,
      [sessionId, contents],
    );
    expect(inserted.rows).toHaveLength(contents.length);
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
    return { list, ids };
  }

  test("scrolling up from a long newest message never drops the reader back to the bottom", async ({ page }) => {
    test.setTimeout(120_000);
    // The newest message is several screens tall and every older one is a
    // line. It is the first row the list measures, so an estimate taken from
    // it makes every older row look thousands of pixels tall; measuring one
    // then shrinks the list by more than the reader is from the bottom.
    const older = Array.from({ length: 40 }, (_, i) => `Older message ${i + 1}`);
    const newest = Array.from({ length: 60 }, (_, i) => `Paragraph ${i + 1}. ${LONG_PARAGRAPH.repeat(3)}`).join("\n\n");
    const { list } = await openSeededChat(page, [...older, newest]);

    const box = (await list.boundingBox())!;
    await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
    let farthest = await distanceFromBottom(list);
    const scrollHeight = () => list.evaluate((el) => el.scrollHeight);
    // Wheel up until well past the long message, into the short ones.
    for (let step = 0; step < 60; step++) {
      await page.mouse.wheel(0, -300);
      await page.waitForTimeout(80);
      const distance = await distanceFromBottom(list);
      // The reader only moves away from the bottom. A row measured a few
      // pixels off its estimate may nudge the distance; being pulled back is
      // a drop of thousands, all the way to the bottom.
      expect(distance, `step ${step}: ${distance}px from the bottom, was ${farthest}px`).toBeGreaterThanOrEqual(farthest - 300);
      farthest = Math.max(farthest, distance);
      if (distance >= (await scrollHeight()) - box.height * 2) break;
    }
    expect(farthest).toBeGreaterThan(box.height * 4);
  });

  test("the row being read stays put when an older page loaded at the top settles", async ({ page }) => {
    test.setTimeout(120_000);
    // Older messages are one line; the newest page's are long, so the older
    // rows are estimated far taller than they measure.
    const older = Array.from({ length: 30 }, (_, i) => `Older message ${i + 1}`);
    const newer = Array.from({ length: 50 }, (_, i) => `Newer message ${i + 1}\n\n${LONG_PARAGRAPH.repeat(12)}`);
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
    expect(after).not.toBeNull();
    expect(Math.abs(after! - before!)).toBeLessThanOrEqual(2);
  });
});
