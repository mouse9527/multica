// Added by the mouse9527/multica fork: where the owner begins a draft, for the to-do bar's report (M-732).
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { renderHook } from "@testing-library/react";

const send = vi.hoisted(() => ({ report: vi.fn(() => null), markEdit: vi.fn(), markTyped: vi.fn(), follow: vi.fn() }));
vi.mock("@multica/core/router/owner-todo-view", () => ({ useOwnerTodoSend: () => send }));

import { isInsertIntoEmptyComposer, useOwnerTodoComposerSend } from "./owner-todo-composer";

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

const insert = (inputType = "insertText") => new InputEvent("beforeinput", { bubbles: true, inputType });
const plain = (type: string) => new Event(type, { bubbles: true });

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  vi.useRealTimers();
  document.body.innerHTML = "";
  send.markEdit.mockClear();
  send.markTyped.mockClear();
});

describe("isInsertIntoEmptyComposer", () => {
  it("is true only for an insertion inside a chat composer that holds no text", () => {
    const empty = composer("  ");
    const filled = composer("3");
    const outside = document.createElement("input");
    document.body.appendChild(outside);
    const at = (el: Element, event: Event) => {
      el.dispatchEvent(event);
      return event;
    };
    expect(isInsertIntoEmptyComposer(at(empty.paragraph, insert()))).toBe(true);
    expect(isInsertIntoEmptyComposer(at(empty.paragraph, insert("insertFromPaste")))).toBe(true);
    expect(isInsertIntoEmptyComposer(at(empty.paragraph, plain("paste")))).toBe(true);
    expect(isInsertIntoEmptyComposer(at(empty.paragraph, insert("deleteContentBackward")))).toBe(false);
    expect(isInsertIntoEmptyComposer(at(filled.paragraph, insert()))).toBe(false);
    expect(isInsertIntoEmptyComposer(at(outside, insert()))).toBe(false);
  });
});

describe("useOwnerTodoComposerSend", () => {
  // Review R1: the start is the first insertion, before the composer's
  // debounced write to the chat store.
  it("marks the draft's start on an insertion into an empty composer, before the store hears of it", () => {
    const empty = composer("");
    const filled = composer("1");
    const { result, unmount } = renderHook(() => useOwnerTodoComposerSend("ws", "chat-1"));
    expect(result.current.report).toBe(send.report);

    empty.paragraph.dispatchEvent(insert());
    empty.paragraph.dispatchEvent(plain("compositionstart"));
    empty.paragraph.dispatchEvent(plain("paste"));
    empty.paragraph.dispatchEvent(plain("drop"));
    expect(send.markEdit).toHaveBeenCalledTimes(4);

    filled.paragraph.dispatchEvent(insert());
    document.body.dispatchEvent(insert());
    expect(send.markEdit).toHaveBeenCalledTimes(4);

    unmount();
    empty.paragraph.dispatchEvent(insert());
    expect(send.markEdit).toHaveBeenCalledTimes(4);
  });

  // Review R2: a key that inserts nothing is no start, and the composer's text
  // after it is read, so a draft put back later is not taken for typed text.
  it("takes no start from a key that inserts nothing, and reads the composer after it", () => {
    const empty = composer("");
    renderHook(() => useOwnerTodoComposerSend("ws", "chat-1"));
    empty.paragraph.dispatchEvent(new KeyboardEvent("keydown", { bubbles: true, key: "Tab" }));
    expect(send.markEdit).not.toHaveBeenCalled();
    vi.runAllTimers();
    expect(send.markTyped).toHaveBeenLastCalledWith("");
  });

  it("reads the composer's text after each edit: at once on input, after the editor's own handling otherwise", () => {
    const box = composer("");
    renderHook(() => useOwnerTodoComposerSend("ws", "chat-1"));
    box.paragraph.textContent = "3";
    box.paragraph.dispatchEvent(plain("input"));
    expect(send.markTyped).toHaveBeenLastCalledWith("3");

    // The editor inserts a paste itself, after the paste event.
    box.paragraph.dispatchEvent(plain("paste"));
    box.paragraph.textContent = "3A";
    expect(send.markTyped).toHaveBeenLastCalledWith("3");
    vi.runAllTimers();
    expect(send.markTyped).toHaveBeenLastCalledWith("3A");

    document.body.dispatchEvent(plain("input"));
    vi.runAllTimers();
    expect(send.markTyped).toHaveBeenLastCalledWith("3A");
  });

  it("follows no edits without a chat", () => {
    const empty = composer("");
    renderHook(() => useOwnerTodoComposerSend("ws", null));
    empty.paragraph.dispatchEvent(insert());
    vi.runAllTimers();
    expect(send.markEdit).not.toHaveBeenCalled();
    expect(send.markTyped).not.toHaveBeenCalled();
  });
});
