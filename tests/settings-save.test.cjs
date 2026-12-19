'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const API = require('../static/js/api.js');

function fixture(scope) {
  const state = {
    Accounts: [{ groupKey: 'g' }],
    traffic_threshold: 87,
    admin_password: '',
    Notification: { password: '********', telegram: { token: '', chat_id: '' } },
    Ddns: { cloudflare: { token: '********' } }
  };
  const config = { value: state };
  const configBaseline = { value: 'previous-dirty-baseline' };
  const calls = [];
  const notices = [];
  const persist = (message, persistScope) => API.persistConfig({
    config,
    configBaseline,
    validateAccounts: () => { calls.push('validate'); return true; },
    fetchImpl: async (url, options) => {
      calls.push(JSON.parse(options.body));
      return {
        ok: true,
        json: async () => ({
          success: true,
          warnings: scope === 'warning' ? ['账号配置已保存，但实例同步失败'] : []
        })
      };
    },
    fetchConfig: async () => {
      calls.push('fetchConfig');
      config.value = { ...state, traffic_threshold: 95, Accounts: [{ groupKey: 'canonical' }] };
      configBaseline.value = 'server-clean';
    },
    fetchStatusData: async () => calls.push('status'),
    fetchAllInstances: async () => calls.push('instances'),
    openAlert: (...v) => notices.push(v),
    message,
    scope: persistScope
  });
  return { persist, config, baseline: configBaseline, calls, notices };
}

test('system settings payload excludes Accounts and never reloads instances', async () => {
  const f = fixture();
  await f.persist();
  const body = f.calls.find((v) => typeof v === 'object');
  assert.equal(body.save_scope, 'settings');
  assert.ok(!('Accounts' in body));
  assert.ok(!f.calls.includes('status'));
  assert.ok(!f.calls.includes('fetchConfig'));
  assert.equal(f.notices[0][0], '系统设置已保存');
  assert.equal(f.config.value.Notification.telegram.token, '');
});

test('account save submits only Accounts and preserves unrelated dirty settings', async () => {
  const f = fixture('warning');
  await f.persist('账号已保存', 'accounts');
  const body = f.calls.find((v) => typeof v === 'object');
  assert.deepEqual(Object.keys(body).sort(), ['Accounts', 'save_scope']);
  assert.equal(f.config.value.traffic_threshold, 87);
  assert.equal(f.baseline.value, 'previous-dirty-baseline');
  assert.equal(f.notices[0][1], 'info');
  assert.match(f.notices[0][0], /同步失败/);
});

test('newly saved secret is masked without restoring an explicitly cleared value', async () => {
  const f = fixture();
  f.config.value.Notification.telegram.token = 'new-dummy-token';
  await f.persist();
  assert.equal(f.config.value.Notification.telegram.token, '********');
  assert.ok(!f.baseline.value.includes('new-dummy-token'));
});
