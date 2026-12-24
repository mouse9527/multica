// Throwaway black-box acceptance check against the real API and web build. Not for merge.
import { createHash, randomBytes } from "node:crypto";
import { mkdirSync } from "node:fs";
import { expect, test } from "@playwright/test";
import pg from "pg";
import { TestApiClient } from "../fixtures";

const API = "http://localhost:8080";
const RUN = Date.now().toString(36);
const OUT = "m1096-verify";
const SECRETS = /SECRET-|at-(owner|member|ui)-|rt-(owner|member|ui)-|WORDS-OF-SERVER/;
const FIXED = "https://localhost:8443";
const OAUTH = "https://localhost:8444";

const failures: string[] = [];
function check(name: string, ok: boolean, detail: unknown = "") {
  console.log(`${ok ? "PASS" : "FAIL"} ${name}${detail === "" ? "" : ` :: ${JSON.stringify(detail).slice(0, 400)}`}`);
  if (!ok) failures.push(name);
}

const fake = async (path = "/", body?: unknown) =>
  (await fetch(`http://localhost:9999${path}`, body ? { method: "POST", body: JSON.stringify(body) } : {})).json() as Promise<
    { port: number; path: string; method: string; auth: string; team: string }[]
  >;

async function call(token: string | null, method: string, path: string, ws?: string, body?: unknown) {
  const started = Date.now();
  const res = await fetch(API + path, {
    method,
    headers: {
      "Content-Type": "application/json",
      ...(token ? { Authorization: `Bearer ${token}` } : {}),
      ...(ws ? { "X-Workspace-ID": ws } : {}),
    },
    body: body ? JSON.stringify(body) : undefined,
  });
  const text = await res.text();
  let json: any = null;
  try { json = JSON.parse(text); } catch { /* not JSON */ }
  return { status: res.status, text, json, ms: Date.now() - started, cache: res.headers.get("cache-control") };
}

async function person(label: string) {
  const client = new TestApiClient();
  const email = `verify-${label}-${RUN}@multica.ai`;
  await client.login(email, `Verify ${label}`);
  return { client, email, token: client.getToken()! };
}

async function world(prefix: string) {
  const db = new pg.Client(process.env.DATABASE_URL!);
  await db.connect();
  const one = async (sql: string, args: unknown[] = []) => (await db.query(sql, args)).rows[0];
  const people: Record<string, Awaited<ReturnType<typeof person>> & { id: string }> = {};
  for (const label of ["owner", "admin", "member", "other", "outsider"]) {
    const p = await person(`${prefix}-${label}`);
    people[label] = { ...p, id: (await one(`SELECT id FROM "user" WHERE email = $1`, [p.email])).id };
  }
  const ws = await people.owner.client.ensureWorkspace(`Verify ${prefix}`, `verify-${prefix}-${RUN}`);
  for (const [label, role] of [["admin", "admin"], ["member", "member"], ["other", "member"]]) {
    await db.query(`INSERT INTO member (workspace_id, user_id, role) VALUES ($1, $2, $3)`, [ws.id, people[label].id, role]);
  }
  for (const label of ["owner", "admin", "member", "other"]) await people[label].client.markUserOnboarded();
  const add = async (name: string, config: unknown) => {
    const res = await call(people.owner.token, "POST", `/api/workspaces/${ws.id}/mcp-servers`, ws.id, { name, config });
    if (res.status >= 300) throw new Error(`create ${name}: ${res.status} ${res.text}`);
    return res.json.id as string;
  };
  const runtime = (await one(
    `INSERT INTO agent_runtime (workspace_id, daemon_id, name, runtime_mode, provider, status, device_info, metadata, last_seen_at, owner_id)
     VALUES ($1, NULL, 'Example runtime', 'cloud', 'claude', 'online', '', '{}'::jsonb, now(), $2) RETURNING id`, [ws.id, people.owner.id])).id;
  const agent = async (name: string, ownerId: string, mcp: unknown) =>
    (await one(
      `INSERT INTO agent (workspace_id, name, description, runtime_mode, runtime_config, runtime_id, visibility, max_concurrent_tasks, owner_id, mcp_config)
       VALUES ($1, $2, '', 'cloud', '{}'::jsonb, $3, 'workspace', 1, $4, $5) RETURNING id`,
      [ws.id, name, runtime, ownerId, JSON.stringify(mcp)])).id as string;
  return { db, one, people, ws, add, agent, runtime };
}

test("api", async () => {
  test.setTimeout(420_000);
  const { db, one, people, ws, add, agent, runtime } = await world("api");
  const { owner, admin, member, other, outsider } = people;
  const bodies: string[] = [];
  const tools = async (token: string | null, id: string) => {
    const res = await call(token, "GET", `/api/workspaces/${ws.id}/mcp-servers/${id}/tools`, ws.id);
    bodies.push(res.text);
    return res;
  };
  const names = (res: { json: any }) => (res.json?.tools ?? []).map((t: any) => t.name);
  const problem = async (label: string, id: string, want: string, token = member.token) => {
    const res = await tools(token, id);
    check(label, res.status === 200 && res.json.problem === want && res.json.tools.length === 0, { status: res.status, body: res.json, ms: res.ms });
    return res;
  };

  const headers = { Authorization: "Bearer SECRET-bearer-7788", "X-Api-Key": "SECRET-apikey-9900", Cookie: "sid=SECRET-cookie-1122", "X-Team": "blue" };
  const paged = await add("paged", { type: "http", url: `${FIXED}/paged`, headers });
  const simple: Record<string, string> = {};
  for (const name of ["empty", "down", "hang", "s401", "s403", "redirect", "huge", "many", "exact", "endless"]) {
    simple[name] = await add(name, { type: "http", url: `${FIXED}/${name}`, headers });
  }

  // Listing and pagination.
  await fake("/reset");
  let res = await tools(member.token, paged);
  check("member lists all pages in order", res.status === 200 && !res.json.problem && names(res).join() === "p1,p2,p3,p4,p5" && !res.json.own_sign_in, res.json);
  check("answer is no-store", res.cache === "no-store", res.cache);
  let asked = await fake();
  check("only initialize, initialized and tools/list are sent", asked.map((a) => a.method).join() === "initialize,notifications/initialized,tools/list,tools/list,tools/list", asked.map((a) => a.method));
  check("configured headers are sent", asked.every((a) => a.auth === headers.Authorization && a.team === "blue"));
  res = await tools(member.token, simple.empty);
  check("server without tools", res.status === 200 && !res.json.problem && res.json.tools.length === 0, res.json);
  res = await tools(member.token, simple.exact);
  check("exactly 1000 tools are listed", names(res).length === 1000, res.json?.problem);

  // Failures.
  await problem("503 is unreachable", simple.down, "unreachable");
  await problem("401 is unauthorized", simple.s401, "unauthorized");
  await problem("403 is unauthorized", simple.s403, "unauthorized");
  await fake("/reset");
  await problem("redirect is refused", simple.redirect, "unreachable");
  asked = await fake();
  check("redirect target is not requested", !asked.some((a) => a.path === "/redirect-target"), asked.map((a) => a.path));
  await problem("response over 4MB", simple.huge, "too_large");
  await problem("1001 tools", simple.many, "too_large");
  await problem("endless pages", simple.endless, "bad_response");
  res = await problem("hanging server is unreachable", simple.hang, "unreachable");
  check("real 30s budget", res.ms > 25_000 && res.ms < 36_000, res.ms);
  const leak = await add("leak", { type: "http", url: `${FIXED}/leak`, headers });
  await problem("JSON-RPC error is not passed on", leak, "bad_response");
  const closed = await add("closed", { type: "http", url: `https://nonexistent.invalid/mcp` });
  await problem("unresolvable host is unreachable", closed, "unreachable");

  // Entries that cannot be asked.
  await fake("/reset");
  for (const [name, config, want] of [
    ["stdio", { command: "npx", args: ["-y", "example"] }, "local_server"],
    ["sse", { type: "sse", url: `${FIXED}/paged` }, "unsupported_transport"],
    ["plainhttp", { type: "http", url: "http://mcp.example.com/mcp" }, "address_not_allowed"],
    ["query", { type: "http", url: "https://mcp.example.com/mcp?key=1" }, "address_not_allowed"],
    ["private", { type: "http", url: "https://10.0.0.8/mcp" }, "address_not_allowed"],
    ["fixedonoauthorigin", { type: "http", url: `${OAUTH}/paged`, headers }, "address_not_allowed"],
  ] as const) {
    await problem(`${name} -> ${want}`, await add(name, config), want);
  }
  check("refused entries send nothing", (await fake()).length === 0, await fake());

  // Repeated credentials.
  const echo = async (name: string, url: string, hdr: Record<string, string>) => tools(member.token, await add(name, { type: "http", url, headers: hdr }));
  for (const [name, hdr] of [
    ["echobearer", headers],
    ["echobasic", { Authorization: `Basic ${Buffer.from("SECRET-user:SECRET-pass-33").toString("base64")}` }],
  ] as const) {
    res = await echo(name, `${FIXED}/echo`, hdr);
    const last = res.json.tools.at(-1);
    check(`${name}: no credential in the answer`, !SECRETS.test(res.text) && !res.text.includes("U0VDUkVU"), res.json);
    check(`${name}: hidden entries are marked and still counted`, res.json.tools.slice(0, -2).every((t: any) => t.description_withheld && t.description === "") && res.json.tools.at(-2).name_withheld === true && res.json.tools.length > 3, res.json);
    check(`${name}: ordinary tool mentioning the host is kept`, last.name === "list_teams" && last.description === "Lists teams on localhost.", last);
  }
  res = await echo("longkey", `${FIXED}/k/abcdefghijklmnopqrstuvwx/mcp`, {});
  check("16+ char path key is hidden", !res.text.includes("abcdefghijklmnopqrstuvwx"), res.json);
  res = await echo("shortkey", `${FIXED}/k/8f3a2c1d/mcp`, {});
  console.log(`INFO short (8 char) path key shown to a member: ${res.text.includes("8f3a2c1d")}`);

  // Who may ask.
  for (const [label, token, want] of [["anonymous", null, [401]], ["bad token", "nope", [401]], ["outsider", outsider.token, [403, 404]]] as const) {
    res = await tools(token, paged);
    check(`${label} is refused on the workspace route`, (want as readonly number[]).includes(res.status), res.status);
  }
  const pat = await call(member.token, "POST", "/api/tokens", ws.id, { name: "verify", expires_in_days: 1 });
  res = await tools(pat.json.token, paged);
  console.log(`INFO member's personal access token on the workspace route: ${res.status}`);
  const agentId = await agent("Assistant", member.id, {
    mcpServers: {
      hdr: { type: "http", url: `${FIXED}/paged`, headers },
      gw: { type: "http", url: `${OAUTH}/mcp`, auth: { type: "oauth" } },
      local: { command: "npx" },
    },
  });
  const task = (await one(`INSERT INTO agent_task_queue (agent_id, runtime_id, status, priority) VALUES ($1, $2, 'running', 0) RETURNING id`, [agentId, runtime])).id;
  const mat = `mat_${randomBytes(20).toString("hex")}`;
  await db.query(
    `INSERT INTO task_token (token_hash, task_id, agent_id, workspace_id, user_id, expires_at) VALUES ($1, $2, $3, $4, $5, now() + interval '1 hour')`,
    [createHash("sha256").update(mat).digest("hex"), task, agentId, ws.id, owner.id]);
  check("the task token itself works", (await call(mat, "GET", `/api/workspaces/${ws.id}/mcp-servers`, ws.id)).status === 200);
  res = await tools(mat, paged);
  check("agent task token is refused on the workspace route", res.status === 403, res.status);

  const own = async (token: string | null, name: string) => {
    const r = await call(token, "GET", `/api/agents/${agentId}/mcp-tools?name=${name}`, ws.id);
    bodies.push(r.text);
    return r;
  };
  for (const [label, token, want] of [["anonymous", null, [401]], ["outsider", outsider.token, [403, 404]], ["another member", other.token, [403]], ["task token", mat, [403]]] as const) {
    res = await own(token, "hdr");
    check(`${label} is refused on the agent route`, (want as readonly number[]).includes(res.status), res.status);
  }
  for (const [label, token] of [["agent owner", member.token], ["workspace owner", owner.token], ["workspace admin", admin.token]]) {
    res = await own(token, "hdr");
    check(`${label} lists the agent's header entry`, res.status === 200 && names(res).length === 5, res.json);
  }
  res = await own(member.token, "local");
  check("agent stdio entry says local_server", res.json.problem === "local_server", res.json);
  res = await own(member.token, "nothing");
  check("unknown agent entry is 404", res.status === 404, res.status);

  // OAuth: each person only with their own sign-in.
  const gateway = await add("gateway", { type: "http", url: `${OAUTH}/mcp`, auth: { type: "oauth" } });
  const connect = async (token: string, path: string, code: string) => {
    const start = await call(token, "POST", path, ws.id, {});
    const state = new URL(start.json.authorization_url).searchParams.get("state");
    const done = await call(token, "POST", "/api/mcp-oauth/complete", ws.id, { state, code });
    check(`sign-in as ${code} completes`, done.status === 200, { start: start.status, done: done.status, body: done.text });
  };
  const wsConnect = `/api/workspaces/${ws.id}/mcp-oauth/${gateway}/connect`;
  await connect(owner.token, wsConnect, "owner");
  await fake("/reset");
  await problem("member cannot use the owner's sign-in", gateway, "not_connected", member.token);
  await problem("admin cannot use the owner's sign-in", gateway, "not_connected", admin.token);
  check("nothing is sent for someone not signed in", (await fake()).length === 0, await fake());
  res = await tools(owner.token, gateway);
  check("owner lists with own sign-in", res.json.own_sign_in === true && names(res).join() === "signed_in_as_owner", res.json);
  await connect(member.token, wsConnect, "member");
  await fake("/reset");
  res = await tools(member.token, gateway);
  check("member lists with own sign-in", res.json.own_sign_in === true && names(res).join() === "signed_in_as_member", res.json);
  asked = await fake();
  check("only the member's token is sent", asked.length > 0 && asked.every((a) => a.auth.startsWith("Bearer at-member-")), asked.map((a) => a.auth.slice(0, 16)));

  const ref = `workspace:${gateway}`;
  const row = async () => (await db.query(`SELECT to_jsonb(c)::text AS r, c.status, c.server_ref FROM mcp_oauth_connection c WHERE c.user_id = $1 AND c.server_ref LIKE $2`, [member.id, `%${gateway}%`])).rows[0];
  console.log(`INFO connection ref for ${ref}: ${(await row())?.server_ref}`);
  let before = (await row()).r;
  await fake("/state", { rejected: ["member"] });
  await problem("refused token is reported", gateway, "sign_in_refused");
  check("a refused token leaves the connection row unchanged", (await row()).r === before);
  await fake("/state", { rejected: [] });

  const expire = () => db.query(`UPDATE mcp_oauth_connection SET expires_at = now() - interval '1 minute' WHERE user_id = $1 AND server_ref LIKE $2`, [member.id, `%${gateway}%`]);
  await expire();
  before = (await row()).r;
  res = await tools(member.token, gateway);
  check("expired token is refreshed and the list read", !res.json.problem && names(res).join() === "signed_in_as_member", res.json);
  check("the refreshed connection is saved and connected", (await row()).r !== before && (await row()).status === "connected", (await row()).status);
  await expire();
  await fake("/state", { refresh: "invalid_grant" });
  await problem("lost sign-in asks to reconnect", gateway, "needs_reconnect");
  check("invalid_grant marks the connection", (await row()).status === "needs_reconnect", (await row()).status);
  await fake("/state", { refresh: "ok" });
  res = await tools(owner.token, gateway);
  check("the other person's connection is not affected", names(res).join() === "signed_in_as_owner", res.json);

  // Existing sign-in management and editing.
  let done = await call(owner.token, "DELETE", `/api/workspaces/${ws.id}/mcp-oauth/${gateway}/connection`, ws.id);
  check("disconnect still works", done.status === 204, done.status);
  await problem("after disconnect", gateway, "not_connected", owner.token);
  done = await call(owner.token, "PUT", `/api/workspaces/${ws.id}/mcp-servers/${paged}`, ws.id, { name: "paged2", config: { type: "http", url: `${FIXED}/empty` } });
  res = await tools(member.token, paged);
  check("rename and edit still work, and the list follows", done.status === 200 && !res.json.problem && res.json.tools.length === 0, { done: done.status, list: res.json });
  done = await call(owner.token, "DELETE", `/api/workspaces/${ws.id}/mcp-servers/${paged}`, ws.id);
  res = await tools(member.token, paged);
  check("delete still works, then 404", done.status < 300 && res.status === 404, { done: done.status, after: res.status });

  // The agent's own OAuth entry.
  res = await own(member.token, "gw");
  check("agent owner not signed in yet", res.json.problem === "not_connected", res.json);
  await connect(member.token, `/api/agents/${agentId}/mcp-oauth/gw/connect`, "member");
  res = await own(member.token, "gw");
  check("agent owner lists own OAuth entry", res.json.own_sign_in === true && names(res).join() === "signed_in_as_member", res.json);
  await fake("/reset");
  for (const [label, token] of [["workspace owner", owner.token], ["workspace admin", admin.token]]) {
    res = await own(token, "gw");
    check(`${label} cannot use the agent owner's sign-in`, res.json.problem === "owner_only" && res.json.tools.length === 0, res.json);
  }
  check("nothing is sent for them", (await fake()).length === 0);

  await db.query(`UPDATE workspace SET settings = COALESCE(settings, '{}'::jsonb) || '{"always_redact_env": true}'::jsonb WHERE id = $1`, [ws.id]);
  await fake("/reset");
  for (const [label, token] of [["agent owner", member.token], ["workspace owner", owner.token]]) {
    res = await own(token, "hdr");
    check(`hidden MCP configuration refuses the ${label}`, res.status === 403, res.status);
  }
  check("hidden configuration sends nothing", (await fake()).length === 0);

  const leaked = bodies.filter((b) => SECRETS.test(b));
  check(`no credential or server words in ${bodies.length} answers`, leaked.length === 0, leaked.slice(0, 2));
  await db.end();
  expect(failures).toEqual([]);
});

test.describe("web", () => {
  test.use({ locale: "en-US", ignoreHTTPSErrors: true, viewport: { width: 1280, height: 900 } });
  test("web", async ({ page, browser }) => {
    test.setTimeout(300_000);
    failures.length = 0;
    mkdirSync(OUT, { recursive: true });
    const { db, people, ws, add, agent } = await world("web");
    const { owner, admin } = people;
    const paged = await add("paged", { type: "http", url: `${FIXED}/paged` });
    await add("echo", { type: "http", url: `${FIXED}/echo`, headers: { Authorization: "Bearer SECRET-bearer-7788" } });
    await add("gateway", { type: "http", url: `${OAUTH}/mcp`, auth: { type: "oauth" } });
    await add("local-files", { command: "npx", args: ["-y", "example-files"] });
    await add("reports", { type: "http", url: `${FIXED}/down` });
    const agentId = await agent("Assistant", owner.id, {
      mcpServers: { notes: { type: "http", url: `${FIXED}/paged` }, own: { type: "http", url: `${OAUTH}/mcp`, auth: { type: "oauth" } } },
    });
    await db.query(`INSERT INTO agent_mcp_server (agent_id, server_id) VALUES ($1, $2)`, [agentId, paged]);

    await page.addInitScript((token) => localStorage.setItem("multica_token", token), owner.token);
    const requests: string[] = [];
    const dialogs: string[] = [];
    page.on("request", (r) => { if (/\/tools$|\/mcp-tools\?/.test(r.url())) requests.push(r.url()); });
    page.on("dialog", (d) => { dialogs.push(d.message()); void d.dismiss(); });
    const view = (name: string) => page.getByRole("button", { name: `View tools: ${name}`, exact: true });
    const row = (name: string) => page.locator("li").filter({ has: view(name) }).last();
    const sees = async (label: string, locator: ReturnType<typeof page.getByText>) =>
      check(label, await locator.first().waitFor({ timeout: 40_000 }).then(() => true, () => false));
    const shot = async (name: string) => { await page.waitForTimeout(700); await page.screenshot({ path: `${OUT}/${name}.png`, fullPage: true }); };

    await fake("/reset");
    await page.goto(`/${ws.slug}/settings?tab=mcp`);
    await view("paged").waitFor({ timeout: 40_000 });
    await page.waitForTimeout(4000);
    check("opening settings reads no tool list", requests.length === 0 && (await fake()).filter((a) => a.method === "tools/list").length === 0, requests);

    await view("paged").click();
    await sees("list shows the count", row("paged").getByText("5 tools"));
    check("one request for the opened list", requests.length === 1, requests);
    await sees("markup in a description is plain text", row("paged").getByText("<img src=x onerror=alert(1)><b>bold</b>", { exact: false }));
    check("no element or dialog came from tool text", (await row("paged").locator("ul img, ul b, ul a").count()) === 0 && dialogs.length === 0, dialogs);
    await row("paged").getByRole("button", { name: "Refresh" }).click();
    await page.waitForTimeout(2000);
    check("Refresh reads again", requests.length === 2, requests.length);
    await view("paged").click();
    await page.waitForTimeout(800);
    await view("paged").click();
    await page.waitForTimeout(1500);
    check("reopening uses the kept list", requests.length === 2, requests.length);
    await shot("1-settings-list");

    await view("echo").click();
    await sees("hidden description is explained", row("echo").getByText("Description hidden: it contains a connection credential"));
    await sees("hidden name is explained", row("echo").getByText("Name hidden: it contains a connection credential"));
    check("secret is not in the page", !(await page.content()).includes("SECRET-bearer"));
    await view("local-files").click();
    await sees("stdio reason", row("local-files").getByText("started on the runtime's machine", { exact: false }));
    await view("reports").click();
    await sees("unreachable reason", row("reports").getByText("could not be reached", { exact: false }));
    await view("gateway").click();
    await sees("not signed in reason", row("gateway").getByText("you have not connected this server yet", { exact: false }));
    await shot("2-settings-reasons");

    await page.getByRole("button", { name: "Connect gateway" }).click();
    await page.locator("#approve").click();
    await page.waitForURL("**/settings**", { timeout: 40_000 });
    await view("gateway").click({ timeout: 40_000 });
    await sees("connecting in the page still works, then lists", row("gateway").getByText("Read with your own sign-in", { exact: false }));
    await shot("3-settings-oauth");

    await page.setViewportSize({ width: 390, height: 844 });
    await view("paged").click();
    await sees("phone: list opens", row("paged").getByText("5 tools"));
    const overflow = () => page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
    check("phone: no sideways scroll on settings", (await overflow()) <= 0, await overflow());
    await shot("4-settings-phone");
    await page.setViewportSize({ width: 1280, height: 900 });

    // Existing actions on the same rows.
    await page.getByRole("button", { name: "Edit configuration local-files" }).click();
    await sees("edit configuration still opens", page.getByRole("dialog"));
    await page.keyboard.press("Escape");
    await page.getByRole("dialog").waitFor({ state: "detached" });
    await page.getByRole("button", { name: "Rename server reports" }).click();
    await page.getByRole("textbox", { name: "Rename server" }).fill("reports2");
    await page.getByRole("button", { name: "Save name" }).click();
    await sees("rename still works", view("reports2"));
    await page.getByRole("button", { name: "Remove server reports2" }).click();
    await page.getByRole("button", { name: "Remove", exact: true }).click();
    await view("reports2").waitFor({ state: "detached", timeout: 20_000 }).then(() => check("delete still works", true), () => check("delete still works", false));

    requests.length = 0;
    await page.goto(`/${ws.slug}/agents/${agentId}?view=mcp_config`);
    await view("notes").waitFor({ timeout: 40_000 });
    await page.waitForTimeout(3000);
    check("opening the agent tab reads no tool list", requests.length === 0, requests);
    await view("notes").click();
    await sees("agent entry lists", row("notes").getByText("5 tools"));
    await view("paged").click();
    await sees("bound workspace entry lists on the agent tab", row("paged").getByText("5 tools"));
    await view("own").click();
    await sees("agent OAuth entry: owner not signed in", row("own").getByText("you have not connected this server yet", { exact: false }));
    await shot("5-agent-tab");
    await page.setViewportSize({ width: 390, height: 844 });
    check("phone: no sideways scroll on the agent tab", (await overflow()) <= 0, await overflow());
    await shot("6-agent-tab-phone");

    const context = await browser.newContext({ locale: "en-US", viewport: { width: 1280, height: 900 } });
    const second = await context.newPage();
    await second.addInitScript((token) => localStorage.setItem("multica_token", token), admin.token);
    await second.goto(`http://localhost:3000/${ws.slug}/agents/${agentId}?view=mcp_config`);
    await second.getByRole("button", { name: "View tools: own", exact: true }).click({ timeout: 40_000 });
    check("admin is told only the owner can see an agent's OAuth entry",
      await second.getByText("Only the agent's owner can sign in", { exact: false }).waitFor({ timeout: 30_000 }).then(() => true, () => false));
    await context.close();
    await db.end();
    expect(failures).toEqual([]);
  });
});
