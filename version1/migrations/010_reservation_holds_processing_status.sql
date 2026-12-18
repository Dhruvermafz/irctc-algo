-- Widens reservation_holds.status to include PROCESSING, the transient
-- claim marker used by reservation.ExpireWorker.SweepOnce's atomic
-- SKIP LOCKED claim step (internal/reservation/expire.go). Kept as its own
-- migration rather than silently editing 005 in place, so a database that
-- already ran 005 can still apply this incrementally.
ALTER TABLE reservation_holds DROP CONSTRAINT reservation_holds_status_check;
ALTER TABLE reservation_holds
    ADD CONSTRAINT reservation_holds_status_check
    CHECK (status IN ('ACTIVE','PROCESSING','CONVERTED','EXPIRED','CANCELLED'));
