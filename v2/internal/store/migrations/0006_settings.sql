-- +goose Up
-- Lot 5 : réglages de jeu du serveur (clés de server.properties → valeur), en JSON.
ALTER TABLE servers ADD COLUMN settings TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(settings));

-- +goose Down
ALTER TABLE servers DROP COLUMN settings;