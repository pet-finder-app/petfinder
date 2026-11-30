DROP TRIGGER animal_submission_notify ON animals;
DROP FUNCTION notify_animal_submission();
DROP TRIGGER follower_notify ON organization_followers;
DROP FUNCTION notify_new_follower();
DELETE FROM notifications WHERE kind IN ('follower', 'animal_submission');
