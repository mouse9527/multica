// Evidence only (M-370), on a branch that is never merged: samples the chat
// list's working indicator on every animation frame in a real browser, for
// the case where the count changes right after the indicator mounts.
//
// The chat list is driven by rewritten responses (one Super Agent chat whose
// working count the test sets); nothing is written to the server beyond the
// usual E2E login. The case is reached as in the app: leave the chat page,
// the working count changes, come back. The list mounts with the cached count
// and the read on mount brings the new one.
//
// Env: M370_OUT (output dir), M370_EXPECT ("fixed" asserts; "report" only
// records), M370_RECORD=1 also writes screenshot frames for GIFs.
import { mkdirSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test, type Page } from "@playwright/test";
import { loginAsDefault } from "./helpers";

const OUT = process.env.M370_OUT ?? "m370-out";
const EXPECT = process.env.M370_EXPECT ?? "report";
const RECORD = process.env.M370_RECORD === "1";
const CHAT = "00000000-0000-4000-8000-000000000370";

type Agent = [string, string];
function issue(id: string, agents: Agent[]) {
  return {
    issue_id: id,
    identifier: `M-${id}`,
    title: `Issue ${id}`,
    status: "in_progress",
    runs: agents.map(([agentId, name], i) => ({
      task_id: `${id}-t${i}`,
      agent_id: agentId,
      agent_name: name,
      status: "running",
      started_at: "2026-12-03T00:00:00Z",
    })),
  };
}
// Two issues and two agents against one and one, as in the deployed report.
const WORKING: Record<number, unknown[]> = {
  1: [issue("i1", [["00000000-0000-4000-8000-0000000000a1", "Builder"]])],
  2: [
    issue("i1", [["00000000-0000-4000-8000-0000000000a1", "Builder"], ["00000000-0000-4000-8000-0000000000a2", "Reviewer"]]),
    issue("i2", [["00000000-0000-4000-8000-0000000000a1", "Builder"]]),
  ],
};

type Mock = { count: number; delayMs: number };

async function mockChatList(page: Page, mock: Mock) {
  await page.route(/\/api\/config(\?.*)?$/, async (route) => {
    const response = await route.fetch();
    const body = await response.json();
    body.feature_flags = { ...(body.feature_flags ?? {}), router_chat: true, router_chat_working: true };
    await route.fulfill({ response, json: body });
  });
  await page.route(/\/api\/chat\/sessions(\?.*)?$/, async (route) => {
    if (route.request().method() !== "GET") return route.continue();
    const archived = new URL(route.request().url()).searchParams.get("status") === "archived";
    const now = new Date().toISOString();
    await route.fulfill({
      json: archived
        ? []
        : [{ id: CHAT, agent_id: "", title: "Release notes for the chat list", status: "active", has_unread: false, created_at: now, updated_at: now }],
    });
  });
  await page.route(/\/api\/router\/chats(\?.*)?$/, (route) =>
    route.fulfill({
      json: {
        chats: [
          {
            chat_session_id: CHAT,
            paused_reasons: [],
            scopes: [
              {
                subscription_id: "sub-1",
                scope_type: "project",
                scope_id: "00000000-0000-4000-8000-0000000000b1",
                name: "multica",
                identifier: "",
                visible: true,
                paused_reason: null,
              },
            ],
          },
        ],
      },
    }),
  );
  await page.route(/\/api\/router\/chats\/scope-issues(\?.*)?$/, (route) => route.fulfill({ json: { issue_ids: [] } }));
  await page.route(/\/api\/router\/chats\/working(\?.*)?$/, async (route) => {
    const { count, delayMs } = mock;
    if (delayMs > 0) await new Promise((r) => setTimeout(r, delayMs));
    await route.fulfill({ json: { chats: [{ chat_session_id: CHAT, issues: WORKING[count] }] } });
  });
}

const tile = (page: Page, space: string) => page.locator(`[data-slot="app-rail"] a[data-space="${space}"]`);
const indicator = (page: Page) => page.locator("[data-router-working]");

type Frame = {
  t: number;
  count: string | null;
  box: number | null;
  content: number | null;
  inline: string | null;
  opacity: string | null;
  titleX: number | null;
};

async function startSampler(page: Page) {
  await page.evaluate(() => {
    const round = (n: number) => Math.round(n * 1000) / 1000;
    const state = { frames: [] as unknown[], stopped: false };
    (window as unknown as { __m370: typeof state }).__m370 = state;
    const t0 = performance.now();
    const tick = (now: number) => {
      if (state.stopped) return;
      const box = document.querySelector<HTMLElement>("[data-router-working-motion]");
      const content = box?.firstElementChild ?? null;
      const title = box?.parentElement?.querySelector(":scope > span.truncate") ?? null;
      state.frames.push({
        t: round(now - t0),
        count: box?.querySelector("[data-router-working]")?.getAttribute("data-router-working") ?? null,
        box: box ? round(box.getBoundingClientRect().width) : null,
        content: content ? round(content.getBoundingClientRect().width) : null,
        inline: box ? box.style.width : null,
        opacity: box ? getComputedStyle(box).opacity : null,
        titleX: title ? round(title.getBoundingClientRect().x) : null,
      });
      requestAnimationFrame(tick);
    };
    requestAnimationFrame(tick);
  });
}

async function stopSampler(page: Page): Promise<Frame[]> {
  return page.evaluate(() => {
    const state = (window as unknown as { __m370: { frames: Frame[]; stopped: boolean } }).__m370;
    state.stopped = true;
    return state.frames;
  });
}

/** Shows the chat page at `from`, leaves it, sets `to`, and comes back while `during` runs. */
async function comeBack(page: Page, mock: Mock, from: number, to: number, delayMs: number, during: { start: () => Promise<void>; stop: () => Promise<void> }) {
  // Start away from the chat page, so the visit below mounts the list.
  await tile(page, "work").click();
  await expect(page.locator("[data-router-working-motion]")).toHaveCount(0, { timeout: 15000 });
  mock.count = from;
  mock.delayMs = 0;
  await tile(page, "chat").click();
  await expect(indicator(page)).toHaveAttribute("data-router-working", String(from), { timeout: 15000 });
  await page.waitForTimeout(500);
  await tile(page, "work").click();
  await expect(page.locator("[data-router-working-motion]")).toHaveCount(0, { timeout: 15000 });
  await page.waitForTimeout(300);
  mock.count = to;
  mock.delayMs = delayMs;
  await during.start();
  await tile(page, "chat").click();
  await expect(indicator(page)).toHaveAttribute("data-router-working", String(to), { timeout: 15000 });
  await page.waitForTimeout(600);
  await during.stop();
}

type Pass = { label: string; reducedMotion: boolean; from: number; to: number; delayMs: number; frames: Frame[]; checks: Record<string, unknown> };

function present(frames: Frame[]) {
  return frames.filter((f) => f.box !== null);
}

/** Reduced motion: the box is as wide as its content on every frame, and never goes back to an earlier width. */
function checkReduced(frames: Frame[]) {
  const shown = present(frames);
  const mismatched = shown.filter((f) => Math.abs((f.box ?? 0) - (f.content ?? 0)) > 0.5);
  const final = shown.at(-1)?.box ?? null;
  const firstFinal = shown.findIndex((f) => final !== null && Math.abs((f.box ?? 0) - final) <= 0.5);
  const returned = firstFinal < 0 ? [] : shown.slice(firstFinal).filter((f) => Math.abs((f.box ?? 0) - (final ?? 0)) > 0.5);
  const widths = [...new Set(shown.map((f) => f.box))];
  return { ok: mismatched.length === 0 && returned.length === 0, widths, mismatched, returned, final };
}

/** Normal motion: widths and the title's x move one way only and stay within the start and end values. */
function checkNormal(frames: Frame[]) {
  const shown = present(frames);
  const widths = shown.map((f) => f.box ?? 0);
  const titles = shown.map((f) => f.titleX ?? 0);
  const oneWay = (values: number[]) => {
    if (values.length < 2) return { ok: true, reversals: 0, overshoot: false };
    const first = values[0]!;
    const last = values.at(-1)!;
    const lo = Math.min(first, last) - 0.5;
    const hi = Math.max(first, last) + 0.5;
    const overshoot = values.some((v) => v < lo || v > hi);
    const sign = Math.sign(last - first);
    let reversals = 0;
    for (let i = 1; i < values.length; i++) {
      const d = values[i]! - values[i - 1]!;
      if (Math.abs(d) > 0.5 && Math.sign(d) !== sign) reversals++;
    }
    return { ok: !overshoot && reversals === 0, reversals, overshoot, first, last };
  };
  const width = oneWay(widths);
  const title = oneWay(titles);
  const steps = new Set(widths).size;
  return { ok: width.ok && title.ok, width, title, distinctWidths: steps };
}

async function recordFrames(page: Page, name: string, clip: { x: number; y: number; width: number; height: number }) {
  const cdp = await page.context().newCDPSession(page);
  const shots: { t: number; data: string }[] = [];
  let done = false;
  const loop = (async () => {
    while (!done) {
      const started = Date.now();
      const { data } = await cdp.send("Page.captureScreenshot", {
        format: "jpeg",
        quality: 92,
        clip: { ...clip, scale: 2 },
        optimizeForSpeed: true,
      });
      shots.push({ t: started, data });
      const wait = 1000 / 35 - (Date.now() - started);
      if (wait > 0) await new Promise((r) => setTimeout(r, wait));
    }
  })();
  return {
    stop: async () => {
      done = true;
      await loop.catch(() => {});
      await cdp.detach().catch(() => {});
      const dir = join(OUT, `${name}.frames`);
      mkdirSync(dir, { recursive: true });
      const lines = ["ffconcat version 1.0"];
      shots.forEach((shot, i) => {
        const file = `${String(i).padStart(5, "0")}.jpg`;
        writeFileSync(join(dir, file), Buffer.from(shot.data, "base64"));
        const next = shots[i + 1]?.t ?? shot.t + 1000;
        lines.push(`file '${file}'`, `duration ${((next - shot.t) / 1000).toFixed(3)}`);
      });
      lines.push(`file '${String(shots.length - 1).padStart(5, "0")}.jpg'`);
      writeFileSync(join(dir, "frames.ffconcat"), `${lines.join("\n")}\n`);
      console.log(`[m370] ${name}: ${shots.length} screenshots`);
    },
  };
}

function summarize(pass: Pass) {
  const shown = present(pass.frames);
  const series = shown
    .map((f) => `${f.t}ms ${f.count}: box ${f.box} / content ${f.content} / inline ${f.inline || "-"} / op ${f.opacity} / title ${f.titleX}`)
    .filter((line, i, all) => i === 0 || line.replace(/^\S+ms /, "") !== all[i - 1]!.replace(/^\S+ms /, ""));
  console.log(`[m370] ${pass.label}: ${JSON.stringify(pass.checks.ok)}\n  ${series.join("\n  ")}`);
}

for (const reducedMotion of [true, false]) {
  test(`working indicator, count changing right after mount, ${reducedMotion ? "reduced" : "normal"} motion`, async ({ page }) => {
    test.setTimeout(240000);
    mkdirSync(OUT, { recursive: true });
    await page.setViewportSize({ width: 1440, height: 900 });
    await page.emulateMedia({ reducedMotion: reducedMotion ? "reduce" : "no-preference" });
    const mock: Mock = { count: 2, delayMs: 0 };
    await mockChatList(page, mock);
    await loginAsDefault(page);

    const passes: Pass[] = [];
    const variants = reducedMotion
      ? [
          ...[0, 0, 0, 20, 50].flatMap((delayMs) => [
            { from: 2, to: 1, delayMs },
            { from: 1, to: 2, delayMs },
          ]),
        ]
      : [
          { from: 2, to: 1, delayMs: 0 },
          { from: 1, to: 2, delayMs: 0 },
          { from: 2, to: 1, delayMs: 50 },
          { from: 1, to: 2, delayMs: 50 },
        ];
    for (const [i, v] of variants.entries()) {
      let frames: Frame[] = [];
      await comeBack(page, mock, v.from, v.to, v.delayMs, {
        start: () => startSampler(page),
        stop: async () => {
          frames = await stopSampler(page);
        },
      });
      const checks = reducedMotion ? checkReduced(frames) : checkNormal(frames);
      const pass: Pass = {
        label: `${reducedMotion ? "reduced" : "normal"} ${v.from}→${v.to} delay ${v.delayMs}ms #${i}`,
        reducedMotion,
        ...v,
        frames,
        checks,
      };
      summarize(pass);
      passes.push(pass);
    }

    if (RECORD) {
      // Separate passes: screenshots hold back animation frames, so these are
      // for looking at, not for the numbers above.
      mock.count = 2;
      await tile(page, "chat").click();
      await expect(indicator(page)).toBeVisible({ timeout: 15000 });
      const row = page.locator("[data-router-working-motion]").locator('xpath=ancestor::*[contains(@class, "group/row")][1]');
      const rect = await row.boundingBox();
      if (!rect) throw new Error("no row to record");
      const clip = { x: Math.floor(rect.x), y: Math.floor(rect.y), width: Math.ceil(rect.width), height: Math.ceil(rect.height) };
      for (const [from, to] of [[2, 1], [1, 2]] as const) {
        const name = `${reducedMotion ? "reduced" : "normal"}-${from}to${to}`;
        let recorder: Awaited<ReturnType<typeof recordFrames>> | null = null;
        await comeBack(page, mock, from, to, 0, {
          start: async () => {
            recorder = await recordFrames(page, name, clip);
          },
          stop: async () => {
            await recorder?.stop();
          },
        });
      }
    }

    writeFileSync(join(OUT, `${reducedMotion ? "reduced" : "normal"}.json`), `${JSON.stringify(passes, null, 1)}\n`);
    const failed = passes.filter((p) => !(p.checks as { ok: boolean }).ok).map((p) => p.label);
    console.log(`[m370] ${reducedMotion ? "reduced" : "normal"}: ${passes.length - failed.length}/${passes.length} passes clean${failed.length ? `; not clean: ${failed.join(", ")}` : ""}`);
    if (EXPECT === "fixed") expect(failed).toEqual([]);
  });
}
