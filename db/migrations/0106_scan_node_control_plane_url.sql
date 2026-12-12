ALTER TABLE scan_nodes
    ADD COLUMN IF NOT EXISTS control_plane_url TEXT NOT NULL DEFAULT '';
