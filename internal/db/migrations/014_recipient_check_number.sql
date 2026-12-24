-- A check now shows the bank's name for a number, and saving needs a recent check of that same
-- number, so the number is kept with each check. Older rows have none and allow no save.
ALTER TABLE recipient_checks ADD COLUMN channel text, ADD COLUMN account_number text;
CREATE INDEX recipient_checks_sender_number ON recipient_checks (sender_id, channel, account_number, checked_at);
