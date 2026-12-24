// Raison du dernier échec d'installation ou de mise à jour (JSON) : elle n'existait que dans un
// message envoyé en direct, et disparaissait dès que la page était rechargée.
module.exports = [
  'ALTER TABLE servers ADD COLUMN install_error TEXT',
];
