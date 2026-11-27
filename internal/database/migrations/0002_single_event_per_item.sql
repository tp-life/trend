-- A source item must belong to exactly one event. This prevents duplicate
-- links when an item is reprocessed and lands in a gray zone, and keeps merge/
-- split corrections deterministic.
--
-- Clean up pre-existing duplicate links conservatively: keep the earliest
-- assignment, then remove events that no longer have any items.
DELETE FROM event_items a
USING event_items b
WHERE a.source_item_id = b.source_item_id
  AND a.event_id <> b.event_id
  AND (a.assigned_at, a.event_id::text) > (b.assigned_at, b.event_id::text);

CREATE UNIQUE INDEX IF NOT EXISTS idx_event_items_one_event
  ON event_items(source_item_id);

DELETE FROM events e
WHERE NOT EXISTS (SELECT 1 FROM event_items ei WHERE ei.event_id = e.id);
