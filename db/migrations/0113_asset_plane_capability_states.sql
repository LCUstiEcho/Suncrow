-- Distinguish settled-empty and disabled directory capabilities from
-- not-configured or ready states. Existing rows keep their current meaning.

DO $$
DECLARE
    constraint_row RECORD;
BEGIN
    FOR constraint_row IN
        SELECT conname
        FROM pg_constraint
        WHERE conrelid = 'asset_plane_capabilities'::regclass
          AND contype = 'c'
          AND pg_get_constraintdef(oid) ILIKE '%state%'
          AND pg_get_constraintdef(oid) ILIKE '%not_configured%'
    LOOP
        EXECUTE format('ALTER TABLE asset_plane_capabilities DROP CONSTRAINT %I', constraint_row.conname);
    END LOOP;
    ALTER TABLE asset_plane_capabilities
        ADD CONSTRAINT ck_asset_plane_capabilities_state
        CHECK (state IN (
            'not_configured',
            'configured_not_synced',
            'syncing',
            'ready',
            'empty',
            'stale',
            'error',
            'disabled',
            'unsupported'
        ));
END $$;
