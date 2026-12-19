'use strict';
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const test = require('node:test');
const assert = require('node:assert/strict');

const Themes = require('../static/js/themes.js');
const Charts = require('../static/js/charts.js');
const Dashboard = require('../static/js/dashboard.js');

const h = (tag, attrs, children) => ({ tag, attrs: attrs || {}, children: children || [] });

test('classic and shadcn themes have valid metadata, clean WebP assets, and CSS rules', () => {
  const root = path.resolve(__dirname, '..');
  const expected = ['classic', 'shadcn'];
  assert.deepEqual(Themes.THEMES.map((t) => t.id), expected);

  let shadcnAssetBytes = 0;
  for (const theme of Themes.THEMES) {
    assert.ok(theme.name && theme.short && theme.tag && theme.desc, `theme ${theme.id} missing metadata`);
    assert.equal(theme.swatches.length, 4, `theme ${theme.id} must have 4 swatches`);

    for (const rel of [theme.logo, theme.hero]) {
      const abs = path.join(root, rel);
      assert.ok(fs.existsSync(abs), `missing theme asset: ${rel}`);
      const buf = fs.readFileSync(abs);
      assert.equal(buf.toString('ascii', 0, 4), 'RIFF', `${rel} is not RIFF/WEBP`);
      assert.equal(buf.toString('ascii', 8, 12), 'WEBP', `${rel} is not WEBP`);
      assert.ok(!buf.includes(Buffer.from('ANIM')), `${rel} must be static WebP`);
      if (theme.id === 'shadcn') {
        assert.ok(!buf.includes(Buffer.from('EXIF')), `${rel} contains EXIF metadata`);
        assert.ok(!buf.includes(Buffer.from('XMP ')), `${rel} contains XMP metadata`);
        assert.ok(!buf.includes(Buffer.from('ICCP')), `${rel} contains ICC profile`);
        shadcnAssetBytes += buf.length;
      }
    }
  }

  assert.ok(shadcnAssetBytes > 0 && shadcnAssetBytes < 20 * 1024, `expected compressed shadcn assets < 20KB, got ${shadcnAssetBytes}B`);
  assert.equal(Themes.normalizeStyle('unknown-style'), 'classic');
  assert.equal(Themes.normalizeStyle(null), 'classic');
  assert.equal(Themes.normalizeStyle('classic'), 'classic');
  assert.equal(Themes.normalizeStyle('shadcn'), 'shadcn');

  const themesCss = fs.readFileSync(path.join(root, 'static/css/themes.css'), 'utf8');
  assert.ok(themesCss.includes('[data-style="shadcn"]'), 'missing light-mode CSS rules for [data-style="shadcn"]');
  assert.ok(themesCss.includes('[data-style="shadcn"][data-theme="dark"]'), 'missing dark-mode CSS rules for [data-style="shadcn"]');
  assert.ok(themesCss.includes('--sh-ring-offset'), 'missing shadcn focus ring tokens');
  assert.ok(themesCss.includes('prefers-reduced-transparency: reduce'), 'missing reduced-transparency fallback');
});

test('shadcn renders crisp Lucide vector icons while classic preserves Umaru portraits', () => {
  const root = path.resolve(__dirname, '..');
  const html = fs.readFileSync(path.join(root, 'template.html'), 'utf8');
  const window = { Vue: { h }, ECSThemes: Themes, ECSDashboard: Dashboard };
  vm.runInNewContext(fs.readFileSync(path.join(root, 'static/js/stickers.js'), 'utf8'), { window });

  const stickerNames = [...new Set([...html.matchAll(/<sticker\s+name="([^"]+)"/g)].map((m) => m[1]))];
  assert.ok(stickerNames.length > 20, 'expected static stickers in template.html');

  for (const name of stickerNames) {
    const classicVnode = window.ECSSticker.render.call({ name, $root: { uiStyle: 'classic' } });
    assert.equal(classicVnode.children[0].tag, 'img', `classic sticker "${name}" must render Umaru img`);
    assert.match(classicVnode.children[0].attrs.src, /^static\/img\/umaru\/.+\.webp$/);

    const shadcnVnode = window.ECSSticker.render.call({ name, $root: { uiStyle: 'shadcn' } });
    assert.equal(shadcnVnode.children[0].tag, 'svg', `shadcn sticker "${name}" must render Lucide svg`);
    assert.equal(shadcnVnode.children[0].attrs.viewBox, '0 0 24 24');
    assert.ok(shadcnVnode.children[0].children[0].attrs.d.length > 5, `shadcn sticker "${name}" missing SVG path`);
    assert.notEqual(JSON.stringify(classicVnode), JSON.stringify(shadcnVnode));
  }

  for (const navItem of Dashboard.nav) {
    assert.equal(Themes.renderIconByTheme(h, 'classic', navItem.id), null);
    const navSvg = Themes.renderIconByTheme(h, 'shadcn', navItem.id);
    assert.equal(navSvg.tag, 'svg');
    assert.equal(navSvg.attrs.viewBox, '0 0 24 24');
    assert.ok(navSvg.children[0].attrs.d.length > 5);
  }
});

test('charts.js switches palette cleanly for shadcn light/dark and keeps classic intact', () => {
  const captured = [];
  const fakeChart = {
    isDisposed: () => false,
    dispose: () => {},
    resize: () => {},
    setOption: (opt) => captured.push(opt)
  };
  const root = { echarts: { init: () => fakeChart } };
  const sandbox = { globalThis: root };
  const chartsSrc = fs.readFileSync(path.resolve(__dirname, '../static/js/charts.js'), 'utf8');
  const mod = { exports: {} };
  vm.runInNewContext(chartsSrc, { ...sandbox, module: mod, exports: mod.exports });
  const api = mod.exports;

  const el = {};
  const pts = [{ time: '00:00', value: 1.5 }, { time: '01:00', value: 2.25 }];

  api.renderTrafficTrend(el, pts, '24h', false, 'classic');
  api.renderTrafficTrend(el, pts, '24h', false, 'shadcn');
  api.renderTrafficTrend(el, pts, '24h', true, 'shadcn');

  assert.equal(captured.length, 3);
  assert.equal(captured[0].series[0].lineStyle.color, '#e26f32');
  assert.equal(captured[0].xAxis.axisLine.show, false);

  assert.equal(captured[1].series[0].lineStyle.color, '#18181b');
  assert.equal(captured[1].tooltip.backgroundColor, '#ffffff');
  assert.equal(captured[1].xAxis.axisLine.show, true);

  assert.equal(captured[2].series[0].lineStyle.color, '#fafafa');
  assert.equal(captured[2].tooltip.backgroundColor, '#09090b');
  assert.equal(captured[2].xAxis.axisLine.show, true);
});

test('template.html wires themes assets and share-safe style switcher', () => {
  const html = fs.readFileSync(path.resolve(__dirname, '../template.html'), 'utf8');
  assert.ok(html.includes('static/css/themes.css?v=__ASSET_VERSION__'), 'missing themes.css link');
  assert.ok(html.includes('static/js/themes.js?v=__ASSET_VERSION__'), 'missing themes.js script');
  assert.ok(html.includes('class="style-switcher-wrap" data-share-safe'), 'style switcher must be share-safe');
  assert.equal((html.match(/<theme-nav-icon\b/g) || []).length, 2, 'expected desktop & mobile theme-nav-icon hooks');
});
