"use client";

import {
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
} from "react";
import { Globe2, Loader2, Plus, SquareTerminal, Trash2 } from "@multica/ui/icons";
import { Button } from "@multica/ui/components/ui/button";
import { IconButton } from "@multica/ui/components/common/icon-button";
import { cn } from "@multica/ui/lib/utils";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@multica/ui/components/ui/dialog";
import {
  Field,
  FieldDescription,
  FieldError,
  FieldGroup,
  FieldLabel,
} from "@multica/ui/components/ui/field";
import { Input } from "@multica/ui/components/ui/input";
import {
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
} from "@multica/ui/components/ui/tabs";
import { Textarea } from "@multica/ui/components/ui/textarea";
import { useT } from "../../../i18n";
import type { ManagedMcpServer } from "./mcp-config-model";
import { isRecord, mcpTransport } from "./mcp-config-model";
import {
  McpOAuthAuthPicker,
  McpOAuthSavedEntryNote,
  emptyOAuthForm,
  oauthAuthFromForm,
  oauthClientSecretChange,
  oauthFormAuthFromConfig,
  oauthFormError,
  oauthIdleLimitChange,
  type McpFormAuth,
  type McpOAuthFormValue,
} from "../../../mcp-oauth/mcp-oauth-auth";
import type { McpOAuthIdleLimitControls } from "../../../mcp-oauth/mcp-oauth-idle-limit";

type EditorMode = "form" | "json";
type FormTransport = "stdio" | "http";
type KeyValue = { key: string; value: string };
type McpFormState = {
  transport: FormTransport;
  command: string;
  args: string[];
  env: KeyValue[];
  url: string;
  headers: KeyValue[];
  // mouse9527/multica fork (M-269, M-295): how an HTTP entry authenticates.
  // Only read and written when OAuth is available; otherwise `auth` stays in
  // `extras` untouched, as upstream.
  auth: McpFormAuth;
  oauth: McpOAuthFormValue;
  extras: Record<string, unknown>;
  shape: McpFormShape;
};

/**
 * mouse9527/multica fork (M-535): how a saved entry spells the fields the form
 * edits, so saving writes them back the same way instead of in the form's own
 * spelling. A new entry has no saved spelling and gets the form's.
 */
type McpFormShape = {
  /** The saved `type`; null when the entry had none, undefined for a new entry. */
  type: string | null | undefined;
  /** The transport the saved entry was on; its spelling applies only to it. */
  transport: FormTransport | undefined;
  envKey: "env" | "environment";
  /** The saved `command` was an argv array with no separate `args`. */
  commandArray: boolean;
  /** Keys the saved entry carried, kept even when emptied in the form. */
  present: { args: boolean; env: boolean; headers: boolean };
};

const newEntryShape = (): McpFormShape => ({
  type: undefined,
  transport: undefined,
  envKey: "env",
  commandArray: false,
  present: { args: false, env: false, headers: false },
});

const STDIO_TYPES = new Set(["local", "stdio"]);
const HTTP_TYPES = new Set(["remote", "http", "streamable-http"]);

const emptyForm = (): McpFormState => ({
  transport: "stdio",
  command: "",
  args: [],
  env: [],
  url: "",
  headers: [],
  auth: "none",
  oauth: emptyOAuthForm(),
  extras: {},
  shape: newEntryShape(),
});

function pairsFromRecord(value: unknown): KeyValue[] {
  if (!isRecord(value)) return [];
  return Object.entries(value).flatMap(([key, item]) =>
    typeof item === "string" ? [{ key, value: item }] : [],
  );
}

function formFromConfig(config: Record<string, unknown>, oauthAvailable = false): McpFormState {
  const extras = { ...config };
  for (const key of [
    "type",
    "command",
    "args",
    "env",
    "environment",
    "url",
    "headers",
  ]) {
    delete extras[key];
  }

  const transport = mcpTransport(config) === "stdio" ? "stdio" : "http";
  let command = "";
  let args: string[] = [];
  if (typeof config.command === "string") command = config.command;
  else if (Array.isArray(config.command)) {
    const tokens = config.command.filter(
      (value): value is string => typeof value === "string",
    );
    command = tokens[0] ?? "";
    args = tokens.slice(1);
  }
  if (Array.isArray(config.args)) {
    args = config.args.filter(
      (value): value is string => typeof value === "string",
    );
  }

  const headers = pairsFromRecord(config.headers);
  const oauth = oauthAvailable ? oauthFormAuthFromConfig(config) : null;
  if (oauth) delete extras.auth;
  const envKey =
    config.env === undefined && config.environment !== undefined ? "environment" : "env";
  return {
    transport,
    command,
    args,
    env: pairsFromRecord(config[envKey]),
    url: typeof config.url === "string" ? config.url : "",
    headers,
    auth: oauth ? "oauth" : headers.length > 0 ? "headers" : "none",
    oauth: oauth ?? emptyOAuthForm(),
    extras,
    shape: {
      type: typeof config.type === "string" ? config.type : null,
      transport,
      envKey,
      commandArray: Array.isArray(config.command) && config.args === undefined,
      present: {
        args: config.args !== undefined,
        env: config[envKey] !== undefined,
        headers: config.headers !== undefined,
      },
    },
  };
}

function recordFromPairs(pairs: KeyValue[], keepEmpty = false): Record<string, string> | undefined {
  const entries = pairs
    .map(({ key, value }) => [key.trim(), value] as const)
    .filter(([key]) => key !== "");
  return entries.length > 0 || keepEmpty ? Object.fromEntries(entries) : undefined;
}

/** JSON equality that ignores object key order. */
function sameJson(a: unknown, b: unknown): boolean {
  if (Array.isArray(a) || Array.isArray(b)) {
    return (
      Array.isArray(a) &&
      Array.isArray(b) &&
      a.length === b.length &&
      a.every((item, index) => sameJson(item, b[index]))
    );
  }
  if (isRecord(a) || isRecord(b)) {
    if (!isRecord(a) || !isRecord(b)) return false;
    const keys = Object.keys(a);
    return (
      keys.length === Object.keys(b).length &&
      keys.every((key) => Object.prototype.hasOwnProperty.call(b, key) && sameJson(a[key], b[key]))
    );
  }
  return a === b;
}

/**
 * mouse9527/multica fork (M-535): whether saving the entry from the form,
 * untouched, writes back exactly what was saved. Anything the form would drop
 * or respell — fields of the other transport, non-string values, both env
 * spellings, OAuth settings it does not show — fails this, and the entry opens
 * in the JSON editor, which saves it as written.
 */
function formRoundTrips(config: Record<string, unknown>, oauthAvailable: boolean): boolean {
  return sameJson(configFromForm(formFromConfig(config, oauthAvailable), oauthAvailable), config);
}

/**
 * The guided form can only express two transports, and saving from it REWRITES
 * the entry (`configFromForm` emits `type: "http"` for anything non-stdio). An
 * entry on any other transport — `sse` today, whatever a newer backend reports
 * tomorrow — must therefore never be routed through the form, or editing it
 * would silently change its protocol and can break the server outright.
 * Those entries take the JSON path, which round-trips whatever is typed.
 *
 * This one classifies a NON-secret summary transport, which the server emits
 * from a closed set (stdio / http / sse / unknown).
 */
function formCanExpressTransport(transport: string): boolean {
  return transport === "stdio" || transport === "http";
}

/** The `type` values `configFromForm` can write back without changing them. */
const FORM_EXPRESSIBLE_TYPES = new Set([
  "local",
  "stdio",
  "remote",
  "http",
  "streamable-http",
]);

/**
 * Whether the form can round-trip a SAVED entry.
 *
 * Deliberately does not reuse `mcpTransport`: that is a lossy DISPLAY
 * classifier — it reports "http" for any entry carrying a `url`, whatever its
 * `type` — so `{"type":"websocket","url":"wss://…"}` would look form-editable
 * and be rewritten to `type: "http"` on save. Safety decisions need the
 * explicit value, not the display bucket.
 */
function formCanExpressConfig(config: Record<string, unknown>): boolean {
  const type =
    typeof config.type === "string" ? config.type.trim().toLowerCase() : "";
  if (type !== "") return FORM_EXPRESSIBLE_TYPES.has(type);
  // No explicit type: the form infers stdio from `command` and http from
  // `url`, and writes that same shape back. With neither there is nothing for
  // it to express, so leave the entry to the JSON editor.
  return config.command !== undefined || config.url !== undefined;
}

function configFromForm(form: McpFormState, oauthAvailable = false): Record<string, unknown> {
  const config = { ...form.extras };
  // mouse9527/multica fork (M-535): a saved entry keeps its own spelling.
  const { shape } = form;
  const sameTransport = shape.transport === form.transport;
  const savedType = shape.type?.trim().toLowerCase() ?? "";
  if (form.transport === "stdio") {
    if (shape.type && STDIO_TYPES.has(savedType)) config.type = shape.type;
    const command = form.command.trim();
    if (shape.commandArray && sameTransport) {
      config.command = [command, ...form.args];
    } else {
      config.command = command;
      if (form.args.length > 0 || (shape.present.args && sameTransport)) config.args = form.args;
    }
    const env = recordFromPairs(form.env, shape.present.env && sameTransport);
    if (env) config[shape.envKey] = env;
  } else {
    if (shape.type && HTTP_TYPES.has(savedType)) config.type = shape.type;
    else if (!(shape.type === null && sameTransport)) config.type = "http";
    config.url = form.url.trim();
    if (oauthAvailable && form.auth === "oauth") {
      // An OAuth entry carries no credential of its own: the token is the
      // connection's, added when a run starts, and a client secret is saved
      // on its own (onSaveOAuthClientSecret).
      config.auth = oauthAuthFromForm(form.oauth);
      // mouse9527/multica fork (M-820): fixed headers sent next to the token,
      // stored as plain settings.
      const headers = recordFromPairs(form.headers, shape.present.headers && sameTransport);
      if (headers) config.headers = headers;
    } else {
      const headers =
        !oauthAvailable || form.auth === "headers"
          ? recordFromPairs(form.headers, shape.present.headers && sameTransport)
          : undefined;
      if (headers) config.headers = headers;
    }
  }
  return config;
}

function parseServerJson(text: string):
  | { ok: true; value: Record<string, unknown> }
  | { ok: false; error: string } {
  try {
    const value = JSON.parse(text);
    if (!isRecord(value)) return { ok: false, error: "not_object" };
    if (!value.command && !value.url) return { ok: false, error: "missing_target" };
    return { ok: true, value };
  } catch (error) {
    return {
      ok: false,
      error: error instanceof Error ? error.message : "invalid JSON",
    };
  }
}

/**
 * Whether the guided form can edit this entry without changing it. The legacy
 * `mcp` container is provider-native and must round-trip verbatim; so is any
 * entry whose transport the form cannot express. When the caller could not read
 * the saved config back, the safe summary's transport is the only signal.
 */
function formSupportsServer(server: ManagedMcpServer, oauthAvailable: boolean): boolean {
  if (server.container === "mcp") return false;
  // With a saved entry in hand, judge the entry itself; the summary transport
  // is only a fallback for callers that could not read one back.
  return Object.keys(server.config).length > 0
    ? formCanExpressConfig(server.config) && formRoundTrips(server.config, oauthAvailable)
    : formCanExpressTransport(server.transport);
}

export function McpServerDialog({
  open,
  server,
  existingNames,
  lockName = false,
  replacementMode = false,
  hideNameWhenEditing = false,
  oauthAvailable = false,
  oauthClientSecretSet = false,
  onSaveOAuthClientSecret,
  oauthIdleLimit,
  onOpenChange,
  onSave,
}: {
  open: boolean;
  server: ManagedMcpServer | null;
  existingNames: Set<string>;
  /**
   * Pins the name while editing. Callers whose backend has no atomic rename
   * must set this: letting the field change would turn "save" into "create a
   * second server" and silently leave the original behind.
   */
  lockName?: boolean;
  /**
   * Starts from an intentionally blank config and replaces the saved entry.
   * Used by the write-only workspace library, where saved values cannot be
   * read back and renaming is handled separately in the list.
   */
  replacementMode?: boolean;
  /**
   * Keeps configuration editing separate from list-level renaming. The saved
   * name still participates in validation and is passed back unchanged.
   */
  hideNameWhenEditing?: boolean;
  /**
   * mouse9527/multica fork (M-269): offer OAuth 2.1 as an HTTP entry's
   * authentication (mcp_oauth_v1 on). Off, the form is upstream's.
   */
  oauthAvailable?: boolean;
  /** mouse9527/multica fork (M-295): the saved entry has a client secret. */
  oauthClientSecretSet?: boolean;
  /**
   * mouse9527/multica fork (M-295): saves a pre-registered client's secret
   * (null removes it) after the entry itself is saved. Without it the form
   * offers no secret field.
   */
  onSaveOAuthClientSecret?: (name: string, clientSecret: string | null) => Promise<void>;
  /**
   * mouse9527/multica fork (M-1063): the entry's idle limit and how to save it
   * after the entry itself. Without it the form does not offer the setting.
   */
  oauthIdleLimit?: McpOAuthIdleLimitControls;
  onOpenChange: (open: boolean) => void;
  onSave: (name: string, config: Record<string, unknown>) => Promise<void>;
}) {
  const { t } = useT("agents");
  const { t: tOAuth } = useT("mcpoauth");
  const [name, setName] = useState("");
  const [mode, setMode] = useState<EditorMode>("form");
  const [form, setForm] = useState<McpFormState>(emptyForm);
  const [jsonText, setJsonText] = useState("{}");
  const [saving, setSaving] = useState(false);
  // mouse9527/multica fork (M-295): the entry this dialog already saved when
  // its client secret (or idle limit, M-1063) then failed to save. Saving
  // again retries only that; the name now belongs to that entry.
  const [savedEntry, setSavedEntry] = useState<{ name: string; config: string; failed: "secret" | "idle_limit" } | null>(null);
  const [savedEntryChanged, setSavedEntryChanged] = useState(false);
  const [saveAttempted, setSaveAttempted] = useState(false);
  const fieldId = useId();
  const nameInputRef = useRef<HTMLInputElement>(null);
  const commandInputRef = useRef<HTMLInputElement>(null);
  const urlInputRef = useRef<HTMLInputElement>(null);
  const jsonInputRef = useRef<HTMLTextAreaElement>(null);
  const formId = `${fieldId}-form`;
  const nameHidden = replacementMode || (hideNameWhenEditing && server !== null);

  useEffect(() => {
    if (!open) return;
    const config = replacementMode ? {} : (server?.config ?? {});
    setName(server?.name ?? "");
    // A caller on an older backend may have only the safe transport summary.
    // Seeding from `formFromConfig({})` there would open an HTTP form for a
    // known stdio server, so take the transport from the summary.
    setForm(
      !server
        ? emptyForm()
        : Object.keys(config).length > 0
          ? formFromConfig(config, oauthAvailable)
          : { ...emptyForm(), transport: server.transport === "stdio" ? "stdio" : "http" },
    );
    setJsonText(JSON.stringify(config, null, 2));
    setMode(server && !formSupportsServer(server, oauthAvailable) ? "json" : "form");
    setSaveAttempted(false);
    setSavedEntry(null);
    setSavedEntryChanged(false);
  }, [oauthAvailable, open, replacementMode, server]);

  const jsonResult = useMemo(() => parseServerJson(jsonText), [jsonText]);
  // The form is unavailable — not merely unselected — for entries it cannot
  // represent, so switching to it cannot rewrite them either.
  // mouse9527/multica fork (M-535): the same holds for the JSON draft being
  // edited — a draft the form would drop or respell stays in JSON. A draft
  // that does not parse switches as before, keeping the last form state.
  const draftFitsForm =
    mode !== "json" ||
    !jsonResult.ok ||
    (formCanExpressConfig(jsonResult.value) && formRoundTrips(jsonResult.value, oauthAvailable));
  const formAvailable =
    (replacementMode || !server || formSupportsServer(server, oauthAvailable)) && draftFitsForm;
  // Existing entries can originate from a runtime or API with a broader name
  // grammar. Configuration edits must retain that identity verbatim; only
  // newly entered names go through the create/rename validation below.
  const preservesServerName = server !== null && name === server.name;
  const submittedName = preservesServerName ? name : name.trim();
  const nameError =
    preservesServerName
      ? null
      : submittedName === ""
        ? "required"
        : !/^[A-Za-z0-9_-]+$/.test(submittedName)
          ? "format"
          : existingNames.has(submittedName) && submittedName !== server?.name && submittedName !== savedEntry?.name
            ? "duplicate"
            : null;
  const formError =
    form.transport === "stdio"
      ? form.command.trim() === ""
        ? "command"
        : null
      : form.url.trim() === ""
        ? "url"
        : oauthAvailable && form.auth === "oauth" && !/^https:\/\//i.test(form.url.trim())
          ? "url_https"
          : oauthAvailable && form.auth === "oauth" && oauthFormError(form.oauth)
            ? "oauth"
            : oauthAvailable && form.auth === "oauth" && hasOAuthReservedHeader(form.headers)
              ? "oauth_header"
              : null;
  const visibleNameError = saveAttempted ? nameError : null;
  const visibleFormError = saveAttempted ? formError : null;
  const visibleOAuthError =
    mode === "form" && visibleFormError === "oauth" ? oauthFormError(form.oauth) : null;
  const visibleJsonError = saveAttempted && !jsonResult.ok ? jsonResult : null;

  const nameErrorMessage =
    visibleNameError === "required"
      ? t(($) => $.tab_body.mcp_config.dialog_name_required)
      : visibleNameError === "format"
        ? t(($) => $.tab_body.mcp_config.dialog_name_invalid)
        : visibleNameError === "duplicate"
          ? t(($) => $.tab_body.mcp_config.dialog_name_duplicate)
          : "";
  const formErrorMessage =
    mode === "form" && visibleFormError === "command"
      ? t(($) => $.tab_body.mcp_config.dialog_command_required)
      : mode === "form" && visibleFormError === "url"
        ? t(($) => $.tab_body.mcp_config.dialog_url_required)
        : mode === "form" && visibleFormError === "url_https"
          ? tOAuth(($) => $.auth.https_required)
          : "";
  const reservedHeader =
    mode === "form" && visibleFormError === "oauth_header" ? firstOAuthReservedHeader(form.headers) : null;
  const headersErrorMessage =
    reservedHeader === null
      ? ""
      : reservedHeader === "Authorization"
        ? tOAuth(($) => $.auth.headers_authorization)
        : tOAuth(($) => $.auth.headers_reserved, { name: reservedHeader });
  const jsonErrorMessage =
    mode === "json" && visibleJsonError?.error === "not_object"
      ? t(($) => $.tab_body.mcp_config.dialog_json_object)
      : mode === "json" && visibleJsonError?.error === "missing_target"
        ? t(($) => $.tab_body.mcp_config.dialog_json_target)
        : mode === "json" && visibleJsonError
          ? t(($) => $.tab_body.mcp_config.invalid_json, {
              error: visibleJsonError.error,
            })
          : "";

  const nameHintId = `${fieldId}-name-hint`;
  const nameErrorId = `${fieldId}-name-error`;
  const commandErrorId = `${fieldId}-command-error`;
  const urlErrorId = `${fieldId}-url-error`;
  const jsonErrorId = `${fieldId}-json-error`;

  const handleModeChange = (next: string | number | null) => {
    if (next !== "form" && next !== "json") return;
    if (next === "form" && !formAvailable) return;
    if (next === "json" && mode === "form") {
      setJsonText(JSON.stringify(configFromForm(form, oauthAvailable), null, 2));
    } else if (next === "form" && mode === "json" && jsonResult.ok) {
      setForm(formFromConfig(jsonResult.value, oauthAvailable));
    }
    setSaveAttempted(false);
    setMode(next);
  };

  const handleSave = async () => {
    setSaveAttempted(true);
    if (
      saving ||
      nameError !== null ||
      (mode === "form" ? formError !== null : !jsonResult.ok)
    ) {
      if (nameError !== null) nameInputRef.current?.focus();
      else if (mode === "json") jsonInputRef.current?.focus();
      else if (formError === "command") commandInputRef.current?.focus();
      else if (formError === "url" || formError === "url_https") urlInputRef.current?.focus();
      return;
    }
    let config: Record<string, unknown>;
    if (mode === "form") config = configFromForm(form, oauthAvailable);
    else if (jsonResult.ok) config = jsonResult.value;
    else return;
    // mouse9527/multica fork (M-295): the client secret is not part of the
    // entry; it is saved through its own endpoint once the entry exists.
    const savesOAuth = mode === "form" && oauthAvailable && form.transport === "http" && form.auth === "oauth";
    const clientSecret = savesOAuth ? oauthClientSecretChange(form.oauth) : undefined;
    const idleLimit = savesOAuth && oauthIdleLimit ? oauthIdleLimitChange(form.oauth, oauthIdleLimit.saved) : undefined;
    // mouse9527/multica fork (M-295): after the entry was saved and its
    // secret was not, an unchanged entry is not saved again. A changed one is
    // an update when editing; a newly added one has to be edited from the
    // list, since saving it again here would add it a second time.
    const configKey = JSON.stringify(config);
    const entryAlreadySaved =
      savedEntry !== null && savedEntry.name === submittedName && savedEntry.config === configKey;
    if (savedEntry !== null && !entryAlreadySaved && server === null) {
      setSavedEntryChanged(true);
      return;
    }
    setSavedEntryChanged(false);
    setSaving(true);
    try {
      if (!entryAlreadySaved) await onSave(submittedName, config);
      // The idle limit goes first: saving a secret again to retry the limit
      // would disconnect the entry again.
      if (idleLimit !== undefined && oauthIdleLimit) {
        try {
          await oauthIdleLimit.save(submittedName, idleLimit);
        } catch {
          setSavedEntry({ name: submittedName, config: configKey, failed: "idle_limit" });
          return;
        }
      }
      if (clientSecret !== undefined && onSaveOAuthClientSecret) {
        try {
          await onSaveOAuthClientSecret(submittedName, clientSecret);
        } catch {
          // The page has shown why; the dialog stays open to retry.
          setSavedEntry({ name: submittedName, config: configKey, failed: "secret" });
          return;
        }
      }
      onOpenChange(false);
    } finally {
      setSaving(false);
    }
  };

  return (
    <Dialog open={open} onOpenChange={(next) => !saving && onOpenChange(next)}>
      <DialogContent className="flex max-h-[88%] flex-col gap-0 overscroll-contain p-0 sm:max-w-2xl [&_[data-slot=dialog-close]]:top-5 [&_[data-slot=dialog-close]]:right-5">
            <DialogHeader className="shrink-0 border-b border-surface-border px-6 py-6 pr-14 sm:px-8 sm:pr-16">
              <DialogTitle>
                {replacementMode
                  ? t(($) => $.tab_body.mcp_config.dialog_replace_title, {
                      name: server?.name ?? "",
                    })
                  : server && hideNameWhenEditing
                    ? t(($) => $.tab_body.mcp_config.dialog_edit_title_named, {
                        name: server.name,
                      })
                    : server
                      ? t(($) => $.tab_body.mcp_config.dialog_edit_title)
                      : t(($) => $.tab_body.mcp_config.dialog_add_title)}
              </DialogTitle>
              {replacementMode && (
                <DialogDescription>
                  {t(($) => $.tab_body.mcp_config.dialog_replace_description)}
                </DialogDescription>
              )}
            </DialogHeader>

            <form
              id={formId}
              data-slot="mcp-dialog-scroll-area"
              className="min-h-0 flex-1 overflow-y-auto overscroll-contain px-6 py-7 sm:px-8 sm:py-8"
              noValidate
              onSubmit={(event) => {
                event.preventDefault();
                void handleSave();
              }}
            >
                <FieldGroup className="gap-8">
                  {!nameHidden ? (
                    <Field>
                      <FieldLabel htmlFor="mcp-server-name">
                        {t(($) => $.tab_body.mcp_config.dialog_name_label)}
                      </FieldLabel>
                      <Input
                        ref={nameInputRef}
                        id="mcp-server-name"
                        name="mcp-server-name"
                        autoFocus
                        required
                        autoComplete="off"
                        spellCheck={false}
                        value={name}
                        onChange={(event) => setName(event.target.value)}
                        aria-invalid={nameErrorMessage ? true : undefined}
                        aria-describedby={nameErrorMessage ? nameErrorId : nameHintId}
                        readOnly={lockName}
                        aria-readonly={lockName || undefined}
                        className={
                          lockName
                            ? "text-muted-foreground aria-invalid:border-input aria-invalid:ring-0"
                            : "aria-invalid:border-input aria-invalid:ring-0"
                        }
                      />
                      {nameErrorMessage ? (
                        <FieldError id={nameErrorId} className="text-caption">
                          {nameErrorMessage}
                        </FieldError>
                      ) : (
                        <FieldDescription id={nameHintId} className="text-caption">
                          {lockName
                            ? t(($) => $.tab_body.mcp_config.dialog_name_locked)
                            : t(($) => $.tab_body.mcp_config.dialog_name_hint)}
                        </FieldDescription>
                      )}
                    </Field>
                  ) : null}

                  <Tabs value={mode} onValueChange={handleModeChange} className="gap-7">
                    <div className="space-y-3">
                      <p className="text-body font-medium">
                        {t(($) => $.tab_body.mcp_config.dialog_editor_label)}
                      </p>
                      <TabsList className="grid w-full grid-cols-2">
                        <TabsTrigger value="form" disabled={!formAvailable}>
                          {t(($) => $.tab_body.mcp_config.dialog_form_tab)}
                        </TabsTrigger>
                        <TabsTrigger value="json">
                          {t(($) => $.tab_body.mcp_config.dialog_json_tab)}
                        </TabsTrigger>
                      </TabsList>
                    </div>

                    <TabsContent value="form" className="space-y-6">
                      <fieldset className="space-y-3">
                        <legend className="text-body font-medium">
                          {t(($) => $.tab_body.mcp_config.dialog_type_label)}
                        </legend>
                        <div className="grid gap-3 sm:grid-cols-2">
                          {(["stdio", "http"] as const).map((transport) => {
                            const selected = form.transport === transport;
                            const Icon = transport === "stdio" ? SquareTerminal : Globe2;
                            return (
                              <button
                                key={transport}
                                type="button"
                                aria-pressed={selected}
                                className={cn(
                                  "flex min-h-16 items-center gap-3 rounded-lg border px-4 py-3 text-left transition-colors",
                                  "focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring",
                                  selected
                                    ? "border-primary bg-accent/50"
                                    : "border-surface-border hover:bg-accent/30",
                                )}
                                onClick={() => {
                                  setSaveAttempted(false);
                                  setForm((current) => ({ ...current, transport }));
                                }}
                              >
                                <span className="flex size-8 shrink-0 items-center justify-center rounded-md bg-muted text-muted-foreground">
                                  <Icon aria-hidden="true" />
                                </span>
                                <span className="min-w-0">
                                  <span className="block text-body font-medium text-foreground">
                                    {transport === "stdio"
                                      ? t(($) => $.tab_body.mcp_config.dialog_type_stdio)
                                      : t(($) => $.tab_body.mcp_config.dialog_type_http)}
                                  </span>
                                  <span className="mt-0.5 block text-caption font-normal text-muted-foreground">
                                    {transport === "stdio"
                                      ? t(($) => $.tab_body.mcp_config.dialog_type_stdio_hint)
                                      : t(($) => $.tab_body.mcp_config.dialog_type_http_hint)}
                                  </span>
                                </span>
                              </button>
                            );
                          })}
                        </div>
                      </fieldset>

                      {form.transport === "stdio" ? (
                        <FieldGroup className="gap-7">
                          <Field>
                            <FieldLabel htmlFor="mcp-server-command">
                              {t(($) => $.tab_body.mcp_config.dialog_command_label)}
                            </FieldLabel>
                            <Input
                              ref={commandInputRef}
                              id="mcp-server-command"
                              name="mcp-server-command"
                              // Example CLI executable: a format hint, not translatable copy.
                              // eslint-disable-next-line no-restricted-syntax
                              placeholder="npx"
                              required
                              autoComplete="off"
                              spellCheck={false}
                              value={form.command}
                              onChange={(event) => {
                                setForm((current) => ({
                                  ...current,
                                  command: event.target.value,
                                }));
                              }}
                              aria-invalid={formErrorMessage ? true : undefined}
                              aria-describedby={
                                formErrorMessage ? commandErrorId : undefined
                              }
                              className="aria-invalid:border-input aria-invalid:ring-0"
                            />
                            {formErrorMessage ? (
                              <FieldError id={commandErrorId} className="text-caption">
                                {formErrorMessage}
                              </FieldError>
                            ) : null}
                          </Field>
                          <StringListEditor
                            label={t(($) => $.tab_body.mcp_config.dialog_args_label)}
                            description={t(($) => $.tab_body.mcp_config.dialog_args_hint)}
                            addLabel={t(($) => $.tab_body.mcp_config.dialog_add_arg)}
                            removeLabel={t(($) => $.tab_body.mcp_config.dialog_remove_arg)}
                            values={form.args}
                            onChange={(args) =>
                              setForm((current) => ({ ...current, args }))
                            }
                          />
                          <KeyValueEditor
                            label={t(($) => $.tab_body.mcp_config.dialog_env_label)}
                            description={t(($) => $.tab_body.mcp_config.dialog_env_hint)}
                            addLabel={t(($) => $.tab_body.mcp_config.dialog_add_env)}
                            removeLabel={t(($) => $.tab_body.mcp_config.dialog_remove_env)}
                            keyLabel={t(($) => $.tab_body.mcp_config.dialog_env_key)}
                            valueLabel={t(($) => $.tab_body.mcp_config.dialog_value)}
                            rows={form.env}
                            onChange={(env) =>
                              setForm((current) => ({ ...current, env }))
                            }
                          />
                        </FieldGroup>
                      ) : (
                        <FieldGroup className="gap-7">
                          <Field>
                            <FieldLabel htmlFor="mcp-server-url">
                              {t(($) => $.tab_body.mcp_config.dialog_url_label)}
                            </FieldLabel>
                            <Input
                              ref={urlInputRef}
                              id="mcp-server-url"
                              name="mcp-server-url"
                              placeholder="https://mcp.example.com/mcp"
                              type="url"
                              inputMode="url"
                              required
                              autoComplete="off"
                              spellCheck={false}
                              value={form.url}
                              onChange={(event) => {
                                setForm((current) => ({
                                  ...current,
                                  url: event.target.value,
                                }));
                              }}
                              aria-invalid={formErrorMessage ? true : undefined}
                              aria-describedby={formErrorMessage ? urlErrorId : undefined}
                              className="aria-invalid:border-input aria-invalid:ring-0"
                            />
                            {formErrorMessage ? (
                              <FieldError id={urlErrorId} className="text-caption">
                                {formErrorMessage}
                              </FieldError>
                            ) : null}
                          </Field>
                          {oauthAvailable ? (
                            <McpOAuthAuthPicker
                              value={form.auth}
                              oauth={form.oauth}
                              error={visibleOAuthError}
                              clientSecretSet={oauthClientSecretSet}
                              clientSecretEditable={onSaveOAuthClientSecret !== undefined}
                              savedIdleLimit={oauthIdleLimit?.saved}
                              onChange={(auth) => {
                                setSaveAttempted(false);
                                setForm((current) => ({ ...current, auth }));
                              }}
                              onOAuthChange={(patch) =>
                                setForm((current) => ({ ...current, oauth: { ...current.oauth, ...patch } }))
                              }
                            />
                          ) : null}
                          {oauthAvailable && form.auth === "oauth" ? (
                            // mouse9527/multica fork (M-820): fixed headers of an OAuth entry.
                            <KeyValueEditor
                              label={tOAuth(($) => $.auth.headers_label)}
                              description={tOAuth(($) => $.auth.headers_hint)}
                              addLabel={t(($) => $.tab_body.mcp_config.dialog_add_header)}
                              removeLabel={t(($) => $.tab_body.mcp_config.dialog_remove_header)}
                              keyLabel={t(($) => $.tab_body.mcp_config.dialog_header_key)}
                              valueLabel={t(($) => $.tab_body.mcp_config.dialog_value)}
                              rows={form.headers}
                              error={headersErrorMessage}
                              onChange={(headers) =>
                                setForm((current) => ({ ...current, headers }))
                              }
                            />
                          ) : null}
                          {!oauthAvailable || form.auth === "headers" ? (
                            <KeyValueEditor
                              label={t(($) => $.tab_body.mcp_config.dialog_headers_label)}
                              description={t(($) => $.tab_body.mcp_config.dialog_headers_hint)}
                              addLabel={t(($) => $.tab_body.mcp_config.dialog_add_header)}
                              removeLabel={t(($) => $.tab_body.mcp_config.dialog_remove_header)}
                              keyLabel={t(($) => $.tab_body.mcp_config.dialog_header_key)}
                              valueLabel={t(($) => $.tab_body.mcp_config.dialog_value)}
                              rows={form.headers}
                              onChange={(headers) =>
                                setForm((current) => ({ ...current, headers }))
                              }
                            />
                          ) : null}
                        </FieldGroup>
                      )}
                    </TabsContent>

                    <TabsContent value="json">
                      <p className="text-caption text-muted-foreground">
                        {t(($) => $.tab_body.mcp_config.dialog_json_help)}
                      </p>
                      <Field>
                        <FieldLabel htmlFor="mcp-server-json">
                          {t(($) => $.tab_body.mcp_config.dialog_json_label)}
                        </FieldLabel>
                        {server?.container === "mcp" ? (
                          <FieldDescription className="text-caption">
                            {t(($) => $.tab_body.mcp_config.dialog_native_json_hint)}
                          </FieldDescription>
                        ) : null}
                        <Textarea
                          ref={jsonInputRef}
                          id="mcp-server-json"
                          name="mcp-server-json"
                          autoComplete="off"
                          spellCheck={false}
                          rows={14}
                          className="min-h-72 resize-none font-mono text-caption leading-5 aria-invalid:border-input aria-invalid:ring-0"
                          value={jsonText}
                          onChange={(event) => setJsonText(event.target.value)}
                          aria-invalid={jsonErrorMessage ? true : undefined}
                          aria-describedby={jsonErrorMessage ? jsonErrorId : undefined}
                          aria-label={t(($) => $.tab_body.mcp_config.dialog_json_aria)}
                        />
                        {jsonErrorMessage ? (
                          <FieldError id={jsonErrorId} className="text-caption">
                            {jsonErrorMessage}
                          </FieldError>
                        ) : null}
                      </Field>
                    </TabsContent>
                  </Tabs>
                </FieldGroup>
            </form>

              <div
                data-slot="mcp-dialog-footer"
                className="flex shrink-0 justify-end gap-2 border-t bg-muted/30 px-6 py-3 sm:px-8"
              >
                {savedEntry ? <McpOAuthSavedEntryNote changed={savedEntryChanged} failed={savedEntry.failed} /> : null}
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  onClick={() => onOpenChange(false)}
                  disabled={saving}
                >
                  {t(($) => $.tab_body.mcp_config.dialog_cancel)}
                </Button>
                <Button type="submit" size="sm" form={formId} disabled={saving}>
                  {saving ? (
                    <Loader2
                      className="h-3.5 w-3.5 animate-spin motion-reduce:animate-none"
                      aria-hidden="true"
                    />
                  ) : null}
                  {replacementMode
                    ? t(($) => $.tab_body.mcp_config.dialog_replace_action)
                    : server
                    ? t(($) => $.tab_body.mcp_config.dialog_update_action)
                    : t(($) => $.tab_body.mcp_config.dialog_add_action)}
                </Button>
              </div>
      </DialogContent>
    </Dialog>
  );
}

function StringListEditor({
  label,
  description,
  addLabel,
  removeLabel,
  values,
  onChange,
}: {
  label: string;
  description: string;
  addLabel: string;
  removeLabel: string;
  values: string[];
  onChange: (values: string[]) => void;
}) {
  const labelId = useId();
  return (
    <div role="group" aria-labelledby={labelId} className="space-y-3">
      <div className="flex items-start justify-between gap-4">
        <div className="min-w-0">
          <p id={labelId} className="text-body font-medium">
            {label}
          </p>
          <p className="mt-1 text-caption text-muted-foreground">{description}</p>
        </div>
        <Button
          type="button"
          variant="ghost"
          size="sm"
          className="shrink-0"
          onClick={() => onChange([...values, ""])}
        >
          <Plus aria-hidden="true" />
          {addLabel}
        </Button>
      </div>
      {values.length > 0 ? (
        <div className="space-y-2">
          {values.map((value, index) => (
            <div key={index} className="flex items-center gap-2">
              <Input
                aria-label={`${label} ${index + 1}`}
                name={`mcp-argument-${index}`}
                autoComplete="off"
                spellCheck={false}
                value={value}
                onChange={(event) =>
                  onChange(values.map((item, itemIndex) =>
                    itemIndex === index ? event.target.value : item,
                  ))
                }
              />
              <IconButton
                type="button"
                variant="ghost"
                size="icon"
                className="shrink-0 text-muted-foreground hover:text-destructive"
                label={`${removeLabel} ${index + 1}`}
                onClick={() =>
                  onChange(values.filter((_, itemIndex) => itemIndex !== index))
                }
              >
                <Trash2 aria-hidden="true" />
              </IconButton>
            </div>
          ))}
        </div>
      ) : null}
    </div>
  );
}

function KeyValueEditor({
  label,
  description,
  addLabel,
  removeLabel,
  keyLabel,
  valueLabel,
  rows,
  error = "",
  onChange,
}: {
  label: string;
  description: string;
  addLabel: string;
  removeLabel: string;
  keyLabel: string;
  valueLabel: string;
  rows: KeyValue[];
  /** mouse9527/multica fork (M-820): shown under the rows once saving was tried. */
  error?: string;
  onChange: (rows: KeyValue[]) => void;
}) {
  const labelId = useId();
  const errorId = `${labelId}-error`;
  return (
    <div role="group" aria-labelledby={labelId} className="space-y-3">
      <div className="flex items-start justify-between gap-4">
        <div className="min-w-0">
          <p id={labelId} className="text-body font-medium">
            {label}
          </p>
          <p className="mt-1 text-caption text-muted-foreground">{description}</p>
        </div>
        <Button
          type="button"
          variant="ghost"
          size="sm"
          className="shrink-0"
          onClick={() => onChange([...rows, { key: "", value: "" }])}
        >
          <Plus aria-hidden="true" />
          {addLabel}
        </Button>
      </div>
      {rows.length > 0 ? (
        <div className="space-y-2">
          {rows.map((row, index) => (
            <div key={index} className="flex items-start gap-2">
              <div className="grid min-w-0 flex-1 gap-2 sm:grid-cols-2">
                <Input
                  aria-label={`${label}: ${keyLabel} ${index + 1}`}
                  name={`mcp-pair-key-${index}`}
                  autoComplete="off"
                  spellCheck={false}
                  aria-invalid={error && isOAuthReservedHeader(row.key) ? true : undefined}
                  aria-describedby={error && isOAuthReservedHeader(row.key) ? errorId : undefined}
                  className="aria-invalid:border-input aria-invalid:ring-0"
                  value={row.key}
                  onChange={(event) =>
                    onChange(rows.map((item, itemIndex) =>
                      itemIndex === index
                        ? { ...item, key: event.target.value }
                        : item,
                    ))
                  }
                />
                <Input
                  aria-label={`${label}: ${valueLabel} ${index + 1}`}
                  name={`mcp-pair-value-${index}`}
                  autoComplete="off"
                  spellCheck={false}
                  value={row.value}
                  onChange={(event) =>
                    onChange(rows.map((item, itemIndex) =>
                      itemIndex === index
                        ? { ...item, value: event.target.value }
                        : item,
                    ))
                  }
                />
              </div>
              <IconButton
                type="button"
                variant="ghost"
                size="icon"
                className="shrink-0 text-muted-foreground hover:text-destructive"
                label={`${removeLabel} ${index + 1}`}
                onClick={() =>
                  onChange(rows.filter((_, itemIndex) => itemIndex !== index))
                }
              >
                <Trash2 aria-hidden="true" />
              </IconButton>
            </div>
          ))}
        </div>
      ) : null}
      {error ? (
        <FieldError id={errorId} className="text-caption">
          {error}
        </FieldError>
      ) : null}
    </div>
  );
}

/**
 * mouse9527/multica fork (M-820): headers an OAuth entry cannot fix, keyed by
 * lower-case name — Authorization (the token's) and the ones the HTTP
 * connection or the MCP client sets per call. Mirrors the server's
 * ReservedFixedHeader, which refuses them on save too.
 */
const OAUTH_RESERVED_HEADERS: ReadonlyMap<string, string> = new Map(
  [
    "Authorization",
    "Host",
    "Content-Length",
    "Transfer-Encoding",
    "Trailer",
    "TE",
    "Connection",
    "Keep-Alive",
    "Proxy-Connection",
    "Upgrade",
    "Proxy-Authorization",
    "Proxy-Authenticate",
    "Content-Type",
    "Accept",
    "Mcp-Session-Id",
    "Mcp-Protocol-Version",
    "Last-Event-ID",
  ].map((name) => [name.toLowerCase(), name] as const),
);

// A Map, not an object: a header such as "Constructor" must not find an
// inherited Object.prototype property and read as reserved.
function oauthReservedHeader(name: string): string | null {
  return OAUTH_RESERVED_HEADERS.get(name.trim().toLowerCase()) ?? null;
}

function isOAuthReservedHeader(name: string): boolean {
  return oauthReservedHeader(name) !== null;
}

function hasOAuthReservedHeader(rows: KeyValue[]): boolean {
  return rows.some((row) => isOAuthReservedHeader(row.key));
}

function firstOAuthReservedHeader(rows: KeyValue[]): string | null {
  for (const row of rows) {
    const reserved = oauthReservedHeader(row.key);
    if (reserved) return reserved;
  }
  return null;
}
