'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const rootDir = path.join(__dirname, '..');
const template = fs.readFileSync(path.join(rootDir, 'template.html'), 'utf8');
const css = fs.readFileSync(path.join(rootDir, 'static/app.css'), 'utf8');

test('dead echarts bundle is removed and Google Fonts external links are gone', () => {
    assert.equal(fs.existsSync(path.join(rootDir, 'static/echarts.min.js')), false);
    assert.ok(!template.includes('fonts.googleapis.com'));
    assert.ok(!template.includes('fonts.gstatic.com'));
    assert.ok(template.includes('static/app.css?v=__ASSET_VERSION__'));
    assert.ok(!template.includes('<style>'));
});

test('CSS defines refined dark tokens, privacy mask, Hero Bento, and nowrap summary labels', () => {
    assert.ok(css.includes('--canvas: #090d12'));
    assert.ok(css.includes('[data-privacy="masked"] .privacy-sensitive'));
    assert.ok(css.includes('.hero-bento'));
    assert.match(css, /\.summary-list div > span\s*\{[^}]*white-space:\s*nowrap/);
    assert.ok(css.includes('.history-svg'));
});

test('template includes theme switcher, privacy toggle, Top-Nav, Hero Bento, unified workbench, IP copy, and SVG history', () => {
    assert.ok(template.includes("ecs_theme_mode"));
    assert.ok(template.includes("ecs_privacy_mode"));
    assert.ok(template.includes('cycleThemeMode'));
    assert.ok(template.includes('togglePrivacyMode'));
    assert.ok(template.includes('class="glass-panel top-nav"'));
    assert.ok(template.includes('class="glass-panel hero-bento"'));
    assert.ok(template.includes('class="hero-trend"'));
    assert.ok(template.includes('class="glass-panel instances-bento"'));
    assert.ok(template.includes('class="inst-table"'));
    assert.ok(template.includes('inst-card-grid'));
    assert.ok(template.includes('instanceOverview'));
    assert.ok(template.includes('instanceViewMode'));
    assert.ok(template.includes('copyCredential(item.publicIp)'));
    assert.ok(template.includes('copyCredential(inst.publicIp)'));
    assert.ok(template.includes('openTrafficHistory'));
    assert.ok(template.includes('action=get_history'));
    assert.ok(template.includes('historyChart'));
    assert.ok(!/<app-select\b(?:[^"'>]|"[^"]*"|'[^']*')*\/>/.test(template), 'self-closing app-select breaks HTML5 DOM parsing');
    assert.ok(!/<time-picker\b(?:[^"'>]|"[^"]*"|'[^']*')*\/>/.test(template), 'self-closing time-picker breaks HTML5 DOM parsing');
    assert.ok(template.includes("currentSettingsTab === 'about'"), 'about should be rendered inside system settings');
    assert.ok(!template.includes("currentMenu === 'about'"), 'about should not have a standalone top-level menu view');
    assert.ok(!/\.mobile-bottom-nav\s*\{[^}]*repeat\(5,\s*minmax/.test(css), 'mobile bottom nav should adapt to item count instead of hardcoding 5 columns');
    assert.ok(template.includes('traffic_warnings'), 'settings should expose multi-level traffic warnings');
    assert.ok(template.includes('soft_fuse_eip') && template.includes('soft_fuse_sg'), 'settings should expose soft-fuse actions');
    assert.ok(template.includes("currentNotifyTab === 'bark'") && template.includes('sendTestBark'), 'notifications should include Bark tab');
    assert.ok(template.includes('openEipSwapModal') && template.includes('confirmEipSwapAction') && template.includes('rollbackEipSwapAction'), 'instances should support lossless EIP swap confirmation/rollback');
    assert.ok(template.includes('openWindowModal') && template.includes('save_instance_window'), 'instances should expose per-instance run window modal');
    assert.ok(template.includes('createNewApiKey') && template.includes('/api/v1/widget/summary'), 'security settings should expose read-only API keys');
    assert.ok(template.includes('runRemoteBackupNow') && template.includes('RemoteBackup'), 'backup settings should expose scheduled remote backup');
    assert.ok(template.includes('hero-forecast-banner'), 'dashboard should include standalone overrun forecast banner');
    assert.ok(template.includes("heroHistoryRange = '7d'"), 'dashboard trend should support 7d range');
    assert.ok(template.includes('openInstanceDetail') && template.includes('showInstanceDetailModal'), 'dashboard should include instance detail modal');
    assert.ok(template.includes('oldestSampleText'), 'instance list should show oldest sample freshness time');
    assert.ok(template.includes('今日出站') && template.includes('昨日出站') && template.includes('最少保护余量') && template.includes('日均可用合计'), 'hero metrics should show traffic decision KPIs');
    assert.ok(template.includes('inst-progress-threshold'), 'instance traffic bars should show protection threshold marker');
});

test('WxPusher settings mask the personal token and expose a test action', () => {
    assert.ok(template.includes("currentNotifyTab === 'wxpusher'"));
    assert.ok(template.includes('v-model.trim="config.Notification.wxpusher.spt" type="password"'));
    assert.ok(template.includes("['Notification', 'wxpusher', 'spt']"));
    assert.ok(template.includes('action=send_test_wxpusher'));
});
