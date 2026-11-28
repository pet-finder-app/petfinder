-- Notifications snapshot what happened when they are written: the side of the
-- case the recipient is on, the organization involved, the event (usually the
-- new status) and the names the title and body mention. Go renders the text.
-- New messages no longer create notifications; chat has its own unread counts.
DROP TRIGGER messages_notify ON messages;
DROP FUNCTION notify_message_participants();
DELETE FROM notifications WHERE kind = 'message';

ALTER TABLE notifications
    ADD COLUMN organization_id uuid REFERENCES organizations(id),
    ADD COLUMN audience text NOT NULL DEFAULT 'requester' CHECK (audience IN ('requester', 'organization')),
    ADD COLUMN event text NOT NULL DEFAULT '',
    ADD COLUMN data jsonb NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(data) = 'object');
CREATE INDEX notifications_user_audience_idx ON notifications(user_id, audience, organization_id, created_at DESC, id);

-- Backfill earlier notifications from the current state of their subject; the
-- status they reported at the time was not recorded.
UPDATE notifications n SET organization_id = a.organization_id,
    audience = CASE WHEN a.adopter_id = n.user_id THEN 'requester' ELSE 'organization' END,
    event = a.status,
    data = jsonb_build_object('animal_name', an.name, 'adopter_name', u.display_name)
FROM adoption_applications a JOIN animals an ON an.id = a.animal_id JOIN users u ON u.id = a.adopter_id
WHERE n.kind = 'application' AND a.id = n.subject_id;
UPDATE notifications n SET organization_id = ap.organization_id,
    audience = CASE WHEN a.adopter_id = n.user_id THEN 'requester' ELSE 'organization' END,
    event = ap.status,
    data = jsonb_build_object('animal_name', an.name, 'adopter_name', u.display_name, 'appointment_kind', ap.kind,
        'starts_at', ap.starts_at, 'timezone', ap.timezone, 'location_name', ap.location_name)
FROM appointments ap JOIN adoption_applications a ON a.id = ap.application_id
JOIN animals an ON an.id = a.animal_id JOIN users u ON u.id = a.adopter_id
WHERE n.kind = 'appointment' AND ap.id = n.subject_id;
UPDATE notifications n SET organization_id = f.organization_id,
    audience = CASE WHEN a.adopter_id = n.user_id THEN 'requester' ELSE 'organization' END,
    event = CASE WHEN n.kind = 'followup_due' THEN 'due' ELSE f.status END,
    data = jsonb_build_object('animal_name', an.name, 'adopter_name', u.display_name, 'due_at', f.due_at)
FROM followup_tasks f JOIN adoption_applications a ON a.id = f.application_id
JOIN animals an ON an.id = a.animal_id JOIN users u ON u.id = a.adopter_id
WHERE n.kind IN ('followup', 'followup_due') AND f.id = n.subject_id;
UPDATE notifications n SET organization_id = d.organization_id,
    audience = CASE WHEN d.donor_id = n.user_id THEN 'requester' ELSE 'organization' END,
    event = d.status,
    data = jsonb_build_object('amount_cents', d.amount_cents,
        'donor_name', CASE WHEN d.anonymous THEN NULL ELSE u.display_name END)
FROM donations d JOIN users u ON u.id = d.donor_id
WHERE n.kind = 'donation' AND d.id = n.subject_id;
UPDATE notifications n SET organization_id = s.organization_id,
    audience = CASE WHEN s.requester_id = n.user_id THEN 'requester' ELSE 'organization' END,
    event = s.status,
    data = jsonb_build_object('surrender_kind', s.kind, 'requester_name', u.display_name,
        'animal_name', COALESCE((SELECT name FROM animals WHERE id = s.animal_id), s.animal_snapshot->>'name'))
FROM surrenders s JOIN users u ON u.id = s.requester_id
WHERE n.kind = 'surrender' AND s.id = n.subject_id;
UPDATE notifications n SET organization_id = p.organization_id, event = 'published',
    data = jsonb_build_object('excerpt', left(btrim(p.body), 140))
FROM posts p WHERE n.kind = 'post' AND p.id = n.subject_id;
UPDATE notifications n SET organization_id = v.organization_id, event = v.status,
    audience = CASE WHEN v.organization_id IS NULL THEN 'requester' ELSE 'organization' END,
    data = jsonb_build_object('target', CASE WHEN v.organization_id IS NULL THEN 'personal' ELSE 'organization' END, 'reason', v.reason)
FROM verification_submissions v WHERE n.kind = 'verification' AND v.id = n.subject_id;

-- Updates that leave the status unchanged notify nobody.
CREATE OR REPLACE FUNCTION notify_application_participants() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE details jsonb;
BEGIN
    IF TG_OP = 'UPDATE' AND NEW.status IS NOT DISTINCT FROM OLD.status THEN RETURN NEW; END IF;
    details := jsonb_build_object(
        'animal_name', (SELECT name FROM animals WHERE id = NEW.animal_id),
        'adopter_name', (SELECT display_name FROM users WHERE id = NEW.adopter_id),
        'reason', NEW.decision_reason,
        'previous_status', CASE WHEN TG_OP = 'UPDATE' THEN OLD.status END);
    INSERT INTO notifications(user_id, kind, subject_id, organization_id, audience, event, data)
    SELECT NEW.adopter_id, 'application', NEW.id, NEW.organization_id, 'requester', NEW.status, details
    UNION SELECT user_id, 'application', NEW.id, NEW.organization_id, 'organization', NEW.status, details
    FROM organization_members WHERE organization_id = NEW.organization_id AND status = 'active' AND user_id <> NEW.adopter_id;
    RETURN NEW;
END $$;

CREATE OR REPLACE FUNCTION notify_new_post() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
    INSERT INTO notifications(user_id, kind, subject_id, organization_id, audience, event, data)
    SELECT user_id, 'post', NEW.id, NEW.organization_id, 'requester', 'published', jsonb_build_object('excerpt', left(btrim(NEW.body), 140))
    FROM organization_followers WHERE organization_id = NEW.organization_id AND user_id <> NEW.author_id;
    RETURN NEW;
END $$;

CREATE OR REPLACE FUNCTION notify_donation() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE details jsonb;
BEGIN
    IF TG_OP = 'UPDATE' AND NEW.status IS NOT DISTINCT FROM OLD.status THEN RETURN NEW; END IF;
    details := jsonb_build_object(
        'amount_cents', NEW.amount_cents,
        -- Anonymous donors stay anonymous to the organization.
        'donor_name', CASE WHEN NEW.anonymous THEN NULL ELSE (SELECT display_name FROM users WHERE id = NEW.donor_id) END,
        'reason', NEW.decision_reason);
    INSERT INTO notifications(user_id, kind, subject_id, organization_id, audience, event, data)
    SELECT NEW.donor_id, 'donation', NEW.id, NEW.organization_id, 'requester', NEW.status, details
    UNION SELECT user_id, 'donation', NEW.id, NEW.organization_id, 'organization', NEW.status, details
    FROM organization_members WHERE organization_id = NEW.organization_id AND status = 'active' AND can_manage_members AND user_id <> NEW.donor_id;
    RETURN NEW;
END $$;

CREATE OR REPLACE FUNCTION notify_followup() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE details jsonb; adopter uuid;
BEGIN
    IF TG_OP = 'UPDATE' AND NEW.status IS NOT DISTINCT FROM OLD.status THEN RETURN NEW; END IF;
    SELECT a.adopter_id, jsonb_build_object('animal_name', an.name, 'adopter_name', u.display_name,
        'due_at', NEW.due_at, 'reason', NEW.cancellation_reason)
    INTO adopter, details
    FROM adoption_applications a JOIN animals an ON an.id = a.animal_id JOIN users u ON u.id = a.adopter_id
    WHERE a.id = NEW.application_id;
    INSERT INTO notifications(user_id, kind, subject_id, organization_id, audience, event, data)
    VALUES (adopter, 'followup', NEW.id, NEW.organization_id, 'requester', NEW.status, details);
    INSERT INTO notifications(user_id, kind, subject_id, organization_id, audience, event, data)
    SELECT user_id, 'followup', NEW.id, NEW.organization_id, 'organization', NEW.status, details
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
    INSERT INTO notifications(user_id, kind, subject_id, organization_id, audience, event, data)
    SELECT NEW.requester_id, 'surrender', NEW.id, NEW.organization_id, 'requester', NEW.status, details
    UNION SELECT user_id, 'surrender', NEW.id, NEW.organization_id, 'organization', NEW.status, details
    FROM organization_members WHERE organization_id = NEW.organization_id AND status = 'active' AND can_manage_applications AND user_id <> NEW.requester_id;
    RETURN NEW;
END $$;

-- A changed time keeps the status, so it is reported as "rescheduled".
CREATE OR REPLACE FUNCTION notify_appointment() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE details jsonb; adopter uuid; happened text;
BEGIN
    IF TG_OP = 'UPDATE' AND NEW.status IS NOT DISTINCT FROM OLD.status AND NEW.starts_at IS NOT DISTINCT FROM OLD.starts_at THEN RETURN NEW; END IF;
    happened := CASE WHEN TG_OP = 'UPDATE' AND NEW.status IS NOT DISTINCT FROM OLD.status THEN 'rescheduled' ELSE NEW.status END;
    SELECT a.adopter_id, jsonb_build_object('animal_name', an.name, 'adopter_name', u.display_name,
        'appointment_kind', NEW.kind, 'starts_at', NEW.starts_at, 'timezone', NEW.timezone,
        'location_name', NEW.location_name, 'reason', NEW.cancellation_reason)
    INTO adopter, details
    FROM adoption_applications a JOIN animals an ON an.id = a.animal_id JOIN users u ON u.id = a.adopter_id
    WHERE a.id = NEW.application_id;
    INSERT INTO notifications(user_id, kind, subject_id, organization_id, audience, event, data)
    VALUES (adopter, 'appointment', NEW.id, NEW.organization_id, 'requester', happened, details);
    INSERT INTO notifications(user_id, kind, subject_id, organization_id, audience, event, data)
    SELECT user_id, 'appointment', NEW.id, NEW.organization_id, 'organization', happened, details
    FROM organization_members WHERE organization_id = NEW.organization_id AND status = 'active' AND can_manage_applications AND user_id <> adopter;
    RETURN NEW;
END $$;

CREATE OR REPLACE FUNCTION notify_verification() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
    IF NEW.status IS NOT DISTINCT FROM OLD.status THEN RETURN NEW; END IF;
    INSERT INTO notifications(user_id, kind, subject_id, organization_id, audience, event, data)
    VALUES (NEW.submitted_by, 'verification', NEW.id, NEW.organization_id,
        CASE WHEN NEW.organization_id IS NULL THEN 'requester' ELSE 'organization' END, NEW.status,
        jsonb_build_object('target', CASE WHEN NEW.organization_id IS NULL THEN 'personal' ELSE 'organization' END, 'reason', NEW.reason));
    RETURN NEW;
END $$;
