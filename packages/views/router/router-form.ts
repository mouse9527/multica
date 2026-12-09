// Added by the mouse9527/multica fork: Router page settings (M-105), and
// per-field batching across a Router's subscriptions (M-692).

import {
  ROUTER_BATCHING,
  routerSettingsDiff,
  ROUTER_EVENT_TYPES,
  type RouterScopeInput,
  type RouterSettingsInput,
  type RouterSubscription,
} from "@multica/core/router";

/** A scope chosen in the form but not created yet, with its display label. */
export interface PendingScope extends RouterScopeInput {
  label: string;
}

export const DEFAULT_ROUTER_SETTINGS: RouterSettingsInput = {
  event_types: [...ROUTER_EVENT_TYPES],
  debounce_seconds: ROUTER_BATCHING.defaultDebounceSeconds,
  max_wait_seconds: ROUTER_BATCHING.defaultMaxWaitSeconds,
  max_runs_per_hour: ROUTER_BATCHING.defaultMaxRunsPerHour,
};

export const BATCHING_KEYS = ["debounce_seconds", "max_wait_seconds", "max_runs_per_hour"] as const;
export type BatchingKey = (typeof BATCHING_KEYS)[number];

function subscriptionSettings(sub: RouterSubscription): RouterSettingsInput {
  return {
    event_types: sub.event_types.length ? [...sub.event_types] : [...ROUTER_EVENT_TYPES],
    debounce_seconds: sub.debounce_seconds,
    max_wait_seconds: sub.max_wait_seconds,
    max_runs_per_hour: sub.max_runs_per_hour,
  };
}

/** Batching fields the Router's subscriptions disagree on. */
function mixedBatching(subs: RouterSubscription[]): Set<BatchingKey> {
  return new Set(BATCHING_KEYS.filter((key) => subs.some((sub) => sub[key] !== subs[0]?.[key])));
}

/**
 * The form starts from the Router's subscriptions: event types from the
 * first one, and each batching field from the value they share. A field they
 * disagree on starts empty (NaN), and left empty each keeps its own value.
 */
export function settingsOf(subs: RouterSubscription[]): RouterSettingsInput {
  const first = subs[0];
  if (!first) return DEFAULT_ROUTER_SETTINGS;
  const settings = subscriptionSettings(first);
  for (const key of mixedBatching(subs)) settings[key] = Number.NaN;
  return settings;
}

/**
 * What Save writes to every subscription: only the fields the member changed
 * from `start`, the form's values when it opened. Comparing with `start`
 * rather than the live subscriptions keeps a value changed elsewhere while
 * the form is open from being written back over.
 */
export function settingsPatch(start: RouterSettingsInput, s: RouterSettingsInput): Partial<RouterSettingsInput> {
  const patch: Partial<RouterSettingsInput> = {};
  for (const key of BATCHING_KEYS) {
    if (!Number.isNaN(s[key]) && s[key] !== start[key]) patch[key] = s[key];
  }
  const sorted = (types: string[]) => [...types].sort().join();
  if (sorted(s.event_types) !== sorted(start.event_types)) patch.event_types = s.event_types;
  return patch;
}

/** Fields that opened empty because the subscriptions disagreed; left empty, they are kept. */
export function emptyAtStart(start: RouterSettingsInput): Set<BatchingKey> {
  return new Set(BATCHING_KEYS.filter((key) => Number.isNaN(start[key])));
}

/** Settings for a scope added from the settings page: the first scope's, with the form's changes. */
export function newScopeSettings(
  subs: RouterSubscription[],
  start: RouterSettingsInput,
  s: RouterSettingsInput,
): RouterSettingsInput {
  const first = subs[0];
  return first ? { ...subscriptionSettings(first), ...settingsPatch(start, s) } : s;
}

/** The server's batching limits (agentrouter.Batching.Validate). */
export function validBatching(s: RouterSettingsInput): boolean {
  const { minSeconds, maxSeconds, maxRunsPerHourLimit } = ROUTER_BATCHING;
  const inRange = (n: number, lo: number, hi: number) => Number.isInteger(n) && n >= lo && n <= hi;
  return (
    inRange(s.debounce_seconds, minSeconds, maxSeconds) &&
    inRange(s.max_wait_seconds, minSeconds, maxSeconds) &&
    s.max_wait_seconds >= s.debounce_seconds &&
    inRange(s.max_runs_per_hour, 1, maxRunsPerHourLimit)
  );
}

export function validSettings(s: RouterSettingsInput): boolean {
  return s.event_types.length > 0 && validBatching(s);
}

/**
 * Whether every subscription, as it is now, stays within the server's limits
 * once the form is saved: a new debounce, say, must not exceed any
 * subscription's max wait. Only a field that opened empty may be left empty.
 */
export function validBatchingFor(
  subs: RouterSubscription[],
  start: RouterSettingsInput,
  s: RouterSettingsInput,
): boolean {
  const keep = emptyAtStart(start);
  if (BATCHING_KEYS.some((key) => Number.isNaN(s[key]) && !keep.has(key))) return false;
  const patch = settingsPatch(start, s);
  return subs.every((sub) => validBatching({ ...subscriptionSettings(sub), ...patch }));
}

export function validSettingsFor(
  subs: RouterSubscription[],
  start: RouterSettingsInput,
  s: RouterSettingsInput,
): boolean {
  return s.event_types.length > 0 && validBatchingFor(subs, start, s);
}

/** Whether Save would change any subscription as it is now. */
export function settingsChanged(
  subs: RouterSubscription[],
  start: RouterSettingsInput,
  s: RouterSettingsInput,
): boolean {
  const patch = settingsPatch(start, s);
  return subs.some((sub) => Object.keys(routerSettingsDiff(sub, patch)).length > 0);
}
