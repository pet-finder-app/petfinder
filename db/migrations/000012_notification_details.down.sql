-- Restores the trigger functions of migrations 000005 to 000010. Deleted
-- message notifications are not recreated.
CREATE OR REPLACE FUNCTION notify_application_participants() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 INSERT INTO notifications(user_id,kind,subject_id)
 SELECT recipient,'application',NEW.id FROM (
 SELECT NEW.adopter_id recipient
 UNION SELECT user_id FROM organization_members WHERE organization_id=NEW.organization_id AND status='active'
 ) recipients;
 RETURN NEW;
END $$;
CREATE OR REPLACE FUNCTION notify_new_post() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 INSERT INTO notifications(user_id,kind,subject_id) SELECT user_id,'post',NEW.id FROM organization_followers WHERE organization_id=NEW.organization_id AND user_id<>NEW.author_id;
 RETURN NEW;
END $$;
CREATE OR REPLACE FUNCTION notify_donation() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
 INSERT INTO notifications(user_id,kind,subject_id) SELECT NEW.donor_id,'donation',NEW.id
 UNION SELECT user_id,'donation',NEW.id FROM organization_members WHERE organization_id=NEW.organization_id AND status='active' AND can_manage_members;
 RETURN NEW;END $$;
CREATE OR REPLACE FUNCTION notify_followup() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
 INSERT INTO notifications(user_id,kind,subject_id) SELECT adopter_id,'followup',NEW.id FROM adoption_applications WHERE id=NEW.application_id;
 INSERT INTO notifications(user_id,kind,subject_id) SELECT user_id,'followup',NEW.id FROM organization_members WHERE organization_id=NEW.organization_id AND status='active' AND can_manage_applications;
 RETURN NEW;END $$;
CREATE OR REPLACE FUNCTION notify_surrender() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
 INSERT INTO notifications(user_id,kind,subject_id) SELECT NEW.requester_id,'surrender',NEW.id
 UNION SELECT user_id,'surrender',NEW.id FROM organization_members WHERE organization_id=NEW.organization_id AND status='active' AND can_manage_applications;
 RETURN NEW;END $$;
CREATE OR REPLACE FUNCTION notify_appointment() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
 INSERT INTO notifications(user_id,kind,subject_id) SELECT adopter_id,'appointment',NEW.id FROM adoption_applications WHERE id=NEW.application_id
 UNION SELECT user_id,'appointment',NEW.id FROM organization_members WHERE organization_id=NEW.organization_id AND status='active' AND can_manage_applications;
 RETURN NEW;END $$;
CREATE OR REPLACE FUNCTION notify_verification() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
 INSERT INTO notifications(user_id,kind,subject_id) VALUES(NEW.submitted_by,'verification',NEW.id);
 RETURN NEW;END $$;

DROP INDEX notifications_user_audience_idx;
ALTER TABLE notifications DROP COLUMN data, DROP COLUMN event, DROP COLUMN audience, DROP COLUMN organization_id;

CREATE FUNCTION notify_message_participants() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 INSERT INTO notifications(user_id,kind,subject_id)
 SELECT recipient,'message',NEW.conversation_id FROM (
 SELECT c.counterparty_user_id recipient FROM conversations c WHERE c.id=NEW.conversation_id
 UNION SELECT om.user_id FROM conversations c JOIN organization_members om ON om.organization_id=c.organization_id AND om.status='active' WHERE c.id=NEW.conversation_id
 ) recipients WHERE recipient<>NEW.sender_id;
 RETURN NEW;
END $$;
CREATE TRIGGER messages_notify AFTER INSERT ON messages FOR EACH ROW EXECUTE FUNCTION notify_message_participants();
