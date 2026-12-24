-- +goose Up
-- État voulu par l'utilisateur : Craftarr relance au démarrage les serveurs qui doivent tourner.
-- (Docker ne redémarre lui-même un conteneur qu'après un plantage : politique on-failure.)
ALTER TABLE servers ADD COLUMN desired_running INTEGER NOT NULL DEFAULT 0 CHECK (desired_running IN (0, 1));

-- +goose Down
ALTER TABLE servers DROP COLUMN desired_running;
