(async function () {
  try {
    const b = await (await fetch('/api/branding')).json();
    document.getElementById('product').textContent = b.product;
    document.getElementById('company').textContent = b.company;
    document.title = b.product + ' — sign in';
  } catch (e) { /* branding is cosmetic */ }

  const f = document.getElementById('f');
  const err = document.getElementById('err');
  const go = document.getElementById('go');
  f.addEventListener('submit', async (ev) => {
    ev.preventDefault();
    err.textContent = '';
    go.disabled = true;
    try {
      const r = await fetch('/api/login', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ username: f.username.value.trim(), password: f.password.value })
      });
      const j = await r.json().catch(() => ({}));
      if (!r.ok) { err.textContent = j.error || ('Sign-in failed (' + r.status + ')'); return; }
      location.href = '/console';
    } catch (e) {
      err.textContent = 'Network error. Please try again.';
    } finally {
      go.disabled = false;
    }
  });
})();
