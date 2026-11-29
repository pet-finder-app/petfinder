-- A person may request the same animal again after withdrawing; any other
-- request (open, rejected, cancelled or completed) still blocks a new one.
ALTER TABLE adoption_applications DROP CONSTRAINT adoption_applications_animal_id_adopter_id_key;
CREATE UNIQUE INDEX adoption_applications_adopter_animal_uidx
    ON adoption_applications (animal_id, adopter_id) WHERE status <> 'withdrawn';
