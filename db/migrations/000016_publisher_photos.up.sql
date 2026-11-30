-- Photos of organization animals no longer wait for the organization to
-- approve its own uploads.
UPDATE animal_images i
SET moderation_status = 'approved', moderated_by = an.submitted_by, moderated_at = now()
FROM animals an
WHERE an.id = i.animal_id AND an.source = 'organization'
  AND i.moderation_status = 'pending' AND i.removed_at IS NULL;
