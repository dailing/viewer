import { beforeEach, describe, expect, it, vi } from "vitest";
import {
  clearTaskReadingPosition,
  loadTaskReadingPosition,
  mergeMessageWindow,
  storeTaskReadingPosition,
  storeTaskSourceAnchor,
  takeTaskSourceAnchor,
} from "./historyWindow";

function storageMock(): Storage {
  const values = new Map<string, string>();
  return {
    get length() { return values.size; },
    clear: () => values.clear(),
    getItem: (key) => values.get(key) ?? null,
    key: (index) => [...values.keys()][index] ?? null,
    removeItem: (key) => { values.delete(key); },
    setItem: (key, value) => { values.set(key, value); },
  };
}

function message(id: string, createdAt: number) { return { id, created_at: createdAt }; }

describe("Task history window", () => {
  beforeEach(() => { vi.stubGlobal("localStorage", storageMock()); });
  it("deduplicates, deletes and caps the DOM window at 300 messages", () => {
    const initial = Array.from({ length: 300 }, (_, index) => message(`m${index}`, index + 1));
    const result = mergeMessageWindow(initial, [message("m0", 1), message("m300", 301), message("m301", 302), { ...message("m2", 3), deleted: true }]);
    expect(result.messages).toHaveLength(300);
    expect(result.evictedOlder).toBe(true);
    expect(result.evictedNewer).toBe(false);
    expect(result.messages[0]?.id).toBe("m1");
    expect(result.messages.at(-1)?.id).toBe("m301");
    expect(result.messages.some((item) => item.id === "m2")).toBe(false);
  });

  it("slides backward and forward through cursor pages without discarding the requested page", () => {
    const initial = Array.from({ length: 300 }, (_, index) => message(`m${index + 50}`, index + 51));
    const older = Array.from({ length: 50 }, (_, index) => message(`m${index}`, index + 1));
    const backward = mergeMessageWindow(initial, older, 300, "newer");
    expect(backward.messages).toHaveLength(300);
    expect(backward.messages[0]?.id).toBe("m0");
    expect(backward.messages.at(-1)?.id).toBe("m299");
    expect(backward.evictedOlder).toBe(false);
    expect(backward.evictedNewer).toBe(true);

    const newer = Array.from({ length: 50 }, (_, index) => message(`m${index + 300}`, index + 301));
    const forward = mergeMessageWindow(backward.messages, newer);
    expect(forward.messages).toHaveLength(300);
    expect(forward.messages[0]?.id).toBe("m50");
    expect(forward.messages.at(-1)?.id).toBe("m349");
    expect(forward.evictedOlder).toBe(true);
    expect(forward.evictedNewer).toBe(false);
  });

  it("uses no persisted reading position for an ordinary Task open", () => {
    expect(takeTaskSourceAnchor("view-a", "task-a")).toBeUndefined();
  });

  it("keeps an explicit Decision-source anchor scoped and consumes it once", () => {
    const anchor = { createdAt: 10, messageId: "m10" };
    storeTaskSourceAnchor("view-a", "task-a", anchor);
    expect(takeTaskSourceAnchor("view-b", "task-a")).toBeUndefined();
    expect(takeTaskSourceAnchor("view-a", "task-a")).toEqual(anchor);
    expect(takeTaskSourceAnchor("view-a", "task-a")).toBeUndefined();
  });

  it("persists manual return positions per Task with the viewport offset", () => {
    const anchor = { createdAt: 10, messageId: "m10", offset: -24 };
    storeTaskReadingPosition("task-a", anchor);
    storeTaskReadingPosition("task-b", { createdAt: 20, messageId: "m20", offset: 12 });
    expect(loadTaskReadingPosition("task-a")).toEqual(anchor);
    expect(loadTaskReadingPosition("task-b")?.messageId).toBe("m20");
    clearTaskReadingPosition("task-a");
    expect(loadTaskReadingPosition("task-a")).toBeUndefined();
    expect(loadTaskReadingPosition("task-b")?.messageId).toBe("m20");
  });

  it("rejects malformed persisted positions without affecting source handoffs", () => {
    localStorage.setItem("viewer.readingPosition.v1:chat:task-a", JSON.stringify({ createdAt: 10, messageId: "m10", offset: "bad" }));
    expect(loadTaskReadingPosition("task-a")).toBeUndefined();
    storeTaskSourceAnchor("view-a", "task-a", { createdAt: 10, messageId: "m10" });
    expect(takeTaskSourceAnchor("view-a", "task-a")).toEqual({ createdAt: 10, messageId: "m10", offset: undefined });
  });

  it("drops malformed or stale source handoffs instead of restoring old history", () => {
    storeTaskSourceAnchor("view-a", "task-old", { createdAt: 10, messageId: "m10" });
    expect(takeTaskSourceAnchor("view-a", "task-new")).toBeUndefined();
    expect(takeTaskSourceAnchor("view-a", "task-old")).toBeUndefined();

    localStorage.setItem("viewer:chat:view-a:sourceAnchor", "not-json");
    expect(takeTaskSourceAnchor("view-a", "task-a")).toBeUndefined();
  });
});
