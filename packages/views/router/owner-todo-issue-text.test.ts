// @vitest-environment node
// Added by the mouse9527/multica fork: issue keys on the owner's to-do bar open their issue (M-764).
import { describe, expect, it, vi } from "vitest";

vi.mock("@multica/core/router", () => ({ useOwnerTodoIssueRef: () => null }));
vi.mock("../navigation", () => ({ AppLink: () => null }));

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
