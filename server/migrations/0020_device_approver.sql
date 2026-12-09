-- 0020_device_approver.sql
--
-- What this changes: two nullable columns, device.approver_user_id and
-- device.approver_name. No row is altered.
--
-- Why: issue #1295, ADR 0038. A Home Assistant user reaching approvePairing
-- through Ingress may approve a device instead of the admin token, and the
-- device records who that was, so an administrator reading listDevices can see
-- who let a device in before revoking it. approver_user_id is the user's Home
-- Assistant id (X-Remote-User-Id), approver_name their login name reduced to one
-- line of visible text (X-Remote-User-Name), or the id when it was missing.
--
-- Both are NULL, together, for a device the admin token approved or an operator
-- issued — every row before this migration among them. The server writes both
-- or neither: the one writer is mintDevice, which takes both from one
-- library.Approver. Nothing here checks it; a reader treats a row without an id
-- as approved by no one, whatever its name column holds.
--
-- Backfill: none. No device before this migration was approved by a Home
-- Assistant user.
--
-- Ordering: after 0002, which creates device.

ALTER TABLE device ADD COLUMN approver_user_id TEXT;
ALTER TABLE device ADD COLUMN approver_name TEXT;
