-- +goose Up
-- Correspondance des éléments importés de Craftarr v1 : un import relancé ne crée pas de doublon.
CREATE TABLE v1_imports (
  kind   TEXT NOT NULL,   -- user, server, key, automation, webhook, setting
  v1_id  TEXT NOT NULL,
  v2_id  TEXT NOT NULL,
  at     INTEGER NOT NULL,
  PRIMARY KEY (kind, v1_id)
) STRICT;

-- +goose Down
DROP TABLE v1_imports;
