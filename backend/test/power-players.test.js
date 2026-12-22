const { test, before } = require('node:test');
const assert = require('node:assert');
const net = require('net');
const fs = require('fs');
const path = require('path');
const { useTempDataPath, src } = require('./helpers');

const DATA = useTempDataPath();
const { initDb, getDb } = require(src('config/database'));
const ID = 'abababab-0000-0000-0000-000000000000';
const row = () => getDb().prepare('SELECT * FROM servers WHERE id = ?').get(ID);
let docker, power, files;

before(() => {
  initDb();
  getDb().prepare(`INSERT INTO servers (id, name, modpack_id, modpack_name, modpack_source, port, rcon_port, rcon_password, ram_mb, max_players, status, container_id, online_mode)
    VALUES (?, 'P', '1', 'P', 'vanilla', 25590, 25591, 'x', 2048, 10, 'stopped', 'vieux', 0)`).run(ID);
  docker = require(src('services/docker'));
  power = require(src('services/power'));
  files = require(src('services/playerFiles'));
});

test('démarrer un serveur dont le container a disparu le recrée', async () => {
  const seen = [];
  docker.getContainerStatus = async () => 'removed';
  docker.removeContainer = async id => { seen.push(`rm ${id}`); };
  docker.createServerContainer = async () => ({ containerId: 'neuf', containerName: 'mc-neuf' });
  docker.startContainer = async id => { seen.push(`start ${id}`); };
  await power.start(row());
  assert.deepStrictEqual(seen, ['rm vieux', 'start neuf']);
  assert.strictEqual(row().status, 'starting');
  assert.strictEqual(row().container_id, 'neuf');
});

test('port occupé : message compréhensible (409)', async () => {
  docker.getContainerStatus = async () => 'exited';
  docker.startContainer = async () => { throw new Error('driver failed: Bind for 0.0.0.0:25590 failed: port is already allocated'); };
  await assert.rejects(power.start(row()), e => e.status === 409 && /25590 est déjà utilisé/.test(e.message));
});

test('ligne « Done » reconnue, y compris moddée, jamais depuis le chat', () => {
  assert.ok(docker.isDoneLine('[12:00:00] [Server thread/INFO]: Done (3.2s)! For help, type "help"'));
  assert.ok(docker.isDoneLine('[12:00:00] [Server thread/INFO] [minecraft/DedicatedServer]: Done (27,193s)! For help'));
  assert.ok(!docker.isDoneLine('[12:00:00] [Server thread/INFO]: <Steve> : Done (1s)'));
});

test('listes de joueurs serveur arrêté : UUID valide, sans doublon, retrait', async () => {
  await files.add(row(), 'whitelist.json', 'Notch');
  await files.add(row(), 'whitelist.json', 'notch');
  const saved = JSON.parse(fs.readFileSync(path.join(DATA, 'servers', ID, 'server', 'whitelist.json'), 'utf8'));
  // Valeur calculée par Minecraft pour OfflinePlayer:Notch
  assert.deepStrictEqual(saved, [{ uuid: 'b50ad385-829d-3141-a216-7e7d7539ba7f', name: 'Notch' }]);
  files.remove(row(), 'whitelist.json', 'NOTCH');
  assert.deepStrictEqual(files.readList(ID, 'whitelist.json'), []);
  for (const bad of ['a b', 'x\nstop', '', 'x'.repeat(17)]) assert.ok(!files.NAME_RE.test(bad), bad);
  assert.ok(files.NAME_RE.test('.Bedrock_1'));
});

test('RCON : réponse en plusieurs paquets reconstituée, coupure signalée sans attendre', async () => {
  const packet = (id, type, body) => {
    const b = Buffer.alloc(14 + body.length);
    b.writeInt32LE(10 + body.length, 0); b.writeInt32LE(id, 4); b.writeInt32LE(type, 8); b.write(body, 12);
    return b;
  };
  let cut = false;
  const srv = net.createServer(sock => sock.on('data', d => {
    const id = d.readInt32LE(4);
    if (d.readInt32LE(8) === 3) return sock.write(packet(id, 2, ''));
    if (cut) return sock.destroy();
    sock.write(packet(id, 0, 'a'.repeat(4096)));
    setTimeout(() => sock.write(packet(id, 0, 'fin')), 20);
  }));
  const listening = await new Promise(resolve => {
    srv.once('error', () => resolve(false));
    srv.listen(25575, '127.0.0.1', () => resolve(true));
  });
  if (!listening) return; // port RCON déjà pris sur cette machine
  try {
    const rcon = require(src('services/rcon'));
    const server = { container_name: '127.0.0.1', rcon_password: 'x' };
    assert.strictEqual(await rcon.sendCommand(server, 'help'), `${'a'.repeat(4096)}fin`);
    cut = true;
    const t0 = Date.now();
    await assert.rejects(rcon.sendCommand(server, 'help'), { status: 503 });
    assert.ok(Date.now() - t0 < 2000);
  } finally { srv.close(); }
});
