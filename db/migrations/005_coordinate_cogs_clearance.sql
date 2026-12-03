BEGIN;

-- Clearance readers hold FOR SHARE on the advocate until they commit.
-- Lock both owners on reassignment; INSERT must participate even if no facts exist yet.
CREATE FUNCTION coordinate_cogs_clearance_write()
RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    old_id uuid;
    new_id uuid;
    old_complaint_id uuid;
    new_complaint_id uuid;
    complaint_owner record;
BEGIN
    IF TG_TABLE_NAME = 'complaint_allegations' THEN
        IF TG_OP <> 'INSERT' THEN
            old_complaint_id := OLD.complaint_id;
        END IF;
        IF TG_OP <> 'DELETE' THEN
            new_complaint_id := NEW.complaint_id;
        END IF;

        -- Keep the parent mapping stable until the allegation write commits.
        FOR complaint_owner IN
            SELECT complaint_id, primary_advocate_id FROM complaints
            WHERE complaint_id IN (old_complaint_id, new_complaint_id)
            ORDER BY complaint_id FOR SHARE
        LOOP
            IF complaint_owner.complaint_id = old_complaint_id THEN
                old_id := complaint_owner.primary_advocate_id;
            END IF;
            IF complaint_owner.complaint_id = new_complaint_id THEN
                new_id := complaint_owner.primary_advocate_id;
            END IF;
        END LOOP;
    ELSIF TG_TABLE_NAME = 'complaints' THEN
        IF TG_OP <> 'INSERT' THEN
            old_id := OLD.primary_advocate_id;
        END IF;
        IF TG_OP <> 'DELETE' THEN
            new_id := NEW.primary_advocate_id;
        END IF;
    ELSE
        IF TG_OP <> 'INSERT' THEN
            old_id := OLD.advocate_id;
        END IF;
        IF TG_OP <> 'DELETE' THEN
            new_id := NEW.advocate_id;
        END IF;
    END IF;

    PERFORM advocate_id FROM advocates WHERE advocate_id IN (old_id, new_id)
        ORDER BY advocate_id FOR NO KEY UPDATE;

    IF TG_OP = 'DELETE' THEN
        RETURN OLD;
    END IF;
    RETURN NEW;
END;
$$;

-- Advocate updates already conflict with the reader's row lock.
CREATE TRIGGER cogs_clearance_complaint_write
    BEFORE INSERT OR UPDATE OF primary_advocate_id, current_state OR DELETE ON complaints
    FOR EACH ROW EXECUTE FUNCTION coordinate_cogs_clearance_write();
CREATE TRIGGER cogs_clearance_allegation_write
    BEFORE INSERT OR UPDATE OF complaint_id, soppec_code, outcome_status OR DELETE ON complaint_allegations
    FOR EACH ROW EXECUTE FUNCTION coordinate_cogs_clearance_write();
CREATE TRIGGER cogs_clearance_sanction_write
    BEFORE INSERT OR UPDATE OR DELETE ON advocate_sanctions
    FOR EACH ROW EXECUTE FUNCTION coordinate_cogs_clearance_write();

COMMIT;
