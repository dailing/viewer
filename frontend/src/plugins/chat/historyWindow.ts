export interface ReadingAnchor {
  createdAt: number;
  messageId: string;
}

export interface HistoryMessage {
  id: string;
  created_at: number;
  deleted?: boolean;
}

export const MESSAGE_WINDOW_LIMIT = 300;

export type MessageWindowEviction = "older" | "newer";

/** Keep one ordered, bounded sliding window per Task. Ordinary updates evict
 * the old edge; backward pagination evicts the new edge so both history
 * cursors remain reachable without growing the DOM indefinitely. */
export function mergeMessageWindow<T extends HistoryMessage>(current: readonly T[], incoming: readonly T[], limit = MESSAGE_WINDOW_LIMIT, evict: MessageWindowEviction = "older"): { messages: T[]; evictedOlder: boolean; evictedNewer: boolean } {
  const byId = new Map(current.map((message) => [message.id, message]));
  for (const message of incoming) {
    if (message.deleted) byId.delete(message.id);
    else byId.set(message.id, message);
  }
  const ordered = [...byId.values()].sort((a, b) => a.created_at - b.created_at || a.id.localeCompare(b.id));
  const evicted = ordered.length > limit;
  return {
    messages: evict === "newer" ? ordered.slice(0, limit) : ordered.slice(-limit),
    evictedOlder: evicted && evict === "older",
    evictedNewer: evicted && evict === "newer",
  };
}

export function readingAnchor(value: unknown, taskId: string): ReadingAnchor | undefined {
  if (!taskId || value === null || typeof value !== "object") return undefined;
  const candidate = (value as Record<string, unknown>)[taskId];
  if (candidate === null || typeof candidate !== "object") return undefined;
  const anchor = candidate as Record<string, unknown>;
  return typeof anchor.createdAt === "number" && Number.isFinite(anchor.createdAt) && anchor.createdAt > 0 && typeof anchor.messageId === "string" && anchor.messageId !== ""
    ? { createdAt: anchor.createdAt, messageId: anchor.messageId }
    : undefined;
}

function sourceAnchorKey(viewKey: string): string {
  return `viewer:chat:${viewKey}:sourceAnchor`;
}

/** Explicit Decision-source navigation is a one-shot handoff. Ordinary Task
 * opens never persist or restore the reader's scroll position. */
export function storeTaskSourceAnchor(viewKey: string, taskId: string, anchor: ReadingAnchor): void {
  localStorage.setItem(sourceAnchorKey(viewKey), JSON.stringify({ taskId, anchor }));
}

export function takeTaskSourceAnchor(viewKey: string, taskId: string): ReadingAnchor | undefined {
  const key = sourceAnchorKey(viewKey);
  const raw = localStorage.getItem(key);
  if (raw === null) return undefined;
  localStorage.removeItem(key);
  try {
    const value = JSON.parse(raw) as { taskId?: unknown; anchor?: unknown };
    if (value.taskId !== taskId) return undefined;
    return readingAnchor({ [taskId]: value.anchor }, taskId);
  } catch {
    return undefined;
  }
}
