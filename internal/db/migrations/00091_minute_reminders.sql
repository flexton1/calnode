-- +goose Up
ALTER TABLE event_types ADD COLUMN reminders_configured INTEGER NOT NULL DEFAULT 0
    CHECK (reminders_configured IN (0, 1));

CREATE TABLE event_type_reminders_minutes (
    id             TEXT PRIMARY KEY,
    event_type_id  TEXT NOT NULL REFERENCES event_types(id) ON DELETE CASCADE,
    minutes_before INTEGER NOT NULL CHECK (minutes_before > 0),
    UNIQUE (event_type_id, minutes_before)
);

INSERT INTO event_type_reminders_minutes (id, event_type_id, minutes_before)
SELECT id, event_type_id, hours_before * 60 FROM event_type_reminders;

DROP TABLE event_type_reminders;
ALTER TABLE event_type_reminders_minutes RENAME TO event_type_reminders;

UPDATE event_types SET reminders_configured = 1
WHERE id IN (SELECT event_type_id FROM event_type_reminders);

CREATE INDEX idx_jobs_reminder_booking ON jobs (json_extract(payload, '$.booking_id'))
WHERE type = 'reminder.send' AND json_valid(payload);

-- Replace queued reminders for upcoming bookings that used the old 24-hour default.
DELETE FROM jobs
WHERE type = 'reminder.send' AND json_valid(payload) AND status = 'pending'
  AND json_extract(payload, '$.minutes_before') IS NULL
  AND COALESCE(json_extract(payload, '$.hours_before'), 24) = 24
  AND json_extract(payload, '$.booking_id') IN (
    SELECT b.id FROM bookings b JOIN event_types et ON et.id = b.event_type_id
    WHERE b.start_at >= strftime('%Y-%m-%dT%H:%M:%S', 'now')
      AND et.reminders_configured = 0
  );

-- The old reschedule committed before it replaced reminder jobs. A stale job
-- must not inherit the new slot and block the backfill. Unattempted jobs were
-- queued for their nominal time or for immediately after creation within grace.
WITH legacy AS (
    SELECT j.id, j.attempts, unixepoch(j.run_at) AS run_at, unixepoch(j.created_at) AS created_at,
           unixepoch(b.start_at) - 3600 * COALESCE(json_extract(j.payload, '$.hours_before'), 24) AS due,
           EXISTS (SELECT 1 FROM booking_reschedules r WHERE r.booking_id = b.id
                   AND unixepoch(r.moved_at) > unixepoch(j.created_at)) AS moved_since_queue
    FROM jobs j JOIN bookings b ON b.id = json_extract(j.payload, '$.booking_id')
    WHERE j.type = 'reminder.send' AND json_valid(j.payload) AND j.status IN ('pending', 'running')
      AND json_extract(j.payload, '$.minutes_before') IS NULL
      AND json_extract(j.payload, '$.start_at') IS NULL
      AND b.start_at >= strftime('%Y-%m-%dT%H:%M:%S', 'now')
)
DELETE FROM jobs WHERE id IN (
    SELECT id FROM legacy WHERE run_at < due OR (run_at > due AND (
        moved_since_queue OR (attempts = 0 AND (run_at > due + 300 OR abs(run_at - created_at) > 1))
    ))
);

-- Record the time on the remaining legacy jobs for future reschedules.
UPDATE jobs AS j SET payload = json_set(j.payload, '$.start_at', b.start_at,
    '$.hours_before', COALESCE(json_extract(j.payload, '$.hours_before'), 24))
FROM bookings b
WHERE j.type = 'reminder.send' AND json_valid(j.payload) AND j.status IN ('pending', 'running')
  AND json_extract(j.payload, '$.minutes_before') IS NULL
  AND json_extract(j.payload, '$.start_at') IS NULL
  AND b.id = json_extract(j.payload, '$.booking_id');

-- Backfill missing reminders for upcoming bookings using the same job identity
-- and grace period as the booking scheduler. Existing jobs keep their state.
-- Stripe holds are confirmed only for slot occupancy.
WITH defaults(minutes) AS (VALUES (180), (30)), upcoming AS (
    SELECT b.id, b.start_at, b.event_type_id, et.reminders_configured
    FROM bookings b JOIN event_types et ON et.id = b.event_type_id
    WHERE b.start_at >= strftime('%Y-%m-%dT%H:%M:%S', 'now')
      AND unixepoch(b.start_at, 'subsec') > unixepoch('now', 'subsec')
      AND b.status = 'confirmed' AND b.payment_status IN ('none', 'paid')
), scheduled AS (
    SELECT id, start_at, minutes FROM upcoming CROSS JOIN defaults WHERE reminders_configured = 0
    UNION ALL
    SELECT b.id, b.start_at, r.minutes_before FROM upcoming b
    JOIN event_type_reminders r ON r.event_type_id = b.event_type_id WHERE b.reminders_configured = 1
), eligible AS (
    SELECT id, start_at, minutes, unixepoch(start_at) - minutes * 60 AS due FROM scheduled
)
INSERT INTO jobs (id, type, payload, run_at)
SELECT 'reminder.send|' || id || '|' || minutes || '|' || start_at,
       'reminder.send',
       json_object('booking_id', id, 'minutes_before', minutes, 'start_at', start_at),
       strftime('%Y-%m-%dT%H:%M:%SZ', max(due, unixepoch('now')), 'unixepoch')
FROM eligible e
WHERE due >= unixepoch('now') - 300
  AND NOT EXISTS (
    SELECT 1 FROM jobs j
    WHERE j.type = 'reminder.send' AND json_valid(j.payload)
      AND json_extract(j.payload, '$.booking_id') = e.id
      AND COALESCE(json_extract(j.payload, '$.minutes_before'), json_extract(j.payload, '$.hours_before') * 60, 1440) = e.minutes
      AND (json_extract(j.payload, '$.start_at') = e.start_at OR (
          json_extract(j.payload, '$.start_at') IS NULL AND unixepoch(j.run_at) >= e.due
      ))
  )
ON CONFLICT DO NOTHING;

-- +goose Down
DROP INDEX idx_jobs_reminder_booking;

DELETE FROM jobs
WHERE type = 'reminder.send' AND json_valid(payload) AND status IN ('pending', 'running')
  AND json_extract(payload, '$.minutes_before') % 60 != 0;

UPDATE jobs SET payload = json_set(json_remove(payload, '$.minutes_before'),
    '$.hours_before', json_extract(payload, '$.minutes_before') / 60)
WHERE type = 'reminder.send' AND json_valid(payload) AND status IN ('pending', 'running')
  AND json_extract(payload, '$.minutes_before') IS NOT NULL;

CREATE TABLE event_type_reminders_hours (
    id            TEXT PRIMARY KEY,
    event_type_id TEXT NOT NULL REFERENCES event_types(id) ON DELETE CASCADE,
    hours_before  INTEGER NOT NULL CHECK (hours_before > 0),
    UNIQUE (event_type_id, hours_before)
);

INSERT INTO event_type_reminders_hours (id, event_type_id, hours_before)
SELECT id, event_type_id, minutes_before / 60 FROM event_type_reminders WHERE minutes_before % 60 = 0;

DROP TABLE event_type_reminders;
ALTER TABLE event_type_reminders_hours RENAME TO event_type_reminders;
ALTER TABLE event_types DROP COLUMN reminders_configured;
