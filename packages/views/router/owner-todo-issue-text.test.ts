// @vitest-environment node
// Added by the mouse9527/multica fork: issue keys on the owner's to-do bar open their issue (M-764).
import { describe, expect, it, vi } from "vitest";

vi.mock("@multica/core/router", () => ({ useOwnerTodoIssueRef: () => null }));
vi.mock("../navigation", () => ({ AppLink: () => null }));
vi.mock("../issues/components/issue-mention-card", () => ({ IssueMentionCard: () => null }));

import { preprocessIssueIdentifiers } from "@multica/ui/markdown/issue-identifiers";
import { splitIssueKeys } from "./owner-todo-issue-text";

describe("splitIssueKeys", () => {
  it("splits the keys out of the text, as comments find them", () => {
    expect(splitIssueKeys("在 B-406 上点「应用」")).toEqual(["在 ", { key: "B-406" }, " 上点「应用」"]);
    expect(splitIssueKeys("B-395 不应用、B-379 恢复原句")).toEqual([
      { key: "B-395" },
      " 不应用、",
      { key: "B-379" },
      " 恢复原句",
    ]);
    expect(splitIssueKeys("（B-397 1 次、B-403 5 次）")).toEqual(["（", { key: "B-397" }, " 1 次、", { key: "B-403" }, " 5 次）"]);
    expect(splitIssueKeys("see M-700.")).toEqual(["see ", { key: "M-700" }, "."]);
  });

  // M-764 review R1: the server allows a prefix to start with a digit.
  it("finds keys whose prefix starts with a digit, as the server allows", () => {
    expect(splitIssueKeys("在 2B-406 上点「应用」")).toEqual(["在 ", { key: "2B-406" }, " 上点「应用」"]);
    expect(splitIssueKeys("见 123-4")).toEqual(["见 ", { key: "123-4" }]);
    // Not a key: a date, an 11-character prefix, a key glued to a word.
    for (const text of ["2026-12-11", "ABCDEFGHIJK-1", "xB-406", "B-406x"]) {
      expect(splitIssueKeys(text)).toEqual([text]);
    }
  });

  // The keys a comment would autolink, found here too and nowhere else.
  it("agrees with the comment autolink on keys with a letter first", () => {
    const keysOf = (text: string) =>
      splitIssueKeys(text).flatMap((p) => (typeof p === "string" ? [] : [p.key]));
    const autolinked = (text: string) =>
      [...preprocessIssueIdentifiers(text).matchAll(/\]\(mention:\/\/issue\/([^)]+)\)/g)].map((m) => m[1]);
    for (const text of [
      "在 B-406 上点「应用」，B-397 1 次、B-403 5 次",
      "see M-700. Then MUL-1, [B-1](https://example.com) and <a href=\"x\">B-2</a>",
      "`B-406` file.B-1 B-2.ts B-3/x x/B-4 https://example.com/B-5 me@B-6.com",
    ]) {
      expect(keysOf(text)).toEqual(autolinked(text));
    }
  });

  it("leaves text without keys whole", () => {
    expect(splitIssueKeys("Merge the release PR?")).toEqual(["Merge the release PR?"]);
    expect(splitIssueKeys("")).toEqual([]);
  });

  it("finds no key in code, URLs, file names, paths or lowercase words", () => {
    for (const text of [
      "run `B-406` first",
      "https://example.com/issues/B-406",
      "open B-406.ts",
      "FOO-1/bar",
      "a abc-1 word",
    ]) {
      expect(splitIssueKeys(text)).toEqual([text]);
    }
  });
});
