/** One merged, time-sorted Order 360 item (#217). */

/** Who a timeline item came from: the service that owns the data. */
export const TIMELINE_SOURCES = ['ORDER', 'PAYMENT', 'DELIVERY', 'NOTIFICATION', 'STAFF_NOTE'] as const;
export type TimelineSource = (typeof TIMELINE_SOURCES)[number];

export interface TimelineItem {
  at: string;
  source: TimelineSource;
  /** Free-form type per source, e.g. `status:CONFIRMED`, `payment:COMPLETED`, `notification:ORDER_CONFIRMED`. */
  type: string;
  /** Who did it, as far as the source records it; null when the source has no actor. */
  actor: { type: string; id: string | null } | null;
  details: Record<string, unknown>;
}
