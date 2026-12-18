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

test('template includes theme switcher, privacy toggle, KPI strip, unified view, IP copy, and SVG history modal', () => {
    assert.ok(template.includes("ecs_theme_mode"));
    assert.ok(template.includes("ecs_privacy_mode"));
    assert.ok(template.includes('cycleThemeMode'));
    assert.ok(template.includes('togglePrivacyMode'));
    assert.ok(template.includes('instanceOverview'));
    assert.ok(template.includes('instanceViewMode'));
    assert.ok(template.includes('copyCredential(item.publicIp)'));
    assert.ok(template.includes('openTrafficHistory'));
    assert.ok(template.includes('action=get_history'));
    assert.ok(template.includes('historyChart'));
});
