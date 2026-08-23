-- btree_gist is required so the exclusion constraint on
-- inventory_allocations can combine an equality column (inventory_id)
-- with a range-overlap column (segment_range) in a single GiST index.
CREATE EXTENSION IF NOT EXISTS btree_gist;

-- pgcrypto provides gen_random_uuid() for UUID primary keys.
CREATE EXTENSION IF NOT EXISTS pgcrypto;
