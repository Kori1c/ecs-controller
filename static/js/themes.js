/* ==========================================================================
   UI Theme Engine for ECS Controller (Umaru Classic + Shadcn UI Neutral/Zinc)
   Classic preserves 100% of existing Umaru artwork, icons, and layout.
   Shadcn provides crisp Neutral/Zinc tokens, Lucide-style monoline icons,
   circular iris view-transitions, and a subtle architectural dot-grid canvas.
   ========================================================================== */
(function (root, factory) {
  const api = factory(root);
  if (typeof module === 'object' && module.exports) module.exports = api;
  else root.ECSThemes = api;
})(typeof globalThis !== 'undefined' ? globalThis : this, function (root) {
  'use strict';

  const img = (theme, kind) => 'static/img/themes/' + theme + '/' + kind + '.webp';

  const THEMES = [
    {
      id: 'classic',
      name: '经典暖系',
      short: '经典',
      tag: 'Umaru Classic',
      desc: '经典小埋暖昼与夜空双色、圆润卡片与手绘贴纸',
      logo: 'static/img/umaru-avatar.webp',
      hero: 'static/img/umaru-day.webp',
      swatches: ['#FFF8F1', '#FFB36B', '#AC461E', '#157055']
    },
    {
      id: 'shadcn',
      name: 'Shadcn UI',
      short: 'Shadcn',
      tag: 'Neutral Zinc',
      desc: '经典 Shadcn 中性灰白、1px 精细描边、双环焦点与 Lucide 图标',
      logo: img('shadcn', 'logo'),
      hero: img('shadcn', 'hero'),
      swatches: ['#FFFFFF', '#F4F4F5', '#18181B', '#09090B']
    }
  ];

  const VALID_IDS = new Set(THEMES.map((t) => t.id));
  const normalizeStyle = (id) => (VALID_IDS.has(id) ? id : 'classic');
  const getThemeMeta = (id) => THEMES.find((t) => t.id === normalizeStyle(id)) || THEMES[0];

  /* Crisp Lucide-style 24x24 Geometric Monoline Set (1.75px round caps/joins) */
  const SHADCN = {
    dashboard: 'M3 5a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v5a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2zm10 0a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v2a2 2 0 0 1-2 2h-4a2 2 0 0 1-2-2zm0 8a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v6a2 2 0 0 1-2 2h-4a2 2 0 0 1-2-2zM3 16a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v3a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z',
    instances: 'M4 4h16a2 2 0 0 1 2 2v3a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2zm0 9h16a2 2 0 0 1 2 2v3a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2v-3a2 2 0 0 1 2-2zm2-5.5h.01M6 16.5h.01M10 7.5h6M10 16.5h6',
    accounts: 'M3 7a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2zm0 3.5h18M7 15h3M14 15h3',
    rotation: 'M21 12a9 9 0 0 0-9-9 9.75 9.75 0 0 0-6.74 2.74L3 8M3 3v5h5M3 12a9 9 0 0 0 9 9 9.75 9.75 0 0 0 6.74-2.74L21 16M16 16h5v5',
    logs: 'M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7zM14 2v5h5M8 13h8M8 17h5M8 9h2',
    settings: 'M21 5h-7M10 5H3M21 12h-9M8 12H3M21 19h-5M12 19H3M14 2.5v5M8 9.5v5M16 16.5v5',
    list: 'M9 6h11M9 12h11M9 18h11M4 6h.01M4 12h.01M4 18h.01',
    pool: 'M12 2.5L2.5 7.5 12 12.5l9.5-5zM2.5 12.5L12 17.5l9.5-5M2.5 17L12 22l9.5-5',
    about: 'M12 22a10 10 0 1 0 0-20 10 10 0 0 0 0 20zm0-6v-4m0-4h.01',
    trend: 'M22 7l-8.5 8.5-5-5L2 17M16 7h6v6',
    today: 'M8 2v4M16 2v4M5 4h14a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2zM3 10h18M8 14h.01M12 14h.01M16 14h.01',
    yesterday: 'M3 12a9 9 0 1 0 9-9 9.75 9.75 0 0 0-6.74 2.74L3 8M3 3v5h5M12 7v5l3.5 2',
    protect: 'M20 13c0 5-3.5 7.5-7.66 8.95a1 1 0 0 1-.67-.01C7.5 20.5 4 18 4 13V6a1 1 0 0 1 1-1c2 0 4.5-1.2 6.24-2.72a1.17 1.17 0 0 1 1.52 0C14.51 3.81 17 5 19 5a1 1 0 0 1 1 1zM9 12l2 2 4-4',
    cup: 'M10 2v2M14 2v2M16 8a1 1 0 0 1 1 1v8a4 4 0 0 1-4 4H7a4 4 0 0 1-4-4V9a1 1 0 0 1 1-1h14a4 4 0 1 1 0 8h-1M6 2v2',
    cost: 'M12 22a10 10 0 1 0 0-20 10 10 0 0 0 0 20zM9 8l3 4 3-4M9 13h6M9 16h6M12 12v6',
    balance: 'M12 3v18M5 7h14M16 16l3-8 3 8c-.87.65-1.92 1-3 1s-2.13-.35-3-1zM2 16l3-8 3 8c-.87.65-1.92 1-3 1s-2.13-.35-3-1zM7 21h10',
    automation: 'M3 5a2 2 0 0 1 2-2h3a2 2 0 0 1 2 2v3a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2zm11 11a2 2 0 0 1 2-2h3a2 2 0 0 1 2 2v3a2 2 0 0 1-2 2h-3a2 2 0 0 1-2-2zM6.5 10v5a2 2 0 0 0 2 2H14',
    ddns: 'M12 22a10 10 0 1 0 0-20 10 10 0 0 0 0 20zM2 12h20M12 2a14.5 14.5 0 0 0 0 20 14.5 14.5 0 0 0 0-20z',
    notify: 'M10.268 21a2 2 0 0 0 3.464 0M3.262 15.326A1 1 0 0 0 4 17h16a1 1 0 0 0 .74-1.673C19.41 13.956 18 12.499 18 8A6 6 0 0 0 6 8c0 4.499-1.411 5.956-2.738 7.326z',
    apikeys: 'M2.586 17.414A2 2 0 0 0 2 18.828V21a1 1 0 0 0 1 1h3a1 1 0 0 0 1-1v-1a1 1 0 0 1 1-1h1a1 1 0 0 0 1-1v-1a1 1 0 0 1 1-1h.172a2 2 0 0 0 1.414-.586l.814-.814a6.5 6.5 0 1 0-4-4zM16.5 7.5a.5.5 0 1 0 0 .01',
    security: 'M5 11h14a2 2 0 0 1 2 2v7a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-7a2 2 0 0 1 2-2zM7 11V7a5 5 0 0 1 10 0v4',
    brand: 'M5.5 8.5L9 12l-3.5 3.5L2 12zM12 2l3.5 3.5L12 9 8.5 5.5zM18.5 8.5L22 12l-3.5 3.5L15 12zM12 15l3.5 3.5L12 22l-3.5-3.5z',
    privacy: 'M10.733 5.076a10.744 10.744 0 0 1 11.205 6.575 1 1 0 0 1 0 .696 10.747 10.747 0 0 1-1.444 2.49M14.084 14.158a3 3 0 0 1-4.242-4.242M17.479 17.499a10.75 10.75 0 0 1-15.417-5.151 1 1 0 0 1 0-.696 10.75 10.75 0 0 1 4.446-5.143M2 2l20 20',
    reveal: 'M2.062 12.348a1 1 0 0 1 0-.696 10.75 10.75 0 0 1 19.876 0 1 1 0 0 1 0 .696 10.75 10.75 0 0 1-19.876 0zM12 15a3 3 0 1 0 0-6 3 3 0 0 0 0 6z',
    sun: 'M12 16a4 4 0 1 0 0-8 4 4 0 0 0 0 8zM12 2v2M12 20v2M4.93 4.93l1.41 1.41M17.66 17.66l1.41 1.41M2 12h2M20 12h2M6.34 17.66l-1.41 1.41M19.07 4.93l-1.41 1.41',
    moon: 'M12 3a6 6 0 0 0 9 9 9 9 0 1 1-9-9z',
    system: 'M4 3h16a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2zM8 21h8M12 17v4',
    search: 'M11 19a8 8 0 1 0 0-16 8 8 0 0 0 0 16zM21 21l-4.3-4.3',
    logout: 'M9 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h4M16 17l5-5-5-5M21 12H9',
    add: 'M5 12h14M12 5v14',
    create: 'M12 22a10 10 0 1 0 0-20 10 10 0 0 0 0 20zM8 12h8M12 8v8',
    edit: 'M21.174 6.812a1 1 0 0 0-3.986-3.987L3.842 16.174a2 2 0 0 0-.5.83l-1.321 4.352a.5.5 0 0 0 .623.622l4.353-1.32a2 2 0 0 0 .83-.497zM15 5l4 4',
    save: 'M20 6L9 17l-5-5',
    remove: 'M3 6h18M19 6v14c0 1-1 2-2 2H7c-1 0-2-1-2-2V6M8 6V4c0-1 1-2 2-2h4c1 0 2 1 2 2v2M10 11v6M14 11v6',
    copy: 'M10 8h10a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2H10a2 2 0 0 1-2-2V10a2 2 0 0 1 2-2zM4 16c-1.1 0-2-.9-2-2V4c0-1.1.9-2 2-2h10c1.1 0 2 .9 2 2',
    close: 'M18 6L6 18M6 6l12 12',
    up: 'M5 12l7-7 7 7M12 19V5',
    down: 'M12 5v14M19 12l-7 7-7-7',
    back: 'M12 19l-7-7 7-7M19 12H5',
    sync: 'M21 12a9 9 0 1 1-9-9c2.52 0 4.93 1 6.74 2.74L21 8M21 3v5h-5',
    swap: 'M8 3L4 7l4 4M4 7h16M16 21l4-4-4-4M20 17H4',
    send: 'M14.536 21.686a.5.5 0 0 0 .937-.024l6.5-19a.496.496 0 0 0-.635-.635l-19 6.5a.5.5 0 0 0-.024.937l7.93 3.18a2 2 0 0 1 1.112 1.11zM21.854 2.147l-10.94 10.939',
    power: 'M12 2v10M18.4 6.6a9 9 0 1 1-12.77.04',
    stop: 'M5 3h14a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2z',
    download: 'M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4M7 10l5 5 5-5M12 15V3',
    upload: 'M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4M17 8l-5-5-5 5M12 3v12',
    next: 'M5 12h14M12 5l7 7-7 7',
    help: 'M12 22a10 10 0 1 0 0-20 10 10 0 0 0 0 20zM9.09 9a3 3 0 0 1 5.83 1c0 2-3 3-3 3M12 17h.01',
    label: 'M12.586 2.586A2 2 0 0 0 11.172 2H4a2 2 0 0 0-2 2v7.172a2 2 0 0 0 .586 1.414l8.704 8.704a2.426 2.426 0 0 0 3.42 0l6.58-6.58a2.426 2.426 0 0 0 0-3.42zM7.5 7.5a.5.5 0 1 0 0 .01',
    speed: 'M12 14l4-4M3.34 19a10 10 0 1 1 17.32 0',
    star: 'M9.937 15.5A2 2 0 0 0 8.5 14.063l-6.135-1.582a.5.5 0 0 1 0-.962L8.5 9.936A2 2 0 0 0 9.937 8.5l1.582-6.135a.5.5 0 0 1 .963 0L14.063 8.5A2 2 0 0 0 15.5 9.937l6.135 1.581a.5.5 0 0 1 0 .964L15.5 14.063a2 2 0 0 0-1.437 1.437l-1.582 6.135a.5.5 0 0 1-.963 0zM20 3v4M22 5h-4',
    theme: 'M12 22a10 10 0 1 0 0-20 10 10 0 0 0 0 20zM12 18a6 6 0 0 0 0-12v12z',
    palette: 'M11 17a4 4 0 0 1-8 0V5a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2zM16.7 13H19a2 2 0 0 1 2 2v4a2 2 0 0 1-2 2H7M7 17h.01M11 8l2.3-2.3a2.4 2.4 0 0 1 3.404.004L18.6 7.6a2.4 2.4 0 0 1 .026 3.434L9.9 19.8'
  };

  function renderIconByTheme(h, rawStyle, rawName) {
    const style = normalizeStyle(rawStyle);
    const name = rawName || 'star';
    if (style === 'shadcn') {
      const d = Object.hasOwn(SHADCN, name) ? SHADCN[name] : SHADCN.star;
      return h('svg', {
        viewBox: '0 0 24 24',
        class: 'theme-svg theme-svg-shadcn',
        focusable: 'false',
        'aria-hidden': 'true'
      }, [
        h('path', {
          d,
          fill: 'none',
          stroke: 'currentColor',
          'stroke-width': '1.75',
          'stroke-linecap': 'round',
          'stroke-linejoin': 'round'
        })
      ]);
    }
    return null;
  }

  function renderSticker(h, style, name) {
    return h('span', {
      class: ['sticker', 'theme-sticker', 'theme-sticker-' + normalizeStyle(style), 'sticker-' + (name || 'star')],
      'aria-hidden': 'true'
    }, [renderIconByTheme(h, style, name)]);
  }

  const NavIconComponent = {
    props: { name: String, theme: String },
    render() {
      return renderIconByTheme(root.Vue.h, this.theme, this.name);
    }
  };

  /* Circular Iris View-Transition & Transition-Suppression Helper */
  let activeVT = null;
  function motionAllowed() {
    if (!root.document) return false;
    if (root.document.querySelector('#app.no-motion')) return false;
    if (root.matchMedia && root.matchMedia('(prefers-reduced-motion: reduce)').matches) return false;
    return true;
  }

  function suppressTransitionsOnce(doc) {
    const html = doc.documentElement;
    html.setAttribute('data-vt-switching', '');
    root.requestAnimationFrame(() => {
      root.requestAnimationFrame(() => html.removeAttribute('data-vt-switching'));
    });
  }

  function runThemeTransition(applyFn, ev) {
    const doc = root.document;
    if (!doc) { applyFn(); return; }
    const hasEvent = ev && (typeof ev.clientX === 'number' || ev.currentTarget);
    if (!hasEvent || !doc.startViewTransition || !motionAllowed() || doc.visibilityState === 'hidden') {
      suppressTransitionsOnce(doc);
      applyFn();
      return;
    }
    let x = ev.clientX, y = ev.clientY;
    if ((!x && !y) && ev.currentTarget && ev.currentTarget.getBoundingClientRect) {
      const rect = ev.currentTarget.getBoundingClientRect();
      x = rect.left + rect.width / 2;
      y = rect.top + rect.height / 2;
    }
    const w = root.innerWidth || 1280, h = root.innerHeight || 800;
    if (!Number.isFinite(x) || !Number.isFinite(y)) { x = w - 56; y = 32; }
    const maxR = Math.ceil(Math.hypot(Math.max(x, w - x), Math.max(y, h - y)));
    const html = doc.documentElement;
    html.style.setProperty('--vt-x', Math.round(x) + 'px');
    html.style.setProperty('--vt-y', Math.round(y) + 'px');
    html.style.setProperty('--vt-r', maxR + 'px');
    if (activeVT) { try { activeVT.skipTransition(); } catch (_) {} }
    html.setAttribute('data-vt-switching', '');
    try {
      const vt = doc.startViewTransition(() => { applyFn(); });
      activeVT = vt;
      vt.finished.finally(() => {
        if (activeVT === vt) activeVT = null;
        html.removeAttribute('data-vt-switching');
      });
    } catch (_) {
      html.removeAttribute('data-vt-switching');
      applyFn();
    }
  }

  /* Restrained architectural zinc dot-grid ambient canvas (active only on shadcn) */
  let fxBound = false;
  function bindInteractiveFX() {
    if (fxBound || !root.document || !root.addEventListener) return;
    fxBound = true;
    const doc = root.document;
    const html = doc.documentElement;
    const canvas = doc.createElement('canvas');
    canvas.className = 'theme-fx-canvas';
    canvas.setAttribute('aria-hidden', 'true');
    if (doc.body) doc.body.prepend(canvas);
    const ctx = canvas.getContext && canvas.getContext('2d');
    if (!ctx) return;

    let cw = 0, ch = 0, dpr = 1, loopId = 0, px = -999, py = -999;
    let lastDraw = 0, lastPtrAt = 0;

    const resize = () => {
      cw = root.innerWidth || 1280;
      ch = root.innerHeight || 800;
      dpr = Math.min(root.devicePixelRatio || 1, 2);
      canvas.width = Math.round(cw * dpr);
      canvas.height = Math.round(ch * dpr);
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
    };

    const draw = (now) => {
      loopId = 0;
      if (doc.hidden || !motionAllowed()) {
        ctx.clearRect(0, 0, cw, ch);
        return;
      }
      const st = html.getAttribute('data-style') || 'classic';
      if (st !== 'shadcn') {
        ctx.clearRect(0, 0, cw, ch);
        return;
      }
      const activeInteractive = now - lastPtrAt < 320;
      const minGap = activeInteractive ? 14 : 38;
      if (lastDraw && now - lastDraw < minGap) {
        loopId = root.requestAnimationFrame(draw);
        return;
      }
      lastDraw = now;

      const dark = html.getAttribute('data-theme') === 'dark';
      const t = now * 0.001;
      ctx.clearRect(0, 0, cw, ch);
      ctx.save();

      const step = 36;
      const rgb = dark ? '250,250,250' : '24,24,27';
      const baseAl = dark ? 0.05 : 0.045;
      ctx.fillStyle = `rgba(${rgb},${baseAl})`;
      for (let gx = step * 0.5; gx < cw; gx += step) {
        for (let gy = step * 0.5; gy < ch; gy += step) {
          ctx.fillRect(gx - 0.65, gy - 0.65, 1.3, 1.3);
        }
      }

      const anchors = [
        [0.18, 0.24, 0],
        [0.82, 0.20, 2.1],
        [0.74, 0.72, 4.2]
      ];
      ctx.lineWidth = 1;
      for (let i = 0; i < anchors.length; i++) {
        const a = anchors[i];
        const nx = Math.round((cw * a[0]) / step) * step + step * 0.5;
        const ny = Math.round((ch * a[1]) / step) * step + step * 0.5;
        const breath = 0.5 + 0.5 * Math.sin(t * 0.75 + a[2]);
        const al = (dark ? 0.07 : 0.06) + breath * (dark ? 0.14 : 0.11);
        ctx.strokeStyle = `rgba(${rgb},${al})`;
        ctx.beginPath();
        ctx.moveTo(nx - 5, ny); ctx.lineTo(nx + 5, ny);
        ctx.moveTo(nx, ny - 5); ctx.lineTo(nx, ny + 5);
        ctx.stroke();
        ctx.fillStyle = `rgba(${rgb},${al * 1.3})`;
        ctx.fillRect(nx - 1.25, ny - 1.25, 2.5, 2.5);
      }

      if (px > 0 && py > 0 && px < cw && py < ch) {
        const r = 132, r2 = r * r;
        const sx = Math.max(step * 0.5, Math.floor((px - r) / step) * step + step * 0.5);
        const sy = Math.max(step * 0.5, Math.floor((py - r) / step) * step + step * 0.5);
        for (let gx = sx; gx <= px + r && gx < cw; gx += step) {
          for (let gy = sy; gy <= py + r && gy < ch; gy += step) {
            const d2 = (gx - px) * (gx - px) + (gy - py) * (gy - py);
            if (d2 < r2) {
              const k = 1 - Math.sqrt(d2) / r;
              const al = k * k * (dark ? 0.24 : 0.18);
              ctx.fillStyle = `rgba(${rgb},${al})`;
              ctx.fillRect(gx - 1.15, gy - 1.15, 2.3, 2.3);
            }
          }
        }
        const nearX = Math.round((px - step * 0.5) / step) * step + step * 0.5;
        const nearY = Math.round((py - step * 0.5) / step) * step + step * 0.5;
        ctx.strokeStyle = `rgba(${rgb},${dark ? 0.22 : 0.16})`;
        ctx.beginPath();
        ctx.moveTo(nearX - 4.5, nearY); ctx.lineTo(nearX + 4.5, nearY);
        ctx.moveTo(nearX, nearY - 4.5); ctx.lineTo(nearX, nearY + 4.5);
        ctx.stroke();
      }
      ctx.restore();
      loopId = root.requestAnimationFrame(draw);
    };

    const ensureLoop = () => {
      if (!loopId && !doc.hidden && motionAllowed() && (html.getAttribute('data-style') || 'classic') === 'shadcn') {
        loopId = root.requestAnimationFrame(draw);
      } else if ((html.getAttribute('data-style') || 'classic') !== 'shadcn') {
        ctx.clearRect(0, 0, cw, ch);
      }
    };

    resize();
    root.addEventListener('resize', resize, { passive: true });
    doc.addEventListener('visibilitychange', () => {
      if (doc.hidden && loopId) { root.cancelAnimationFrame(loopId); loopId = 0; }
      else ensureLoop();
    });
    doc.addEventListener('pointermove', (ev) => {
      if (ev.pointerType === 'touch') return;
      px = ev.clientX; py = ev.clientY;
      lastPtrAt = ev.timeStamp || Date.now();
      ensureLoop();
    }, { passive: true });
    doc.addEventListener('pointerleave', () => { px = -999; py = -999; }, { passive: true });

    if (typeof root.MutationObserver === 'function') {
      new root.MutationObserver(() => ensureLoop()).observe(html, { attributes: true, attributeFilter: ['data-style', 'data-theme'] });
      const appEl = doc.getElementById('app');
      if (appEl) new root.MutationObserver(() => ensureLoop()).observe(appEl, { attributes: true, attributeFilter: ['class'] });
    }
    ensureLoop();
  }

  return {
    THEMES,
    normalizeStyle,
    getThemeMeta,
    renderIconByTheme,
    renderSticker,
    NavIconComponent,
    runThemeTransition,
    bindInteractiveFX
  };
});
