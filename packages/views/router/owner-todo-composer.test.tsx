// Added by the mouse9527/multica fork: where the owner begins a draft, for the to-do bar's report (M-732).
import { afterEach, describe, expect, it, vi } from "vitest";
import { renderHook } from "@testing-library/react";

const send = vi.hoisted(() => ({ report: vi.fn(() => null), markEdit: vi.fn() }));
vi.mock("@multica/core/router/owner-todo-view", () => ({ useOwnerTodoSend: () => send }));

import { isEditOfEmptyComposer, useOwnerTodoComposerSend } from "./owner-todo-composer";

function composer(text: string) {
  const surface = document.createElement("div");
  surface.setAttribute("data-slot", "chat-input-surface");
  const editable = document.createElement("div");
  editable.setAttribute("contenteditable", "true");
  const paragraph = document.createElement("p");
  paragraph.textContent = text;
  editable.appendChild(paragraph);
  surface.appendChild(editable);
  document.body.appendChild(surface);
  return { surface, paragraph };
}

afterEach(() => {
  document.body.innerHTML = "";
  send.markEdit.mockClear();
});

describe("isEditOfEmptyComposer", () => {
  it("is true only for an event inside a chat composer that holds no text", () => {
    const empty = composer("  ");
    const filled = composer("3");
    const outside = document.createElement("input");
    document.body.appendChild(outside);
    const at = (el: Element) => {
      const event = new Event("beforeinput", { bubbles: true });
      el.dispatchEvent(event);
      return event;
    };
    expect(isEditOfEmptyComposer(at(empty.paragraph))).toBe(true);
    expect(isEditOfEmptyComposer(at(filled.paragraph))).toBe(false);
    expect(isEditOfEmptyComposer(at(outside))).toBe(false);
  });
});

describe("useOwnerTodoComposerSend", () => {
  // Review R1: the start is the first edit, before the composer's debounced
  // write to the chat store.
  it("marks the draft's start on an edit of an empty composer, before the store hears of it", () => {
    const empty = composer("");
    const filled = composer("1");
    const { result, unmount } = renderHook(() => useOwnerTodoComposerSend("ws", "chat-1"));
    expect(result.current.report).toBe(send.report);

    for (const type of ["keydown", "beforeinput", "compositionstart", "paste", "drop"]) {
      empty.paragraph.dispatchEvent(new Event(type, { bubbles: true }));
    }
    expect(send.markEdit).toHaveBeenCalledTimes(5);

    filled.paragraph.dispatchEvent(new Event("keydown", { bubbles: true }));
    document.body.dispatchEvent(new Event("keydown", { bubbles: true }));
    expect(send.markEdit).toHaveBeenCalledTimes(5);

    unmount();
    empty.paragraph.dispatchEvent(new Event("keydown", { bubbles: true }));
    expect(send.markEdit).toHaveBeenCalledTimes(5);
  });

  it("follows no edits without a chat", () => {
    const empty = composer("");
    renderHook(() => useOwnerTodoComposerSend("ws", null));
    empty.paragraph.dispatchEvent(new Event("keydown", { bubbles: true }));
    expect(send.markEdit).not.toHaveBeenCalled();
  });
});
