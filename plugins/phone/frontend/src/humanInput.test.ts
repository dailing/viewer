import { describe, expect, it, vi } from "vitest";
import { HumanInputController } from "./humanInput";

interface TestEvent { type: string }
function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((resolvePromise) => { resolve = resolvePromise; });
  return { promise, resolve };
}

describe("Phone HumanInputController", () => {
  it("holds the first gesture until control arrives and preserves order", async () => {
    const control = deferred<boolean>();
    const acquire = vi.fn().mockImplementationOnce(() => control.promise).mockResolvedValue(true);
    const delivered: string[] = [];
    const controller = new HumanInputController<TestEvent>(acquire, async (event) => { delivered.push(event.type); });
    const tap = controller.send({ type: "tap" });
    const key = controller.send({ type: "key" });
    await Promise.resolve();
    expect(delivered).toEqual([]);
    control.resolve(true);
    await expect(Promise.all([tap, key])).resolves.toEqual([true, true]);
    expect(delivered).toEqual(["tap", "key"]);
  });

  it("allows a later retry after control is rejected", async () => {
    const acquire = vi.fn().mockResolvedValueOnce(false).mockResolvedValueOnce(true);
    const delivered: string[] = [];
    const controller = new HumanInputController<TestEvent>(acquire, async (event) => { delivered.push(event.type); });
    await expect(controller.send({ type: "tap" })).resolves.toBe(false);
    await expect(controller.send({ type: "swipe" })).resolves.toBe(true);
    expect(delivered).toEqual(["swipe"]);
  });

  it("does not overtake an action that is still in flight", async () => {
    const delivery = deferred<void>();
    const delivered: string[] = [];
    const controller = new HumanInputController<TestEvent>(() => Promise.resolve(true), async (event) => {
      delivered.push(event.type);
      if (event.type === "tap") await delivery.promise;
    });
    const tap = controller.send({ type: "tap" });
    const type = controller.send({ type: "type" });
    await vi.waitFor(() => expect(delivered).toEqual(["tap"]));
    delivery.resolve();
    await Promise.all([tap, type]);
    expect(delivered).toEqual(["tap", "type"]);
  });
});
