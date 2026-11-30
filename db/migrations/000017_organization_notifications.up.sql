-- Organizations hear about new followers and about animals people refer to
-- them for review.
CREATE FUNCTION notify_new_follower() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO notifications(user_id, kind, subject_id, organization_id, audience, event, data, person_id)
    SELECT om.user_id, 'follower', NEW.user_id, NEW.organization_id, 'organization', 'followed',
           jsonb_build_object('requester_name', (SELECT display_name FROM users WHERE id = NEW.user_id)), NEW.user_id
    FROM organization_members om
    WHERE om.organization_id = NEW.organization_id AND om.status = 'active' AND om.user_id <> NEW.user_id;
    RETURN NEW;
END $$;
CREATE TRIGGER follower_notify AFTER INSERT ON organization_followers FOR EACH ROW EXECUTE FUNCTION notify_new_follower();

CREATE FUNCTION notify_animal_submission() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.source <> 'private_submission' OR NEW.responsible_organization_id IS NULL OR NEW.status <> 'pending_organization' THEN RETURN NEW; END IF;
    IF TG_OP = 'UPDATE' AND NEW.responsible_organization_id IS NOT DISTINCT FROM OLD.responsible_organization_id THEN RETURN NEW; END IF;
    INSERT INTO notifications(user_id, kind, subject_id, organization_id, audience, event, data, animal_id, person_id)
    SELECT om.user_id, 'animal_submission', NEW.id, NEW.responsible_organization_id, 'organization', 'submitted',
           jsonb_build_object('animal_name', NEW.name, 'requester_name', (SELECT display_name FROM users WHERE id = NEW.submitted_by)),
           NEW.id, NEW.submitted_by
    FROM organization_members om
    WHERE om.organization_id = NEW.responsible_organization_id AND om.status = 'active'
      AND om.can_publish_animals AND om.user_id <> NEW.submitted_by;
    RETURN NEW;
END $$;
CREATE TRIGGER animal_submission_notify AFTER INSERT OR UPDATE OF responsible_organization_id ON animals FOR EACH ROW EXECUTE FUNCTION notify_animal_submission();
