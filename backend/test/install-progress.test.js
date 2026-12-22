const test = require('node:test');
const assert = require('node:assert/strict');
const { emit, progress, replay } = require('../src/services/installer/progress');

const seenBy = (id) => {
  const events = [];
  replay({ emit: (event, data) => events.push([event, data.serverId]) }, id);
  return events.map(([event]) => event);
};

test('une page ouverte en cours d\'installation reçoit l\'étape et la question en attente', () => {
  const id = 'aaaaaaaa-1';
  assert.deepEqual(seenBy(id), []);
  progress(id, 'warn', 'Aucun server pack', 22);
  emit(id, 'install:no-server-pack', { modpackName: 'Pack' });
  assert.deepEqual(seenBy(id), ['install:progress', 'install:no-server-pack']);
});

test('la question disparaît dès que l\'installation reprend, et tout à la fin', () => {
  const id = 'bbbbbbbb-2';
  emit(id, 'install:no-server-pack', { modpackName: 'Pack' });
  progress(id, 'info', 'Confirmée', 24);
  assert.deepEqual(seenBy(id), ['install:progress']);
  emit(id, 'install:done', {});
  assert.deepEqual(seenBy(id), []);
});
