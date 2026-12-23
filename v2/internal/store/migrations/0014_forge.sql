-- +goose Up
-- Types Forge et NeoForge sans modpack. Seule la contrainte CHECK de « kind » change : SQLite documente cette
-- édition du schéma, qui ne touche à aucune donnée ni clé étrangère (https://www.sqlite.org/lang_altertable.html#otheralter).
PRAGMA writable_schema = ON;
UPDATE sqlite_schema SET sql = replace(sql, '''purpur'', ''fabric'')', '''purpur'', ''fabric'', ''forge'', ''neoforge'')')
  WHERE type = 'table' AND name IN ('servers', 'profiles');
-- change le numéro du schéma : les autres connexions le relisent
CREATE TABLE schema_touch (x INTEGER);
DROP TABLE schema_touch;
PRAGMA writable_schema = RESET;

-- +goose Down
UPDATE servers SET loader = kind, kind = 'modpack' WHERE kind IN ('forge', 'neoforge');
UPDATE profiles SET kind = 'modpack' WHERE kind IN ('forge', 'neoforge');
PRAGMA writable_schema = ON;
UPDATE sqlite_schema SET sql = replace(sql, ', ''forge'', ''neoforge'')', ')') WHERE type = 'table' AND name IN ('servers', 'profiles');
CREATE TABLE schema_touch (x INTEGER);
DROP TABLE schema_touch;
PRAGMA writable_schema = RESET;
