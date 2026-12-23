-- +goose Up
-- Lot 6c : double authentification, codes de secours, clés d'API limitées à des serveurs.
-- Le secret TOTP est chiffré dans secrets (owner 'totp', name = id du compte ; 'totp-pending' pendant
-- l'activation). totp_step : dernier pas accepté (un code ne sert qu'une fois).
ALTER TABLE users ADD COLUMN totp_enabled INTEGER NOT NULL DEFAULT 0 CHECK (totp_enabled IN (0, 1));
ALTER TABLE users ADD COLUMN totp_step INTEGER NOT NULL DEFAULT 0;

-- Codes de secours : empreinte SHA-256 du code normalisé ; supprimé une fois utilisé.
CREATE TABLE recovery_codes (
  user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  hash    TEXT NOT NULL,
  PRIMARY KEY (user_id, hash)
) STRICT;

-- Serveurs accessibles à une clé (JSON, tableau d'ids) ; vide = tous ceux du compte.
ALTER TABLE api_keys ADD COLUMN servers TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(servers));

CREATE INDEX audit_log_user ON audit_log(user_id, at);

-- +goose Down
DROP INDEX audit_log_user;
ALTER TABLE api_keys DROP COLUMN servers;
DROP TABLE recovery_codes;
ALTER TABLE users DROP COLUMN totp_step;
ALTER TABLE users DROP COLUMN totp_enabled;
