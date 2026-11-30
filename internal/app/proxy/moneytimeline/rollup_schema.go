package moneytimeline

// SlotMillis is the duration of a UTC rollup interval.
const SlotMillis int64 = 900_000

// RollupSchemaV12 is the immutable v12 layout. Amounts are stored separately
// from coverage counters; a known zero is different from missing evidence.
const RollupSchemaV12 = `
CREATE TABLE money_rollup (
 slot INTEGER NOT NULL, client TEXT NOT NULL, provider TEXT NOT NULL, model TEXT NOT NULL, currency TEXT NOT NULL,
 first_ms INTEGER NOT NULL, first_id TEXT NOT NULL, label TEXT NOT NULL,
 cost INTEGER NOT NULL, cost_count INTEGER NOT NULL, estimated INTEGER NOT NULL,
 plan_cost INTEGER NOT NULL, plan_count INTEGER NOT NULL, plan_known INTEGER NOT NULL,
 tokens INTEGER NOT NULL, input INTEGER NOT NULL, output INTEGER NOT NULL, cache_read INTEGER NOT NULL, cache_write INTEGER NOT NULL,
 token_known INTEGER NOT NULL, unknown_cost INTEGER NOT NULL, unknown_tokens INTEGER NOT NULL, plan INTEGER NOT NULL,
 projection INTEGER NOT NULL, -- 0: joint identity, 1: unscoped total
 PRIMARY KEY(projection, slot, client, provider, model, currency)
) WITHOUT ROWID;
CREATE TABLE money_rollup_dirty(slot INTEGER PRIMARY KEY, revision BLOB NOT NULL) WITHOUT ROWID;
CREATE TRIGGER money_rollup_insert AFTER INSERT ON money_history BEGIN
 INSERT INTO money_rollup_dirty VALUES (NEW.started/900000,randomblob(16))
 ON CONFLICT(slot) DO UPDATE SET revision=excluded.revision;
END;
CREATE TRIGGER money_rollup_update AFTER UPDATE ON money_history BEGIN
 INSERT INTO money_rollup_dirty VALUES (OLD.started/900000,randomblob(16))
 ON CONFLICT(slot) DO UPDATE SET revision=excluded.revision;
 INSERT INTO money_rollup_dirty SELECT NEW.started/900000,randomblob(16) WHERE OLD.started/900000 != NEW.started/900000
 ON CONFLICT(slot) DO UPDATE SET revision=excluded.revision;
END;
CREATE TRIGGER money_rollup_delete AFTER DELETE ON money_history BEGIN
 INSERT INTO money_rollup_dirty VALUES (OLD.started/900000,randomblob(16))
 ON CONFLICT(slot) DO UPDATE SET revision=excluded.revision;
END;
`

// SeedRollupV12 jumps from slot to slot using the covering started index. It
// neither visits every index entry nor touches the large JSON table pages.
// Slot zero includes negative timestamps above -900000 (SQLite rounds toward zero).
const SeedRollupV12 = `
WITH RECURSIVE slots(slot) AS (
 SELECT min(started)/900000 FROM money_history
 UNION ALL
 SELECT (SELECT started/900000 FROM money_history WHERE started >=
   CASE WHEN slots.slot<0 THEN slots.slot*900000+1 ELSE (slots.slot+1)*900000 END
   ORDER BY started LIMIT 1) FROM slots WHERE slot IS NOT NULL
)
INSERT INTO money_rollup_dirty SELECT slot,randomblob(16) FROM slots WHERE slot IS NOT NULL;
`
