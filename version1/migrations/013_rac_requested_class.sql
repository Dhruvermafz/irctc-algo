-- Adds requested_class to rac_entries, mirroring waitlist_entries. This
-- lets rac.PromotionWorker read each entry's requested class directly
-- (per-entry) instead of a single worker-wide parameter that would be
-- wrong whenever queued passengers want different classes -- see the
-- same fix applied to journey segment sourcing in
-- internal/waitlist/waitlist.go and internal/rac/rac.go (both now read
-- the segment from the entry's own reservation record instead of a
-- worker-wide parameter).
ALTER TABLE rac_entries ADD COLUMN requested_class VARCHAR(20);
