import { createPinia, setActivePinia } from "pinia";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { BusFrame, FrameHandler } from "@viewer/bus-sdk";
import type { PluginCtx } from "../../shell/ctx";
import chatPlugin from "./index";
import type { Chat, ChatList, Task, TaskList } from "./types";

vi.mock("../../shell/bus", () => ({
  bus: {
    request: vi.fn(),
    publish: vi.fn(),
    set: vi.fn(),
    subscribe: vi.fn(),
    unsubscribe: vi.fn(),
    onStateChange: vi.fn(),
  },
}));

interface Deferred<T> {
  promise: Promise<T>;
  resolve: (value: T) => void;
  reject: (error: Error) => void;
}

function deferred<T>(): Deferred<T> {
  let resolve!: (value: T) => void;
  let reject!: (error: Error) => void;
  const promise = new Promise<T>((res, rej) => { resolve = res; reject = rej; });
  return { promise, resolve, reject };
}

function makeTask(id: string, chatId: string, updatedAt = 1): Task {
  return {
    id,
    chat_id: chatId,
    title: `Task ${id}`,
    title_source: "default",
    title_revision: 0,
    created_by: "test",
    pinned: false,
    created_at: updatedAt,
    updated_at: updatedAt,
    status: "open",
  };
}

function makeChat(id: string): Chat {
  return {
    id,
    name: `Chat ${id}`,
    type: "group",
    pinned: true,
    position: 0,
    root: "/tmp",
    common_prompt: "",
    member_role_ids: [],
    role_routing_policy_overrides: {},
    created_at: 1,
    updated_at: 1,
  };
}

const cleanups: Array<() => void> = [];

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

function fixture(requestImpl: (channel: string, value?: unknown) => Promise<unknown>) {
  vi.stubGlobal("localStorage", storageMock());
  vi.stubGlobal("window", { addEventListener: vi.fn(), removeEventListener: vi.fn() });
  setActivePinia(createPinia());
  const handlers = new Map<string, FrameHandler>();
  const disposeCallbacks: Array<() => void> = [];
  const request = vi.fn(requestImpl);
  const ctx = {
    bus: {
      request,
      subscribe(pattern: string, handler: FrameHandler) { handlers.set(pattern, handler); },
      unsubscribe() {},
    },
    shell: { open: vi.fn() },
    onDispose(callback: () => void) { disposeCallbacks.push(callback); },
  } as unknown as PluginCtx;
  const provider = chatPlugin.createDockProvider?.(ctx);
  if (!provider) throw new Error("Chat Dock provider was not created");
  const dispose = () => { for (const callback of disposeCallbacks.splice(0)) callback(); };
  cleanups.push(dispose);
  return {
    provider,
    request,
    emit(pattern: string, value: unknown) {
      handlers.get(pattern)?.({ channel: pattern, value } as BusFrame);
    },
  };
}

async function flushMicrotasks(): Promise<void> {
  for (let index = 0; index < 10; index += 1) await Promise.resolve();
}

afterEach(() => {
  for (const cleanup of cleanups.splice(0)) cleanup();
  vi.restoreAllMocks();
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe("Chat Dock live updates", () => {
  it("shows a created Task immediately and never applies the older in-flight snapshot", async () => {
    const chat = makeChat("immediate-chat");
    const created = makeTask("immediate-task", chat.id);
    const firstChats = deferred<ChatList>();
    const firstTasks = deferred<TaskList>();
    let chatReads = 0;
    let taskReads = 0;
    const { provider, request } = fixture(async (channel) => {
      if (channel === "chat:_:tasks:create") return { task: created };
      if (channel === "chat:_:chats:list") {
        chatReads += 1;
        return chatReads === 1 ? firstChats.promise : { chats: [chat], active_chat_id: "" };
      }
      if (channel === "chat:_:tasks:list") {
        taskReads += 1;
        return taskReads === 1 ? firstTasks.promise : { tasks: [created], has_more: false };
      }
      throw new Error(`unexpected RPC ${channel}`);
    });

    const viewId = await provider.createForGroup?.(chat.id);
    expect(viewId).toBeTypeOf("string");
    expect(provider.instances.map((item) => item.label)).toEqual([created.title]);
    expect(taskReads).toBe(1);

    firstChats.resolve({ chats: [chat], active_chat_id: "" });
    firstTasks.resolve({ tasks: [], has_more: false });
    await vi.waitFor(() => expect(taskReads).toBe(2));
    await vi.waitFor(() => expect(chatReads).toBe(2));
    expect(provider.instances.map((item) => item.label)).toEqual([created.title]);
    expect(request.mock.calls.filter(([channel]) => channel === "chat:_:tasks:list")).toHaveLength(2);
  });

  it("applies Task and Turn events without waiting for reconciliation", async () => {
    const chat = makeChat("event-chat");
    const original = makeTask("event-original", chat.id);
    const created = makeTask("event-created", chat.id, 2);
    const laterChats = deferred<ChatList>();
    const laterTasks = deferred<TaskList>();
    let initial = true;
    const { provider, emit } = fixture(async (channel) => {
      if (channel === "chat:_:chats:list") {
        if (!initial) return laterChats.promise;
        return { chats: [chat], active_chat_id: "" };
      }
      if (channel === "chat:_:tasks:list") {
        if (!initial) return laterTasks.promise;
        return { tasks: [original], has_more: false };
      }
      throw new Error(`unexpected RPC ${channel}`);
    });
    await vi.waitFor(() => expect(provider.instances).toHaveLength(1));
    initial = false;

    emit("chat:_:task", created);
    expect(provider.instances.map((item) => item.label).sort()).toEqual([created.title, original.title].sort());
    emit("chat:_:turn", { chat_id: chat.id, task_id: created.id, phase: "started" });
    expect(provider.instances.find((item) => item.label === created.title)?.state).toBe("running");
    emit("chat:_:task", { ...original, status: "ended", ended_at: 3 });
    expect(provider.instances.map((item) => item.label)).toEqual([created.title]);

    laterChats.resolve({ chats: [chat], active_chat_id: "" });
    laterTasks.resolve({ tasks: [{ ...created, running: true }], has_more: false });
  });

  it("keeps the current Dock after a failed refresh and retries automatically", async () => {
    vi.useFakeTimers();
    vi.spyOn(console, "error").mockImplementation(() => undefined);
    const chat = makeChat("retry-chat");
    const recovered = makeTask("retry-task", chat.id);
    let chatReads = 0;
    let taskReads = 0;
    const { provider } = fixture(async (channel) => {
      if (channel === "chat:_:chats:list") {
        chatReads += 1;
        if (chatReads === 1) throw new Error("temporary read failure");
        return { chats: [chat], active_chat_id: "" };
      }
      if (channel === "chat:_:tasks:list") {
        taskReads += 1;
        return { tasks: taskReads === 1 ? [] : [recovered], has_more: false };
      }
      throw new Error(`unexpected RPC ${channel}`);
    });
    await flushMicrotasks();
    expect(provider.instances).toEqual([]);
    expect(taskReads).toBe(1);

    await vi.advanceTimersByTimeAsync(1000);
    await flushMicrotasks();
    expect(taskReads).toBe(2);
    expect(provider.instances.map((item) => item.label)).toEqual([recovered.title]);
  });
});
