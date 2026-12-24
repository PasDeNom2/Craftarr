-- +goose Up
-- Lot 5 : clés d'API en lecture seule, et index des droits par serveur.
ALTER TABLE api_keys ADD COLUMN read_only INTEGER NOT NULL DEFAULT 0 CHECK (read_only IN (0, 1));
CREATE INDEX api_keys_user ON api_keys (user_id);
CREATE INDEX server_grants_server ON server_grants (server_id);

-- +goose Down
DROP INDEX server_grants_server;
DROP INDEX api_keys_user;
ALTER TABLE api_keys DROP COLUMN read_only;
