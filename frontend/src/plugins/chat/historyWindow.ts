import {
  clearReadingPosition,
  readReadingPosition,
  readingPositionKey,
  writeReadingPosition,
} from "../../shell/readingPositions";

export interface ReadingAnchor {
  createdAt: number;
  messageId: string;
  /** Viewport-relative offset; omitted for centered Decision-source jumps. */
  offset?: number;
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

function parseReadingAnchor(value: unknown): ReadingAnchor | undefined {
  if (value === null || typeof value !== "object") return undefined;
  const anchor = value as Record<string, unknown>;
  if (typeof anchor.createdAt !== "number" || !Number.isFinite(anchor.createdAt) || anchor.createdAt <= 0) return undefined;
  if (typeof anchor.messageId !== "string" || anchor.messageId === "") return undefined;
  if (anchor.offset !== undefined && (typeof anchor.offset !== "number" || !Number.isFinite(anchor.offset))) return undefined;
  return { createdAt: anchor.createdAt, messageId: anchor.messageId, offset: anchor.offset };
}

export function readingAnchor(value: unknown, taskId: string): ReadingAnchor | undefined {
  if (!taskId || value === null || typeof value !== "object") return undefined;
  return parseReadingAnchor((value as Record<string, unknown>)[taskId]);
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

function readingPositionStorageKey(taskId: string): string {
  return readingPositionKey("chat", taskId);
}

/** Ordinary reading positions are persistent suggestions, never automatic
 * navigation. Only the explicit return button consumes them. */
export function loadTaskReadingPosition(taskId: string): ReadingAnchor | undefined {
  if (!taskId) return undefined;
  return readReadingPosition(readingPositionStorageKey(taskId), parseReadingAnchor);
}

export function storeTaskReadingPosition(taskId: string, anchor: ReadingAnchor): void {
  if (!taskId) return;
  writeReadingPosition(readingPositionStorageKey(taskId), anchor);
}

export function clearTaskReadingPosition(taskId: string): void {
  if (taskId) clearReadingPosition(readingPositionStorageKey(taskId));
}
