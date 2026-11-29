-- Fails while a person has more than one request for the same animal; those
-- repeated requests must be resolved by hand first.
DROP INDEX adoption_applications_adopter_animal_uidx;
ALTER TABLE adoption_applications ADD CONSTRAINT adoption_applications_animal_id_adopter_id_key UNIQUE (animal_id, adopter_id);
