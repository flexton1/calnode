-- +goose Up
-- Invite acceptance checks: some time after a booking is made, look at whether the booker
-- accepted the calendar invite, email them if not, check again, and optionally cancel.
-- Off by default, so upgrading never starts emailing or cancelling anyone's bookers.
ALTER TABLE event_types ADD COLUMN acceptance_enabled INTEGER NOT NULL DEFAULT 0;
-- JSON array of minutes, one entry per nudge: the first counts from the booking, each later
-- one from the nudge before it. Default: 30 minutes, then 3 hours after that.
ALTER TABLE event_types ADD COLUMN acceptance_nudge_minutes TEXT NOT NULL DEFAULT '[30,180]';
-- Minutes from the last nudge to the final check, which cancels the booking if it is still
-- not accepted. 0 = never cancel.
ALTER TABLE event_types ADD COLUMN acceptance_cancel_after_minutes INTEGER NOT NULL DEFAULT 180;
-- Keep nudges and the cancellation inside the booker's daytime, so a booking made at 22:00
-- is not cancelled at 04:30 while they sleep.
ALTER TABLE event_types ADD COLUMN acceptance_daytime_only INTEGER NOT NULL DEFAULT 1;
ALTER TABLE event_types ADD COLUMN subj_acceptance TEXT;
ALTER TABLE event_types ADD COLUMN msg_acceptance TEXT;

-- +goose Down
ALTER TABLE event_types DROP COLUMN msg_acceptance;
ALTER TABLE event_types DROP COLUMN subj_acceptance;
ALTER TABLE event_types DROP COLUMN acceptance_daytime_only;
ALTER TABLE event_types DROP COLUMN acceptance_cancel_after_minutes;
ALTER TABLE event_types DROP COLUMN acceptance_nudge_minutes;
ALTER TABLE event_types DROP COLUMN acceptance_enabled;
