import type { Status } from "./api";

export const STATUS_NAMES: Record<Status, string> = {
  todo: "To do",
  in_progress: "In progress",
  in_review: "In review",
  done: "Done",
  dropped: "Dropped",
};

export const BOARD_STATUSES: Status[] = ["todo", "in_progress", "in_review", "done"];

// The board's Done column lists recent work unless every done item is asked
// for: a long-lived tracker has hundreds, and the column is for "what just
// shipped".
export const RECENT_DONE_DAYS = 14;

export function recentlyDone(done: string | undefined, closedAt: string | undefined, now = new Date()): boolean {
  const when = done ? new Date(done + "T23:59:59") : closedAt ? new Date(closedAt) : null;
  if (!when || Number.isNaN(when.getTime())) return true;
  return now.getTime() - when.getTime() <= RECENT_DONE_DAYS * 24 * 60 * 60 * 1000;
}
