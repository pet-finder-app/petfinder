-- Notifications record the animal they are about and the person who started
-- the case (adopter, surrender requester or a donor who is not anonymous), so
-- clients can show the animal's photo and the person's avatar.
ALTER TABLE notifications
    ADD COLUMN animal_id uuid REFERENCES animals(id),
    ADD COLUMN person_id uuid REFERENCES users(id);

UPDATE notifications n SET animal_id = a.animal_id, person_id = a.adopter_id
FROM adoption_applications a WHERE n.kind = 'application' AND a.id = n.subject_id;
UPDATE notifications n SET animal_id = a.animal_id, person_id = a.adopter_id
FROM appointments ap JOIN adoption_applications a ON a.id = ap.application_id
WHERE n.kind = 'appointment' AND ap.id = n.subject_id;
UPDATE notifications n SET animal_id = a.animal_id, person_id = a.adopter_id
FROM followup_tasks f JOIN adoption_applications a ON a.id = f.application_id
WHERE n.kind IN ('followup', 'followup_due') AND f.id = n.subject_id;
UPDATE notifications n SET animal_id = s.animal_id, person_id = s.requester_id
FROM surrenders s WHERE n.kind = 'surrender' AND s.id = n.subject_id;
UPDATE notifications n SET person_id = CASE WHEN d.anonymous THEN NULL ELSE d.donor_id END
FROM donations d WHERE n.kind = 'donation' AND d.id = n.subject_id;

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

CREATE OR REPLACE FUNCTION notify_donation() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE details jsonb; person uuid;
BEGIN
    IF TG_OP = 'UPDATE' AND NEW.status IS NOT DISTINCT FROM OLD.status THEN RETURN NEW; END IF;
    -- Anonymous donors stay anonymous to the organization.
    person := CASE WHEN NEW.anonymous THEN NULL ELSE NEW.donor_id END;
    details := jsonb_build_object(
        'amount_cents', NEW.amount_cents,
        'donor_name', (SELECT display_name FROM users WHERE id = person),
        'reason', NEW.decision_reason);
    INSERT INTO notifications(user_id, kind, subject_id, organization_id, audience, event, data, person_id)
    SELECT NEW.donor_id, 'donation', NEW.id, NEW.organization_id, 'requester', NEW.status, details, person
    UNION SELECT user_id, 'donation', NEW.id, NEW.organization_id, 'organization', NEW.status, details, person
    FROM organization_members WHERE organization_id = NEW.organization_id AND status = 'active' AND can_manage_members AND user_id <> NEW.donor_id;
    RETURN NEW;
END $$;

CREATE OR REPLACE FUNCTION notify_followup() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE details jsonb; adopter uuid; animal uuid;
BEGIN
    IF TG_OP = 'UPDATE' AND NEW.status IS NOT DISTINCT FROM OLD.status THEN RETURN NEW; END IF;
    SELECT a.adopter_id, a.animal_id, jsonb_build_object('animal_name', an.name, 'adopter_name', u.display_name,
        'due_at', NEW.due_at, 'reason', NEW.cancellation_reason)
    INTO adopter, animal, details
    FROM adoption_applications a JOIN animals an ON an.id = a.animal_id JOIN users u ON u.id = a.adopter_id
    WHERE a.id = NEW.application_id;
    INSERT INTO notifications(user_id, kind, subject_id, organization_id, audience, event, data, animal_id, person_id)
    VALUES (adopter, 'followup', NEW.id, NEW.organization_id, 'requester', NEW.status, details, animal, adopter);
    INSERT INTO notifications(user_id, kind, subject_id, organization_id, audience, event, data, animal_id, person_id)
    SELECT user_id, 'followup', NEW.id, NEW.organization_id, 'organization', NEW.status, details, animal, adopter
    FROM organization_members WHERE organization_id = NEW.organization_id AND status = 'active' AND can_manage_applications AND user_id <> adopter;
    RETURN NEW;
END $$;

CREATE OR REPLACE FUNCTION notify_surrender() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE details jsonb;
BEGIN
    IF TG_OP = 'UPDATE' AND NEW.status IS NOT DISTINCT FROM OLD.status THEN RETURN NEW; END IF;
    details := jsonb_build_object(
        'surrender_kind', NEW.kind,
        'animal_name', COALESCE((SELECT name FROM animals WHERE id = NEW.animal_id), NEW.animal_snapshot->>'name'),
        'requester_name', (SELECT display_name FROM users WHERE id = NEW.requester_id),
        'reason', NEW.review_reason,
        'previous_status', CASE WHEN TG_OP = 'UPDATE' THEN OLD.status END);
    INSERT INTO notifications(user_id, kind, subject_id, organization_id, audience, event, data, animal_id, person_id)
    SELECT NEW.requester_id, 'surrender', NEW.id, NEW.organization_id, 'requester', NEW.status, details, NEW.animal_id, NEW.requester_id
    UNION SELECT user_id, 'surrender', NEW.id, NEW.organization_id, 'organization', NEW.status, details, NEW.animal_id, NEW.requester_id
    FROM organization_members WHERE organization_id = NEW.organization_id AND status = 'active' AND can_manage_applications AND user_id <> NEW.requester_id;
    RETURN NEW;
END $$;

-- A changed time keeps the status, so it is reported as "rescheduled".
CREATE OR REPLACE FUNCTION notify_appointment() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE details jsonb; adopter uuid; animal uuid; happened text;
BEGIN
    IF TG_OP = 'UPDATE' AND NEW.status IS NOT DISTINCT FROM OLD.status AND NEW.starts_at IS NOT DISTINCT FROM OLD.starts_at THEN RETURN NEW; END IF;
    happened := CASE WHEN TG_OP = 'UPDATE' AND NEW.status IS NOT DISTINCT FROM OLD.status THEN 'rescheduled' ELSE NEW.status END;
    SELECT a.adopter_id, a.animal_id, jsonb_build_object('animal_name', an.name, 'adopter_name', u.display_name,
        'appointment_kind', NEW.kind, 'starts_at', NEW.starts_at, 'timezone', NEW.timezone,
        'location_name', NEW.location_name, 'reason', NEW.cancellation_reason,
        'previous_starts_at', CASE WHEN TG_OP = 'UPDATE' AND NEW.starts_at IS DISTINCT FROM OLD.starts_at THEN OLD.starts_at END)
    INTO adopter, animal, details
    FROM adoption_applications a JOIN animals an ON an.id = a.animal_id JOIN users u ON u.id = a.adopter_id
    WHERE a.id = NEW.application_id;
    INSERT INTO notifications(user_id, kind, subject_id, organization_id, audience, event, data, animal_id, person_id)
    VALUES (adopter, 'appointment', NEW.id, NEW.organization_id, 'requester', happened, details, animal, adopter);
    INSERT INTO notifications(user_id, kind, subject_id, organization_id, audience, event, data, animal_id, person_id)
    SELECT user_id, 'appointment', NEW.id, NEW.organization_id, 'organization', happened, details, animal, adopter
    FROM organization_members WHERE organization_id = NEW.organization_id AND status = 'active' AND can_manage_applications AND user_id <> adopter;
    RETURN NEW;
END $$;
