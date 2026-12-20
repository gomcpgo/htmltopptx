// SPDX-License-Identifier: Apache-2.0
//
// normalize.js prepares the live page for extraction. It never changes the
// DOM tree (so structural selectors such as :first-child keep matching); it
// only adds attributes and one stylesheet.
//
//  - freezes motion and jumps animations to their end state
//  - finds the slide roots and resolves the input mode
//  - shows slides the page hides (one-page slide apps)
//  - records speaker notes and hides them
//  - discovers ::before / ::after pseudo-elements that produce output
(() => {
  'use strict';
  const H = (window.__h2p = window.__h2p || {});
  const HTML_NS = 'http://www.w3.org/1999/xhtml';

  const SHOT = 'html[data-h2p-shot]';
  const UNDER = 'html[data-h2p-under]';
  const CSS_TEXT = [
    '*,*::before,*::after{animation-play-state:paused!important;animation-delay:-1ms!important;transition:none!important;caret-color:transparent!important}',
    // Hit-testing (H.stackAt) must see every painted element.
    '*{pointer-events:auto!important}',
    '[data-h2p-skip]{display:none!important}',
    '[data-h2p-probe]{position:absolute!important;left:-99999px!important;top:0!important;visibility:hidden!important;white-space:nowrap!important}',
    // Screenshot isolation: hide everything, then show only the target.
    `${SHOT}:not([data-h2p-show]),${SHOT} body:not([data-h2p-show]){background:transparent!important}`,
    `${SHOT} *,${SHOT} *::before,${SHOT} *::after{visibility:hidden!important}`,
    `${SHOT} [data-h2p-show="tree"],${SHOT} [data-h2p-show="tree"] *,${SHOT} [data-h2p-show="tree"]::before,${SHOT} [data-h2p-show="tree"]::after,${SHOT} [data-h2p-show="tree"] *::before,${SHOT} [data-h2p-show="tree"] *::after{visibility:visible!important}`,
    `${SHOT} [data-h2p-show="deco"]{visibility:visible!important;color:transparent!important;-webkit-text-fill-color:transparent!important;text-shadow:none!important}`,
    `${SHOT} [data-h2p-show="before"]::before,${SHOT} [data-h2p-show="after"]::after{visibility:visible!important}`,
    // Capture with what is behind (blend modes, backdrop filters): only what
    // paints later than the element is hidden.
    `${UNDER} [data-h2p-front],${UNDER} [data-h2p-front]::before,${UNDER} [data-h2p-front]::after,${UNDER} [data-h2p-noafter]::after,${UNDER} [data-h2p-bare]::before,${UNDER} [data-h2p-bare]::after{visibility:hidden!important}`,
    `${UNDER} [data-h2p-bare]{color:transparent!important;-webkit-text-fill-color:transparent!important;text-shadow:none!important}`,
  ].join('\n');

  let idSeq = 0;
  H.idOf = (el) => {
    let id = el.getAttribute('data-h2p-id');
    if (!id) {
      id = 'e' + ++idSeq;
      el.setAttribute('data-h2p-id', id);
    }
    return id;
  };

  const STR = /^"((?:[^"\\]|\\[\s\S])*)"\s*/;
  const unescapeStr = (s) => s.replace(/\\([0-9a-fA-F]{1,6})\s?|\\([\s\S])/g, (_, hex, ch) =>
    hex ? String.fromCodePoint(parseInt(hex, 16)) : ch
  );

  // parseContent turns a computed `content` value into text. Counters and
  // quotes are passed to gen, which returns their text or null. The result
  // is null when a part cannot be expressed as text (url(), or a counter or
  // quote without gen).
  function parseContent(c, gen) {
    let out = '';
    let rest = c.trim();
    while (rest && !rest.startsWith('/')) { // after "/" comes alt text
      let m = STR.exec(rest);
      if (m) {
        out += unescapeStr(m[1]);
        rest = rest.slice(m[0].length);
        continue;
      }
      m = /^(counters?\((?:[^()"]|"(?:[^"\\]|\\[\s\S])*")*\)|(?:no-)?(?:open|close)-quote)\s*/.exec(rest);
      const t = m && gen ? gen(m[1]) : null;
      if (t === null) return null;
      out += t;
      rest = rest.slice(m[0].length);
    }
    return out;
  }

  // H.counterText formats a counter value in a list-style-type. Types it
  // does not know, and values those types cannot show, come out as decimal.
  H.counterText = function (n, type) {
    if (!(n > 0)) return String(n);
    if (/alpha|latin/.test(type)) {
      let s = '';
      for (let k = n; k > 0; k = Math.floor((k - 1) / 26)) s = String.fromCharCode(97 + ((k - 1) % 26)) + s;
      return /upper/.test(type) ? s.toUpperCase() : s;
    }
    if (/roman/.test(type) && n < 4000) {
      const R = [[1000, 'm'], [900, 'cm'], [500, 'd'], [400, 'cd'], [100, 'c'], [90, 'xc'], [50, 'l'], [40, 'xl'], [10, 'x'], [9, 'ix'], [5, 'v'], [4, 'iv'], [1, 'i']];
      let s = '';
      for (const [v, r] of R) while (n >= v) { s += r; n -= v; }
      return /upper/.test(type) ? s.toUpperCase() : s;
    }
    if (type === 'decimal-leading-zero' && n < 10) return '0' + n;
    return String(n);
  };

  // generatedContent resolves the ::before/::after content that uses
  // counter(), counters() or quotes. Both depend on everything earlier in
  // the page, so one walk in document order covers the whole page and
  // returns element -> {before, after} (text, or null if not resolved).
  //  - Counters (CSS Lists 3): an element applies counter-reset, then
  //    counter-increment, then counter-set; ::before and ::after are its
  //    first and last child. A counter is seen by the element that creates
  //    it, its descendants and its following siblings, and a sibling that
  //    creates one with the same name replaces it. Incrementing a counter
  //    that is not in scope creates it. list-item (the counter of list
  //    markers) and reversed() counters are not followed.
  //  - Quotes: open-quote inserts the open string of the nesting level and
  //    goes one level in, close-quote goes out and inserts the close string.
  //    quotes: auto is resolved for English only.
  const STYLES = /^(decimal|decimal-leading-zero|(lower|upper)-(alpha|latin|roman)|none)$/;
  function generatedContent() {
    const out = new Map();
    const counters = new Map(); // name -> stack of {v, scope}
    let depth = 0;
    const own = (scope, name) => {
      const st = counters.get(name) || counters.set(name, []).get(name);
      const top = st[st.length - 1];
      if (top && top.scope === scope) return top; // replaces a sibling's counter
      const c = { v: 0, scope };
      st.push(c);
      scope.add(name);
      return c;
    };
    const apply = (cs, scope) => {
      const each = (val, dflt, fn) => {
        if (!val || val === 'none') return;
        for (const m of val.matchAll(/(reversed\()?(-?[_a-zA-Z][\w-]*)\)?(?:\s+(-?\d+))?/g)) {
          if (m[2] !== 'list-item') fn(m[2], m[3] === undefined ? dflt : +m[3], !!m[1]);
        }
      };
      each(cs.counterReset, 0, (name, v, rev) => { own(scope, name).v = rev ? NaN : v; });
      each(cs.counterIncrement, 1, (name, v) => {
        const st = counters.get(name);
        (st && st.length ? st[st.length - 1] : own(scope, name)).v += v;
      });
      each(cs.counterSet, 0, (name, v) => {
        const st = counters.get(name);
        (st && st.length ? st[st.length - 1] : own(scope, name)).v = v;
      });
    };
    const quotes = (el, cs) => {
      if (cs.quotes === 'none') return [];
      if (cs.quotes !== 'auto') {
        const q = [];
        let rest = cs.quotes.trim();
        for (let m; (m = STR.exec(rest)); rest = rest.slice(m[0].length)) q.push(unescapeStr(m[1]));
        return q;
      }
      const lang = ((el.closest('[lang]') || {}).lang || '').toLowerCase();
      return lang === '' || lang === 'en' || lang.startsWith('en-') ? ['\u201C', '\u201D', '\u2018', '\u2019'] : null;
    };
    const gen = (el, cs) => (tok) => {
      if (tok.endsWith('-quote')) {
        const open = tok.includes('open');
        if (!open) {
          if (depth === 0) return '';
          depth--;
        }
        const q = quotes(el, cs);
        const i = Math.min(depth, q ? q.length / 2 - 1 : 0);
        if (open) depth++;
        if (tok.startsWith('no-')) return '';
        if (q === null) return null;
        return i < 0 ? '' : q[2 * i + (open ? 0 : 1)] || '';
      }
      const m = /^(counters?)\(\s*([\w-]+)\s*(?:,\s*("(?:[^"\\]|\\[\s\S])*")\s*)?(?:,\s*([\w-]+)\s*)?\)$/.exec(tok);
      if (!m || m[2] === 'list-item' || (m[1] === 'counter') === !!m[3]) return null;
      const style = m[4] || 'decimal';
      if (!STYLES.test(style)) return null;
      const st = counters.get(m[2]) || [];
      const vals = m[1] === 'counter' ? [st.length ? st[st.length - 1].v : 0] : st.length ? st.map((c) => c.v) : [0];
      if (vals.some(isNaN)) return null;
      if (style === 'none') return '';
      return vals.map((v) => H.counterText(v, style)).join(m[3] ? unescapeStr(m[3].slice(1, -1)) : '');
    };
    const pseudo = (el, which, scope) => {
      const pcs = getComputedStyle(el, '::' + which);
      const c = pcs.content;
      if (!c || c === 'none' || c === 'normal' || pcs.display === 'none') return;
      apply(pcs, scope);
      const g = out.get(el) || out.set(el, {}).get(el);
      g[which] = parseContent(c, gen(el, pcs));
    };
    const visit = (el, scope) => {
      const cs = getComputedStyle(el);
      if (cs.display === 'none') return;
      apply(cs, scope);
      const inner = new Set();
      if (el.namespaceURI === HTML_NS) pseudo(el, 'before', inner);
      for (let ch = el.firstElementChild; ch; ch = ch.nextElementSibling) visit(ch, inner);
      if (el.namespaceURI === HTML_NS) pseudo(el, 'after', inner);
      for (const name of inner) counters.get(name).pop();
    };
    visit(document.documentElement, new Set());
    return out;
  }

  // notesText reads speaker notes the same way whether the author hid them
  // or not (innerText would collapse line breaks only in a rendered element).
  // Line breaks in the source, <br> and block boundaries become line breaks.
  // Other white space collapses to one space and each line is trimmed, except
  // inside white-space: pre / pre-wrap / break-spaces. Elements that are
  // display: none inside the notes (script, style, hidden parts) are skipped.
  const KEEP = '\uE000'; // a preserved space, until the lines are trimmed
  const EDGE = '\u0001'; // a block boundary: one line break, absorbing the white space around it
  function notesText(root) {
    let out = '';
    const walk = (el) => {
      for (let n = el.firstChild; n; n = n.nextSibling) {
        if (n.nodeType === 3) {
          const ws = getComputedStyle(el).whiteSpace;
          let t = n.nodeValue.replace(/\r\n?/g, '\n');
          if (/^(pre|pre-wrap|break-spaces)$/.test(ws)) t = t.replace(/[ \t]/g, KEEP);
          else t = t.replace(/[ \t\f]+/g, ' ');
          out += t;
          continue;
        }
        if (n.nodeType !== 1) continue;
        if (n.localName === 'br') { out += '\n'; continue; }
        const d = getComputedStyle(n).display;
        if (d === 'none') continue;
        const block = !d.startsWith('inline') && d !== 'contents';
        if (block) out += EDGE;
        walk(n);
        if (block) out += EDGE;
      }
    };
    walk(root);
    return out
      .replace(/[ \n]*\u0001[\u0001 \n]*/g, '\n')
      .split('\n')
      .map((l) => l.trim().replaceAll(KEEP, ' '))
      .join('\n')
      .replace(/\n{3,}/g, '\n\n')
      .trim();
  }

  function hasDeco(cs) {
    if (cs.backgroundImage !== 'none') return true;
    if (!/rgba\(\s*\d+,\s*\d+,\s*\d+,\s*0\)|^transparent$/.test(cs.backgroundColor)) return true;
    if (cs.boxShadow !== 'none') return true;
    for (const s of ['Top', 'Right', 'Bottom', 'Left']) {
      if (parseFloat(cs['border' + s + 'Width']) > 0 && cs['border' + s + 'Style'] !== 'none' && cs['border' + s + 'Style'] !== 'hidden') return true;
    }
    return false;
  }

  H.normalize = function (o) {
    if (!document.getElementById('h2p-style')) {
      const st = document.createElement('style');
      st.id = 'h2p-style';
      st.textContent = CSS_TEXT;
      (document.head || document.documentElement).appendChild(st);
    }
    // Show the end state of entrance animations rather than their first frame.
    try {
      for (const a of document.getAnimations()) {
        try {
          a.finish();
        } catch (e) {
          try { a.pause(); } catch (e2) { /* ignore */ }
        }
      }
    } catch (e) { /* ignore */ }

    const warnings = [];
    let roots = [];
    let mode = o.mode;
    if (mode !== 'page') {
      let all = [];
      try {
        all = Array.from(document.querySelectorAll(o.selector));
      } catch (e) {
        return JSON.stringify({ error: 'invalid slide selector: ' + o.selector });
      }
      all = all.filter((r) => !all.some((p) => p !== r && p.contains(r)));
      // One-page slide apps show one slide and hide the rest. Hidden slides
      // are shown for the whole conversion, laid out with the display value
      // of a visible slide, unless o.skipHidden is set.
      const hiddenBy = (r) => {
        const cs = getComputedStyle(r);
        if (cs.display === 'none') return 'display:none';
        if (cs.visibility !== 'visible') return 'visibility:' + cs.visibility;
        if (parseFloat(cs.opacity) === 0) return 'opacity:0';
        return '';
      };
      const why = all.map(hiddenBy);
      const shown = all.find((r, i) => !why[i]);
      if (!o.skipHidden && why.some(Boolean)) {
        const display = shown ? getComputedStyle(shown).display : 'block';
        document.getElementById('h2p-style').textContent += `\n[data-h2p-reveal]{display:${display}!important;visibility:visible!important;opacity:1!important}`;
        all.forEach((r, i) => why[i] && r.setAttribute('data-h2p-reveal', ''));
        roots = all;
      } else {
        all.forEach((r, i) => {
          if (why[i]) {
            warnings.push({ code: 'W_SLIDE_HIDDEN', slide: 0, element: H.cssPath ? H.cssPath(r) : '', message: `slide element has ${why[i]} and was skipped` });
          } else {
            roots.push(r);
          }
        });
      }
    }
    if (mode === 'selector' && roots.length === 0) {
      return JSON.stringify({ error: 'slide selector ' + JSON.stringify(o.selector) + ' matched no visible elements' });
    }
    if (roots.length === 0) {
      mode = 'page';
      roots = [document.documentElement];
    } else {
      mode = 'selector';
    }

    // Speaker notes.
    const notes = [];
    for (const root of roots) {
      let text = '';
      if (o.notes) {
        let els = [];
        try {
          els = Array.from((mode === 'page' ? document : root).querySelectorAll(o.notes));
        } catch (e) { /* invalid selector: no notes */ }
        text = els.map(notesText).filter(Boolean).join('\n');
        els.forEach((e) => e.setAttribute('data-h2p-skip', ''));
      }
      notes.push(text);
    }

    // Pseudo-elements.
    const pseudo = new Map(); // element -> {before, after}
    let generated = null;
    const geomHosts = [];
    for (const root of roots) {
      const els = [root, ...root.querySelectorAll('*')];
      for (const el of els) {
        if (el.namespaceURI !== HTML_NS) continue;
        let info = null;
        let needGeom = false;
        for (const which of ['before', 'after']) {
          const pcs = getComputedStyle(el, '::' + which);
          const c = pcs.content;
          if (!c || c === 'none' || c === 'normal' || pcs.display === 'none') continue;
          let text = parseContent(c);
          if (text === null && /counters?\(|-quote/.test(c)) {
            generated = generated || generatedContent();
            const g = generated.get(el);
            text = g && g[which] !== undefined ? g[which] : null;
          }
          if (text === null) {
            warnings.push({ code: 'W_PSEUDO_CONTENT', slide: 0, element: H.cssPath ? H.cssPath(el) : el.localName, message: `::${which} content ${c} cannot be converted and was dropped` });
            continue;
          }
          const deco = hasDeco(pcs);
          if (text === '' && !deco) continue;
          const positioned = pcs.position === 'absolute' || pcs.position === 'fixed';
          const inlineText = pcs.display === 'inline' && !deco && !positioned && pcs.float === 'none';
          info = info || {};
          info[which] = { text, inlineText };
          if (!inlineText) needGeom = true;
        }
        if (info) {
          pseudo.set(el, info);
          el.setAttribute('data-h2p-ps', '');
          if (needGeom) geomHosts.push(H.idOf(el));
        }
      }
    }

    // Lazy images below the fold would never load.
    for (const img of document.images) {
      if (img.loading === 'lazy') img.loading = 'eager';
    }

    H.state = { mode, roots, notes, pseudo, warnings };
    return JSON.stringify({ mode, slides: roots.length, geomHosts });
  };

  // H.ready resolves when fonts and images have finished loading.
  H.ready = async function () {
    for (const img of document.images) {
      if (img.loading === 'lazy') img.loading = 'eager';
    }
    try {
      await document.fonts.ready;
    } catch (e) { /* ignore */ }
    await Promise.all(
      Array.from(document.images).map((img) => {
        if (img.complete) return img.naturalWidth ? img.decode().catch(() => {}) : null;
        return new Promise((res) => {
          img.addEventListener('load', () => img.decode().catch(() => {}).then(res), { once: true });
          img.addEventListener('error', res, { once: true });
        });
      })
    );
    try {
      await document.fonts.ready;
    } catch (e) { /* ignore */ }
    return true;
  };

  // H.stackAt lists the elements painted at viewport point (x, y), topmost
  // first (document.elementsFromPoint). A point out of view (a later slide)
  // is scrolled into view for the call, and the page is scrolled back.
  // Empty when the page cannot scroll there.
  H.stackAt = function (x, y) {
    const sx = scrollX, sy = scrollY;
    let dx = 0, dy = 0;
    if (x < 0 || y < 0 || x >= innerWidth || y >= innerHeight) {
      window.scrollTo({ left: sx + x - innerWidth / 2, top: sy + y - innerHeight / 2, behavior: 'instant' });
      dx = scrollX - sx;
      dy = scrollY - sy;
    }
    const out = document.elementsFromPoint(x - dx, y - dy);
    if (dx || dy) window.scrollTo({ left: sx, top: sy, behavior: 'instant' });
    return out;
  };

  // Screenshot isolation (see CSS_TEXT). tree, deco, before and after show
  // the element (or one of its pseudo-elements) alone. under, under-before
  // and under-after show it with everything behind it: the elements that
  // paint above it are hidden. Those are the ones that come later in
  // document order (for ::before also the host's own content and its
  // ::after), and earlier ones stacked above it (z-index), found by
  // hit-testing. under-deco is the element's decoration with what is behind
  // it: its content is hidden too. Other slides are hidden too.
  H.show = function (id, mode) {
    const el = document.querySelector('[data-h2p-id="' + id + '"]');
    if (!el) return false;
    if (mode.startsWith('under')) {
      const before = mode === 'under-before', deco = mode === 'under-deco';
      const above = [];
      const root = H.state.roots.find((r) => r.contains(el));
      if (root) {
        const er = el.getBoundingClientRect();
        for (const n of root.querySelectorAll('*')) {
          if (!(el.compareDocumentPosition(n) & Node.DOCUMENT_POSITION_PRECEDING) || n.contains(el)) continue;
          const r = n.getBoundingClientRect();
          const x0 = Math.max(r.left, er.left), x1 = Math.min(r.right, er.right);
          const y0 = Math.max(r.top, er.top), y1 = Math.min(r.bottom, er.bottom);
          if (x1 - x0 < 0.5 || y1 - y0 < 0.5) continue;
          const s = H.stackAt((x0 + x1) / 2, (y0 + y1) / 2);
          const i = s.indexOf(n);
          if (i >= 0 && s.indexOf(el) > i) above.push(n);
        }
      }
      document.documentElement.setAttribute('data-h2p-under', '');
      if (before) el.setAttribute('data-h2p-noafter', '');
      if (deco) el.setAttribute('data-h2p-bare', '');
      for (const n of document.body ? document.body.querySelectorAll('*') : []) {
        if (!(el.compareDocumentPosition(n) & Node.DOCUMENT_POSITION_FOLLOWING)) continue;
        if (before || deco || !el.contains(n)) n.setAttribute('data-h2p-front', '');
      }
      for (const n of above) {
        n.setAttribute('data-h2p-front', '');
        for (const k of n.querySelectorAll('*')) k.setAttribute('data-h2p-front', '');
      }
      // Other slides are never behind the element, even when stacked under
      // its slide (one-page apps place every slide at the same spot).
      for (const r of H.state.roots) {
        if (r.contains(el)) continue;
        r.setAttribute('data-h2p-front', '');
        for (const n of r.querySelectorAll('*')) n.setAttribute('data-h2p-front', '');
      }
      return true;
    }
    document.documentElement.setAttribute('data-h2p-shot', '');
    el.setAttribute('data-h2p-show', mode);
    return true;
  };
  // H.wake scrolls an element that holds a nested document (iframe, object,
  // embed) into the viewport. Chrome does not paint a nested document that
  // is out of view (other slides, below the first viewport), and
  // captureBeyondViewport does not change that: the picture would be empty.
  // The caller waits for a paint (page timers may be off with JavaScript
  // disabled). H.unshow scrolls back. Returns false when nothing moved.
  H.wake = function (id) {
    const el = document.querySelector('[data-h2p-id="' + id + '"]');
    const FRAMES = 'iframe, object, embed';
    if (!el || (!el.matches(FRAMES) && !el.querySelector(FRAMES))) return false;
    const r = el.getBoundingClientRect();
    if (r.top >= 0 && r.left >= 0 && r.bottom <= innerHeight && r.right <= innerWidth) return false;
    if (!H.scrolled) H.scrolled = [scrollX, scrollY];
    window.scrollTo(scrollX + r.left, scrollY + r.top);
    return true;
  };
  H.unshow = function () {
    if (H.scrolled) {
      window.scrollTo(H.scrolled[0], H.scrolled[1]);
      H.scrolled = null;
    }
    document.documentElement.removeAttribute('data-h2p-shot');
    for (const el of document.querySelectorAll('[data-h2p-show]')) el.removeAttribute('data-h2p-show');
    document.documentElement.removeAttribute('data-h2p-under');
    for (const a of ['data-h2p-front', 'data-h2p-noafter', 'data-h2p-bare']) {
      for (const el of document.querySelectorAll('[' + a + ']')) el.removeAttribute(a);
    }
    return true;
  };
})();
