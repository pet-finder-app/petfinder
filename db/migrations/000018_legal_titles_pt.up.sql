-- The placeholder legal documents were seeded with English titles; the
-- interface is Brazilian Portuguese.
UPDATE legal_documents SET title = 'Termos de uso' WHERE kind = 'terms' AND version = '0.1-placeholder' AND title = 'Terms of use';
UPDATE legal_documents SET title = 'Política de privacidade' WHERE kind = 'privacy' AND version = '0.1-placeholder' AND title = 'Privacy policy';
