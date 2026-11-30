-- Restores the previous application notification trigger. Conversations closed
-- by the up migration stay closed.
CREATE OR REPLACE FUNCTION notify_application_participants() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE details jsonb;
BEGIN
    IF TG_OP = 'UPDATE' AND NEW.status IS NOT DISTINCT FROM OLD.status THEN RETURN NEW; END IF;
    details := jsonb_build_object(
        'animal_name', (SELECT name FROM animals WHERE id = NEW.animal_id),
        'adopter_name', (SELECT display_name FROM users WHERE id = NEW.adopter_id),
        'reason', NEW.decision_reason,
        'previous_status', CASE WHEN TG_OP = 'UPDATE' THEN OLD.status END);
    INSERT INTO notifications(user_id, kind, subject_id, organization_id, audience, event, data, animal_id, person_id)
    SELECT NEW.adopter_id, 'application', NEW.id, NEW.organization_id, 'requester', NEW.status, details, NEW.animal_id, NEW.adopter_id
    UNION SELECT user_id, 'application', NEW.id, NEW.organization_id, 'organization', NEW.status, details, NEW.animal_id, NEW.adopter_id
    FROM organization_members WHERE organization_id = NEW.organization_id AND status = 'active' AND user_id <> NEW.adopter_id;
    RETURN NEW;
END $$;
