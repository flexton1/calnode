-- +goose Up
ALTER TABLE webhooks ADD COLUMN format TEXT NOT NULL DEFAULT 'calnode'
    CHECK (format IN ('calnode', 'calendly'));
ALTER TABLE webhooks ADD COLUMN event_type_ids TEXT NOT NULL DEFAULT '[]';

-- +goose Down
-- Cancel queued work for subscriptions the older workers cannot enforce.
DELETE FROM jobs
WHERE type = 'webhook.deliver' AND status IN ('pending', 'running')
  AND CASE WHEN json_valid(payload) THEN json_extract(payload, '$.webhook_delivery_id') END IN (
      SELECT d.id FROM webhook_deliveries d JOIN webhooks w ON w.id = d.webhook_id
      WHERE w.format = 'calendly' OR w.event_type_ids <> '[]'
  );
DELETE FROM webhook_deliveries
WHERE status = 'pending'
  AND webhook_id IN (SELECT id FROM webhooks WHERE format = 'calendly' OR event_type_ids <> '[]');
UPDATE webhooks SET is_active = 0 WHERE format = 'calendly' OR event_type_ids <> '[]';
ALTER TABLE webhooks DROP COLUMN event_type_ids;
ALTER TABLE webhooks DROP COLUMN format;
