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

test('CSS defines refined dark tokens, privacy mask, KPI strip, and nowrap summary labels', () => {
    assert.ok(css.includes('--canvas: #090d12'));
    assert.ok(css.includes('[data-privacy="masked"] .privacy-sensitive'));
    assert.ok(css.includes('.kpi-grid'));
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
    assert.ok(template.includes('hero-forecast-banner') && template.includes("heroHistoryRange = '7d'"), 'hero should display forecast banner and 7d range');
    assert.ok(template.includes('eip-profile-grid') && template.includes('refreshEipProfile'), 'EIP swap modal should use 3-column profile grid');
    assert.ok(template.includes('inst-swap-bar') && template.includes('inst-dns-pill'), 'instance cards should show inline DNS pills and pending swap action bar');
    assert.ok(css.includes('.eip-profile-grid') && css.includes('.hero-forecast-banner'), 'CSS should define 3-col EIP grid and forecast banner styles');
});
