(function () {
  'use strict';
  const $ = (id) => document.getElementById(id);
  const canvas = $('screen');
  const ctx = canvas.getContext('2d', { alpha: false });
  const back = document.createElement('canvas');
  const bctx = back.getContext('2d', { alpha: false });
  const id = new URLSearchParams(location.search).get('id');
  if (!id) { location.href = '/console'; return; }

  let ws = null;
  let endsAt = 0;
  let monitors = [];
  let currentMon = 0;
  let cursor = { x: -1, y: -1 };
  let lastFrame = null; // {w,h}
  let ended = false;
  const pressed = new Set();

  function overlay(text) {
    $('overlayText').textContent = text;
    $('overlay').classList.toggle('hidden', !text);
  }
  function status(text, cls) {
    const s = $('status');
    s.textContent = text;
    s.className = 'status' + (cls ? ' ' + cls : '');
  }
  function send(obj) {
    if (ws && ws.readyState === WebSocket.OPEN) ws.send(JSON.stringify(obj));
  }
  function fmtLeft(sec) {
    if (sec < 0) sec = 0;
    const h = Math.floor(sec / 3600), m = Math.floor((sec % 3600) / 60), s = sec % 60;
    return (h ? h + 'h ' : '') + String(m).padStart(2, '0') + 'm ' + String(s).padStart(2, '0') + 's left';
  }
  setInterval(() => {
    if (endsAt) {
      const left = endsAt - Math.floor(Date.now() / 1000);
      $('left').textContent = fmtLeft(left);
      $('left').className = 'status countdown' + (left < 300 ? ' warn' : '');
    }
  }, 1000);

  // ---- frames ----
  const RD = (b, o) => b[o] | (b[o + 1] << 8);
  const RD32 = (b, o) => (b[o] | (b[o + 1] << 8) | (b[o + 2] << 16) | (b[o + 3] << 24)) >>> 0;

  const cursorImg = new Path2D('M0 0 L0 16 L4 12 L7 19 L10 18 L7 11 L12 11 Z');
  function drawCursor() {
    if (cursor.x < 0) return;
    ctx.save();
    ctx.translate(cursor.x, cursor.y);
    ctx.fillStyle = '#000'; ctx.strokeStyle = '#fff'; ctx.lineWidth = 1.5;
    ctx.fill(cursorImg); ctx.stroke(cursorImg);
    ctx.restore();
  }

  let frameQueue = Promise.resolve();
  function handleFrame(buf) {
    const b = new Uint8Array(buf);
    if (b.length < 21 || b[0] !== 0xF1) return;
    const mon = b[1], frameId = RD32(b, 2), w = RD(b, 6), h = RD(b, 8);
    const cx = RD32(b, 10) | 0, cy = RD32(b, 14) | 0;
    const key = b[18] === 1, n = RD(b, 19);
    let off = 21;
    const tiles = [];
    for (let i = 0; i < n; i++) {
      const x = RD(b, off), y = RD(b, off + 2), tw = RD(b, off + 4), th = RD(b, off + 6), len = RD32(b, off + 8);
      off += 12;
      tiles.push({ x, y, w: tw, h: th, blob: new Blob([b.subarray(off, off + len)], { type: 'image/jpeg' }) });
      off += len;
    }
    frameQueue = frameQueue.then(async () => {
      if (back.width !== w || back.height !== h) {
        back.width = w; back.height = h; canvas.width = w; canvas.height = h;
      }
      lastFrame = { w, h };
      const bitmaps = await Promise.all(tiles.map(t => createImageBitmap(t.blob).catch(() => null)));
      for (let i = 0; i < tiles.length; i++) {
        if (bitmaps[i]) { bctx.drawImage(bitmaps[i], tiles[i].x, tiles[i].y); bitmaps[i].close(); }
      }
      cursor = { x: cx, y: cy };
      // Visible canvas = backing copy of the remote screen + cursor overlay.
      ctx.drawImage(back, 0, 0);
      drawCursor();
      send({ type: 'ack', frame: frameId });
    }).catch(() => {});
  }

  // ---- input ----
  function norm(ev) {
    const r = canvas.getBoundingClientRect();
    // object-fit: contain -> compute the drawn area inside the element box
    const scale = Math.min(r.width / canvas.width, r.height / canvas.height);
    const dw = canvas.width * scale, dh = canvas.height * scale;
    const ox = r.left + (r.width - dw) / 2, oy = r.top + (r.height - dh) / 2;
    let x = (ev.clientX - ox) / dw, y = (ev.clientY - oy) / dh;
    return { x: Math.min(1, Math.max(0, x)), y: Math.min(1, Math.max(0, y)) };
  }
  let lastMove = 0, pendingMove = null;
  function flushMove() {
    if (pendingMove) { send(pendingMove); pendingMove = null; lastMove = performance.now(); }
  }
  canvas.addEventListener('mousemove', (ev) => {
    const p = norm(ev);
    pendingMove = { type: 'mouse', action: 'move', x: p.x, y: p.y };
    if (performance.now() - lastMove > 16) flushMove(); else setTimeout(flushMove, 16);
  });
  canvas.addEventListener('mousedown', (ev) => {
    canvas.focus(); ev.preventDefault();
    const p = norm(ev); flushMove();
    send({ type: 'mouse', action: 'down', button: ev.button, x: p.x, y: p.y });
  });
  canvas.addEventListener('mouseup', (ev) => {
    ev.preventDefault();
    const p = norm(ev);
    send({ type: 'mouse', action: 'up', button: ev.button, x: p.x, y: p.y });
  });
  canvas.addEventListener('contextmenu', (ev) => ev.preventDefault());
  canvas.addEventListener('wheel', (ev) => {
    ev.preventDefault();
    const p = norm(ev);
    const step = (d) => d === 0 ? 0 : (Math.abs(d) < 50 ? Math.sign(d) : Math.round(d / 100) || Math.sign(d));
    send({ type: 'wheel', x: p.x, y: p.y, dx: step(ev.deltaX), dy: step(ev.deltaY) });
  }, { passive: false });
  canvas.addEventListener('keydown', (ev) => {
    if (ev.repeat && (ev.code.startsWith('Shift') || ev.code.startsWith('Control') || ev.code.startsWith('Alt') || ev.code.startsWith('Meta'))) return;
    ev.preventDefault();
    pressed.add(ev.code);
    send({ type: 'key', action: 'down', code: ev.code, key: ev.key });
  });
  canvas.addEventListener('keyup', (ev) => {
    ev.preventDefault();
    pressed.delete(ev.code);
    send({ type: 'key', action: 'up', code: ev.code, key: ev.key });
  });
  function releaseAll() {
    for (const code of pressed) send({ type: 'key', action: 'up', code, key: '' });
    pressed.clear();
  }
  canvas.addEventListener('blur', releaseAll);
  window.addEventListener('blur', releaseAll);

  // ---- toolbar ----
  $('mon').addEventListener('change', () => { currentMon = parseInt($('mon').value, 10); send({ type: 'monitor', index: currentMon }); canvas.focus(); });
  $('quality').addEventListener('change', () => { send({ type: 'quality', level: $('quality').value }); canvas.focus(); });
  $('refresh').addEventListener('click', () => { send({ type: 'keyframe' }); canvas.focus(); });
  $('fs').addEventListener('click', () => {
    if (document.fullscreenElement) document.exitFullscreen(); else $('stage').requestFullscreen().catch(() => {});
    canvas.focus();
  });
  $('end').addEventListener('click', () => {
    if (confirm('End the support session now? The client program will close.')) send({ type: 'end' });
  });
  function renderMonitors() {
    const sel = $('mon');
    sel.innerHTML = '';
    monitors.forEach((m) => {
      const o = document.createElement('option');
      o.value = m.index;
      o.textContent = (m.index + 1) + ': ' + m.w + '×' + m.h + (m.primary ? ' (primary)' : '');
      if (m.index === currentMon) o.selected = true;
      sel.appendChild(o);
    });
  }

  // ---- connection ----
  function connect() {
    const url = (location.protocol === 'https:' ? 'wss://' : 'ws://') + location.host + '/ws/tech?id=' + encodeURIComponent(id);
    ws = new WebSocket(url);
    ws.binaryType = 'arraybuffer';
    ws.onopen = () => { status('connected'); overlay('Waiting for the first screen update…'); canvas.focus(); };
    ws.onmessage = (ev) => {
      if (ev.data instanceof ArrayBuffer) { if ($('overlay').className.indexOf('hidden') < 0) overlay(''); handleFrame(ev.data); return; }
      let m; try { m = JSON.parse(ev.data); } catch (e) { return; }
      switch (m.type) {
        case 'session':
          endsAt = m.ends_at;
          $('client').textContent = m.client_name;
          $('host').textContent = m.hostname + (m.client_user ? ' · ' + m.client_user : '');
          document.title = 'Viewing ' + m.client_name;
          break;
        case 'monitors':
          monitors = m.list || []; currentMon = m.current || 0; renderMonitors();
          break;
        case 'ended':
          ended = true;
          status('session ended', 'bad');
          overlay('Session ended (' + (m.reason || '').replace(/_/g, ' ') + ').');
          break;
        case 'error':
          ended = true;
          status('error', 'bad');
          overlay(m.message || m.reason || 'error');
          break;
      }
    };
    ws.onclose = (ev) => {
      if (ended) return;
      status('disconnected', 'warn');
      overlay('Connection closed' + (ev.reason ? ': ' + ev.reason : '') + '. Reconnecting…');
      setTimeout(async () => {
        try {
          const r = await fetch('/api/links/' + encodeURIComponent(id));
          const j = await r.json();
          if (r.ok && j.state === 'active') connect();
          else { ended = true; status('session ended', 'bad'); overlay('Session ended.'); }
        } catch (e) { setTimeout(connect, 3000); }
      }, 2000);
    };
    ws.onerror = () => {};
  }

  (async function init() {
    try {
      const r = await fetch('/api/links/' + encodeURIComponent(id));
      if (r.status === 401) { location.href = '/login'; return; }
      const j = await r.json();
      if (!r.ok) { overlay(j.error || 'Link not found'); return; }
      $('client').textContent = j.client_name;
      if (j.state !== 'active') { overlay('This session is not active (' + j.state.replace(/_/g, ' ') + ').'); status('inactive', 'warn'); return; }
      if (j.session) endsAt = Math.floor(new Date(j.session.ends_at).getTime() / 1000);
      connect();
    } catch (e) { overlay('Could not load the session.'); }
  })();
})();
