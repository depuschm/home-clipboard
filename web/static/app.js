'use strict';

const $ = (sel) => document.querySelector(sel);
const narrow = matchMedia('(max-width: 760px)');

let state = null;      // last answer from /api/state
let filter = 'all';
let query = '';
let events = null;     // EventSource for live updates
const uploads = new Map();

// ---------- small helpers ----------

function el(tag, attrs = {}, ...children) {
  const e = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (v === undefined || v === null || v === false) continue;
    if (k === 'class') e.className = v;
    else if (k.startsWith('on')) e.addEventListener(k.slice(2), v);
    else e.setAttribute(k, v === true ? '' : v);
  }
  for (const c of children.flat()) if (c !== null && c !== undefined && c !== false) e.append(c);
  return e;
}

function icon(name, cls = 'ic') {
  const ns = 'http://www.w3.org/2000/svg';
  const svg = document.createElementNS(ns, 'svg');
  svg.setAttribute('class', cls);
  svg.setAttribute('aria-hidden', 'true');
  const use = document.createElementNS(ns, 'use');
  use.setAttribute('href', '#i-' + name);
  svg.append(use);
  return svg;
}

let toastTimer;
function toast(msg) {
  const t = $('#toast');
  t.textContent = msg;
  t.hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => { t.hidden = true; }, 4000);
}

function size(n) {
  if (n < 1024) return n + ' B';
  if (n < 1024 ** 2) return Math.round(n / 1024) + ' KB';
  if (n < 1024 ** 3) return (n / 1024 ** 2).toFixed(n < 10 * 1024 ** 2 ? 1 : 0) + ' MB';
  return (n / 1024 ** 3).toFixed(1) + ' GB';
}

function ago(ms) {
  const s = (Date.now() - ms) / 1000;
  if (s < 45) return 'Just now';
  if (s < 3600) return Math.max(1, Math.round(s / 60)) + ' min ago';
  if (s < 86400) return Math.round(s / 3600) + ' h ago';
  if (s < 2 * 86400) return 'Yesterday';
  return new Date(ms).toLocaleDateString(undefined, { day: 'numeric', month: 'short' });
}

function typeLabel(it) {
  const m = it.mime || '';
  const ext = (it.name.split('.').pop() || '').toUpperCase();
  if (it.kind === 'image') return (ext || 'Image') + ' image';
  if (m === 'application/pdf') return 'PDF document';
  if (m.startsWith('video/')) return 'Video';
  if (m.startsWith('audio/')) return 'Audio';
  if (m === 'application/zip') return 'ZIP archive';
  if (it.kind === 'textfile') return ext ? ext + ' text' : 'Text';
  return ext ? ext + ' file' : 'File';
}

function guessDevice() {
  const ua = navigator.userAgent;
  if (/iPhone/.test(ua)) return ['iPhone', 'phone'];
  if (/iPad/.test(ua) || (/Macintosh/.test(ua) && navigator.maxTouchPoints > 1)) return ['iPad', 'tablet'];
  if (/Android/.test(ua)) return /Mobile/.test(ua) ? ['Android phone', 'phone'] : ['Android tablet', 'tablet'];
  if (/Windows/.test(ua)) return ['Windows PC', 'desktop'];
  if (/Macintosh/.test(ua)) return ['Mac', 'desktop'];
  if (/CrOS/.test(ua)) return ['Chromebook', 'desktop'];
  return ['Computer', 'desktop'];
}

function stamp() {
  const d = new Date();
  const p = (n) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}.${p(d.getMinutes())}.${p(d.getSeconds())}`;
}

const fileURL = (it) => `/files/${it.id}/${encodeURIComponent(it.name)}`;

// ---------- talking to the server ----------

async function api(method, url, body) {
  const opts = { method, headers: {} };
  if (body !== undefined) {
    opts.headers['Content-Type'] = 'application/json';
    opts.body = JSON.stringify(body);
  }
  let res;
  try {
    res = await fetch(url, opts);
  } catch {
    throw new Error("Can't reach Home Clipboard. Are you on your home Wi-Fi?");
  }
  const data = await res.json().catch(() => ({}));
  if (res.status === 401 && url !== '/api/login') {
    showLogin(data.pin);
    throw new Error('Signed out.');
  }
  if (!res.ok) throw new Error(data.error || `Something went wrong (${res.status}).`);
  return data;
}

let refreshing = null;
let refreshAgain = false;
async function refresh() {
  if (refreshing) { refreshAgain = true; return refreshing; }
  refreshing = (async () => {
    try {
      state = await api('GET', '/api/state');
      render();
    } catch (e) {
      if (e.message !== 'Signed out.') console.warn(e);
    } finally {
      refreshing = null;
      if (refreshAgain) { refreshAgain = false; refresh(); }
    }
  })();
  return refreshing;
}

function connect() {
  if (events) events.close();
  events = new EventSource('/api/events');
  events.onmessage = () => refresh();
  events.onopen = () => refresh();
  events.onerror = () => {
    if (events.readyState === EventSource.CLOSED) {
      setTimeout(() => { if (!$('#app').hidden) { refresh(); connect(); } }, 5000);
    }
  };
}

// ---------- sign in ----------

function showLogin(pinOn) {
  if (events) { events.close(); events = null; }
  $('#loading').hidden = true;
  $('#app').hidden = true;
  $('#login').hidden = false;
  $('#login-pin-field').hidden = pinOn === false;
  const name = $('#login-name');
  if (!name.value) name.value = guessDevice()[0];
  (pinOn === false ? name : $('#login-pin')).focus();
}

$('#login-form').addEventListener('submit', async (e) => {
  e.preventDefault();
  const btn = e.submitter || $('#login-form [type=submit]');
  btn.disabled = true;
  $('#login-error').textContent = '';
  try {
    await api('POST', '/api/login', {
      name: $('#login-name').value, kind: guessDevice()[1], pin: $('#login-pin').value,
    });
    $('#login-pin').value = '';
    startApp();
  } catch (err) {
    $('#login-error').textContent = err.message;
  } finally {
    btn.disabled = false;
  }
});

function startApp() {
  $('#loading').hidden = true;
  $('#login').hidden = true;
  $('#app').hidden = false;
  autoGrow();
  connect();
}

// ---------- drawing the page ----------

const GROUP = { text: 'text', image: 'images', textfile: 'files', file: 'files' };
const TABS = [['all', 'All'], ['text', 'Text'], ['images', 'Images'], ['files', 'Files']];
const COPY_LABEL = { text: 'Copy', image: 'Copy image', textfile: 'Copy text', file: 'Copy link' };

function deviceName(it) {
  const d = state.devices.find((d) => d.id === it.deviceId);
  if (d && d.me) return 'This device';
  return d ? d.name : it.deviceName;
}

function render() {
  if (!state) return;
  const me = state.devices.find((d) => d.me);
  if (me) $('#me-name').textContent = me.name;
  renderTabs();
  renderFeed();
  renderSide();
}

function renderTabs() {
  const box = $('#tabs');
  box.replaceChildren(...TABS.map(([id, label]) => {
    const n = state.items.filter((it) => id === 'all' || GROUP[it.kind] === id).length;
    return el('button', {
      type: 'button', class: 'tab', 'aria-pressed': String(filter === id),
      onclick: () => { filter = id; renderTabs(); renderFeed(); },
    }, `${label} ${n}`);
  }));
}

function matches(it) {
  if (filter !== 'all' && GROUP[it.kind] !== filter) return false;
  if (!query) return true;
  const q = query.toLowerCase();
  return [it.text, it.name, it.deviceName].some((s) => s && s.toLowerCase().includes(q));
}

function renderFeed() {
  const cards = [];
  for (const [id, u] of uploads) cards.push(uploadCard(id, u));
  const shown = state.items.filter(matches);
  for (const it of shown) cards.push(itemCard(it));
  if (!cards.length) {
    cards.push(el('div', { class: 'empty' }, state.items.length
      ? 'Nothing matches.'
      : 'Nothing here yet. Send a message or drop a file.'));
  }
  $('#feed').replaceChildren(...cards);
}

function uploadCard(id, u) {
  const pct = u.total ? Math.round((u.loaded / u.total) * 100) : 0;
  const bar = el('div');
  bar.style.width = pct + '%';
  return el('article', { class: 'card item', 'data-upload': id },
    el('div', { class: 'file-row' },
      el('span', { class: 'file-icon' }, icon('file', 'ic')),
      el('div', {}, el('div', { class: 'file-name' }, u.name),
        el('div', { class: 'file-sub' }, `Uploading… ${pct}% of ${size(u.total)}`))),
    el('div', { class: 'progress' }, bar));
}

function itemCard(it) {
  const body = [];
  if (it.kind !== 'text') {
    body.push(el('div', { class: 'file-row' },
      el('span', { class: 'file-icon' }, icon('file')),
      el('div', {}, el('div', { class: 'file-name', title: it.name }, it.name),
        el('div', { class: 'file-sub' }, `${size(it.size)} · ${typeLabel(it)}`))));
  }
  if (it.kind === 'text') {
    body.push(el('div', { class: 'text' + (it.text.length > 2000 ? ' text-clip' : '') }, it.text));
  } else if (it.kind === 'textfile') {
    body.push(el('pre', { class: 'code' }, it.text));
    if (it.truncated) body.push(el('p', { class: 'muted small' }, 'Showing the start of the file. Copy text copies all of it.'));
  } else if (it.kind === 'image') {
    body.push(el('a', { class: 'preview', href: fileURL(it), target: '_blank', rel: 'noopener' },
      el('img', { src: fileURL(it), alt: it.name, loading: 'lazy' })));
  }

  const m = it.mime || '';
  const canOpen = it.kind === 'image' || it.kind === 'textfile' || m === 'application/pdf' ||
    m.startsWith('video/') || m.startsWith('audio/');

  const copyBtn = el('button', { type: 'button', class: 'btn primary', onclick: () => copyItem(it, copyBtn) },
    icon('copy', 'ic sm'), COPY_LABEL[it.kind]);

  const actions = el('div', { class: 'actions' },
    copyBtn,
    canOpen && el('a', { class: 'btn', href: fileURL(it), target: '_blank', rel: 'noopener' }, icon('open', 'ic sm'), 'Open'),
    it.kind === 'text'
      ? el('button', { type: 'button', class: 'btn', onclick: () => downloadText(it) }, icon('download', 'ic sm'), 'Download')
      : el('a', { class: 'btn', href: fileURL(it) + '?download', download: it.name }, icon('download', 'ic sm'), 'Download'),
    el('span', { class: 'spacer' }),
    el('button', { type: 'button', class: 'icon-btn', 'aria-label': 'Delete item', onclick: () => deleteItem(it) }, icon('trash')));

  return el('article', { class: 'card item' },
    el('div', { class: 'meta' }, icon(it.deviceKind || 'desktop', 'ic sm'),
      el('strong', {}, deviceName(it)), el('span', {}, '· ' + ago(it.created))),
    ...body,
    actions);
}

function renderSide() {
  const qr = $('#qr');
  if (qr.dataset.url !== state.url) {
    qr.dataset.url = state.url;
    qr.src = '/qr.svg?u=' + encodeURIComponent(state.url);
  }
  $('#url').textContent = state.url;

  $('#devices').replaceChildren(...state.devices.map((d) => el('li', {},
    el('span', { class: 'dot' + (d.online ? ' on' : '') }),
    el('div', { class: 'grow' },
      el('div', { class: 'name' }, d.name + (d.me ? ' (this device)' : '')),
      el('div', { class: 'seen' }, d.online ? 'Online now' : 'Last seen ' + ago(d.lastSeen).toLowerCase())),
    d.me ? null : el('button', {
      type: 'button', class: 'btn sm', onclick: () => removeDevice(d),
    }, 'Sign out'))));

  const free = state.free >= 0 ? ` · ${size(state.free)} free` : '';
  const count = state.items.length;
  $('#storage').replaceChildren(el('strong', {}, size(state.used)),
    ` used by ${count} item${count === 1 ? '' : 's'}${free}`);
  const pct = state.free > 0 ? Math.max(1, Math.round((state.used / (state.used + state.free)) * 100)) : 0;
  $('#meter').style.width = pct + '%';
  $('#keep').value = state.keep;

  $('#pin-status').textContent = state.pin
    ? 'A PIN is needed to sign in a new device. Leave New PIN empty to turn it off.'
    : 'No PIN: anyone on your Wi-Fi can open this page. Set one to keep guests out.';
  $('#pin-current-field').hidden = !state.pin;
  $('#pin-new-label').textContent = state.pin ? 'New PIN (4–12 digits)' : 'PIN (4–12 digits)';
  $('#pin-save').textContent = state.pin ? 'Save PIN' : 'Turn on PIN';
}

// Relative times ("2 min ago") stay current.
setInterval(() => { if (state && !$('#app').hidden && !uploads.size) renderFeed(); }, 60_000);

// ---------- copying ----------

function flashCopied(btn, label) {
  const original = [...btn.childNodes];
  btn.classList.add('copied');
  btn.replaceChildren(icon('check', 'ic sm'), label || 'Copied');
  setTimeout(() => { btn.classList.remove('copied'); btn.replaceChildren(...original); }, 1600);
}

async function copyText(text) {
  if (navigator.clipboard && window.isSecureContext) {
    try { await navigator.clipboard.writeText(text); return; } catch { /* fall back below */ }
  }
  const ta = el('textarea', { readonly: true, 'aria-hidden': 'true' });
  ta.value = text;
  ta.style.position = 'fixed';
  ta.style.opacity = '0';
  document.body.append(ta);
  ta.select();
  const ok = document.execCommand('copy');
  ta.remove();
  if (!ok) throw new Error("Couldn't copy.");
}

// Browsers only accept PNG pictures on the clipboard, so convert others.
async function pngBlob(url) {
  const res = await fetch(url);
  if (!res.ok) throw new Error('Could not load the picture.');
  const blob = await res.blob();
  if (blob.type === 'image/png') return blob;
  const img = new Image();
  const src = URL.createObjectURL(blob);
  try {
    img.src = src;
    await img.decode();
    const c = document.createElement('canvas');
    c.width = img.naturalWidth || 1024;
    c.height = img.naturalHeight || 1024;
    c.getContext('2d').drawImage(img, 0, 0, c.width, c.height);
    return await new Promise((ok, fail) => c.toBlob((b) => (b ? ok(b) : fail(new Error('Conversion failed'))), 'image/png'));
  } finally {
    URL.revokeObjectURL(src);
  }
}

// The ClipboardItem is created right away, inside the click, which Safari requires.
function writeBlob(type, blobPromise) {
  if (!navigator.clipboard || !window.ClipboardItem) throw new Error('unsupported');
  return navigator.clipboard.write([new ClipboardItem({ [type]: blobPromise })]);
}

async function copyItem(it, btn) {
  try {
    if (it.kind === 'text' || (it.kind === 'textfile' && !it.truncated)) {
      await copyText(it.text);
    } else if (it.kind === 'textfile') {
      await writeBlob('text/plain', fetch(fileURL(it)).then((r) => r.blob())
        .then((b) => new Blob([b], { type: 'text/plain' })));
    } else if (it.kind === 'image') {
      await writeBlob('image/png', pngBlob(fileURL(it)));
    } else {
      await copyText(new URL(fileURL(it), location.href).href);
    }
    flashCopied(btn, it.kind === 'file' ? 'Link copied' : 'Copied');
  } catch (e) {
    console.warn(e);
    toast(it.kind === 'image'
      ? "This browser won't copy pictures. Right-click or long-press the picture and choose Copy."
      : "Couldn't copy. Your browser may have blocked the clipboard.");
  }
}

function downloadText(it) {
  const url = URL.createObjectURL(new Blob([it.text], { type: 'text/plain;charset=utf-8' }));
  const a = el('a', { href: url, download: `message ${stamp()}.txt` });
  document.body.append(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 10_000);
}

// ---------- sending ----------

async function sendText(text) {
  if (!text.trim()) return false;
  try {
    await api('POST', '/api/text', { text });
    refresh();
    return true;
  } catch (e) {
    toast(e.message);
    return false;
  }
}

$('#composer').addEventListener('submit', async (e) => {
  e.preventDefault();
  const msg = $('#msg');
  if (await sendText(msg.value)) {
    msg.value = '';
    autoGrow();
  }
});

$('#msg').addEventListener('keydown', (e) => {
  if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) {
    e.preventDefault();
    $('#composer').requestSubmit();
  }
});

function autoGrow() {
  const msg = $('#msg');
  msg.placeholder = narrow.matches ? 'Type or paste…' : 'Type or paste text, a link, a code…';
  if (!narrow.matches || !msg.offsetParent) { msg.style.height = ''; return; }
  msg.style.height = '44px';
  msg.style.height = Math.min(msg.scrollHeight + 2, 120) + 'px';
}
$('#msg').addEventListener('input', autoGrow);
narrow.addEventListener('change', autoGrow);
autoGrow();

function uploadFiles(files) {
  const list = [...files].filter((f) => f && f.size >= 0);
  if (!list.length) return;
  const id = 'u' + Date.now() + Math.random().toString(16).slice(2);
  const total = list.reduce((n, f) => n + f.size, 0);
  const fd = new FormData();
  for (const f of list) fd.append('file', f, f.name || `Pasted ${stamp()}`);
  uploads.set(id, { name: list.length === 1 ? (list[0].name || 'Pasted file') : `${list.length} files`, loaded: 0, total });
  if (state) renderFeed();

  const xhr = new XMLHttpRequest();
  xhr.open('POST', '/api/files');
  xhr.upload.onprogress = (e) => {
    const u = uploads.get(id);
    if (!u) return;
    u.loaded = e.loaded;
    u.total = e.lengthComputable ? e.total : total;
    const card = document.querySelector(`[data-upload="${id}"]`);
    if (card) card.replaceWith(uploadCard(id, u));
  };
  const done = (msg) => {
    uploads.delete(id);
    if (msg) toast(msg);
    refresh();
  };
  xhr.onload = () => {
    if (xhr.status === 401) { uploads.delete(id); showLogin(); return; }
    let err = null;
    if (xhr.status < 200 || xhr.status >= 300) {
      try { err = JSON.parse(xhr.responseText).error; } catch { err = `Upload failed (${xhr.status}).`; }
    }
    done(err);
  };
  xhr.onerror = () => done("The upload didn't finish. Are you still on your home Wi-Fi?");
  xhr.send(fd);
}

$('#attach').addEventListener('click', () => $('#file-input').click());
$('#file-input').addEventListener('change', (e) => {
  uploadFiles(e.target.files);
  e.target.value = '';
});

// Paste & send: shares whatever is on this device's clipboard, picture or text.
$('#paste-send').addEventListener('click', async () => {
  if (!navigator.clipboard) {
    toast('This browser has no clipboard access here. Paste into the box instead.');
    return;
  }
  try {
    if (navigator.clipboard.read) {
      const items = await navigator.clipboard.read();
      for (const ci of items) {
        const type = ci.types.find((t) => t.startsWith('image/'));
        if (type) {
          const blob = await ci.getType(type);
          const ext = type.split('/')[1].replace('jpeg', 'jpg');
          uploadFiles([new File([blob], `Pasted image ${stamp()}.${ext}`, { type })]);
          return;
        }
      }
      for (const ci of items) {
        if (ci.types.includes('text/plain')) {
          const text = await (await ci.getType('text/plain')).text();
          if (await sendText(text)) toast('Sent what you copied.');
          else if (!text.trim()) toast('Your clipboard is empty.');
          return;
        }
      }
      toast('Your clipboard is empty.');
      return;
    }
    const text = await navigator.clipboard.readText();
    if (await sendText(text)) toast('Sent what you copied.');
    else toast('Your clipboard is empty.');
  } catch (e) {
    console.warn(e);
    toast("Couldn't read the clipboard. Allow clipboard access, or paste into the box instead.");
  }
});

// Ctrl+V anywhere shares pasted files and screenshots.
document.addEventListener('paste', (e) => {
  if ($('#app').hidden) return;
  const files = [...(e.clipboardData?.files || [])];
  if (!files.length) return;
  e.preventDefault();
  uploadFiles(files.map((f) => (f.name && f.name !== 'image.png')
    ? f
    : new File([f], `Pasted image ${stamp()}.${(f.type.split('/')[1] || 'png').replace('jpeg', 'jpg')}`, { type: f.type })));
});

// Drag and drop anywhere on the page.
let dragDepth = 0;
const hasFiles = (e) => [...(e.dataTransfer?.types || [])].includes('Files');
addEventListener('dragenter', (e) => {
  if (!hasFiles(e) || $('#app').hidden) return;
  dragDepth++;
  $('#drop').hidden = false;
});
addEventListener('dragover', (e) => { if (hasFiles(e)) e.preventDefault(); });
addEventListener('dragleave', (e) => {
  if (!hasFiles(e)) return;
  dragDepth = Math.max(0, dragDepth - 1);
  if (!dragDepth) $('#drop').hidden = true;
});
addEventListener('drop', (e) => {
  if (!hasFiles(e)) return;
  e.preventDefault();
  dragDepth = 0;
  $('#drop').hidden = true;
  uploadFiles(e.dataTransfer.files);
});

// ---------- other actions ----------

async function deleteItem(it) {
  try {
    await api('DELETE', `/api/items/${it.id}`);
    state.items = state.items.filter((x) => x.id !== it.id);
    render();
  } catch (e) { toast(e.message); }
}

async function removeDevice(d) {
  if (!confirm(`Sign out "${d.name}"? It will need the PIN to come back.`)) return;
  try { await api('DELETE', `/api/devices/${d.id}`); refresh(); } catch (e) { toast(e.message); }
}

async function rename() {
  const me = state && state.devices.find((d) => d.me);
  const name = prompt('Name this device', me ? me.name : '');
  if (name === null || !name.trim()) return;
  try { await api('PUT', '/api/device', { name }); refresh(); } catch (e) { toast(e.message); }
}
$('#rename').addEventListener('click', rename);
$('#rename-2').addEventListener('click', rename);

$('#search').addEventListener('input', (e) => { query = e.target.value.trim(); renderFeed(); });

// Light or dark, per device (theme.js applies and saves it).
function renderTheme() {
  const choice = window.homeClipboardTheme?.get() ?? 'auto';
  for (const b of document.querySelectorAll('[data-theme-choice]')) {
    b.setAttribute('aria-pressed', String(b.dataset.themeChoice === choice));
  }
}
for (const b of document.querySelectorAll('[data-theme-choice]')) {
  b.addEventListener('click', () => { window.homeClipboardTheme?.set(b.dataset.themeChoice); renderTheme(); });
}
addEventListener('storage', renderTheme);
renderTheme();

$('#keep').addEventListener('change', async (e) => {
  try { await api('PUT', '/api/settings', { keep: e.target.value }); refresh(); } catch (err) { toast(err.message); }
});

$('#clear').addEventListener('click', async () => {
  if (!confirm('Delete every message and file on all your devices? This can’t be undone.')) return;
  try { await api('POST', '/api/clear'); refresh(); } catch (e) { toast(e.message); }
});

$('#copy-url').addEventListener('click', async (e) => {
  try { await copyText(state.url); flashCopied(e.currentTarget, 'Copied'); } catch { toast("Couldn't copy."); }
});

$('#pin-form').addEventListener('submit', async (e) => {
  e.preventDefault();
  const current = $('#pin-current').value;
  const next = $('#pin-new').value;
  if (!state.pin && !next) { toast('Type a PIN first.'); return; }
  if (state.pin && !next && !confirm('Turn the PIN off? Anyone on your Wi-Fi could then open this page.')) return;
  try {
    const r = await api('POST', '/api/pin', { current, new: next });
    $('#pin-current').value = '';
    $('#pin-new').value = '';
    toast(r.pin ? 'PIN saved.' : 'PIN turned off.');
    refresh();
  } catch (err) { toast(err.message); }
});

$('#logout').addEventListener('click', async () => {
  if (!confirm('Sign out of this device?')) return;
  try { await api('POST', '/api/logout'); } catch { /* signed out either way */ }
  document.body.classList.remove('show-side');
  showLogin(state ? state.pin : true);
});

$('#open-side').addEventListener('click', () => document.body.classList.add('show-side'));
$('#close-side').addEventListener('click', () => document.body.classList.remove('show-side'));

document.addEventListener('visibilitychange', () => {
  if (!document.hidden && !$('#app').hidden) refresh();
});

// ---------- start ----------

(async function boot() {
  try {
    const res = await fetch('/api/me');
    const data = await res.json();
    if (data.device) startApp(); else showLogin(data.pin);
  } catch {
    $('#loading').textContent = "Can't reach Home Clipboard. Are you on your home Wi-Fi?";
  }
})();
