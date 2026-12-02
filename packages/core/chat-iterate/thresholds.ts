// Added by the mouse9527/multica fork: workspace chat iteration thresholds (M-425).
//
// A workspace may set its own automatic-iteration thresholds in its settings,
// one for Super Agent chats and one for other chats. An unset key falls back
// to the server's threshold (its environment, else the code default). The
// server refuses values outside the range below.
//
// `PATCH /api/workspaces/:id` replaces the whole settings object, so a write
// must start from the workspace's current settings and change only its key.

/** Workspace settings keys of the thresholds, in estimated context tokens. */
export const CHAT_ITERATE_THRESHOLD_KEYS = {
  superAgent: "chat_iterate_super_agent_tokens",
  chat: "chat_iterate_chat_tokens",
} as const;

export type ChatIterateThresholdKind = keyof typeof CHAT_ITERATE_THRESHOLD_KEYS;

export const CHAT_ITERATE_THRESHOLD_MIN = 100_000;
export const CHAT_ITERATE_THRESHOLD_MAX = 800_000;

/** The server's code defaults, used while a workspace and the server's environment set none. */
export const CHAT_ITERATE_THRESHOLD_DEFAULTS: Record<ChatIterateThresholdKind, number> = {
  superAgent: 300_000,
  chat: 400_000,
};

/** Whether a value is one the server accepts for a threshold setting. */
export function isValidChatIterateThreshold(value: unknown): value is number {
  return (
    typeof value === "number" &&
    Number.isInteger(value) &&
    value >= CHAT_ITERATE_THRESHOLD_MIN &&
    value <= CHAT_ITERATE_THRESHOLD_MAX
  );
}

/**
 * A workspace's threshold setting, or null when it is unset. A stored value
 * the server would ignore (wrong type, out of range) also reads as unset.
 */
export function readChatIterateThreshold(
  settings: Record<string, unknown> | null | undefined,
  kind: ChatIterateThresholdKind,
): number | null {
  const value = settings?.[CHAT_ITERATE_THRESHOLD_KEYS[kind]];
  return isValidChatIterateThreshold(value) ? value : null;
}

/**
 * Parses what a member typed: digits with optional thousands separators or
 * spaces. Returns null for an empty field, NaN for anything else that is not
 * a whole number.
 */
export function parseChatIterateThresholdInput(text: string): number | null {
  const compact = text.replace(/[\s,_]/g, "");
  if (compact === "") return null;
  if (!/^\d+$/.test(compact)) return Number.NaN;
  return Number(compact);
}

/**
 * The settings to save: the workspace's current settings with one threshold
 * set, or removed when value is null. Every other key is kept.
 */
export function withChatIterateThreshold(
  settings: Record<string, unknown> | null | undefined,
  kind: ChatIterateThresholdKind,
  value: number | null,
): Record<string, unknown> {
  const key = CHAT_ITERATE_THRESHOLD_KEYS[kind];
  const next: Record<string, unknown> = { ...(settings ?? {}) };
  if (value === null) {
    delete next[key];
  } else {
    next[key] = value;
  }
  return next;
}
