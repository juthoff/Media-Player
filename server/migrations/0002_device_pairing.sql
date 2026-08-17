-- 0002_device_pairing.sql
--
-- What this changes: adds the two tables device pairing needs — device, one row
-- per credential the household has issued, and pairing_attempt, one row per
-- attempt in flight. Nothing existing is altered.
--
-- Why now: 0001 left both out deliberately, saying device tokens "depend on how
-- pairing works" and that adding a table is the cheap direction. The contract
-- settled that shape, so this is that table.
--
-- Ordering constraints: device is created before pairing_attempt, which
-- references it. There is no backfill — nothing has paired, because until this
-- migration there was nowhere to record that it had.
--
-- The conventions of 0001 apply unchanged: STRICT, opaque TEXT identifiers,
-- RFC 3339 UTC text timestamps, named unique indexes, and no triggers.

-- device is one credential the household has issued, or is about to.
--
-- Two states, distinguished by token_hash rather than by a status column.
-- Approving a pairing attempt mints this row with no token; the claim that
-- follows fills token_hash and paired_at together. Both are therefore nullable,
-- and a row with neither is the approved-but-unclaimed device the contract
-- requires listDevices to show and revokeDevice to reach — a mis-approval has to
-- be undoable before the device it approved ever polls.
--
-- token_hash is a hash and never a token. The server keeps no copy of what it
-- issued: a lost token is revoked and re-paired rather than recovered, which is
-- what the contract means by "this response is the sole copy". The column is
-- what a request is authenticated against, by hashing the presented token and
-- looking the result up — never by reading candidates out and comparing them,
-- which is also why the hash is a plain SHA-256 rather than a password hash with
-- a per-row salt. A device token is 128 bits from a cryptographic source, so
-- there is no dictionary for a salt to defeat, and a salt would make the lookup
-- a scan.
--
-- last_seen_at is what tells an operator which device to revoke: a paired one
-- that has gone quiet is the one nobody can find any more. It is null until the
-- device makes its first authenticated request.
CREATE TABLE device (
  id           TEXT NOT NULL PRIMARY KEY,
  name         TEXT NOT NULL,
  token_hash   TEXT,
  created_at   TEXT NOT NULL,
  paired_at    TEXT,
  last_seen_at TEXT
) STRICT;

-- Unique rather than merely indexed, and the index is the authentication path
-- rather than a lookup convenience: it is what makes "match by looking the hash
-- up" one indexed read. Uniqueness costs nothing over 128-bit tokens and refuses
-- the one state that would make authentication ambiguous. SQLite treats NULLs as
-- distinct in a unique index, so any number of approved-but-unclaimed devices
-- coexist.
CREATE UNIQUE INDEX device_token_hash_unique ON device (token_hash);

-- listDevices is newest first, including the unclaimed rows, so the ordering
-- key is created_at rather than paired_at — paired_at is null on exactly the
-- rows an operator is most likely to be looking for.
CREATE INDEX device_created_at ON device (created_at DESC);

-- pairing_attempt is one pairing in flight: opened by startPairing, resolved by
-- approvePairing, and consumed by the claimPairing that carries the token.
--
-- device_id IS the approval state; there is no status column to disagree with
-- it. Approving is what creates the device row this attempt will hand a token
-- to, so an attempt with a device is approved and one without is still waiting,
-- and the two facts cannot drift apart. ON DELETE CASCADE is the other half:
-- revoking an approved-but-unclaimed device deletes this row with it, so an undo
-- does not leave an attempt that is still claimable.
--
-- Both codes are stored as hashes, and both are credentials while the attempt is
-- open. That the device code is one is obvious — whoever holds it receives the
-- token. The user code is one too: it is what an approval names, so anyone who
-- learns it before the household reads it aloud can have that attempt approved
-- in place of the device standing in the room. Neither is ever needed back in
-- the clear, because approvePairing hashes what it was given and looks that up,
-- exactly as authentication does with a token.
--
-- Hashing the user code is also how the contract's constant-time comparison is
-- met on a value a database index has to find: the comparison is over a digest,
-- so what an equality test's timing could reveal is nothing about the code.
--
-- expires_at is written from the server's clock and is only ever compared
-- against the server's clock; nothing a caller restates reaches it. An attempt
-- past it is deleted rather than merely refused, so an abandoned pairing does
-- not hold its user code against the uniqueness rule below for ever.
CREATE TABLE pairing_attempt (
  id               TEXT NOT NULL PRIMARY KEY,
  device_name      TEXT NOT NULL,
  user_code_hash   TEXT NOT NULL,
  device_code_hash TEXT NOT NULL,
  device_id        TEXT REFERENCES device (id) ON DELETE CASCADE,
  created_at       TEXT NOT NULL,
  expires_at       TEXT NOT NULL
) STRICT;

-- The contract requires the user code to be unique "across every attempt that is
-- open or approved but unclaimed", and this index is exactly that set: a claimed
-- attempt is deleted by the claim, and an expired one is purged, so every row
-- that exists is in it. Without uniqueness, flooding the server with attempts
-- eventually lands one that collides with the code a household is about to read
-- aloud, and the approval goes to the wrong device. Generation retries on the
-- constraint violation rather than checking first, which is what makes two
-- concurrent startPairing calls safe. Unique on the hash rather than on the code
-- says the same thing: SHA-256 is injective for every input this server will
-- ever put through it.
CREATE UNIQUE INDEX pairing_attempt_user_code_unique ON pairing_attempt (user_code_hash);

-- The claim looks an attempt up by this and by nothing else, so it is indexed
-- for the same reason device_token_hash_unique is. Unique because two attempts
-- sharing a device code would make the single conditional write that consumes an
-- attempt ambiguous about which one it consumed.
CREATE UNIQUE INDEX pairing_attempt_device_code_unique ON pairing_attempt (device_code_hash);

-- The purge runs on every attempt opened, so it is the one query here that scans
-- by time rather than by a code.
CREATE INDEX pairing_attempt_expires_at ON pairing_attempt (expires_at);
