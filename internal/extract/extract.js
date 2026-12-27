// SPDX-License-Identifier: Apache-2.0
//
// extract.js walks each slide root and returns the scene fragment for this
// source as JSON. The JSON field names match the Go scene package.
//
// Coordinates: getBoundingClientRect() values are mapped into slide space by
// G (origin, slide scale, centering offset). Lengths read from computed style
// are multiplied by L = G.s * ctx.ts (slide scale x cumulative CSS transform
// scale).
(() => {
  'use strict';
  const H = (window.__h2p = window.__h2p || {});

  const REPLACED = new Set(['img', 'svg', 'canvas', 'video', 'iframe', 'object', 'embed', 'input', 'textarea', 'select', 'progress', 'meter', 'audio']);
  // Equations (MathJax, KaTeX, MathML) are drawn from many small positioned
  // glyphs in fonts PowerPoint does not have, or not at all (MathML): each
  // one becomes a single picture, and in a line of text it is handled like
  // a replaced element.
  const MATH = 'mjx-container, .katex, math';
  const replaced = (n) => REPLACED.has(n.localName) || n.matches(MATH);
  const RASTER_TAGS = new Set(['canvas', 'video', 'iframe', 'object', 'embed', 'input', 'textarea', 'select', 'progress', 'meter']);
  const GENERIC = new Set(['serif', 'sans-serif', 'monospace', 'cursive', 'fantasy', 'system-ui', 'ui-serif', 'ui-sans-serif', 'ui-monospace', 'ui-rounded', 'math', 'emoji', 'fangsong', '-apple-system', 'blinkmacsystemfont']);

  let O; // options
  let G; // per-slide geometry {i, ox, oy, s, dx, dy, W, H, clip}
  let OUT; // result under construction
  const R = document.createRange();

  const px = (v) => parseFloat(v) || 0;
  const near = (a, b, e) => Math.abs(a - b) <= (e === undefined ? 0.5 : e);
  const X = (x) => (x - G.ox) * G.s + G.dx;
  const Y = (y) => (y - G.oy) * G.s + G.dy;
  const rectBox = (r) => ({ x: X(r.left), y: Y(r.top), w: r.width * G.s, h: r.height * G.s });

  // ---------------------------------------------------------------- utils

  function splitTop(s, sep) {
    const out = [];
    let depth = 0, cur = '', q = '';
    for (const ch of s) {
      if (q) {
        cur += ch;
        if (ch === q) q = '';
        continue;
      }
      if (ch === '"' || ch === "'") { q = ch; cur += ch; continue; }
      if (ch === '(') depth++;
      else if (ch === ')') depth--;
      if (depth === 0 && (sep === ' ' ? /\s/.test(ch) : ch === sep)) {
        if (cur.trim() !== '') out.push(cur.trim());
        cur = '';
      } else cur += ch;
    }
    if (cur.trim() !== '') out.push(cur.trim());
    return out;
  }

  const colorCache = new Map();
  let colorCtx = null;
  function parseColor(str) {
    if (!str || str === 'transparent' || str === 'none') return { r: 0, g: 0, b: 0, a: 0 };
    let c = colorCache.get(str);
    if (c) return c;
    const m = /^rgba?\(\s*([\d.]+)\s*,\s*([\d.]+)\s*,\s*([\d.]+)\s*(?:,\s*([\d.]+)\s*)?\)$/.exec(str);
    if (m) {
      c = { r: Math.round(+m[1]), g: Math.round(+m[2]), b: Math.round(+m[3]), a: m[4] === undefined ? 1 : +m[4] };
    } else {
      // Modern color spaces (oklch, lab, color(display-p3 ...)): let the
      // canvas convert to 8-bit sRGB.
      if (!colorCtx) {
        const cv = document.createElement('canvas');
        cv.width = cv.height = 1;
        colorCtx = cv.getContext('2d', { willReadFrequently: true });
      }
      colorCtx.clearRect(0, 0, 1, 1);
      colorCtx.fillStyle = '#000';
      colorCtx.fillStyle = str;
      colorCtx.fillRect(0, 0, 1, 1);
      const d = colorCtx.getImageData(0, 0, 1, 1).data;
      c = { r: d[0], g: d[1], b: d[2], a: Math.round((d[3] / 255) * 1000) / 1000 };
    }
    colorCache.set(str, c);
    return c;
  }
  const sameColor = (a, b) => a.r === b.r && a.g === b.g && a.b === b.b && near(a.a, b.a, 0.004);
  function over(top, bottom) {
    // Composite `top` over an opaque-ish `bottom`.
    const a = top.a + bottom.a * (1 - top.a);
    if (a <= 0) return { r: 0, g: 0, b: 0, a: 0 };
    const ch = (t, b) => Math.round((t * top.a + b * bottom.a * (1 - top.a)) / a);
    return { r: ch(top.r, bottom.r), g: ch(top.g, bottom.g), b: ch(top.b, bottom.b), a };
  }

  function fnv(s) {
    let h = 0x811c9dc5;
    for (let i = 0; i < s.length; i++) {
      h ^= s.charCodeAt(i);
      h = Math.imul(h, 0x01000193);
    }
    return (h >>> 0).toString(16).padStart(8, '0');
  }
  function domPath(el) {
    const parts = [];
    for (let n = el; n && n.nodeType === 1 && n !== document.documentElement; n = n.parentElement) {
      let i = 1;
      for (let s = n.previousElementSibling; s; s = s.previousElementSibling) i++;
      parts.push(n.localName + ':' + i);
    }
    return parts.reverse().join('/');
  }
  // cssPath names an element for warnings: up to three steps, stopping at an
  // id. A step that would also match a sibling gets :nth-child, so two
  // elements never share a name.
  H.cssPath = function (el) {
    const parts = [];
    const step = (n) => {
      if (n.id) return n.localName + '#' + n.id;
      return n.localName + (n.classList && n.classList.length ? '.' + n.classList[0] : '');
    };
    for (let n = el, d = 0; n && n.nodeType === 1 && d < 3; n = n.parentElement, d++) {
      let s = step(n);
      const p = n.parentElement;
      if (!n.id && p) {
        const sibs = Array.from(p.children);
        if (sibs.some((c) => c !== n && step(c) === s)) s += ':nth-child(' + (sibs.indexOf(n) + 1) + ')';
      }
      parts.push(s);
      if (n.id) break;
    }
    return parts.reverse().join(' > ');
  };
  const warned = new Set();
  function warn(code, el, message) {
    const element = el ? H.cssPath(el) : '';
    const key = code + '|' + G.i + '|' + (el ? domPath(el) : '') + '|' + message;
    if (warned.has(key)) return;
    warned.add(key);
    OUT.warnings.push({ code, slide: G.i + 1, element, message });
  }
  function nameOf(el) {
    return el.id || (el.classList && el.classList[0]) || el.localName;
  }
  function baseNode(el, kind, box, ctx, suffix) {
    return {
      id: 's' + G.i + '-' + fnv(domPath(el)) + (suffix || ''),
      name: nameOf(el) + (suffix && suffix[1] === 'p' ? suffix : ''),
      kind,
      box: { x: box.x, y: box.y, w: box.w, h: box.h },
      rotate: box.rot || 0,
      opacity: ctx.opacity,
      radius: [0, 0, 0, 0],
    };
  }
  function linkOf(el) {
    const a = el.closest ? el.closest('a[href]') : null;
    if (!a) return '';
    const href = a.href || '';
    return /^(https?:|mailto:|tel:)/i.test(href) ? href : '';
  }

  // ---------------------------------------------------------------- geometry

  // parseTransform reads the element's own 2D transform. ok=false means the
  // transform cannot be expressed as rotation + uniform scale.
  function parseTransform(cs) {
    let ang = 0, sc = 1, ok = true;
    const t = cs.transform;
    if (t && t !== 'none') {
      const m = /^matrix\(([^)]+)\)$/.exec(t);
      if (!m) return { ok: false, ang: 0, sc: 1 };
      const [a, b, c, d] = m[1].split(',').map(Number);
      sc = Math.hypot(a, b);
      if (sc < 1e-6 || Math.abs(a - d) > 1e-3 * Math.max(1, sc) || Math.abs(b + c) > 1e-3 * Math.max(1, sc)) return { ok: false, ang: 0, sc: 1 };
      ang = (Math.atan2(b, a) * 180) / Math.PI;
    }
    if (cs.rotate && cs.rotate !== 'none') {
      const m = /^(-?[\d.]+)(deg|rad|turn|grad)$/.exec(cs.rotate);
      if (!m) return { ok: false, ang: 0, sc: 1 };
      ang += +m[1] * { deg: 1, rad: 180 / Math.PI, turn: 360, grad: 0.9 }[m[2]];
    }
    if (cs.scale && cs.scale !== 'none') {
      const p = cs.scale.split(/\s+/).map(Number);
      if (p.some((v) => !(v > 0)) || (p.length > 1 && !near(p[0], p[1], 1e-3)) || (p.length > 2 && !near(p[2], 1, 1e-3))) return { ok: false, ang: 0, sc: 1 };
      sc *= p[0];
    }
    return { ok, ang, sc };
  }
  const normAng = (a) => {
    a = ((a % 360) + 360) % 360;
    return near(a, 0, 0.01) || near(a, 360, 0.01) ? 0 : a;
  };

  // boxOf returns the element's untransformed border box in slide space,
  // centered where the transformed element is, plus the rotation.
  function boxOf(el, ctx) {
    const r = el.getBoundingClientRect();
    const rot = normAng(ctx.ang);
    if (!rot || el.offsetWidth === undefined) {
      const b = rectBox(r);
      b.rot = 0;
      return b;
    }
    const w = el.offsetWidth * ctx.ts * G.s, h = el.offsetHeight * ctx.ts * G.s;
    const cx = X(r.left + r.width / 2), cy = Y(r.top + r.height / 2);
    return { x: cx - w / 2, y: cy - h / 2, w, h, rot };
  }
  // quadBox converts a border quad (8 numbers, viewport px) into a box.
  function quadBox(q) {
    const w = Math.hypot(q[2] - q[0], q[3] - q[1]) * G.s, h = Math.hypot(q[4] - q[2], q[5] - q[3]) * G.s;
    const cx = X((q[0] + q[2] + q[4] + q[6]) / 4), cy = Y((q[1] + q[3] + q[5] + q[7]) / 4);
    const rot = normAng((Math.atan2(q[3] - q[1], q[2] - q[0]) * 180) / Math.PI);
    return { x: cx - w / 2, y: cy - h / 2, w, h, rot };
  }
  function union(boxes) {
    let x0 = Infinity, y0 = Infinity, x1 = -Infinity, y1 = -Infinity;
    for (const b of boxes) {
      x0 = Math.min(x0, b.x); y0 = Math.min(y0, b.y);
      x1 = Math.max(x1, b.x + b.w); y1 = Math.max(y1, b.y + b.h);
    }
    return { x: x0, y: y0, w: x1 - x0, h: y1 - y0 };
  }

  // ---------------------------------------------------------------- decoration

  function parseShadows(str) {
    if (!str || str === 'none') return [];
    const out = [];
    for (let part of splitTop(str, ',')) {
      const inset = /\binset\b/.test(part);
      part = part.replace(/\binset\b/, '').trim();
      const m = /(-?[\d.]+)px\s+(-?[\d.]+)px(?:\s+(-?[\d.]+)px)?(?:\s+(-?[\d.]+)px)?/.exec(part);
      if (!m) continue;
      const color = parseColor(part.replace(m[0], '').trim() || 'rgb(0,0,0)');
      const s = { inset, color, x: +m[1], y: +m[2], blur: +(m[3] || 0), spread: +(m[4] || 0) };
      if (color.a <= 0.003 || (!s.x && !s.y && !s.blur && !s.spread)) continue;
      out.push(s);
    }
    return out;
  }

  function parseAngle(tok, w, h) {
    let m = /^(-?[\d.]+)(deg|rad|turn|grad)$/.exec(tok);
    if (m) return +m[1] * { deg: 1, rad: 180 / Math.PI, turn: 360, grad: 0.9 }[m[2]];
    m = /^to\s+(.+)$/.exec(tok);
    if (!m) return null;
    const side = m[1].split(/\s+/).sort().join(' ');
    const corner = (Math.atan2(h, w) * 180) / Math.PI; // magic corners
    switch (side) {
      case 'top': return 0;
      case 'right': return 90;
      case 'bottom': return 180;
      case 'left': return 270;
      case 'right top': return corner;
      case 'bottom right': return 180 - corner;
      case 'bottom left': return 180 + corner;
      case 'left top': return 360 - corner;
    }
    return null;
  }

  // parseLinear parses one computed linear-gradient() layer. Returns null if
  // it cannot be represented.
  function parseLinear(layer, w, h) {
    const m = /^linear-gradient\((.*)\)$/s.exec(layer);
    if (!m) return null;
    const args = splitTop(m[1], ',');
    if (!args.length) return null;
    let angle = 180;
    let first = args[0];
    if (/^in\s/.test(first) || /\sin\s+\w+/.test(first)) {
      // color interpolation space ("in oklab"): strip it, keep any direction
      first = first.replace(/\bin\s+[\w-]+(\s+(shorter|longer|increasing|decreasing)\s+hue)?/, '').trim();
      if (first === '') args.shift();
      else args[0] = first;
    }
    const a = parseAngle(args[0], w, h);
    if (a !== null) {
      angle = a;
      args.shift();
    }
    const rad = (angle * Math.PI) / 180;
    const len = Math.abs(w * Math.sin(rad)) + Math.abs(h * Math.cos(rad)) || 1;
    const stops = [];
    for (const arg of args) {
      const toks = splitTop(arg, ' ');
      const pos = [];
      while (toks.length && /^-?[\d.]+(%|px)$/.test(toks[toks.length - 1])) pos.unshift(toks.pop());
      if (!toks.length) continue; // bare color hint: ignore
      const color = parseColor(toks.join(' '));
      const conv = (p) => (p.endsWith('%') ? parseFloat(p) / 100 : (parseFloat(p) * G.s) / len);
      if (!pos.length) stops.push({ pos: null, color });
      for (const p of pos) stops.push({ pos: conv(p), color });
    }
    if (stops.length < 2 || stops.length > 10) return null;
    // Resolve missing positions (CSS rules).
    if (stops[0].pos === null) stops[0].pos = 0;
    if (stops[stops.length - 1].pos === null) stops[stops.length - 1].pos = 1;
    let max = 0;
    for (const s of stops) {
      if (s.pos !== null) {
        s.pos = Math.max(s.pos, max);
        max = s.pos;
      }
    }
    for (let i = 1; i < stops.length - 1; i++) {
      if (stops[i].pos !== null) continue;
      let j = i;
      while (stops[j].pos === null) j++;
      const a0 = stops[i - 1].pos, a1 = stops[j].pos;
      for (let k = i; k < j; k++) stops[k].pos = a0 + ((a1 - a0) * (k - i + 1)) / (j - i + 1);
      i = j;
    }
    for (const s of stops) s.pos = Math.min(1, Math.max(0, s.pos));
    return { kind: 'linear', color: { r: 0, g: 0, b: 0, a: 0 }, angle: ((angle % 360) + 360) % 360, stops };
  }

  const bgImages = new Map(); // url -> {w, h} | null
  const urlOf = (layer) => {
    const m = /^url\((["']?)(.*)\1\)$/s.exec(layer);
    return m ? m[2].replace(/\\(["'()\\])/g, '$1') : null;
  };
  async function preloadBackgrounds(roots) {
    const urls = new Set();
    for (const root of roots) {
      for (const el of [root, document.body, document.documentElement, ...root.querySelectorAll('*')]) {
        for (const pe of [null, '::before', '::after']) {
          const bi = getComputedStyle(el, pe).backgroundImage;
          if (!bi || bi === 'none' || bi.indexOf('url(') < 0) continue;
          for (const layer of splitTop(bi, ',')) {
            const u = urlOf(layer);
            if (u) urls.add(u);
          }
        }
      }
    }
    await Promise.all(
      Array.from(urls).map(
        (u) =>
          new Promise((res) => {
            const img = new Image();
            img.onload = () => { bgImages.set(u, { w: img.naturalWidth, h: img.naturalHeight }); res(); };
            img.onerror = () => { bgImages.set(u, null); res(); };
            img.src = u;
          })
      )
    );
  }

  function posPct(tok) {
    return /^-?[\d.]+%$/.test(tok) ? parseFloat(tok) / 100 : null;
  }

  // imageFill maps a single url() background layer. Returns a fill, null (no
  // image), or 'raster'.
  function imageFill(url, cs, box, el, which) {
    const nat = bgImages.get(url);
    if (!nat) return null;
    const size = cs.backgroundSize, rep = cs.backgroundRepeat;
    const pos = splitTop(cs.backgroundPosition, ' ');
    const pxp = posPct(pos[0] || '0%'), pyp = posPct(pos[1] || '0%');
    const img = { src: url, crop: [0, 0, 0, 0], inset: [0, 0, 0, 0] };
    const fill = { kind: 'image', color: { r: 0, g: 0, b: 0, a: 0 }, image: img };
    if (size === '100% 100%') return fill;
    if (!nat.w || !nat.h || pxp === null || pyp === null || box.w <= 0 || box.h <= 0) return 'raster';
    if (size === 'cover') {
      const s = Math.max(box.w / nat.w, box.h / nat.h);
      const rw = nat.w * s, rh = nat.h * s;
      const ex = rw - box.w, ey = rh - box.h;
      img.crop = [(pxp * ex) / rw, (pyp * ey) / rh, ((1 - pxp) * ex) / rw, ((1 - pyp) * ey) / rh];
      return fill;
    }
    if (size === 'contain') {
      const s = Math.min(box.w / nat.w, box.h / nat.h);
      const fx = box.w - nat.w * s, fy = box.h - nat.h * s;
      if (!/no-repeat/.test(rep) && (fx > 0.5 || fy > 0.5)) return 'raster';
      img.inset = [(pxp * fx) / box.w, (pyp * fy) / box.h, ((1 - pxp) * fx) / box.w, ((1 - pyp) * fy) / box.h];
      return fill;
    }
    return 'raster';
  }

  function radii(cs, w, h, L) {
    const names = ['borderTopLeftRadius', 'borderTopRightRadius', 'borderBottomRightRadius', 'borderBottomLeftRadius'];
    const rx = [], ry = [];
    for (const n of names) {
      const p = (cs[n] || '0px').split(/\s+/);
      const one = (tok, ref) => (tok.endsWith('%') ? (parseFloat(tok) / 100) * ref : px(tok) * L);
      rx.push(one(p[0], w));
      ry.push(one(p[1] || p[0], h));
    }
    if (!rx.some((v) => v > 0) || w <= 0 || h <= 0) return { r: [0, 0, 0, 0], ellipse: false };
    const f = Math.min(1, w / (rx[0] + rx[1] || 1e-9), w / (rx[3] + rx[2] || 1e-9), h / (ry[0] + ry[3] || 1e-9), h / (ry[1] + ry[2] || 1e-9));
    let ellipse = true;
    const r = [];
    for (let i = 0; i < 4; i++) {
      const x = rx[i] * f, y = ry[i] * f;
      if (x < w / 2 - 0.5 || y < h / 2 - 0.5) ellipse = false;
      r.push(Math.min(x, y));
    }
    return { r, ellipse };
  }

  const DASH = { solid: 'solid', dashed: 'dash', dotted: 'dot', double: 'double' };

  // Chrome draws a <button> the author did not style with its own look, not
  // with the computed style (which says 2px outset in the system button
  // colours). Measured in Chrome: a 1px #767676 border, an #efefef fill
  // and corners rounded by 2.5px; disabled, a #d0d0d0 border and an #eeeeee
  // fill; in a dark colour scheme, one colour for both (the computed
  // background).
  const NATIVE_PROPS = ['backgroundColor', 'backgroundImage', 'borderTopLeftRadius', 'borderTopRightRadius', 'borderBottomRightRadius', 'borderBottomLeftRadius'];
  for (const s of ['Top', 'Right', 'Bottom', 'Left']) for (const p of ['Width', 'Style', 'Color']) NATIVE_PROPS.push('border' + s + p);
  const nativeRefs = new Map();
  // nativeButton returns the look Chrome draws a button with, or null when
  // the author styled it. Any author background, border or radius (or
  // appearance: none) turns the native look off, so the button's style is
  // compared with a probe button whose author styles are reverted. The probe
  // is added and removed in one synchronous step.
  function nativeButton(el, cs) {
    if (!cs.appearance || cs.appearance === 'none') return null;
    const disabled = el.matches(':disabled');
    const key = cs.colorScheme + '|' + disabled;
    let ref = nativeRefs.get(key);
    if (!ref) {
      const wrap = document.createElement('div');
      wrap.setAttribute('data-h2p-probe', '0');
      wrap.style.colorScheme = cs.colorScheme;
      const b = document.createElement('button');
      b.style.cssText = 'all: revert';
      b.disabled = disabled;
      wrap.appendChild(b);
      document.documentElement.appendChild(wrap);
      const pcs = getComputedStyle(b);
      ref = {};
      for (const p of NATIVE_PROPS) ref[p] = pcs[p];
      wrap.remove();
      nativeRefs.set(key, ref);
    }
    for (const p of NATIVE_PROPS) if (cs[p] !== ref[p]) return null;
    const bg = parseColor(cs.backgroundColor);
    if (bg.r + bg.g + bg.b < 3 * 128) return { fill: bg, border: bg }; // dark colour scheme
    if (disabled) return { fill: { r: 238, g: 238, b: 238, a: 1 }, border: { r: 208, g: 208, b: 208, a: 1 } };
    return { fill: { r: 239, g: 239, b: 239, a: 1 }, border: { r: 118, g: 118, b: 118, a: 1 } };
  }

  // decoration reads fill, border, radius and shadow from a computed style.
  // el/which are used for warnings only.
  function decoration(el, cs, box, L, opts) {
    const d = { fill: null, border: null, radius: [0, 0, 0, 0], shape: '', shadow: null, raster: '', visible: false };
    const native = opts && opts.native;
    if (native) {
      // A native button (nativeButton): its own look, plus any box-shadow.
      d.fill = { kind: 'solid', color: native.fill };
      d.border = { width: L, color: native.border, dash: 'solid' };
      const r = Math.min(2.5 * L, box.w / 2, box.h / 2);
      d.radius = [r, r, r, r];
    }
    const clipText = cs.backgroundClip === 'text' || cs.webkitBackgroundClip === 'text';
    const skipFill = (opts && opts.skipFill) || clipText || native;

    // background
    if (!skipFill) {
      const color = parseColor(cs.backgroundColor);
      const layers = cs.backgroundImage && cs.backgroundImage !== 'none' ? splitTop(cs.backgroundImage, ',').filter((l) => l !== 'none') : [];
      if (layers.length > 1) d.raster = 'multiple background layers';
      else if (layers.length === 1) {
        const layer = layers[0];
        const url = urlOf(layer);
        if (url !== null) {
          const f = imageFill(url, cs, box, el);
          if (f === 'raster') d.raster = 'background image size or position';
          else if (f) d.fill = f;
        } else if (/^linear-gradient\(/.test(layer)) {
          const g = parseLinear(layer, box.w, box.h);
          const plain = (cs.backgroundSize === 'auto' || cs.backgroundSize === '100% 100%' || cs.backgroundSize === 'auto auto');
          if (!g || !plain) d.raster = 'gradient';
          else {
            if (color.a > 0) for (const s of g.stops) s.color = over(s.color, color);
            if (g.stops.some((s) => s.color.a > 0.003)) d.fill = g;
          }
        } else d.raster = layer.replace(/\(.*$/s, '');
      }
      if (!d.fill && !d.raster && color.a > 0.003) d.fill = { kind: 'solid', color };
    }
    if (cs.borderImageSource && cs.borderImageSource !== 'none') d.raster = d.raster || 'border-image';

    // borders: top, right, bottom, left
    const sides = [];
    let any = false;
    for (const s of native ? [] : ['Top', 'Right', 'Bottom', 'Left']) {
      const style = cs['border' + s + 'Style'];
      const width = px(cs['border' + s + 'Width']) * L;
      const color = parseColor(cs['border' + s + 'Color']);
      const vis = width > 0 && style !== 'none' && style !== 'hidden' && color.a > 0.003;
      if (vis && !DASH[style]) warn('W_BORDER_STYLE', el, `border-style ${style} is drawn as a solid line`);
      // A double border thinner than 3 CSS px has no room for two lines and a gap.
      let dash = DASH[style] || 'solid';
      if (dash === 'double' && px(cs['border' + s + 'Width']) < 3) dash = 'solid';
      sides.push(vis ? { width, color, dash } : { width: 0, color: { r: 0, g: 0, b: 0, a: 0 }, dash: 'solid' });
      any = any || vis;
    }
    if (any) {
      const [t, r, b, l] = sides;
      const same = (p, q) => near(p.width, q.width, 0.01) && sameColor(p.color, q.color) && p.dash === q.dash;
      if (same(t, r) && same(t, b) && same(t, l)) d.border = { width: t.width, color: t.color, dash: t.dash };
      else d.border = { color: { r: 0, g: 0, b: 0, a: 0 }, sides };
    }

    // radius
    if (!native) {
      const rr = radii(cs, box.w, box.h, L);
      d.radius = rr.r;
      if (rr.ellipse) d.shape = 'ellipse';
    }

    // shadow
    const shadows = parseShadows(cs.boxShadow);
    if (shadows.some((s) => s.inset)) d.raster = d.raster || 'inset shadow';
    const outer = shadows.filter((s) => !s.inset);
    if (outer.length) {
      let pick = outer[0];
      if (outer.length > 1) {
        for (const s of outer) if (s.blur > pick.blur) pick = s;
        warn('W_SHADOW_APPROX', el, `${outer.length} box-shadows: only the one with the largest blur is kept`);
      }
      let blur = pick.blur;
      if (pick.spread) {
        blur = Math.max(0, blur + pick.spread);
        warn('W_SHADOW_APPROX', el, 'box-shadow spread is added to the blur radius');
      }
      d.shadow = { offsetX: pick.x * L, offsetY: pick.y * L, blur: blur * L, color: pick.color };
    }
    d.visible = !!(d.fill || d.border || d.shadow || d.raster);
    if (d.raster && !(shadows.length || any || cs.backgroundImage !== 'none')) d.raster = '';
    return d;
  }

  function applyDeco(node, d) {
    if (d.fill) node.fill = d.fill;
    if (d.border) node.border = d.border;
    node.radius = d.radius;
    if (d.shape) node.shape = d.shape;
    if (d.shadow) node.shadow = d.shadow;
  }

  // applyClip rounds the corners of a node that sits in the corner of a
  // rounded overflow:hidden ancestor (card headers, avatars).
  function applyClip(node, ctx) {
    const c = ctx.clip;
    if (!c || node.rotate) return;
    const b = node.box, e = 1;
    const cx1 = c.x + c.w, cy1 = c.y + c.h, bx1 = b.x + b.w, by1 = b.y + b.h;
    const hit = [
      b.x <= c.x + e && b.y <= c.y + e,
      bx1 >= cx1 - e && b.y <= c.y + e,
      bx1 >= cx1 - e && by1 >= cy1 - e,
      b.x <= c.x + e && by1 >= cy1 - e,
    ];
    let changed = false;
    for (let i = 0; i < 4; i++) {
      if (hit[i] && c.r[i] > node.radius[i]) {
        node.radius[i] = c.r[i];
        changed = true;
      }
    }
    if (changed && c.ellipse && hit.every(Boolean)) node.shape = 'ellipse';
  }

  // ---------------------------------------------------------------- compositing

  const WHITE = { r: 255, g: 255, b: 255, a: 1 };
  const CLEAR = { r: 0, g: 0, b: 0, a: 0 };

  // layersOf lists what Chrome paints under el's content at viewport point
  // pt, from el's own background down to the slide root, as steps for
  // seenColour: { bg, img } for a background (img: something that is not a
  // plain colour) and { op } where an opacity group ends. The layers come
  // from hit-testing, so positioned siblings behind el count. A sibling
  // layer is faded by its own opacity; two layers inside one faded sibling
  // cannot be composited one at a time and give an img step. Without a
  // point, or when el is not hit there, only el and its ancestors are used.
  function layersOf(el, pt) {
    const root = H.state.roots[G.i];
    const anc = [];
    for (let e = el; e && e.nodeType === 1; e = e.parentElement) {
      anc.push(e);
      if (e === root || e === document.documentElement) break;
    }
    let list = anc;
    if (pt) {
      const s = H.stackAt(pt.x, pt.y);
      const i = s.indexOf(el);
      if (i >= 0 && s.includes(root)) list = s.slice(i, s.indexOf(root) + 1).filter((e) => root.contains(e));
    }
    const steps = [], faded = [];
    let k = 0;
    const close = (e) => {
      for (; k < anc.length && !(e && anc[k].contains(e)); k++) {
        const top = anc[k] === root || anc[k] === document.documentElement;
        steps.push({ op: top ? 1 : +getComputedStyle(anc[k]).opacity });
      }
    };
    for (const e of list) {
      close(e);
      const cs = getComputedStyle(e);
      const clip = cs.backgroundClip === 'text' || cs.webkitBackgroundClip === 'text';
      let bg = clip ? CLEAR : parseColor(cs.backgroundColor);
      let img = !clip && (cs.backgroundImage !== 'none' || e.localName === 'img' || RASTER_TAGS.has(e.localName) ||
        e.namespaceURI !== 'http://www.w3.org/1999/xhtml');
      if (anc[k] !== e) {
        if (faded.some((g) => g.contains(e))) img = true;
        let f = 1, top = null;
        for (let a = e; a && !a.contains(el); a = a.parentElement) {
          const o = +getComputedStyle(a).opacity;
          if (o < 1) { f *= o; top = a; }
        }
        if (top) { faded.push(top); bg = { ...bg, a: bg.a * f }; }
      }
      steps.push({ bg, img });
    }
    close(null);
    return steps;
  }

  // shadowFill handles a box shadow on a box without a fill: PowerPoint
  // casts no box shadow from a shape without a fill (it shadows the text
  // and the outline instead). The box is filled with the colour of the
  // layers behind it when that is a plain colour; otherwise its decoration
  // is captured as a picture.
  function shadowFill(d, op, layers) {
    const behind = op >= 0.999 ? seenColour(CLEAR, layers) : null;
    if (behind) d.fill = { kind: 'solid', color: behind };
    else d.raster = 'box-shadow on a box without a background';
  }

  // contentIn reports whether a child element or text of el overlaps the
  // viewport rect r.
  function contentIn(el, r) {
    const hit = (q) => q.width > 0 && q.height > 0 && q.left < r.right && q.right > r.left && q.top < r.bottom && q.bottom > r.top;
    const range = document.createRange();
    for (const n of el.childNodes) {
      if (n.nodeType === 1 && hit(n.getBoundingClientRect())) return true;
      if (n.nodeType !== 3 || !n.data.trim()) continue;
      range.selectNodeContents(n);
      for (const q of range.getClientRects()) if (hit(q)) return true;
    }
    return false;
  }

  const mid = (r) => ({ x: (r.left + r.right) / 2, y: (r.top + r.bottom) / 2 });

  // seenColour returns what Chrome shows for colour c painted above the
  // layers (layersOf): c over each background in turn, each opacity group's
  // opacity applied to everything inside it, and the page's white canvas at
  // the end. null when something that is not a plain colour would show
  // through.
  function seenColour(c, layers) {
    let x = c;
    for (const l of layers) {
      if (l.op !== undefined) {
        if (l.op < 1) x = { r: x.r, g: x.g, b: x.b, a: x.a * l.op };
        continue;
      }
      if (x.a < 0.999) {
        if (l.img) return null;
        x = over(x, l.bg);
      }
    }
    return x.a < 0.999 ? over(x, WHITE) : x;
  }

  // recolour replaces every colour in the paragraphs' text (runs, highlights,
  // gradient stops, bullets) with f(colour), on copies, and fades text
  // shadows by op.
  function recolour(paras, f, op) {
    for (const p of paras) {
      if (p.bullet && p.bullet.color) p.bullet = { ...p.bullet, color: f(p.bullet.color) };
      for (const r of p.runs) {
        if (r.break) continue;
        r.color = f(r.color);
        if (r.highlight) r.highlight = f(r.highlight);
        if (r.fill) r.fill = { ...r.fill, stops: r.fill.stops.map((s) => ({ pos: s.pos, color: f(s.color) })) };
        if (r.shadow) r.shadow = { ...r.shadow, color: { ...r.shadow.color, a: r.shadow.color.a * op } };
      }
    }
  }

  // flattenOpacity fixes text inside an element with opacity that is drawn
  // over a background within the same opacity group (#20). Chrome paints
  // the text over that background and then fades the two together;
  // PowerPoint fades the text and the background separately, so the
  // background shows through the text. When everything behind is a plain
  // colour, the text gets the colour Chrome shows, fully opaque, and the
  // caller draws it at opacity 1. pt is a viewport point on the text; pre
  // lists layers above el's own background (a pseudo-element's). Returns
  // true when it did that; warns when it cannot.
  const flatNodes = new WeakSet();
  function flattenOpacity(el, paras, op, pt, pre) {
    if (!(op < 0.999)) return false;
    const layers = (pre || []).concat(layersOf(el, pt));
    let filled = false, mixed = false;
    for (const l of layers) {
      if (l.op === undefined) filled = filled || l.bg.a > 0.003 || l.img;
      else if (l.op < 1 && filled) { mixed = true; break; }
    }
    if (!mixed) return false;
    const colours = [];
    recolour(paras.map((p) => ({ ...p, runs: p.runs.map((r) => ({ ...r })) })), (c) => { colours.push(c); return c; }, op);
    if (colours.some((c) => !seenColour(c, layers))) {
      warn('W_GROUP_OPACITY', el, 'opacity is applied to the text and to the background under it separately');
      return false;
    }
    recolour(paras, (c) => ({ ...seenColour(c, layers), a: 1 }), op);
    return true;
  }

  // ---------------------------------------------------------------- rasters

  function shadowPad(cs, L) {
    let pad = 0;
    for (const s of parseShadows(cs.boxShadow)) if (!s.inset) pad = Math.max(pad, Math.max(Math.abs(s.x), Math.abs(s.y)) + s.blur + Math.max(0, s.spread));
    if (cs.filter && cs.filter !== 'none') {
      let m = 0;
      for (const n of cs.filter.match(/-?[\d.]+px/g) || []) m = Math.max(m, Math.abs(parseFloat(n)));
      pad = Math.max(pad, m * 3);
    }
    return Math.min(pad, 300);
  }

  // registerRaster records a screenshot job and returns its key and the box
  // (slide space) the picture will occupy. rect is in viewport px.
  function registerRaster(el, mode, rect, pad) {
    const id = H.idOf(el);
    let x0 = rect.left - pad, y0 = rect.top - pad, x1 = rect.right + pad, y1 = rect.bottom + pad;
    // Content outside the slide is ignored.
    x0 = Math.max(x0, G.clip.left); y0 = Math.max(y0, G.clip.top);
    x1 = Math.min(x1, G.clip.right); y1 = Math.min(y1, G.clip.bottom);
    if (x1 - x0 < 0.5 || y1 - y0 < 0.5) return null;
    const key = id + ':' + mode;
    const box = { x: X(x0), y: Y(y0), w: (x1 - x0) * G.s, h: (y1 - y0) * G.s, rot: 0 };
    OUT.rasters[key] = { id, mode, clip: { x: x0 + window.scrollX, y: y0 + window.scrollY, width: x1 - x0, height: y1 - y0 }, box: { x: box.x, y: box.y, w: box.w, h: box.h } };
    return { key, box };
  }

  // imageFallback registers a screenshot that replaces an image fill whose
  // format PowerPoint cannot read.
  function imageFallback(node, el, mode, rect) {
    if (!node.fill || node.fill.kind !== 'image') return;
    const reg = registerRaster(el, mode, rect, 0);
    if (reg) node.fill.image.fallback = '@el:' + reg.key;
  }

  function rasterNode(el, mode, reason, code, ctx, rect, pad, suffix) {
    const reg = registerRaster(el, mode, rect || el.getBoundingClientRect(), pad || 0);
    if (!reg) return null;
    // A picture taken with what is behind the element covers those parts
    // of the slide too: they stay as shapes underneath, but what shows is
    // flattened into the picture.
    warn(code, el, (mode.startsWith('under') ? 'rasterized with what is behind it: ' : 'rasterized: ') + reason);
    const n = baseNode(el, 'raster', reg.box, { opacity: 1 }, suffix || '-r');
    n.rasterId = reg.key;
    n.rasterReason = reason;
    n.image = { crop: [0, 0, 0, 0], inset: [0, 0, 0, 0], alt: 'Rasterized: ' + reason };
    const link = linkOf(el);
    if (link) n.link = link;
    return n;
  }

  function effectReason(cs) {
    if (cs.filter && cs.filter !== 'none') return 'filter';
    const bf = cs.backdropFilter || cs.webkitBackdropFilter;
    if (bf && bf !== 'none') return 'backdrop-filter';
    if (cs.mixBlendMode && cs.mixBlendMode !== 'normal') return 'mix-blend-mode';
    const mask = cs.maskImage || cs.webkitMaskImage;
    if (mask && mask !== 'none') return 'mask';
    if (cs.clipPath && cs.clipPath !== 'none') return 'clip-path';
    return '';
  }
  // underMode returns the screenshot mode for an effect raster: blend modes
  // and backdrop filters work on what is behind the element, so they are
  // captured with it ('under'); everything else is captured alone (alone).
  function underMode(cs, alone) {
    const bf = cs.backdropFilter || cs.webkitBackdropFilter;
    const blend = cs.mixBlendMode && cs.mixBlendMode !== 'normal';
    if (!blend && !(bf && bf !== 'none')) return alone;
    return alone === 'tree' ? 'under' : 'under-' + alone;
  }

  // ---------------------------------------------------------------- fonts

  const famCache = new Map();
  let webFamilies = null;
  let measureCtx = null;
  function mctx() {
    if (!measureCtx) measureCtx = document.createElement('canvas').getContext('2d');
    return measureCtx;
  }
  const unquote = (s) => s.replace(/^["']|["']$/g, '').trim();
  function installed(name) {
    const c = mctx();
    const text = 'mmMwWLliI0O&1@#jgqy';
    for (const base of ['monospace', 'serif', 'sans-serif']) {
      c.font = '72px ' + base;
      const w0 = c.measureText(text).width;
      c.font = '72px "' + name.replace(/"/g, '') + '", ' + base;
      if (c.measureText(text).width !== w0) return true;
    }
    return false;
  }
  // resolveFamily works out the font of a run. Web fonts keep their CSS
  // name. Every other family is resolved by Chrome itself: an off-page probe
  // per (family list, weight, style, stretch), and the Go side asks which
  // platform font drew it. That turns aliases into the real font (Helvetica
  // is Arial on Windows) and generic families into a name.
  //  - family: the font at the regular or bold weight, the two faces
  //    PowerPoint picks by itself from the b attribute.
  //  - face: for any other weight or a font-stretch, a second probe. When
  //    Chrome drew a face that is a family of its own (Arial Black, Segoe UI
  //    Semibold, Calibri Light), the Go side writes that name.
  const fontProbes = new Map();
  function fontProbe(cs, weight, stretch, generic, named, ref) {
    const key = [cs.fontFamily, weight, cs.fontStyle, stretch].join('|');
    let id = fontProbes.get(key);
    if (id) return id;
    id = OUT.probes.length + 1;
    const span = document.createElement('span');
    span.setAttribute('data-h2p-probe', String(id));
    span.style.fontFamily = cs.fontFamily;
    span.style.fontWeight = String(weight);
    span.style.fontStyle = cs.fontStyle;
    span.style.fontStretch = stretch;
    span.textContent = 'The quick brown fox 0123456789';
    document.body.appendChild(span);
    const p = { id, generic, named, css: key };
    if (ref) { p.kind = 'face'; p.ref = ref; }
    OUT.probes.push(p);
    fontProbes.set(key, id);
    return id;
  }
  function loadedWeb() {
    if (!webFamilies) {
      webFamilies = new Set();
      for (const face of document.fonts) if (face.status === 'loaded') webFamilies.add(unquote(face.family).toLowerCase());
    }
    return webFamilies;
  }
  // webWeight returns the weight of the face Chrome draws for a loaded web
  // font family at a weight and style: CSS font matching over the family's
  // loaded faces. A page may load only some weights (one bold face for
  // headings set at normal weight); Chrome then draws the nearest face it
  // has. 0 when the family has no loaded face.
  function webWeight(name, weight, style) {
    const lower = name.toLowerCase();
    let faces = Array.from(document.fonts).filter((f) => f.status === 'loaded' && unquote(f.family).toLowerCase() === lower);
    if (!faces.length) return 0;
    const slanted = (s) => s !== 'normal';
    if (faces.some((f) => slanted(f.style) === slanted(style))) faces = faces.filter((f) => slanted(f.style) === slanted(style));
    const ranges = faces.map((f) => {
      const v = f.weight.split(/\s+/).map((w) => (w === 'bold' ? 700 : w === 'normal' ? 400 : +w));
      return [v[0], v[v.length - 1]];
    });
    if (ranges.some(([a, b]) => a <= weight && weight <= b)) return weight;
    const above = ranges.map(([a]) => a).filter((w) => w > weight), below = ranges.map(([, b]) => b).filter((w) => w < weight);
    const up = above.length ? Math.min(...above) : 0, down = below.length ? Math.max(...below) : 0;
    if (weight >= 400 && weight <= 500 && up && up <= 500) return up;
    return weight > 500 ? up || down : down || up;
  }
  function resolveFamily(cs) {
    const weight = parseInt(cs.fontWeight, 10) || 400;
    const stretch = cs.fontStretch || '100%';
    const key = [cs.fontFamily, weight, cs.fontStyle, stretch].join('|');
    let f = famCache.get(key);
    if (f) return f;
    const list = splitTop(cs.fontFamily, ',').map(unquote);
    let named = '';
    for (const name of list) {
      const lower = name.toLowerCase();
      if (GENERIC.has(lower)) break;
      if (loadedWeb().has(lower)) {
        f = { family: name, web: true };
        // A bolder face drawn instead is written as such; a lighter face
        // made bold by Chrome (synthetic bold) stays bold.
        const w = webWeight(name, weight, cs.fontStyle);
        if (w && w !== weight && !(weight >= 600 && w < 600 && cs.fontSynthesisWeight !== 'none')) f.weight = w;
        break;
      }
      if (installed(name)) { named = name; break; }
    }
    if (!f) {
      const generic = list.map((n) => n.toLowerCase()).find((n) => GENERIC.has(n)) || '';
      const ref = weight >= 600 ? 700 : 400;
      const id = fontProbe(cs, ref, '100%', generic, named, 0);
      f = { family: '@probe:' + id, web: false };
      if (weight !== ref || !/^(100%|normal)$/.test(stretch)) f.face = '@probe:' + fontProbe(cs, weight, stretch, generic, named, id);
    }
    famCache.set(key, f);
    return f;
  }

  // Icon fonts (Font Awesome, Material Symbols, Bootstrap Icons) draw icons
  // for Private Use Area characters, or for a word that a ligature turns
  // into one glyph. PowerPoint does not have the font, so such text becomes
  // a picture. iconText reports whether text is icons: its first font is a
  // loaded web font, and it is either of those.
  const PUA = /^[\uE000-\uF8FF\u{F0000}-\u{10FFFD}]+$/u;
  function iconText(cs, text) {
    const t = text.replace(/\s+/g, '');
    if (!t || !loadedWeb().has(unquote(splitTop(cs.fontFamily, ',')[0] || '').toLowerCase())) return false;
    if (PUA.test(t)) return true;
    if (!/^\w{2,}$/.test(t)) return false;
    // A ligature: the word draws far narrower than its letters one by one.
    const c = mctx();
    c.font = `${cs.fontStyle} ${cs.fontWeight} ${cs.fontSize} ${cs.fontFamily}`;
    let sum = 0;
    for (const ch of t) sum += c.measureText(ch).width;
    return c.measureText(t).width < sum / 2;
  }
  // iconElement reports whether all an element shows is icons: it has no
  // child elements, and its text and ::before/::after content are icons.
  function iconElement(el, cs) {
    if (el.firstElementChild) return false;
    const parts = [];
    if (el.textContent.trim()) parts.push([cs, el.textContent]);
    const pinfo = H.state.pseudo.get(el) || {};
    for (const w of ['before', 'after']) {
      if (pinfo[w] && pinfo[w].text && pinfo[w].text.trim()) parts.push([getComputedStyle(el, '::' + w), pinfo[w].text]);
    }
    return parts.length > 0 && parts.every(([s, t]) => iconText(s, t));
  }
  // iconRect is the viewport rect of an icon element and its pseudo-element
  // boxes (an inline-block ::before can stick out of an inline host).
  function iconRect(el) {
    const r = el.getBoundingClientRect();
    let x0 = r.left, y0 = r.top, x1 = r.right, y1 = r.bottom;
    const q = O.pseudo[el.getAttribute('data-h2p-id')] || {};
    for (const w of ['before', 'after']) {
      if (!q[w]) continue;
      for (let i = 0; i < 8; i += 2) {
        x0 = Math.min(x0, q[w][i]); x1 = Math.max(x1, q[w][i]);
        y0 = Math.min(y0, q[w][i + 1]); y1 = Math.max(y1, q[w][i + 1]);
      }
    }
    return { left: x0, top: y0, right: x1, bottom: y1 };
  }

  // scriptFonts finds the fonts Chrome used for East Asian and complex-script
  // (Arabic, Hebrew, Indic, Thai) characters. The run's own family rarely
  // has those glyphs; Chrome falls back per character, and PowerPoint needs
  // the name for a:ea / a:cs. Each (style, locale, script) gets one off-page
  // probe holding the characters seen; the Go side asks Chrome which
  // platform font drew them, as for resolveFamily's probes.
  const EA_RE = /[ᄀ-ᇿ⺀-鿿가-힯豈-﫿＀-￯]|[\uD840-\uD8BF][\uDC00-\uDFFF]/g;
  const CS_RE = /[֐-ࣿऀ-๿יִ-﷿ﹰ-﻿]/g;
  const scriptProbes = new Map();
  function scriptFonts(runs) {
    for (const r of runs) {
      const cs = r._t && r._t._cs;
      if (r.break || !cs || !r.text) continue;
      for (const [kind, re] of [['ea', EA_RE], ['cs', CS_RE]]) {
        const chars = r.text.match(re);
        if (!chars) continue;
        const loc = cs.webkitLocale && cs.webkitLocale !== 'auto' ? unquote(cs.webkitLocale) : '';
        const key = [kind, cs.fontFamily, cs.fontWeight, cs.fontStyle, loc].join('|');
        let p = scriptProbes.get(key);
        if (!p) {
          const span = document.createElement('span');
          const id = OUT.probes.length + 1;
          span.setAttribute('data-h2p-probe', String(id));
          span.style.cssText = 'position:absolute;left:-10000px;top:0;white-space:nowrap';
          span.style.fontFamily = cs.fontFamily;
          span.style.fontWeight = cs.fontWeight;
          span.style.fontStyle = cs.fontStyle;
          if (loc) span.lang = loc;
          document.body.appendChild(span);
          OUT.probes.push({ id, generic: '', kind });
          p = { id, span, seen: new Set() };
          scriptProbes.set(key, p);
        }
        for (const ch of chars) {
          if (p.seen.size < 64 && !p.seen.has(ch)) { p.seen.add(ch); p.span.textContent += ch; }
        }
        r[kind === 'ea' ? 'eaFamily' : 'csFamily'] = '@probe:' + p.id;
      }
    }
  }
  // normalLineHeight measures Chrome's line-height: normal for the font of
  // cs, in viewport px. The probe is attached and removed in the same
  // synchronous step, so nothing else ever sees it (selectors such as
  // :last-child and later measurements are unaffected).
  const normalCache = new Map();
  function normalLineHeight(cs) {
    const font = `${cs.fontStyle} ${cs.fontWeight} ${cs.fontSize} ${cs.fontFamily}`;
    let v = normalCache.get(font);
    if (v === undefined) {
      const d = document.createElement('div');
      d.setAttribute('data-h2p-probe', '0');
      d.style.cssText = 'position:absolute;left:-10000px;top:0;visibility:hidden;white-space:nowrap;margin:0;padding:0;border:0';
      d.style.font = font;
      d.style.lineHeight = 'normal';
      d.textContent = 'Hg';
      document.documentElement.appendChild(d);
      v = d.getBoundingClientRect().height;
      d.remove();
      normalCache.set(font, v);
    }
    return v;
  }

  const metricCache = new Map();
  function fontMetrics(cs) {
    const font = `${cs.fontStyle} ${cs.fontWeight} ${cs.fontSize} ${cs.fontFamily}`;
    let m = metricCache.get(font);
    if (!m) {
      const c = mctx();
      c.font = font;
      const t = c.measureText('Hg');
      m = { a: t.fontBoundingBoxAscent || 0, d: t.fontBoundingBoxDescent || 0 };
      metricCache.set(font, m);
    }
    return m;
  }

  // ---------------------------------------------------------------- text

  function baseStyle(cs, L) {
    const fam = resolveFamily(cs);
    const weight = fam.weight || parseInt(cs.fontWeight, 10) || 400;
    const t = {
      family: fam.family,
      webFont: fam.web,
      face: fam.face,
      sizePx: px(cs.fontSize) * L,
      weight,
      bold: weight >= 600,
      italic: cs.fontStyle === 'italic' || cs.fontStyle.startsWith('oblique'),
      color: parseColor(cs.color),
      letterSpacingPx: cs.letterSpacing === 'normal' ? 0 : px(cs.letterSpacing) * L,
      _transform: cs.textTransform,
      _ws: cs.whiteSpace,
      _cs: cs,
    };
    if (cs.textTransform === 'uppercase') t.caps = 'all';
    else if (/small-caps/.test(cs.fontVariantCaps || cs.fontVariant || '')) t.caps = 'small';
    const fillColor = cs.webkitTextFillColor;
    if (fillColor && fillColor !== cs.color) {
      const fc = parseColor(fillColor);
      if (fc.a > 0.003) t.color = fc;
    }
    const ts = parseShadows(cs.textShadow);
    if (ts.length) t.shadow = { offsetX: ts[0].x * L, offsetY: ts[0].y * L, blur: ts[0].blur * L, color: ts[0].color };
    return t;
  }

  // textGradient reads a background-clip: text gradient on el. It returns
  // {color, el, cs, layer}: color is the middle stop, a stand-in for viewers
  // without gradient text; layer is set when the gradient can be drawn
  // natively (one linear-gradient layer that covers its box once), and is
  // laid out per line by gradientFill. null when there is no gradient.
  function textGradient(cs, el) {
    const layers = splitTop(cs.backgroundImage || '', ',').filter((l) => l !== 'none');
    const g = layers.length ? parseLinear(layers[0], 100, 100) : null;
    if (!g) return null;
    const plain = layers.length === 1 && /^(auto|auto auto|100% 100%)$/.test(cs.backgroundSize) &&
      splitTop(cs.backgroundPosition, ' ').every((v) => /%$/.test(v));
    return { color: g.stops[Math.floor((g.stops.length - 1) / 2)].color, el, cs, layer: plain ? layers[0] : null };
  }

  // gradientFill gives a run its gradient (scene Run.Fill, FillBox,
  // LineBox) from the line it sits on in Chrome: the extent of that line's
  // words and one line height around them. The gradient's own box is the
  // element's background area; an inline element broken over several lines
  // lays its background out as if the pieces stood side by side, as Chrome
  // does by default. Returns false when the run cannot be placed.
  function gradientFill(r, g, st, para) {
    const line = g.layer && st.track && r._line !== undefined ? st.li[r._line] : null;
    if (!line || !line.p.length) return false;
    let l = Infinity, rt = -Infinity, top = Infinity, bottom = -Infinity;
    for (const w of line.p) {
      l = Math.min(l, w.l); rt = Math.max(rt, w.r);
      top = Math.min(top, w.t); bottom = Math.max(bottom, w.b);
    }
    const lh = para.lineHeightPx ? para.lineHeightPx / G.s : bottom - top;
    const mid = (top + bottom) / 2;
    const k = st.ctx.ts, cs = g.cs;
    const edge = (s) => {
      const b = px(cs['border' + s + 'Width']);
      return (cs.backgroundOrigin === 'border-box' ? 0 : cs.backgroundOrigin === 'content-box' ? b + px(cs['padding' + s]) : b) * k;
    };
    let area;
    if (cs.display === 'inline') {
      const frags = Array.from(g.el.getClientRects()).filter((q) => q.width > 0);
      const at = frags.findIndex((q) => q.top < mid && q.bottom > mid);
      if (at < 0) return false;
      let before = 0, total = 0;
      frags.forEach((q, i) => { total += q.width; if (i < at) before += q.width; });
      const q = frags[at];
      area = { left: q.left - before, top: q.top, right: q.left - before + total, bottom: q.bottom };
    } else {
      const q = g.el.getBoundingClientRect();
      area = { left: q.left + edge('Left'), top: q.top + edge('Top'), right: q.right - edge('Right'), bottom: q.bottom - edge('Bottom') };
    }
    const fillBox = rectBox({ left: area.left, top: area.top, width: area.right - area.left, height: area.bottom - area.top });
    const fill = parseLinear(g.layer, fillBox.w, fillBox.h);
    if (!fill || fillBox.w <= 0 || fillBox.h <= 0) return false;
    const bg = parseColor(cs.backgroundColor);
    if (bg.a > 0) for (const s of fill.stops) s.color = over(s.color, bg);
    r.fill = fill;
    r.fillBox = fillBox;
    r.lineBox = rectBox({ left: l, top: mid - lh / 2, width: rt - l, height: lh });
    return true;
  }

  function runStyle(pe, st) {
    let t = st.tpl.get(pe);
    if (t) return t;
    const cs = getComputedStyle(pe);
    t = baseStyle(cs, st.L);
    let base = 0;
    for (let p = pe; p; p = p.parentElement) {
      const pcs = p === pe ? cs : getComputedStyle(p);
      const dl = pcs.textDecorationLine || '';
      if (dl.includes('underline')) t.underline = true;
      if (dl.includes('line-through')) t.strike = true;
      if ((pcs.backgroundClip === 'text' || pcs.webkitBackgroundClip === 'text') && !t._grad) {
        const g = textGradient(pcs, p);
        if (g) { t.color = g.color; t._grad = g; }
      }
      if (p === st.container) break;
      if (!base) {
        const va = pcs.verticalAlign;
        if (va === 'super' || va === 'sub') {
          base = va === 'super' ? 30 : -25;
          // DrawingML shrinks baseline-shifted text itself; use the outer size.
          if (p.parentElement) t.sizePx = px(getComputedStyle(p.parentElement).fontSize) * st.L;
        }
      }
      if (!t.highlight && pcs.display === 'inline' && !st.promoted.has(p)) {
        const bg = parseColor(pcs.backgroundColor);
        if (bg.a > 0.003) t.highlight = bg;
      }
    }
    if (base) t.baseline = base;
    const link = linkOf(pe);
    if (link) t.link = link;
    st.tpl.set(pe, t);
    return t;
  }

  function pseudoStyle(host, which, st) {
    const cs = getComputedStyle(host, '::' + which);
    const t = baseStyle(cs, st.L);
    const dl = cs.textDecorationLine || '';
    if (dl.includes('underline')) t.underline = true;
    if (dl.includes('line-through')) t.strike = true;
    const link = linkOf(host);
    if (link) t.link = link;
    return t;
  }

  function transformText(text, tr, el) {
    if (tr === 'lowercase') { warn('W_TEXT_TRANSFORM', el, 'text-transform: lowercase is applied to the text itself'); return text.toLowerCase(); }
    if (tr === 'capitalize') { warn('W_TEXT_TRANSFORM', el, 'text-transform: capitalize is applied to the text itself'); return text.replace(/(^|[\s\-(\["'])(\p{L})/gu, (m, a, b) => a + b.toUpperCase()); }
    return text;
  }

  // Keep the marked element out of the serialized scene.
  const fieldHosts = new WeakMap();

  // pushRun appends text in style t. line, when given, is the visual line
  // the text is on: runs on different lines are kept apart (gradient text
  // is laid out per line).
  function pushRun(st, t, text, line) {
    const last = st.runs[st.runs.length - 1];
    if (last && !last.break && last._t === t && last._line === line) {
      last.text += text;
      return;
    }
    const run = { text, _t: t };
    if (t._fieldHost) fieldHosts.set(run, t._fieldHost);
    if (line !== undefined) run._line = line;
    for (const k in t) if (k[0] !== '_') run[k] = t[k];
    st.runs.push(run);
  }
  function pushBreak(st) {
    st.runs.push({ break: true, color: { r: 0, g: 0, b: 0, a: 1 } });
    st.atStart = true;
    st.gap = false;
    st.lines.push('');
    if (st.li) st.li.push({ p: [], forced: true });
    st.band = null;
  }
  // trackWord adds a word (a run of non-space characters within one text
  // node; gap says whether white space precedes it) to the current visual
  // line, starting a new line when the word's first character sits lower.
  // hyph says the word continues the previous one after a hyphen (a break
  // opportunity without a space). st.li[i].p collects each word's viewport
  // left and right for lineRoom.
  function trackWord(st, tn, idx, word, gap, hyph) {
    if (tn && st.track) {
      R.setStart(tn, idx);
      R.setEnd(tn, idx + 1);
      const r = R.getClientRects()[0];
      if (r && r.height > 0) {
        const b = st.band;
        if (b) {
          const ov = Math.min(b.bottom, r.bottom) - Math.max(b.top, r.top);
          if (ov < 0.3 * Math.min(b.bottom - b.top, r.height)) {
            st.lines.push('');
            st.li.push({ p: [], forced: false });
            st.band = { top: r.top, bottom: r.bottom };
          }
        } else st.band = { top: r.top, bottom: r.bottom };
        // The whole word: more than one box means it was broken across
        // lines (a hyphen, no spaces at all) or split by bidi reordering.
        R.setEnd(tn, idx + word.length);
        const rs = Array.from(R.getClientRects()).filter((q) => q.width > 0);
        if (rs.length === 1) st.li[st.li.length - 1].p.push({ l: rs[0].left, r: rs[0].right, t: rs[0].top, b: rs[0].bottom, gap, brk: gap || !!hyph });
        else st.roomBad = true;
      } else st.roomBad = true;
    } else st.roomBad = true;
    const i = st.lines.length - 1;
    st.lines[i] += (gap && st.lines[i] ? ' ' : '') + word;
  }

  // Characters Chrome draws from a colour emoji font: emoji-presentation
  // characters, pictographs followed by VS16, and keycap sequences. Plain ©,
  // ™ or ↔ are text-presentation by default and do not count.
  const EMOJI = /\p{Emoji_Presentation}|\p{Extended_Pictographic}️|[#*0-9]️?⃣/u;

  function addText(st, tn, raw, t, el) {
    if (!t._spacer && el.hasAttribute('data-pptx-field')) t._fieldHost = el;
    const ws = t._ws || 'normal';
    raw = transformText(raw, t._transform, el);
    if (EMOJI.test(raw)) warn('W_EMOJI', el, 'emoji are drawn in black and white by PowerPoint for Windows');
    if (/^(pre|pre-wrap|break-spaces)$/.test(ws)) {
      st.exact = false;
      const parts = raw.replace(/\r\n?/g, '\n').split('\n');
      parts.forEach((p, i) => {
        if (i > 0) pushBreak(st);
        if (p !== '') { pushRun(st, t, p); st.atStart = false; }
      });
      return;
    }
    const segs = ws === 'pre-line' ? raw.split('\n') : [raw];
    let offset = 0;
    segs.forEach((seg, si) => {
      if (si > 0) pushBreak(st);
      let text = seg.replace(/[ \t\n\r\f]+/g, ' ');
      if (text !== '') {
        if (st.atStart || st.lastSpace) text = text.replace(/^ /, '');
        // Gradient text is pushed word by word after tracking, so each run
        // stays on one line.
        const split = !!t._grad && st.track;
        if (text !== '') {
          if (!split) pushRun(st, t, text);
          st.atStart = false;
          st.lastSpace = text.endsWith(' ');
        }
        const re = /[^ \t\n\r\f]+/g;
        const wordLines = [];
        let m, end = 0;
        while ((m = re.exec(seg))) {
          const gap = st.gap || m.index > end;
          // Chrome (and PowerPoint) may break after a hyphen: track the parts
          // separately so a break there is seen and each part is one box.
          let at = 0;
          for (const part of m[0].match(/[^-]*-+|[^-]+/g)) {
            trackWord(st, tn, offset + m.index + at, part, at === 0 && gap, at > 0);
            if (at === 0) wordLines.push(st.lines.length - 1); // the line the word starts on
            at += part.length;
          }
          st.gap = false;
          end = m.index + m[0].length;
        }
        if (end < seg.length) st.gap = true;
        if (split && text !== '') {
          // The collapsed text has the same words, one space apart: each
          // piece is a word and the space after it.
          const starts = [];
          for (const w of text.matchAll(/[^ ]+/g)) starts.push(w.index);
          if (starts.length !== wordLines.length || !starts.length) pushRun(st, t, text, wordLines.length ? wordLines[0] : st.lines.length - 1);
          else starts.forEach((s, k) => pushRun(st, t, text.slice(k ? s : 0, k + 1 < starts.length ? starts[k + 1] : text.length), wordLines[k]));
        }
      }
      offset += seg.length + 1;
    });
  }

  function inlineDecoKind(n, cs) {
    const bg = parseColor(cs.backgroundColor);
    let border = false;
    for (const s of ['Top', 'Right', 'Bottom', 'Left']) if (px(cs['border' + s + 'Width']) > 0 && cs['border' + s + 'Style'] !== 'none') border = true;
    const img = cs.backgroundImage !== 'none' && cs.backgroundClip !== 'text' && cs.webkitBackgroundClip !== 'text';
    if (bg.a <= 0.003 && !border && !img) return '';
    const rounded = ['borderTopLeftRadius', 'borderTopRightRadius', 'borderBottomRightRadius', 'borderBottomLeftRadius'].some((k) => px(cs[k]) > 0);
    const padded = px(cs.paddingLeft) + px(cs.paddingRight) + px(cs.paddingTop) + px(cs.paddingBottom) > 0;
    return !border && !img && !rounded && !padded ? 'plain' : 'box';
  }

  // collectRuns walks inline content. Elements that are not inline are pushed
  // to st.atomics for the caller to walk as separate nodes.
  function collectRuns(nodes, st) {
    for (const n of nodes) {
      if (n.vp) {
        const info = (H.state.pseudo.get(n.host) || {})[n.vp];
        if (info && info.text) {
          const t = pseudoStyle(n.host, n.vp, st);
          if (iconText(getComputedStyle(n.host, '::' + n.vp), info.text)) warn('W_ICON_FONT', n.host, 'icon font glyph in ::' + n.vp + ' next to text is kept as text');
          addText(st, null, info.text, t, n.host);
        }
        continue;
      }
      if (n.nodeType === 3) {
        if (n.nodeValue && n.parentElement) addText(st, n, n.nodeValue, runStyle(n.parentElement, st), n.parentElement);
        continue;
      }
      if (n.nodeType !== 1) continue;
      const cs = getComputedStyle(n);
      if (cs.display === 'none') continue;
      if (n.localName === 'br') { pushBreak(st); continue; }
      if (cs.display === 'contents') { collectRuns(childItems(n), st); continue; }
      if (cs.display !== 'inline' || replaced(n) || iconElement(n, cs)) {
        st.atomics.push(n);
        // Keep the following text clear of an in-flow inline box (badge,
        // icon): reserve its width with no-break spaces.
        if (st.container && cs.position !== 'absolute' && cs.position !== 'fixed' && cs.float === 'none' && (cs.display.startsWith('inline') || replaced(n))) {
          const ccs = getComputedStyle(st.container);
          const c = mctx();
          c.font = `${ccs.fontStyle} ${ccs.fontWeight} ${ccs.fontSize} ${ccs.fontFamily}`;
          const sw = c.measureText('\u00A0').width || px(ccs.fontSize) / 4;
          const w = n.getBoundingClientRect().width / (st.ctx.ts || 1) + px(cs.marginLeft) + px(cs.marginRight);
          if (w > 0.5) {
            const t = st.spacer || (st.spacer = Object.assign(baseStyle(ccs, st.L), { _ws: 'normal', _transform: 'none', _spacer: true }));
            delete t.caps;
            addText(st, null, '\u00A0'.repeat(Math.max(1, Math.round(w / sw))), t, n);
          }
        }
        continue;
      }
      if (cs.visibility !== 'visible' && !n.querySelector('*')) continue;
      const kind = inlineDecoKind(n, cs);
      if (kind === 'box') {
        const rects = n.getClientRects();
        if (rects.length === 1 && !st.rot) {
          st.promoted.add(n);
          const box = rectBox(rects[0]);
          const d = decoration(n, cs, box, st.L);
          if (d.visible && !d.raster) {
            const node = baseNode(n, 'shape', box, st.ctx, '-i');
            applyDeco(node, d);
            st.behind.push(node);
          }
        } else warn('W_INLINE_DECORATION', n, 'decorated inline element spans several lines; drawn as a text highlight');
      }
      const pinfo = H.state.pseudo.get(n);
      const kids = [];
      if (pinfo && pinfo.before && pinfo.before.inlineText) kids.push({ vp: 'before', host: n });
      for (const k of childItems(n)) kids.push(k);
      if (pinfo && pinfo.after && pinfo.after.inlineText) kids.push({ vp: 'after', host: n });
      const saved = st.pinfo;
      st.pinfo = pinfo || {};
      collectRuns(kids, st);
      st.pinfo = saved;
      if (pinfo) for (const which of ['before', 'after']) if (pinfo[which] && !pinfo[which].inlineText) st.pboxes.push({ host: n, which });
    }
  }

  function countLines(rects) {
    const rs = Array.from(rects).filter((r) => r.height > 0 && r.width > 0).sort((a, b) => a.top - b.top);
    let n = 0, band = null;
    for (const r of rs) {
      if (band) {
        const ov = Math.min(band.bottom, r.bottom) - Math.max(band.top, r.top);
        if (ov >= 0.3 * Math.min(band.bottom - band.top, r.height)) {
          band.bottom = Math.max(band.bottom, r.bottom);
          continue;
        }
      }
      n++;
      band = { top: r.top, bottom: r.bottom };
    }
    return n;
  }

  function paraProps(cs, L) {
    const ta = cs.textAlign, rtl = cs.direction === 'rtl';
    let align = 'l';
    if (ta === 'center' || ta === '-webkit-center') align = 'ctr';
    else if (ta === 'right' || ta === '-webkit-right') align = 'r';
    else if (ta === 'justify') align = 'just';
    else if (ta === 'start') align = rtl ? 'r' : 'l';
    else if (ta === 'end') align = rtl ? 'l' : 'r';
    const p = { align, runs: [] };
    if (rtl) p.rtl = true;
    // line-height: normal is resolved to Chrome's value too, so PowerPoint
    // gets exact spacing (its own single spacing is wider) and the baseline
    // calibration applies.
    if (cs.lineHeight !== 'normal') p.lineHeightPx = px(cs.lineHeight) * L;
    else {
      const n = normalLineHeight(cs) * L;
      if (n > 0) { p.lineHeightPx = n; p._normal = true; }
    }
    const m = fontMetrics(cs);
    if (m.a) { p.ascentPx = m.a * L; p.descentPx = m.d * L; }
    const ti = px(cs.textIndent) * L;
    if (ti) p.indentPx = ti;
    return p;
  }

  // tabStop returns the distance between tab stops (slide px) for tabs kept
  // by white-space: pre*. CSS tab-size is either a length or a number of
  // space advances in the block's font, letter-spacing and word-spacing
  // included.
  function tabStop(cs, L) {
    const v = cs.tabSize || '8';
    if (/px$/.test(v)) return px(v) * L;
    const c = mctx();
    c.font = `${cs.fontStyle} ${cs.fontWeight} ${cs.fontSize} ${cs.fontFamily}`;
    const ls = cs.letterSpacing === 'normal' ? 0 : px(cs.letterSpacing);
    return (parseFloat(v) || 0) * (c.measureText(' ').width + ls + px(cs.wordSpacing)) * L;
  }

  // tallLine works out the CSS line box of a line holding all the runs:
  // each inline box adds half its leading above its ascent and below its
  // descent, and the paragraph's own strut takes part too. It returns
  // {lh, a, d} (slide px; a and d of the largest run) when that box is taller
  // than the paragraph's line height, else null.
  function tallLine(runs, para, L) {
    if (!para.lineHeightPx || !para.ascentPx) return null;
    const half = (lh, a, d) => (lh - a - d) / 2;
    let up = para.ascentPx + half(para.lineHeightPx, para.ascentPx, para.descentPx || 0);
    let down = (para.descentPx || 0) + half(para.lineHeightPx, para.ascentPx, para.descentPx || 0);
    let big = null;
    for (const r of runs) {
      const cs = r._t && r._t._cs;
      if (r.break || !cs || r.baseline || r.text === '') continue;
      const m = fontMetrics(cs);
      const a = m.a * L, d = m.d * L;
      if (!a) continue;
      const lh = (cs.lineHeight === 'normal' ? normalLineHeight(cs) : px(cs.lineHeight)) * L;
      up = Math.max(up, a + half(lh, a, d));
      down = Math.max(down, d + half(lh, a, d));
      if (!big || r.sizePx > big.size) big = { size: r.sizePx, a, d };
    }
    const lh = up + down;
    if (!big || lh <= para.lineHeightPx + 0.5) return null;
    return { lh, a: big.a, d: big.d };
  }

  // buildPara turns one inline sequence into a paragraph. Returns null when
  // the sequence has no visible text. rect is in viewport px, grown to the
  // line boxes (half-leading included).
  // lineRoom works out how far the width available to a paragraph can change
  // before its lines break differently from Chrome's: shrink is the smallest
  // free space at the end of a line (narrower, and that line overflows), grow
  // the smallest extra width that would pull the next line's first word up
  // (0 when no line ends in a soft wrap). Both in slide px. null when the
  // lines cannot be measured word by word.
  function lineRoom(st, el, cs, ctx, align, rtl) {
    if (st.roomBad || !st.li || st.atomics.length || st.pboxes.length) return null;
    const lines = [];
    let forced = false;
    for (const l of st.li) {
      forced = forced || l.forced;
      if (!l.p.length) continue;
      lines.push({ p: l.p, forced });
      forced = false;
    }
    if (!lines.length) return null;
    const er = el.getBoundingClientRect(), k = ctx.ts;
    const cl = er.left + (px(cs.borderLeftWidth) + px(cs.paddingLeft)) * k;
    const cr = er.right - (px(cs.borderRightWidth) + px(cs.paddingRight)) * k;
    const c = mctx();
    c.font = `${cs.fontStyle} ${cs.fontWeight} ${cs.fontSize} ${cs.fontFamily}`;
    const ls = cs.letterSpacing === 'normal' ? 0 : px(cs.letterSpacing);
    const sp = (c.measureText(' ').width + ls + px(cs.wordSpacing)) * k;
    let shrink = Infinity, grow = Infinity;
    for (let i = 0; i < lines.length; i++) {
      const p = lines[i].p, next = lines[i + 1];
      const soft = next && !next.forced;
      let lo = Infinity, hi = -Infinity, nat = 0;
      for (const w of p) { lo = Math.min(lo, w.l); hi = Math.max(hi, w.r); }
      if (align === 'just' && soft) {
        // Chrome stretched the spaces of this line; add them back unstretched.
        for (let j = 0; j < p.length; j++) nat += p[j].r - p[j].l + (j > 0 && p[j].gap ? sp : 0);
      } else nat = hi - lo;
      const start = align === 'r' || (align === 'just' && rtl) ? 'r' : align === 'ctr' ? 'c' : 'l';
      const free = start === 'l' ? cr - (lo + nat) : start === 'r' ? (hi - nat) - cl : (cr - cl) - nat;
      shrink = Math.min(shrink, free);
      if (soft) {
        let word = 0;
        for (let j = 0; j < next.p.length && (j === 0 || !next.p[j].brk); j++) word += next.p[j].r - next.p[j].l;
        const need = (next.p[0].gap ? sp : 0) + word - free;
        if (need <= 0) return null; // Chrome broke where the model says it fits
        grow = Math.min(grow, need);
      }
    }
    const room = { shrinkPx: shrink * G.s };
    if (grow < Infinity) room.growPx = grow * G.s;
    return room;
  }

  function buildPara(nodes, el, cs, ctx, pinfo) {
    const L = G.s * ctx.ts;
    const wsv = cs.whiteSpace;
    const st = {
      runs: [], lines: [''], li: [{ p: [], forced: false }], band: null, atStart: true, lastSpace: false, gap: false, exact: true,
      atomics: [], behind: [], pboxes: [], promoted: new Set(), tpl: new Map(),
      container: el, ctx, L, pinfo: pinfo || {}, rot: normAng(ctx.ang) !== 0,
      track: normAng(ctx.ang) === 0,
    };
    collectRuns(nodes, st);
    // Trim trailing whitespace and trailing breaks.
    while (st.runs.length) {
      const last = st.runs[st.runs.length - 1];
      if (last.break) { st.runs.pop(); continue; }
      if (!/^(pre|pre-wrap|break-spaces)$/.test(last._t._ws || '')) last.text = last.text.replace(/ +$/, '');
      if (last.text === '') { st.runs.pop(); continue; }
      break;
    }
    const res = { para: null, rect: null, atomics: st.atomics, behind: st.behind, pboxes: st.pboxes, lineCount: 0 };
    if (!st.runs.some((r) => !r.break && r.text.trim() !== '')) return res;

    const para = paraProps(cs, L);
    if (st.runs.some((r) => !r.break && r.text.includes('\t'))) {
      // Tabs stay tabs; PowerPoint's default tab stops are set to tab-size.
      const ts = tabStop(cs, L);
      if (ts > 0) para.tabSizePx = ts;
      else for (const r of st.runs) if (!r.break) r.text = r.text.replace(/\t/g, '');
    }
    const tall = tallLine(st.runs, para, L);
    scriptFonts(st.runs);
    for (const r of st.runs) {
      const g = r._t && r._t._grad;
      if (g && !r.break && r.text.trim() !== '' && !gradientFill(r, g, st, para)) {
        warn('W_TEXT_GRADIENT', g.el, 'gradient text is drawn in a single color');
      }
    }
    for (const r of st.runs) { delete r._t; delete r._line; }
    para.runs = st.runs;

    // Geometry of the sequence.
    const real = nodes.filter((n) => !n.vp);
    let rects = [];
    if (real.length) {
      R.setStartBefore(real[0]);
      R.setEndAfter(real[real.length - 1]);
      rects = Array.from(R.getClientRects()).filter((r) => r.width > 0 && r.height > 0);
    }
    if (rects.length) {
      let left = Infinity, top = Infinity, right = -Infinity, bottom = -Infinity, first = rects[0], last = rects[0];
      for (const r of rects) {
        left = Math.min(left, r.left); right = Math.max(right, r.right);
        if (r.top < top) { top = r.top; first = r; }
        if (r.bottom > bottom) { bottom = r.bottom; last = r; }
      }
      // An inline box (equation, icon, badge) counts as its own box: text
      // inside it that hangs out of it is not a line of this paragraph.
      let lineRects = rects;
      if (st.atomics.length) {
        const key = (r) => [r.left, r.top, r.width, r.height].join();
        const inner = new Set();
        for (const a of st.atomics) {
          R.selectNodeContents(a);
          for (const r of R.getClientRects()) inner.add(key(r));
        }
        lineRects = rects.filter((r) => !inner.has(key(r)));
        for (const a of st.atomics) lineRects.push(...a.getClientRects());
      }
      res.lineCount = countLines(lineRects);
      if (tall && res.lineCount <= 1 && !st.runs.some((r) => r.break)) {
        // One line whose box Chrome grew to fit a larger run (a big quote
        // mark, an icon glyph): PowerPoint's exact spacing does not grow, so
        // carry the real line height and the large run's metrics.
        para.lineHeightPx = tall.lh;
        para.ascentPx = tall.a;
        para.descentPx = tall.d;
      } else if (tall && para._normal) {
        // line-height: normal over several lines with runs of different
        // sizes: Chrome sizes each line to its content, which exact spacing
        // cannot do. Leave the spacing to PowerPoint.
        delete para.lineHeightPx;
      }
      if (para.lineHeightPx) {
        const lh = para.lineHeightPx / G.s; // viewport px
        top -= (lh - first.height) / 2;
        bottom += (lh - last.height) / 2;
      }
      res.rect = { left, top, right, bottom, width: right - left, height: bottom - top };
    } else {
      res.lineCount = 1;
    }
    const lines = st.lines.filter((l) => l !== '');
    const wraps = !/^(nowrap|pre)$/.test(wsv);
    if (st.exact && st.track && wraps && lines.length > 1) para.lines = lines;
    if (st.exact && st.track && wraps) {
      const room = lineRoom(st, el, cs, ctx, para.align, !!para.rtl);
      if (room) para.room = room;
    }
    delete para._normal;
    res.para = para;
    res.wrap = wraps;
    return res;
  }

  // ---------------------------------------------------------------- lists

  const AUTONUM = {
    decimal: 'arabicPeriod', 'decimal-leading-zero': 'arabicPeriod',
    'lower-alpha': 'alphaLcPeriod', 'lower-latin': 'alphaLcPeriod',
    'upper-alpha': 'alphaUcPeriod', 'upper-latin': 'alphaUcPeriod',
    'lower-roman': 'romanLcPeriod', 'upper-roman': 'romanUcPeriod',
  };
  const BUCHAR = { disc: '•', circle: '◦', square: '▪' };

  function bulletFor(li, lcs) {
    if (lcs.display !== 'list-item') return null;
    const t = lcs.listStyleType;
    if (t === 'none') return { kind: 'none' };
    let b;
    if (AUTONUM[t]) {
      b = { kind: 'auto', scheme: AUTONUM[t] };
      const list = li.parentElement;
      if (list && list.localName === 'ol' && list.start > 1) b.startAt = list.start;
    } else if (BUCHAR[t]) b = { kind: 'char', glyph: BUCHAR[t] };
    else {
      const m = /^"(.*)"$/s.exec(t);
      b = { kind: 'char', glyph: (m ? m[1].trim() : '') || '•' };
    }
    try {
      const mcs = getComputedStyle(li, '::marker');
      const mc = parseColor(mcs.color);
      if (!sameColor(mc, parseColor(lcs.color))) b.color = mc;
      const ratio = px(mcs.fontSize) / (px(lcs.fontSize) || 1);
      if (ratio > 0 && !near(ratio, 1, 0.02)) b.sizePct = Math.round(ratio * 100);
    } catch (e) { /* ::marker unsupported */ }
    return b;
  }

  // markerIndent returns the width (slide px) of an outside list marker's
  // text: "• ", "3. ", "iv. " or a custom string, in the ::marker font.
  // Chrome ends the marker where the item's content starts, so a hanging
  // indent of minus this width puts PowerPoint's bullet in the same place.
  // Returns 0 when it cannot be worked out.
  function markerIndent(li, lcs, b, L) {
    if (!b || b.kind === 'none' || lcs.listStylePosition === 'inside') return 0;
    let text;
    if (b.kind === 'auto') {
      let n = 1;
      const list = li.parentElement;
      if (list && list.localName === 'ol') {
        n = list.start || 1;
        for (let s = list.firstElementChild; s && s !== li; s = s.nextElementSibling) {
          if (s.localName !== 'li') continue;
          n = s.hasAttribute('value') ? parseInt(s.getAttribute('value'), 10) + 1 : n + 1;
        }
        if (li.hasAttribute('value')) n = parseInt(li.getAttribute('value'), 10);
      }
      text = H.counterText(n, lcs.listStyleType) + '. ';
    } else {
      const m = /^"(.*)"$/s.exec(lcs.listStyleType);
      text = m ? m[1] : b.glyph + ' ';
    }
    let mcs = lcs;
    try { mcs = getComputedStyle(li, '::marker'); } catch (e) { /* unsupported */ }
    const c = mctx();
    c.font = `${mcs.fontStyle} ${mcs.fontWeight} ${mcs.fontSize} ${mcs.fontFamily}`;
    if (BUCHAR[lcs.listStyleType]) {
      // Chrome paints disc/circle/square as a shape, not as text: measured
      // across fonts and sizes, its centre is ascent/2 + 6.6px before the
      // content edge. PowerPoint draws the glyph with its ink centred in its
      // advance, so start the glyph half an advance before that centre.
      const a = fontMetrics(mcs).a;
      if (a) return (a / 2 + 6.6 + c.measureText(b.glyph).width / 2) * L;
    }
    return c.measureText(text).width * L;
  }

  function visiblyDecorated(cs) {
    if (parseColor(cs.backgroundColor).a > 0.003 || cs.backgroundImage !== 'none' || cs.boxShadow !== 'none') return true;
    for (const s of ['Top', 'Right', 'Bottom', 'Left']) {
      if (px(cs['border' + s + 'Width']) > 0 && cs['border' + s + 'Style'] !== 'none' && parseColor(cs['border' + s + 'Color']).a > 0.003) return true;
    }
    return false;
  }

  // flowParas flattens block content into paragraphs (table cells, lists).
  // st: {out: [{para, rect}], ok, strict, lost, frameLeft, lineCount}
  function flowParas(el, ctx, st, level) {
    const cs = getComputedStyle(el);
    const L = G.s * ctx.ts;
    const pinfo = H.state.pseudo.get(el) || {};
    let seq = [];
    let bulletDone = false;
    const flush = () => {
      const nodes = seq;
      seq = [];
      if (!nodes.length) return;
      const res = buildPara(nodes, el, cs, ctx, pinfo);
      if (!res || !res.para) return;
      if (res.atomics.length || res.behind.length || res.pboxes.length) {
        if (st.strict) st.ok = false;
        else st.lost = true;
      }
      const para = res.para;
      if (level) para.level = Math.min(level, 8);
      if (el.localName === 'li') {
        const b = bulletDone ? { kind: 'none' } : bulletFor(el, cs);
        bulletDone = true;
        if (b) para.bullet = b;
        if (res.rect && st.frameLeft !== undefined) {
          const r = el.getBoundingClientRect();
          const contentLeft = r.left + (px(cs.paddingLeft) + px(cs.borderLeftWidth)) * ctx.ts;
          const ml = Math.max(0, (contentLeft - st.frameLeft) * G.s);
          if (ml) para.marginLeftPx = ml;
          if (b && b.kind !== 'none' && ml) {
            const w = markerIndent(el, cs, b, L) || px(cs.fontSize) * L * 1.5;
            para.indentPx = -Math.min(ml, w);
          }
        }
      }
      st.lineCount += res.lineCount;
      st.out.push({ para, rect: res.rect });
    };
    if (pinfo.before && pinfo.before.inlineText) seq.push({ vp: 'before', host: el });
    else if (pinfo.before && st.strict) st.ok = false;
    for (const ch of childItems(el)) {
      if (ch.nodeType === 3) { seq.push(ch); continue; }
      if (ch.nodeType !== 1) continue;
      const ccs = getComputedStyle(ch);
      if (ccs.display === 'none') continue;
      if (ccs.display === 'inline' && !replaced(ch)) { seq.push(ch); continue; }
      if (replaced(ch) || ccs.display.startsWith('inline-')) {
        if (st.strict) st.ok = false;
        else st.lost = true;
        continue;
      }
      flush();
      if (ccs.position === 'absolute' || ccs.position === 'fixed' || visiblyDecorated(ccs) || ch.localName === 'table' || effectReason(ccs) || !parseTransform(ccs).ok || parseTransform(ccs).ang) {
        if (st.strict) st.ok = false;
        else st.lost = true;
        if (st.strict) return;
      }
      const isList = ch.localName === 'ul' || ch.localName === 'ol';
      flowParas(ch, ctx, st, isList && el.localName === 'li' ? level + 1 : level);
      if (st.strict && !st.ok) return;
    }
    if (pinfo.after && pinfo.after.inlineText) seq.push({ vp: 'after', host: el });
    else if (pinfo.after && st.strict) st.ok = false;
    flush();
  }

  // finishFlow sets paragraph spacing from the measured gaps and returns the
  // union rect (viewport px) of all paragraphs.
  function finishFlow(st) {
    let top = Infinity, bottom = -Infinity, prevBottom = null;
    for (const it of st.out) {
      if (!it.rect) continue;
      if (prevBottom !== null) {
        const gap = (it.rect.top - prevBottom) * G.s;
        if (gap > 0.25) it.para.spaceBefore = gap;
      }
      prevBottom = it.rect.bottom;
      top = Math.min(top, it.rect.top);
      bottom = Math.max(bottom, it.rect.bottom);
    }
    return top === Infinity ? null : { top, bottom };
  }

  // tryList converts a whole <ul>/<ol> into one text box. Returns null when
  // the list is not a simple vertical list of text items.
  function tryList(el, cs, ctx, box) {
    if (normAng(ctx.ang) !== 0) return null;
    if (/flex|grid/.test(cs.display)) {
      if (cs.display.includes('grid') || !/column/.test(cs.flexDirection)) return null;
    }
    const items = Array.from(el.children).filter((c) => getComputedStyle(c).display !== 'none');
    if (!items.length || items.some((c) => c.localName !== 'li')) return null;
    let prev = null;
    for (const li of items) {
      const lcs = getComputedStyle(li);
      if (visiblyDecorated(lcs) || /flex|grid/.test(lcs.display) || effectReason(lcs) || lcs.transform !== 'none') return null;
      const r = li.getBoundingClientRect();
      if (prev && r.top < prev.bottom - 1) return null; // not stacked vertically
      prev = r;
    }
    const er = el.getBoundingClientRect();
    const st = { out: [], ok: true, strict: true, lost: false, frameLeft: er.left, lineCount: 0 };
    flowParas(el, ctx, st, 0);
    if (!st.ok || !st.out.length) return null;
    const v = finishFlow(st);
    if (!v) return null;
    const node = baseNode(el, 'text', { x: box.x, y: Y(v.top), w: box.w, h: (v.bottom - v.top) * G.s }, ctx, '-t');
    node.text = { insets: [0, 0, 0, 0], anchor: 't', wrap: !/^(nowrap|pre)$/.test(cs.whiteSpace), singleLine: false, paras: st.out.map((o) => o.para) };
    if (st.out.length === 1 && st.lineCount <= 1) node.text.singleLine = true;
    if (flattenOpacity(el, node.text.paras, ctx.opacity, { x: (er.left + er.right) / 2, y: (v.top + v.bottom) / 2 })) {
      node.opacity = 1;
      flatNodes.add(node);
    }
    return node;
  }

  // tryFlow makes one text box, one paragraph per block, of an element whose
  // text is split over stacked blocks (<h1><span style="display:block">…).
  // Every block child must span the element's content box with no padding
  // or border of its own, so the paragraphs keep Chrome's line breaks; any
  // decoration, inline box or positioned child gives null.
  function tryFlow(el, cs, ctx, box, insets, wraps) {
    if (normAng(ctx.ang) !== 0 || box.rot) return null;
    if (/flex|grid/.test(cs.display) && (cs.display.includes('grid') || !/column/.test(cs.flexDirection))) return null;
    const er = el.getBoundingClientRect();
    const left = er.left + (px(cs.paddingLeft) + px(cs.borderLeftWidth)) * ctx.ts;
    const right = er.right - (px(cs.paddingRight) + px(cs.borderRightWidth)) * ctx.ts;
    const check = (p) => {
      for (const ch of p.children) {
        const ccs = getComputedStyle(ch);
        if (ccs.display === 'none' || ccs.display === 'inline' || ccs.display === 'contents') continue;
        if (ccs.display.startsWith('inline-') || replaced(ch)) continue; // flowParas rejects these
        const r = ch.getBoundingClientRect();
        if (Math.abs(r.left - left) > 1 || Math.abs(r.right - right) > 1) return false;
        for (const s of ['Left', 'Right']) {
          if (px(ccs['padding' + s]) || px(ccs['border' + s + 'Width'])) return false;
        }
        if (!check(ch)) return false;
      }
      return true;
    };
    if (!check(el)) return null;
    const st = { out: [], ok: true, strict: true, lost: false, lineCount: 0 };
    flowParas(el, ctx, st, 0);
    if (!st.ok || st.out.length < 2) return null;
    let prev = null;
    for (const o of st.out) {
      if (!o.rect || (prev && o.rect.top < prev.bottom - 1)) return null; // not stacked
      prev = o.rect;
    }
    const v = finishFlow(st);
    if (!v) return null;
    const node = baseNode(el, 'text', { x: box.x + insets[0], y: Y(v.top), w: Math.max(1, box.w - insets[0] - insets[2]), h: (v.bottom - v.top) * G.s }, ctx, '-t');
    node.text = { insets: [0, 0, 0, 0], anchor: 't', wrap: wraps, singleLine: false, paras: st.out.map((o) => o.para) };
    if (flattenOpacity(el, node.text.paras, ctx.opacity, { x: (er.left + er.right) / 2, y: (v.top + v.bottom) / 2 })) {
      node.opacity = 1;
      flatNodes.add(node);
    }
    return node;
  }

  // ---------------------------------------------------------------- tables

  function sideOf(cs, s, L) {
    const style = cs['border' + s + 'Style'];
    const width = px(cs['border' + s + 'Width']) * L;
    const color = parseColor(cs['border' + s + 'Color']);
    if (!(width > 0) || style === 'none' || style === 'hidden' || color.a <= 0.003) return null;
    let dash = DASH[style] || 'solid';
    if (dash === 'double' && px(cs['border' + s + 'Width']) < 3) dash = 'solid';
    return { width, color, dash };
  }

  function tableNode(el, cs, ctx, box) {
    const L = G.s * ctx.ts;
    const trs = Array.from(el.rows);
    if (!trs.length) return null;
    const grid = [];
    let ncols = 0;
    trs.forEach((tr, r) => {
      grid[r] = grid[r] || [];
      let c = 0;
      for (const td of tr.cells) {
        while (grid[r][c]) c++;
        const cspan = Math.max(1, td.colSpan || 1), rspan = Math.max(1, Math.min(td.rowSpan || 1, trs.length - r));
        for (let i = 0; i < rspan; i++) {
          grid[r + i] = grid[r + i] || [];
          for (let j = 0; j < cspan; j++) grid[r + i][c + j] = { td, tr, origin: i === 0 && j === 0, i, j, cspan, rspan };
        }
        c += cspan;
      }
      ncols = Math.max(ncols, grid[r].length);
    });
    if (!ncols) return null;
    const tr0 = el.getBoundingClientRect();
    const xs = new Array(ncols + 1).fill(null), ys = new Array(trs.length + 1).fill(null);
    for (let r = 0; r < trs.length; r++) {
      for (let c = 0; c < ncols; c++) {
        const g = grid[r][c];
        if (!g || !g.origin) continue;
        const q = g.td.getBoundingClientRect();
        xs[c] = q.left;
        if (xs[c + g.cspan] === null) xs[c + g.cspan] = q.right;
        ys[r] = q.top;
        if (ys[r + g.rspan] === null) ys[r + g.rspan] = q.bottom;
      }
    }
    const fillGaps = (a, lo, hi) => {
      if (a[0] === null) a[0] = lo;
      a[a.length - 1] = Math.max(a[a.length - 1] === null ? hi : a[a.length - 1], hi);
      for (let i = 1; i < a.length - 1; i++) {
        if (a[i] !== null) continue;
        let j = i;
        while (a[j] === null) j++;
        for (let k = i; k < j; k++) a[k] = a[i - 1] + ((a[j] - a[i - 1]) * (k - i + 1)) / (j - i + 1);
      }
      for (let i = 1; i < a.length; i++) a[i] = Math.max(a[i], a[i - 1]);
    };
    xs[0] = xs[0] === null ? tr0.left : Math.min(xs[0], tr0.left);
    ys[0] = ys[0] === null ? tr0.top : ys[0];
    fillGaps(xs, tr0.left, tr0.right);
    fillGaps(ys, ys[0], ys[ys.length - 1] === null ? tr0.bottom : ys[ys.length - 1]);

    const collapse = cs.borderCollapse === 'collapse';
    let lost = false, own = false;
    const rows = [], faded = [];
    for (let r = 0; r < trs.length; r++) {
      const cells = [];
      for (let c = 0; c < ncols; c++) {
        const g = grid[r][c];
        const cell = { borders: [null, null, null, null] };
        if (!g) { cells.push(cell); continue; }
        // Same flags PowerPoint writes: spans on the first row/column of the
        // merged block, hMerge/vMerge on the covered cells.
        if (g.j === 0 && g.cspan > 1) cell.colSpan = g.cspan;
        if (g.i === 0 && g.rspan > 1) cell.rowSpan = g.rspan;
        if (g.j > 0) cell.hMerge = true;
        if (g.i > 0) cell.vMerge = true;
        if (!g.origin) { cells.push(cell); continue; }
        const tcs = getComputedStyle(g.td);
        const rcs = getComputedStyle(g.tr);
        for (const src of [g.td, g.tr, g.tr.parentElement, el]) {
          if (!src) continue;
          const bg = parseColor(getComputedStyle(src).backgroundColor);
          if (bg.a > 0.003) { cell.fill = { kind: 'solid', color: bg }; break; }
        }
        ['Top', 'Right', 'Bottom', 'Left'].forEach((s, i) => {
          cell.borders[i] = sideOf(tcs, s, L) || (collapse && (s === 'Top' || s === 'Bottom') ? sideOf(rcs, s, L) : null);
        });
        const st = { out: [], ok: true, strict: false, lost: false, lineCount: 0 };
        flowParas(g.td, ctx, st, 0);
        finishFlow(st);
        if (st.lost) lost = true;
        const va = tcs.verticalAlign;
        cell.text = {
          insets: [px(tcs.paddingLeft) * L, px(tcs.paddingTop) * L, px(tcs.paddingRight) * L, px(tcs.paddingBottom) * L],
          anchor: va === 'middle' ? 'ctr' : va === 'bottom' ? 'b' : 't',
          wrap: !/^(nowrap|pre)$/.test(tcs.whiteSpace),
          singleLine: false,
          paras: st.out.map((o) => o.para),
        };
        // The table is one node with one opacity. Text faded together with
        // the cell background under it gets the colour Chrome shows
        // (flattenOpacity); then, as with cells with their own opacity, the
        // table is drawn at opacity 1 and every cell carries its own.
        let cop = 1;
        for (const src of [g.td, g.tr, g.tr.parentElement]) if (src && src !== el) cop *= +getComputedStyle(src).opacity;
        const flat = flattenOpacity(g.td, cell.text.paras, ctx.opacity * cop, mid(g.td.getBoundingClientRect()));
        own = own || flat || cop < 1;
        faded.push({ cell, f: ctx.opacity * cop, flat });
        cells.push(cell);
      }
      rows.push({ h: (ys[r + 1] - ys[r]) * G.s, cells });
    }
    if (lost) warn('W_TABLE_CONTENT', el, 'non-text content inside table cells was dropped');
    const cols = [];
    for (let c = 0; c < ncols; c++) cols.push((xs[c + 1] - xs[c]) * G.s);
    const tb = { x: X(xs[0]), y: Y(ys[0]), w: (xs[ncols] - xs[0]) * G.s, h: (ys[trs.length] - ys[0]) * G.s };
    if (own) {
      for (const { cell, f, flat } of faded) {
        const fade = (c) => ({ ...c, a: c.a * f });
        if (cell.fill) cell.fill = { kind: 'solid', color: fade(cell.fill.color) };
        cell.borders = cell.borders.map((b) => b && { ...b, color: fade(b.color) });
        if (!flat) recolour(cell.text.paras, fade, f);
      }
    }
    const node = baseNode(el, 'table', tb, own ? { opacity: 1 } : ctx, '');
    node.rotate = 0;
    node.table = { cols, rows };
    return node;
  }

  // ---------------------------------------------------------------- images, svg

  function imageNode(el, cs, ctx) {
    const L = G.s * ctx.ts;
    const src = el.currentSrc || el.src;
    if (!src) return null;
    if (!el.complete || !el.naturalWidth) {
      warn('W_IMAGE_MISSING', el, 'image did not load and was dropped: ' + (src.startsWith('data:') ? 'data: URI' : src.slice(0, 120)));
      return null;
    }
    const box = boxOf(el, ctx);
    const pl = (px(cs.paddingLeft) + px(cs.borderLeftWidth)) * L, pt = (px(cs.paddingTop) + px(cs.borderTopWidth)) * L;
    const pr = (px(cs.paddingRight) + px(cs.borderRightWidth)) * L, pb = (px(cs.paddingBottom) + px(cs.borderBottomWidth)) * L;
    const cw = box.w - pl - pr, ch = box.h - pt - pb;
    if (cw <= 0.5 || ch <= 0.5) return null;
    const nw = el.naturalWidth, nh = el.naturalHeight;
    let rw = cw, rh = ch;
    const fit = cs.objectFit;
    if (nw && nh && fit !== 'fill') {
      let s;
      if (fit === 'contain') s = Math.min(cw / nw, ch / nh);
      else if (fit === 'cover') s = Math.max(cw / nw, ch / nh);
      else if (fit === 'none') s = L;
      else s = Math.min(L, cw / nw, ch / nh); // scale-down
      rw = nw * s;
      rh = nh * s;
    }
    const pos = splitTop(cs.objectPosition || '50% 50%', ' ');
    const off = (tok, free) => (tok && tok.endsWith('%') ? (parseFloat(tok) / 100) * free : px(tok) * L);
    const rx = off(pos[0], cw - rw), ry = off(pos[1], ch - rh);
    const vx0 = Math.max(0, rx), vy0 = Math.max(0, ry), vx1 = Math.min(cw, rx + rw), vy1 = Math.min(ch, ry + rh);
    if (vx1 - vx0 <= 0.5 || vy1 - vy0 <= 0.5) return null;
    const full = near(vx0, 0) && near(vy0, 0) && near(vx1, cw) && near(vy1, ch);
    const nb = { x: box.x + pl + vx0, y: box.y + pt + vy0, w: vx1 - vx0, h: vy1 - vy0, rot: box.rot };
    const node = baseNode(el, 'image', nb, ctx, '');
    node.image = {
      src,
      crop: [(vx0 - rx) / rw, (vy0 - ry) / rh, (rx + rw - vx1) / rw, (ry + rh - vy1) / rh].map((v) => Math.max(0, v)),
      inset: [0, 0, 0, 0],
      alt: el.alt || '',
    };
    if (full) {
      const d = decoration(el, cs, box, L, { skipFill: true });
      const padded = pl + pt + pr + pb > 0.5 && !d.border;
      if (!padded) {
        // radius of the content box
        const rr = radii(cs, box.w, box.h, L);
        node.radius = rr.r.map((r) => Math.max(0, r - Math.max(pl, pt)));
        if (rr.ellipse) node.shape = 'ellipse';
        if (d.border && !d.border.sides) {
          // The picture outline is centered on the content edge; grow the
          // picture back to the border box so the outline stays inside it.
          node.box = { x: box.x, y: box.y, w: box.w, h: box.h };
          node.radius = rr.r;
          node.border = d.border;
        }
        if (d.shadow) node.shadow = d.shadow;
      }
      applyClip(node, ctx);
    }
    const reg = registerRaster(el, 'tree', el.getBoundingClientRect(), 0);
    if (reg) node.rasterId = reg.key;
    const link = linkOf(el);
    if (link) node.link = link;
    return node;
  }

  const SVG_PROPS = ['fill', 'stroke', 'stroke-width', 'stroke-linecap', 'stroke-linejoin', 'stroke-dasharray', 'stroke-dashoffset', 'stroke-miterlimit', 'opacity', 'fill-opacity', 'stroke-opacity', 'fill-rule', 'clip-rule', 'font-family', 'font-size', 'font-weight', 'font-style', 'text-anchor', 'dominant-baseline', 'letter-spacing', 'display', 'visibility', 'stop-color', 'stop-opacity', 'transform'];
  function serializeSVG(el, w, h) {
    const clone = el.cloneNode(true);
    const src = [el, ...el.querySelectorAll('*')], dst = [clone, ...clone.querySelectorAll('*')];
    if (src.length <= 3000) {
      for (let i = 0; i < src.length; i++) {
        if (i === 0) continue;
        const cs = getComputedStyle(src[i]);
        let css = '';
        for (const p of SVG_PROPS) {
          let v = cs.getPropertyValue(p);
          if (!v) continue;
          if ((p === 'fill' || p === 'stroke' || p === 'stop-color') && !/^(none|url|rgb)/.test(v)) {
            const c = parseColor(v);
            v = `rgba(${c.r},${c.g},${c.b},${c.a})`;
          }
          if (p === 'transform' && (v === 'none' || src[i].hasAttribute('transform'))) continue;
          css += p + ':' + v + ';';
        }
        dst[i].setAttribute('style', css);
        dst[i].removeAttribute('class');
      }
    }
    const rcs = getComputedStyle(el);
    const c = parseColor(rcs.color);
    clone.setAttribute('xmlns', 'http://www.w3.org/2000/svg');
    clone.setAttribute('xmlns:xlink', 'http://www.w3.org/1999/xlink');
    if (!clone.getAttribute('viewBox')) clone.setAttribute('viewBox', `0 0 ${el.clientWidth || w} ${el.clientHeight || h}`);
    clone.setAttribute('width', String(Math.round(w * 1000) / 1000));
    clone.setAttribute('height', String(Math.round(h * 1000) / 1000));
    clone.removeAttribute('class');
    clone.removeAttribute('data-h2p-id');
    const rc = (v) => {
      if (/^(none|url)/.test(v)) return v;
      const k = parseColor(v);
      return `rgba(${k.r},${k.g},${k.b},${k.a})`;
    };
    clone.setAttribute('style', `color:rgba(${c.r},${c.g},${c.b},${c.a});fill:${rc(rcs.fill)};stroke:${rc(rcs.stroke)};stroke-width:${rcs.strokeWidth};overflow:${rcs.overflow === 'visible' ? 'visible' : 'hidden'}`);
    for (const s of clone.querySelectorAll('script')) s.remove();
    return new XMLSerializer().serializeToString(clone);
  }

  function svgNode(el, cs, ctx) {
    const r = el.getBoundingClientRect();
    if (r.width < 0.5 || r.height < 0.5) return null;
    // <use> pointing outside this <svg> (icon sprites) cannot be made standalone.
    for (const u of el.querySelectorAll('use')) {
      const href = u.getAttribute('href') || u.getAttribute('xlink:href') || '';
      if (!href.startsWith('#') || !el.querySelector('[id="' + href.slice(1).replace(/"/g, '') + '"]')) {
        return rasterNode(el, 'tree', 'svg with external <use> reference', 'W_RASTER_ELEMENT', ctx);
      }
    }
    if (el.querySelector('foreignObject')) return rasterNode(el, 'tree', 'svg with foreignObject', 'W_RASTER_ELEMENT', ctx);
    const reg = registerRaster(el, 'tree', r, 0);
    if (!reg) return null;
    const whole = near(reg.box.w, r.width * G.s, 1) && near(reg.box.h, r.height * G.s, 1);
    if (!whole || normAng(ctx.ang) !== 0) {
      // Partly outside the slide or rotated: the PNG is the faithful form.
      delete OUT.rasters[reg.key];
      return rasterNode(el, 'tree', 'svg clipped by the slide or rotated', 'W_RASTER_ELEMENT', ctx);
    }
    const node = baseNode(el, 'svg', reg.box, ctx, '');
    const id = H.idOf(el);
    OUT.svgs[id] = serializeSVG(el, r.width, r.height);
    node.image = { media: '@svg:' + id, crop: [0, 0, 0, 0], inset: [0, 0, 0, 0], alt: el.getAttribute('aria-label') || (el.querySelector('title') || {}).textContent || '' };
    node.rasterId = reg.key;
    const link = linkOf(el);
    if (link) node.link = link;
    return node;
  }

  // ---------------------------------------------------------------- walk

  function childItems(el) {
    const out = [];
    for (const n of el.childNodes) {
      if (n.nodeType === 3) out.push(n);
      else if (n.nodeType === 1) {
        if (getComputedStyle(n).display === 'contents') out.push(...childItems(n));
        else out.push(n);
      }
    }
    return out;
  }

  function zKey(cs) {
    const positioned = cs.position !== 'static';
    const zi = cs.zIndex === 'auto' ? null : parseInt(cs.zIndex, 10);
    if (zi !== null && !Number.isNaN(zi) && zi !== 0) return zi < 0 ? [0, zi] : [3, zi];
    if (positioned || zi === 0 || +cs.opacity < 1 || cs.transform !== 'none') return [2, 0];
    return [1, 0];
  }
  const unit = (node, z) => ({ node, z });
  function sortUnits(units) {
    return units
      .map((u, i) => ({ u, i }))
      .sort((a, b) => a.u.z[0] - b.u.z[0] || a.u.z[1] - b.u.z[1] || a.i - b.i)
      .map((x) => x.u);
  }

  function hasInlineContent(n) {
    return /\S/.test(n.textContent) || n.localName === 'br' || n.hasAttribute('data-h2p-ps') || !!n.querySelector('[data-h2p-ps],br,img,svg');
  }

  // classify splits the children of a block container into inline sequences
  // and separately walked elements, in DOM order.
  function classify(el, cs, pinfo) {
    const flexy = /flex|grid/.test(cs.display);
    const order = [];
    let seq = null;
    const endSeq = () => {
      if (seq) {
        if (seq.has) order.push({ t: 'seq', nodes: seq.nodes, anon: false });
        else for (const n of seq.nodes) if (n.nodeType === 1) order.push({ t: 'el', el: n, soft: true });
        seq = null;
      }
    };
    const add = (n, has) => {
      seq = seq || { nodes: [], has: false };
      seq.nodes.push(n);
      if (has) seq.has = true;
    };
    const pseudoItem = (which) => {
      const p = pinfo[which];
      if (!p) return;
      if (p.inlineText) {
        if (flexy) { endSeq(); order.push({ t: 'seq', nodes: [{ vp: which, host: el }], anon: true }); }
        else add({ vp: which, host: el }, true);
      } else {
        const pcs = getComputedStyle(el, '::' + which);
        const oof = pcs.position === 'absolute' || pcs.position === 'fixed';
        const inl = pcs.display.startsWith('inline');
        if (!oof && !inl && !flexy) endSeq();
        order.push({ t: 'pbox', which, soft: oof || inl, inline: inl && !oof && !flexy });
      }
    };
    pseudoItem('before');
    for (const n of childItems(el)) {
      if (n.nodeType === 3) {
        const has = /[^ \t\n\r\f]/.test(n.nodeValue);
        if (flexy) {
          if (has) { endSeq(); order.push({ t: 'seq', nodes: [n], anon: true }); }
        } else if (has || seq) add(n, has);
        continue;
      }
      if (n.nodeType !== 1) continue;
      const ncs = getComputedStyle(n);
      if (ncs.display === 'none') continue;
      if (!flexy && ncs.display === 'inline' && !replaced(n)) {
        add(n, hasInlineContent(n));
        continue;
      }
      const oof = ncs.position === 'absolute' || ncs.position === 'fixed';
      const atomic = !flexy && (ncs.display.startsWith('inline') || (replaced(n) && /^(inline|math)$/.test(ncs.display)));
      if (atomic) {
        // stays in the inline sequence: collectRuns reserves its width and
        // hands it back to be walked as its own node
        add(n, false);
        continue;
      }
      if (oof) {
        order.push({ t: 'el', el: n, soft: true });
        continue;
      }
      endSeq();
      order.push({ t: 'el', el: n, soft: false });
    }
    pseudoItem('after');
    endSeq();
    return { order, flexy };
  }

  function pseudoUnits(el, which, ctx) {
    const info = (H.state.pseudo.get(el) || {})[which];
    const q = (O.pseudo[el.getAttribute('data-h2p-id')] || {})[which];
    if (!info || !q) return [];
    const pcs = getComputedStyle(el, '::' + which);
    if (pcs.visibility !== 'visible') return [];
    const op = ctx.opacity * +pcs.opacity;
    if (op <= 0.003) return [];
    const tr = parseTransform(pcs);
    const pctx = { ...ctx, opacity: op, ts: ctx.ts * (tr.ok ? tr.sc : 1) };
    const L = G.s * pctx.ts;
    const z = zKey(pcs);
    const xs = [q[0], q[2], q[4], q[6]], ys = [q[1], q[3], q[5], q[7]];
    const aabb = { left: Math.min(...xs), top: Math.min(...ys), right: Math.max(...xs), bottom: Math.max(...ys) };
    const effect = effectReason(pcs) || (!tr.ok ? 'transform' : '');
    if (effect) {
      const n = rasterNode(el, underMode(pcs, which), effect, 'W_RASTER_EFFECT', pctx, aabb, shadowPad(pcs, L), '-p' + which[0]);
      return n ? [unit(n, z)] : [];
    }
    if (info.text && iconText(pcs, info.text)) {
      const n = rasterNode(el, which, 'icon font', 'W_ICON_FONT', pctx, aabb, 0, '-p' + which[0]);
      return n ? [unit(n, z)] : [];
    }
    const box = quadBox(q);
    if (box.w < 0.25 && box.h < 0.25) return [];
    const d = decoration(el, pcs, box, L);
    if (d.shadow && !d.fill && !d.raster) {
      // A fill would hide the host's content under the box: then only the
      // decoration is captured, clear inside.
      if (contentIn(el, aabb)) d.raster = 'box-shadow on a box without a background';
      else shadowFill(d, op, layersOf(el, mid(aabb)));
    }
    const out = [];
    let node = null;
    if (d.raster) {
      const n = rasterNode(el, which, d.raster, 'W_RASTER_DECORATION', pctx, aabb, shadowPad(pcs, L), '-p' + which[0]);
      if (n) out.push(unit(n, z));
    } else if (d.visible) {
      node = baseNode(el, 'shape', box, pctx, '-p' + which[0]);
      applyDeco(node, d);
      applyClip(node, ctx);
      if (!box.rot) imageFallback(node, el, which, aabb);
    }
    if (info.text && !d.raster) {
      const st = { runs: [], lines: [''], band: null, atStart: true, lastSpace: false, gap: false, exact: false, track: false, L, tpl: new Map(), promoted: new Set() };
      addText(st, null, info.text, pseudoStyle(el, which, st), el);
      scriptFonts(st.runs);
      for (const r of st.runs) delete r._t;
      if (st.runs.length) {
        const para = paraProps(pcs, L);
        delete para._normal;
        para.runs = st.runs;
        // Text faded together with the pseudo-element's or the host's
        // background gets its own opaque node (flattenOpacity).
        const own = [{ bg: d.fill && d.fill.kind === 'solid' ? d.fill.color : CLEAR, img: !!d.fill && d.fill.kind !== 'solid' }, { op: +pcs.opacity }];
        if (flattenOpacity(el, [para], op, mid(aabb), own)) {
          if (node) out.push(unit(node, z));
          node = baseNode(el, 'text', box, { opacity: 1 }, '-p' + which[0] + 't');
          flatNodes.add(node);
        } else if (!node) node = baseNode(el, 'text', box, pctx, '-p' + which[0]);
        const flexy = /flex|grid/.test(pcs.display);
        node.text = {
          insets: [(px(pcs.paddingLeft) + px(pcs.borderLeftWidth)) * L, (px(pcs.paddingTop) + px(pcs.borderTopWidth)) * L, (px(pcs.paddingRight) + px(pcs.borderRightWidth)) * L, (px(pcs.paddingBottom) + px(pcs.borderBottomWidth)) * L],
          anchor: flexy && /center/.test(pcs.alignItems) ? 'ctr' : 't',
          wrap: false, singleLine: true, paras: [para],
        };
        if (flexy && /center/.test(pcs.justifyContent)) para.align = 'ctr';
      }
    }
    if (node) out.push(unit(node, z));
    return out;
  }

  // adjustFlexText positions merged text inside a flex/grid container from
  // where Chrome actually put it.
  function adjustFlexText(node, body, rect, single) {
    const b = node.box, ins = body.insets;
    const inner = { l: b.x + ins[0], t: b.y + ins[1], r: b.x + b.w - ins[2], b: b.y + b.h - ins[3] };
    const tr = { l: X(rect.left), t: Y(rect.top), r: X(rect.right), b: Y(rect.bottom) };
    const tGap = tr.t - inner.t, bGap = inner.b - tr.b;
    if (tGap > 1 || bGap > 1) {
      if (Math.abs(tGap - bGap) <= 1.5) body.anchor = 'ctr';
      else if (bGap < 1) body.anchor = 'b';
      else ins[1] += Math.max(0, tGap);
    }
    if (single) {
      const lGap = tr.l - inner.l, rGap = inner.r - tr.r;
      if (lGap > 1 || rGap > 1) {
        const para = body.paras[0];
        if (Math.abs(lGap - rGap) <= 1.5) para.align = 'ctr';
        else if (rGap < 1) para.align = 'r';
        else if (lGap > 1) { ins[0] += lGap; para.align = 'l'; }
      }
    }
  }

  // overflowsClip reports whether clipping el cuts through something visible.
  // A scroll size larger than the box is not enough on its own: the empty
  // line-box space under an inline image (or trailing padding) counts towards
  // scrollHeight but is never seen, so the descendants' own boxes and text
  // decide. Pseudo-element content has no box to measure, so when there is
  // any the scroll size is trusted.
  function overflowsClip(el, cs) {
    const scrolls = el.scrollWidth > el.clientWidth + 1 || el.scrollHeight > el.clientHeight + 1;
    const r = el.getBoundingClientRect();
    const outside = (q) => q.width >= 0.5 && q.height >= 0.5 &&
      (q.left < r.left - 1 || q.top < r.top - 1 || q.right > r.right + 1 || q.bottom > r.bottom + 1);
    const shown = (k) => {
      const kcs = getComputedStyle(k);
      return kcs.display !== 'none' && kcs.visibility === 'visible';
    };
    const kids = el.querySelectorAll('*');
    if (kids.length > 400) return scrolls;
    for (const k of kids) if (outside(k.getBoundingClientRect()) && shown(k)) return true;
    if (!scrolls) return false;
    const hasPseudo = (k) => ['::before', '::after'].some((p) => {
      const c = getComputedStyle(k, p).content;
      return c && c !== 'none' && c !== 'normal';
    });
    if (hasPseudo(el)) return true;
    for (const k of kids) if (hasPseudo(k)) return true;
    const tw = document.createTreeWalker(el, NodeFilter.SHOW_TEXT);
    const range = document.createRange();
    for (let t = tw.nextNode(); t; t = tw.nextNode()) {
      if (!t.data.trim() || !t.parentElement || !shown(t.parentElement)) continue;
      range.selectNodeContents(t);
      for (const q of range.getClientRects()) if (outside(q)) return true;
    }
    return false;
  }

  // walk returns the units (node + z key) produced by el and its subtree.
  function walk(el, ctx, isRoot) {
    if (el.hasAttribute('data-h2p-skip') || el.hasAttribute('data-h2p-probe')) return [];
    const cs = getComputedStyle(el);
    if (cs.display === 'none') return [];
    const tag = el.localName;
    if (cs.display === 'contents') {
      let out = [];
      for (const ch of el.children) out = out.concat(walk(ch, ctx));
      return out;
    }
    const op = isRoot ? 1 : ctx.opacity * +cs.opacity;
    if (op <= 0.003) return [];
    const hidden = cs.visibility !== 'visible';
    const tr = isRoot ? { ok: true, ang: 0, sc: 1 } : parseTransform(cs);
    const z = isRoot ? [1, 0] : zKey(cs);
    const L0 = G.s * ctx.ts;

    // A backdrop-filter that is the only effect (a glass card) needs a
    // picture of the backdrop alone: the decoration is captured with what is
    // behind it, and the content stays native.
    let glass = false;
    if (!isRoot) {
      const effect = effectReason(cs) || (!tr.ok ? 'transform' : '');
      const mask = cs.maskImage || cs.webkitMaskImage;
      glass = effect === 'backdrop-filter' && tr.ok && !(cs.mixBlendMode && cs.mixBlendMode !== 'normal') &&
        !(mask && mask !== 'none') && !(cs.clipPath && cs.clipPath !== 'none');
      if (effect && !glass) {
        if (hidden) return [];
        const n = rasterNode(el, underMode(cs, 'tree'), effect, 'W_RASTER_EFFECT', ctx, null, shadowPad(cs, L0));
        return n ? [unit(n, z)] : [];
      }
      if (RASTER_TAGS.has(tag)) {
        if (hidden || (tag === 'input' && el.type === 'hidden')) return [];
        const n = rasterNode(el, 'tree', '<' + tag + '>', 'W_RASTER_ELEMENT', ctx);
        return n ? [unit(n, z)] : [];
      }
      if (el.matches(MATH)) {
        if (hidden) return [];
        const n = rasterNode(el, 'tree', 'equation', 'W_RASTER_ELEMENT', ctx);
        return n ? [unit(n, z)] : [];
      }
      if (iconElement(el, cs)) {
        if (hidden) return [];
        const n = rasterNode(el, 'tree', 'icon font', 'W_ICON_FONT', ctx, iconRect(el));
        return n ? [unit(n, z)] : [];
      }
    }
    const nctx = { ...ctx, opacity: op, ang: ctx.ang + tr.ang, ts: ctx.ts * tr.sc };
    const L = G.s * nctx.ts;
    if (tag === 'img') {
      if (hidden) return [];
      const n = imageNode(el, cs, nctx);
      return n ? [unit(n, z)] : [];
    }
    if (tag === 'svg') {
      if (hidden) return [];
      const n = svgNode(el, cs, nctx);
      return n ? [unit(n, z)] : [];
    }
    if (el.namespaceURI !== 'http://www.w3.org/1999/xhtml') return [];
    const box = isRoot ? { x: 0, y: 0, w: G.W, h: G.H, rot: 0 } : boxOf(el, nctx);

    if (tag === 'table' && !hidden) {
      const out = [];
      const d = decoration(el, cs, box, L);
      if (d.shadow || d.radius.some((r) => r > 0)) {
        // keep the table's own frame only when it is more than cell borders
        if (!d.raster && (d.fill || d.shadow)) {
          const s = baseNode(el, 'shape', box, nctx, '-b');
          applyDeco(s, { ...d, border: null });
          out.push(unit(s, z));
        }
      }
      const n = tableNode(el, cs, nctx, box);
      if (n) out.push(unit(n, z));
      if (el.caption) out.push(...walk(el.caption, nctx));
      return out;
    }

    // overflow clipping
    const clipping = !isRoot && (cs.overflowX !== 'visible' || cs.overflowY !== 'visible');
    if (clipping) {
      if (!hidden && overflowsClip(el, cs)) {
        const n = rasterNode(el, 'tree', 'overflow clipping', 'W_RASTER_CLIP', ctx, null, shadowPad(cs, L0));
        return n ? [unit(n, z)] : [];
      }
      const rr = radii(cs, box.w, box.h, L);
      if (rr.r.some((r) => r > 0) && !box.rot) {
        const bw = [px(cs.borderLeftWidth) * L, px(cs.borderTopWidth) * L, px(cs.borderRightWidth) * L, px(cs.borderBottomWidth) * L];
        const m = Math.max(...bw);
        nctx.clip = { x: box.x + bw[0], y: box.y + bw[1], w: box.w - bw[0] - bw[2], h: box.h - bw[1] - bw[3], r: rr.r.map((r) => Math.max(0, r - m)), ellipse: rr.ellipse };
      } else nctx.clip = null;
    }

    // own decoration
    const own = [];
    let shape = null;
    if (!hidden) {
      const d = decoration(el, cs, box, L, { skipFill: isRoot || G.skipFill === el, native: tag === 'button' && nativeButton(el, cs) });
      if (isRoot) { d.visible = false; d.raster = ''; } // the root's fill is the slide background
      else if (glass) d.raster = 'backdrop-filter';
      else if (d.shadow && !d.fill && !d.raster) shadowFill(d, nctx.opacity, layersOf(el, mid(el.getBoundingClientRect())).slice(1));
      if (d.raster) {
        const n = rasterNode(el, glass ? 'under-deco' : 'deco', d.raster, 'W_RASTER_DECORATION', nctx, null, shadowPad(cs, L), '-d');
        if (n) { n.opacity = 1; own.push(n); }
      } else if (d.visible) {
        shape = baseNode(el, 'shape', box, nctx, '');
        applyDeco(shape, d);
        applyClip(shape, ctx);
        if (!box.rot) imageFallback(shape, el, 'deco', el.getBoundingClientRect());
        own.push(shape);
      }
    }

    // whole simple lists become one text box
    if ((tag === 'ul' || tag === 'ol') && !hidden && !isRoot) {
      const list = tryList(el, cs, nctx, box);
      if (list) {
        own.push(list);
        return [unit(own.length > 1 ? group(el, own, nctx) : own[0], z)];
      }
    }

    const pinfo = H.state.pseudo.get(el) || {};
    const { order, flexy } = classify(el, cs, pinfo);
    const seqs = order.filter((o) => o.t === 'seq');
    const blocking = order.some((o) => o.t !== 'seq' && !o.soft);
    const merged = seqs.length === 1 && !blocking && !hidden;
    const insets = [(px(cs.paddingLeft) + px(cs.borderLeftWidth)) * L, (px(cs.paddingTop) + px(cs.borderTopWidth)) * L, (px(cs.paddingRight) + px(cs.borderRightWidth)) * L, (px(cs.paddingBottom) + px(cs.borderBottomWidth)) * L];
    const wraps = !/^(nowrap|pre)$/.test(cs.whiteSpace);
    let kids = [];

    // A title candidate whose text is split over stacked blocks becomes one
    // text box, so that it can be the slide's title.
    if (!merged && !hidden && !isRoot && G.cands.has(el)) {
      const flow = tryFlow(el, cs, nctx, box, insets, wraps);
      if (flow) {
        G.hits.set(el, flow);
        own.push(flow);
        return [unit(own.length > 1 ? group(el, own, nctx) : own[0], z)];
      }
    }

    // Inline boxes (code chips, badges drawn behind their text) are pushed by
    // the caller, which knows where the text node goes: they must paint
    // before it.
    const afterText = (res) => {
      const later = [];
      for (const a of res.atomics) later.push(...walk(a, nctx));
      for (const p of res.pboxes) later.push(...pseudoUnits(p.host, p.which, nctx));
      return later;
    };

    for (const item of order) {
      if (item.t === 'el') {
        kids = kids.concat(walk(item.el, nctx));
        continue;
      }
      if (item.t === 'pbox') {
        kids = kids.concat(pseudoUnits(el, item.which, nctx));
        continue;
      }
      // inline sequence
      const res = buildPara(item.nodes, el, cs, nctx, pinfo);
      if (!res) continue;
      const later = afterText(res);
      const behind = res.behind;
      if (!res.para || hidden) for (const n of behind) kids.push(unit(n, [1, 0]));
      if (res.para && !hidden) {
        const para = res.para;
        // an inline-level ::before box (dot, icon) shifts the first line
        const lead = order.find((o) => o.t === 'pbox' && o.which === 'before' && o.inline);
        if (lead && item === seqs[0]) {
          const q = (O.pseudo[el.getAttribute('data-h2p-id')] || {}).before;
          if (q) {
            const pcs = getComputedStyle(el, '::before');
            para.indentPx = (para.indentPx || 0) + Math.hypot(q[2] - q[0], q[3] - q[1]) * G.s + (px(pcs.marginLeft) + px(pcs.marginRight)) * L;
          }
        }
        const single = res.lineCount <= 1 && !para.runs.some((r) => r.break);
        const body = { insets: [0, 0, 0, 0], anchor: 't', wrap: wraps, singleLine: single, paras: [para] };
        // Text faded together with a background under it gets its own
        // opaque node (flattenOpacity).
        const flat = flattenOpacity(el, body.paras, nctx.opacity, mid(res.rect || el.getBoundingClientRect()));
        const fade = (n) => { if (flat) { n.opacity = 1; flatNodes.add(n); } return n; };
        let node;
        if (merged) {
          body.insets = insets.slice();
          if (tag === 'li') {
            const b = bulletFor(el, cs);
            if (b && b.kind !== 'none' && !shape && !box.rot && el.parentElement) {
              // marker sits outside the li box: widen the frame to hold it
              const gutter = Math.max(0, Math.min(box.x - X(el.parentElement.getBoundingClientRect().left), 4 * px(cs.fontSize) * L));
              if (gutter > 2) {
                box.x -= gutter;
                box.w += gutter;
                para.bullet = b;
                para.marginLeftPx = gutter;
                para.indentPx = -Math.min(gutter, markerIndent(el, cs, b, L) || px(cs.fontSize) * L * 1.5);
              }
            } else if (b) para.bullet = { kind: 'none' };
          }
          if (shape && !behind.length && !flat) {
            node = shape;
            node.text = body;
          } else {
            // With inline boxes the text cannot share the element's shape:
            // the order must be decoration, inline boxes, text.
            own.push(...behind);
            node = fade(baseNode(el, 'text', box, nctx, '-t'));
            node.text = body;
            own.push(node);
          }
          if (G.cands.has(el) && !G.hits.has(el)) G.hits.set(el, node);
          if (flexy && res.rect && !box.rot) adjustFlexText(node, body, res.rect, single);
          else if (flexy) {
            // rotated: line boxes are not axis-aligned, go by the CSS intent
            const col = /column/.test(cs.flexDirection) && cs.display.includes('flex');
            const main = /center/.test(cs.justifyContent), cross = /center/.test(cs.alignItems);
            if (col ? main : cross) body.anchor = 'ctr';
            if (col ? cross : main) para.align = 'ctr';
          }
        } else if (res.rect && !box.rot) {
          // anonymous block: frame from the line boxes
          const nb = flexy || item.anon
            ? rectBox(res.rect)
            : { x: box.x + insets[0], y: Y(res.rect.top), w: Math.max(1, box.w - insets[0] - insets[2]), h: res.rect.height * G.s };
          node = fade(baseNode(el, 'text', nb, nctx, '-t' + seqs.indexOf(item)));
          node.text = body;
          for (const n of behind) kids.push(unit(n, [1, 0]));
          kids.push(unit(node, [1, 0]));
        } else {
          node = fade(baseNode(el, 'text', box, nctx, '-t' + seqs.indexOf(item)));
          body.insets = insets.slice();
          node.text = body;
          for (const n of behind) kids.push(unit(n, [1, 0]));
          kids.push(unit(node, [1, 0]));
        }
      }
      kids = kids.concat(later);
    }

    kids = sortUnits(kids);
    if (!isRoot && +cs.opacity < 1 && kids.length + own.length > 1) {
      // Text already flattened to its final colours does not take part.
      const boxes = kids.map((k) => k.node).concat(own).filter((n) => !flatNodes.has(n)).map((n) => n.box);
      let overlap = false;
      for (let i = 0; i < boxes.length && !overlap; i++) {
        for (let j = i + 1; j < boxes.length; j++) {
          const a = boxes[i], b = boxes[j];
          if (a.x < b.x + b.w - 0.5 && b.x < a.x + a.w - 0.5 && a.y < b.y + b.h - 0.5 && b.y < a.y + a.h - 0.5) { overlap = true; break; }
        }
      }
      if (overlap) warn('W_GROUP_OPACITY', el, 'opacity is applied to each overlapping descendant separately');
    }
    if (isRoot) return own.map((n) => unit(n, [1, 0])).concat(kids);
    if (!own.length) {
      if (z[0] !== 1) for (const k of kids) k.z = z;
      return kids;
    }
    if (!kids.length) return own.length === 1 ? [unit(own[0], z)] : [unit(group(el, own, nctx), z)];
    return [unit(group(el, own.concat(kids.map((k) => k.node)), nctx), z)];
  }

  function group(el, children, ctx) {
    const g = baseNode(el, 'group', union(children.map((c) => c.box)), ctx, '-g');
    g.rotate = 0;
    g.opacity = 1;
    g.children = children;
    return g;
  }

  // ---------------------------------------------------------------- slides

  // Only count runs that made it into the slide. A trial layout (e.g. a
  // list) may be discarded, and a rasterized subtree has no native runs.
  function markFields(root, nodes) {
    const marked = Array.from(root.querySelectorAll('[data-pptx-field]'));
    if (root.hasAttribute('data-pptx-field')) marked.unshift(root);
    if (!marked.length) return;
    const runs = new Map();
    function collect(body) {
      if (!body) return;
      for (const p of body.paras) for (const r of p.runs) {
        const el = fieldHosts.get(r);
        if (el) runs.set(el, runs.has(el) ? null : r);
      }
    }
    function visit(n) {
      collect(n.text);
      if (n.table) for (const row of n.table.rows) for (const cell of row.cells) collect(cell.text);
      if (n.children) n.children.forEach(visit);
    }
    nodes.forEach(visit);
    for (const el of marked) {
      if (el.closest('[data-h2p-skip]')) continue;
      const r = runs.get(el);
      if (el.getAttribute('data-pptx-field') !== 'slidenum') {
        warn('W_FIELD', el, 'data-pptx-field only supports "slidenum"');
      } else if (el.childElementCount || !r || !r.text.trim()) {
        warn('W_FIELD', el, 'data-pptx-field needs one native text run and no child elements');
      } else r.field = 'slidenum';
    }
  }

  // titleCandidates lists, in order of preference, the elements whose text
  // may become the slide's title placeholder: those marked data-pptx-title,
  // then the visible h1s, then the visible h2s. The first one that becomes
  // one native text box wins (pickTitle). data-pptx-title="none" on the
  // slide root turns the title off; on a heading it leaves that heading out.
  function titleCandidates(root) {
    const off = (el) => el.getAttribute('data-pptx-title') === 'none';
    const usable = (el) => !off(el) && !el.closest('[data-h2p-skip]') && !!el.textContent.trim() &&
      el.checkVisibility({ visibilityProperty: true, opacityProperty: true });
    if (off(root)) return [];
    const out = [], seen = new Set();
    const add = (el, marked) => {
      if (!seen.has(el) && usable(el)) { seen.add(el); out.push({ el, marked }); }
    };
    for (const el of root.querySelectorAll('[data-pptx-title]')) add(el, true);
    for (const tag of ['h1', 'h2']) for (const el of root.querySelectorAll(tag)) add(el, false);
    return out;
  }

  // pickTitle gives the title role to the text box of the first candidate
  // that walk() turned into one (G.hits), and warns when a marked element or
  // every heading could not be used.
  function pickTitle(cands) {
    const pick = cands.find((c) => G.hits.has(c.el));
    if (pick) G.hits.get(pick.el).role = 'title';
    const why = 'is not one native text box (rasterized, in a table, or split into parts that cannot be joined)';
    const marked = cands.find((c) => c.marked);
    if (marked && !(pick && pick.marked)) {
      warn('W_TITLE', marked.el, `the element marked data-pptx-title ${why}, so ` +
        (pick ? `the title is taken from ${H.cssPath(pick.el)} instead` : 'the slide has no title placeholder'));
    } else if (!pick && cands.length) {
      warn('W_TITLE', cands[0].el, `the slide's heading ${why}, so the slide has no title placeholder`);
    }
  }

  function extractSlide(root, i) {
    const page = H.state.mode === 'page';
    const W = O.width, Hh = O.height;
    G = { i, ox: 0, oy: 0, s: 1, dx: 0, dy: 0, W, H: Hh, skipFill: null, clip: { left: 0, top: 0, right: W, bottom: Hh } };
    const slide = { nodes: [], notes: H.state.notes[i] || '' };
    if (!page) {
      const rr = root.getBoundingClientRect();
      G.ox = rr.left;
      G.oy = rr.top;
      G.clip = { left: rr.left, top: rr.top, right: rr.right, bottom: rr.bottom };
      if (Math.abs(rr.width - W) > 1 || Math.abs(rr.height - Hh) > 1) {
        const scale = O.sizeMismatch !== 'crop' && rr.width > 0 && rr.height > 0;
        warn('W_SLIDE_SIZE_MISMATCH', root, `slide element is ${Math.round(rr.width)}x${Math.round(rr.height)} px, expected ${W}x${Hh}; content was ${scale ? 'scaled to fit' : 'cropped'}`);
        if (scale) {
          G.s = Math.min(W / rr.width, Hh / rr.height);
          G.dx = (W - rr.width * G.s) / 2;
          G.dy = (Hh - rr.height * G.s) / 2;
        } else {
          G.clip.right = Math.min(rr.right, rr.left + W);
          G.clip.bottom = Math.min(rr.top + Hh, rr.bottom);
        }
      }
    }
    // Slide background: the root's own fill (page mode: html, else body).
    let bgEl = root;
    const full = { x: 0, y: 0, w: W, h: Hh };
    let d = decoration(root, getComputedStyle(root), full, G.s);
    if (page && !d.fill && !d.raster && document.body) {
      const bd = decoration(document.body, getComputedStyle(document.body), full, G.s);
      if (bd.fill || bd.raster) {
        d = bd;
        bgEl = document.body;
        G.skipFill = document.body;
      }
    }
    const ctx = { opacity: 1, ang: 0, ts: 1, clip: null };
    if (d.raster) {
      const rect = page ? { left: 0, top: 0, right: W, bottom: Hh } : root.getBoundingClientRect();
      const n = rasterNode(bgEl, 'deco', d.raster, 'W_RASTER_DECORATION', ctx, rect, 0, '-bg');
      if (n) { n.name = 'background'; slide.nodes.push(n); }
    } else if (d.fill) {
      slide.background = d.fill;
      if (d.fill.kind === 'image') {
        const reg = registerRaster(bgEl, 'deco', page ? { left: 0, top: 0, right: W, bottom: Hh } : root.getBoundingClientRect(), 0);
        if (reg) d.fill.image.fallback = '@el:' + reg.key;
      }
    }
    const cands = titleCandidates(root);
    G.cands = new Set(cands.map((c) => c.el));
    G.hits = new Map();
    for (const u of walk(root, ctx, true)) slide.nodes.push(u.node);
    pickTitle(cands);
    markFields(root, slide.nodes);
    return slide;
  }

  H.extract = async function (o) {
    O = o;
    O.pseudo = O.pseudo || {};
    OUT = { mode: H.state.mode, slides: [], warnings: H.state.warnings.slice(), rasters: {}, svgs: {}, probes: [] };
    warned.clear();
    await preloadBackgrounds(H.state.roots);
    H.state.roots.forEach((root, i) => {
      OUT.slides.push(extractSlide(root, i));
    });
    return JSON.stringify(OUT, (k, v) => (typeof v === 'number' ? Math.round(v * 1000) / 1000 : v));
  };
})();
