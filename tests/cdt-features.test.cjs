'use strict';
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const assert = require('node:assert/strict');
const API = require('../static/js/api.js');

test('Bark notification secrets are masked after save while preserving cleared values', async () => {
  const state = {
    Accounts: [{ groupKey: 'g1' }],
    traffic_threshold: 95,
    reconcile_offset: 18,
    public_url: 'https://panel.example.com/ecs',
    admin_password: '',
    Notification: {
      password: '********',
      telegram: { token: '', chat_id: '' },
      bark: {
        enabled: true,
        endpoint: 'https://api.day.app',
        device_key: 'bark-device-secret',
        group: 'ECS控制台',
        sound: 'bell',
        basic_user: 'admin',
        basic_pass: 'bark-basic-secret',
      },
    },
    Ddns: { cloudflare: { token: '********' } },
  };
  const config = { value: state };
  const configBaseline = { value: 'old' };
  let sentBody = null;

  await API.persistConfig({
    config,
    configBaseline,
    validateAccounts: () => true,
    fetchImpl: async (_url, options) => {
      sentBody = JSON.parse(options.body);
      return { ok: true, json: async () => ({ success: true, warnings: [] }) };
    },
    fetchConfig: async () => {},
    fetchStatusData: async () => {},
    fetchAllInstances: async () => {},
    openAlert: () => {},
    message: '已保存',
    scope: 'settings',
  });

  assert.equal(sentBody.reconcile_offset, 18);
  assert.equal(sentBody.public_url, 'https://panel.example.com/ecs');
  assert.equal(sentBody.Notification.bark.device_key, 'bark-device-secret');
  assert.equal(config.value.Notification.bark.device_key, '********');
  assert.equal(config.value.Notification.bark.basic_pass, '********');
  assert.ok(!configBaseline.value.includes('bark-device-secret'));
  assert.ok(!configBaseline.value.includes('bark-basic-secret'));

  // Clearing basic_pass stays empty rather than reverting to ********
  config.value.Notification.bark.basic_pass = '';
  API.maskSavedSecrets(config.value);
  assert.equal(config.value.Notification.bark.basic_pass, '');
  assert.equal(config.value.Notification.bark.device_key, '********');
});

test('all static stickers referenced in template.html are registered in stickers.js', () => {
  const root = path.resolve(__dirname, '..');
  const html = fs.readFileSync(path.join(root, 'template.html'), 'utf8');
  const stickersSrc = fs.readFileSync(path.join(root, 'static/js/stickers.js'), 'utf8');

  const used = [...html.matchAll(/<sticker\s+name="([^"]+)"/g)].map(m => m[1]);
  assert.ok(used.length > 20, 'expected static sticker tags in template.html');

  for (const name of new Set(used)) {
    assert.ok(
      stickersSrc.includes(`${name}:`) || stickersSrc.includes(`'${name}':`) || stickersSrc.includes(`"${name}":`),
      `sticker "${name}" in template.html is missing from static/js/stickers.js`
    );
  }
});
