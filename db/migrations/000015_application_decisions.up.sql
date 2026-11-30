-- Application notifications take the reason of the transition that caused
-- them from the status history written in the same transaction, so requests
-- for more information carry the organization's message too. decision_reason
-- stays the fallback for transitions that write no history.
CREATE OR REPLACE FUNCTION notify_application_participants() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE details jsonb;
BEGIN
    IF TG_OP = 'UPDATE' AND NEW.status IS NOT DISTINCT FROM OLD.status THEN RETURN NEW; END IF;
    details := jsonb_build_object(
        'animal_name', (SELECT name FROM animals WHERE id = NEW.animal_id),
        'adopter_name', (SELECT display_name FROM users WHERE id = NEW.adopter_id),
        'reason', COALESCE(
            (SELECT h.reason FROM application_status_history h
             WHERE h.application_id = NEW.id AND h.to_status = NEW.status AND h.created_at = now()
             ORDER BY h.id DESC LIMIT 1),
            NEW.decision_reason),
        'previous_status', CASE WHEN TG_OP = 'UPDATE' THEN OLD.status END);
    INSERT INTO notifications(user_id, kind, subject_id, organization_id, audience, event, data, animal_id, person_id)
    SELECT NEW.adopter_id, 'application', NEW.id, NEW.organization_id, 'requester', NEW.status, details, NEW.animal_id, NEW.adopter_id
    UNION SELECT user_id, 'application', NEW.id, NEW.organization_id, 'organization', NEW.status, details, NEW.animal_id, NEW.adopter_id
    FROM organization_members WHERE organization_id = NEW.organization_id AND status = 'active' AND user_id <> NEW.adopter_id;
    RETURN NEW;
END $$;

-- Rejections now close the adopter conversation, as withdrawals and
-- cancellations already did; close the ones left open before.
UPDATE conversations c
SET status = 'closed', closed_by = a.decided_by, closed_at = COALESCE(a.decided_at, now())
FROM adoption_applications a
WHERE c.application_id = a.id AND c.status = 'open'
  AND a.status IN ('rejected', 'withdrawn', 'cancelled');
