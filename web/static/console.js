(function () {
  'use strict';
  const $ = (id) => document.getElementById(id);
  let serverOffset = 0; // server now - local now, seconds
  let links = [];

  async function api(path, opts) {
    const r = await fetch(path, Object.assign({ headers: { 'Content-Type': 'application/json' } }, opts || {}));
    if (r.status === 401) { location.href = '/login'; throw new Error('signed out'); }
    const j = await r.json().catch(() => ({}));
    if (!r.ok) throw new Error(j.error || ('HTTP ' + r.status));
    return j;
  }

  function esc(s) { return String(s == null ? '' : s).replace(/[&<>"']/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c])); }
  function fmtTime(iso) { const d = new Date(iso); return d.toLocaleString(undefined, { dateStyle: 'short', timeStyle: 'short' }); }
  function fmtDur(sec) {
    if (sec < 0) sec = 0;
    const h = Math.floor(sec / 3600), m = Math.floor((sec % 3600) / 60), s = sec % 60;
    return (h ? h + 'h ' : '') + String(m).padStart(2, '0') + 'm ' + String(s).padStart(2, '0') + 's';
  }
  function nowSec() { return Math.floor(Date.now() / 1000) + serverOffset; }
  const labels = {
    new: 'Not downloaded', downloaded: 'Downloaded', agent_connected: 'Waiting for consent',
    active: 'Session active', ended: 'Ended', denied: 'Denied', expired: 'Expired', revoked: 'Revoked'
  };
  const reasons = {
    client_ended: 'client ended', technician_ended: 'you ended', ttl_expired: 'time limit reached',
    agent_disconnected: 'client disconnected', agent_timeout: 'client connection lost', client_denied: 'client clicked Deny',
    consent_timeout: 'no answer in time', invalid_duration: 'invalid duration', link_expired: 'unused', technician_revoked: 'revoked',
    server_restart: 'server restarted', server_shutdown: 'server stopped', too_many_attempts: 'too many attempts', agent_write_failed: 'connection error'
  };

  function render() {
    const tb = $('links').querySelector('tbody');
    tb.innerHTML = '';
    $('empty').hidden = links.length > 0;
    for (const l of links) {
      const tr = document.createElement('tr');
      let session = '';
      if (l.state === 'active' && l.session) {
        const left = Math.floor(new Date(l.session.ends_at).getTime() / 1000) - nowSec();
        session = '<span class="dot' + (l.viewer_connected ? '' : ' off') + '"></span>' +
          '<span class="countdown" data-ends="' + Math.floor(new Date(l.session.ends_at).getTime() / 1000) + '">' + fmtDur(left) + '</span> left' +
          '<div class="small muted">' + esc(l.session.client_host) + (l.session.client_user ? ' · ' + esc(l.session.client_user) : '') + ' · ' + esc(l.session.client_ip) + '</div>';
      } else if (l.session) {
        session = '<span class="small">' + esc(l.session.client_host) + ' · ' + l.session.duration_min + ' min allowed</span>' +
          '<div class="small muted">' + fmtTime(l.session.started_at) + (l.session.ended_at ? ' → ' + fmtTime(l.session.ended_at) : '') + '</div>';
      } else if (l.state === 'agent_connected') {
        session = '<span class="small muted">consent dialog is showing on the client</span>';
      } else if (l.state === 'new' || l.state === 'downloaded') {
        session = '<span class="small muted">' + (l.downloads ? 'downloaded ' + l.downloads + '×, ' : '') + 'expires ' + fmtTime(l.expires_at) + '</span>';
      }
      let status = '<span class="badge ' + esc(l.state) + '">' + esc(labels[l.state] || l.state) + '</span>';
      if (l.end_reason && reasons[l.end_reason]) status += '<div class="small muted">' + esc(reasons[l.end_reason]) + '</div>';
      let actions = '';
      if (l.state === 'active') {
        actions += '<a class="btn sm primary" href="/viewer?id=' + encodeURIComponent(l.id) + '">View</a> ' +
          '<button class="btn sm" data-act="end" data-id="' + esc(l.id) + '">End</button>';
      } else if (l.state === 'new' || l.state === 'downloaded') {
        actions += '<button class="btn sm" data-act="copy" data-url="' + esc(l.url) + '">Copy link</button> ' +
          '<button class="btn sm" data-act="revoke" data-id="' + esc(l.id) + '">Revoke</button>';
      }
      tr.innerHTML = '<td><strong>' + esc(l.client_name) + '</strong>' + (l.note ? '<div class="small muted">' + esc(l.note) + '</div>' : '') +
        (l.code ? '<div class="small muted mono">code ' + esc(l.code) + '</div>' : '') + '</td>' +
        '<td>' + status + '</td><td>' + session + '</td><td class="small">' + fmtTime(l.created_at) + '</td><td class="row">' + actions + '</td>';
      tb.appendChild(tr);
    }
  }

  function tick() {
    document.querySelectorAll('.countdown[data-ends]').forEach(el => {
      el.textContent = fmtDur(parseInt(el.dataset.ends, 10) - nowSec());
    });
  }

  async function refresh() {
    try {
      const j = await api('/api/links');
      serverOffset = j.now - Math.floor(Date.now() / 1000);
      links = j.links;
      render();
      $('refreshed').textContent = 'updated ' + new Date().toLocaleTimeString();
    } catch (e) {
      $('refreshed').textContent = 'refresh failed: ' + e.message;
    }
  }

  async function copyText(t, btn) {
    try { await navigator.clipboard.writeText(t); } catch (e) {
      const i = document.createElement('input'); i.value = t; document.body.appendChild(i); i.select(); document.execCommand('copy'); i.remove();
    }
    if (btn) { const o = btn.textContent; btn.textContent = 'Copied'; setTimeout(() => btn.textContent = o, 1200); }
  }

  $('links').addEventListener('click', async (ev) => {
    const b = ev.target.closest('button[data-act]');
    if (!b) return;
    const act = b.dataset.act;
    try {
      if (act === 'copy') copyText(b.dataset.url, b);
      else if (act === 'revoke') { if (confirm('Revoke this link? The client will no longer be able to use it.')) { await api('/api/links/' + b.dataset.id + '/revoke', { method: 'POST', body: '{}' }); refresh(); } }
      else if (act === 'end') { if (confirm('End this session now?')) { await api('/api/links/' + b.dataset.id + '/end', { method: 'POST', body: '{}' }); refresh(); } }
    } catch (e) { alert(e.message); }
  });

  $('create').addEventListener('submit', async (ev) => {
    ev.preventDefault();
    $('cerr').textContent = '';
    $('cbtn').disabled = true;
    try {
      const l = await api('/api/links', { method: 'POST', body: JSON.stringify({ client_name: $('client').value.trim(), note: $('note').value.trim() }) });
      $('rurl').value = l.url;
      $('rcode').textContent = l.code;
      $('rexp').textContent = fmtTime(l.expires_at);
      $('rpreview').href = l.url;
      $('result').hidden = false;
      $('client').value = ''; $('note').value = '';
      refresh();
    } catch (e) { $('cerr').textContent = e.message; }
    finally { $('cbtn').disabled = false; }
  });
  $('rcopy').addEventListener('click', () => copyText($('rurl').value, $('rcopy')));
  $('logout').addEventListener('click', async () => { try { await api('/api/logout', { method: 'POST', body: '{}' }); } finally { location.href = '/login'; } });

  (async function init() {
    try {
      const b = await api('/api/branding');
      $('product').textContent = b.product; $('company').textContent = b.company; $('ttl').textContent = b.link_ttl_hours;
      document.title = b.product + ' — console';
      const me = await api('/api/me');
      $('who').textContent = me.display_name + ' (' + me.username + ')';
    } catch (e) { /* redirected on 401 */ }
    await refresh();
    setInterval(refresh, 3000);
    setInterval(tick, 1000);
  })();
})();
