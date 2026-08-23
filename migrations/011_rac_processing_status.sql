-- Widens rac_entries.status to include PROCESSING, the transient claim
-- marker used by rac.PromotionWorker.SweepOnce's atomic SKIP LOCKED claim
-- step (internal/rac/rac.go) -- mirrors migration 010's fix for
-- reservation_holds. Kept as its own incremental migration for the same
-- reason: a database that already ran 007 can still apply this on top.
ALTER TABLE rac_entries DROP CONSTRAINT rac_entries_status_check;
ALTER TABLE rac_entries
    ADD CONSTRAINT rac_entries_status_check
    CHECK (status IN ('ACTIVE','PROCESSING','PROMOTED','CANCELLED','EXPIRED'));
