// The pages. Every rule (who may do what, what may be applied) is in Rust (src-tauri); text from the server only ever
// becomes text nodes.
const { invoke } = window.__TAURI__.core;
const { listen } = window.__TAURI__.event;
const { ask, open } = window.__TAURI__.dialog;
const $ = (id) => document.getElementById(id);
document.documentElement.classList.toggle('mac', /Mac/.test(navigator.platform));

const LEVELS = ['Player', 'Moderator', 'Game master', 'Administrator'];
const LIVE = 'forever';
let tab = 'realms';
let busy = false;
let reviewing = null;   // the target whose diff is shown

function el(tag, props = {}, ...children) {
  const node = Object.assign(document.createElement(tag), props);
  node.append(...children);
  return node;
}

function toast(text) {
  $('toast').textContent = text;
  $('toast').hidden = false;
  clearTimeout(toast.timer);
  toast.timer = setTimeout(() => { $('toast').hidden = true; }, 4000);
}

function showError(id, e) {
  $(id).textContent = e ? String(e) : '';
  $(id).hidden = !e;
}

const isLive = () => $('context').value === LIVE;
const where = () => (isLive() ? 'the live server' : 'this Mac');

function ago(since) {
  const minutes = Math.max(0, Math.floor((Date.now() - new Date(since)) / 60000));
  if (minutes < 60) return `${minutes} min`;
  return minutes < 2880 ? `${Math.floor(minutes / 60)} h` : `${Math.floor(minutes / 1440)} days`;
}

// one slow command at a time, with every button off meanwhile
async function working(button, text, errorId, run) {
  if (busy) return;
  busy = true;
  const label = button.textContent;
  button.textContent = text;
  document.body.inert = true;
  showError(errorId, null);
  try {
    await run();
  } catch (e) {
    showError(errorId, e);
  } finally {
    busy = false;
    button.textContent = label;
    document.body.inert = false;
  }
}

// ---- realms

async function loadRealms() {
  let r;
  const context = $('context').value;
  try {
    r = await invoke('realms');
  } catch (e) {
    $('realms-list').replaceChildren();
    $('realms-players').textContent = '';
    return showError('realms-error', e);
  }
  if (context !== $('context').value) return;   // another cluster was chosen meanwhile
  showError('realms-error', null);
  const managed = r.workloads.find((w) => w.managed);
  $('realms-players').textContent = r.players && managed
    ? `${managed.title}: ${r.players.length ? `${r.players.length} online (${r.players.join(', ')})` : 'no players online'}, ${r.botsOnline} bots`
    : 'Who is online is not known here.';
  $('realms-list').replaceChildren(...r.workloads.map(realmRow));
  if (!r.workloads.length) showError('realms-error', 'Nothing of the server runs in this cluster.');
}

function realmRow(w) {
  const facts = [w.state, w.version, `${w.namespace}/${w.name}`];
  if (w.since && w.state !== 'stopped') facts.push(`up ${ago(w.since)}`);
  if (w.restarts) facts.push(`${w.restarts} restarts`);
  const buttons = (w.state === 'stopped' ? ['start'] : ['restart', 'stop']).map((action) => {
    const b = el('button', { className: 'btn small', type: 'button', textContent: action[0].toUpperCase() + action.slice(1) });
    b.addEventListener('click', () => act(b, w, action));
    return b;
  });
  return el('div', { className: 'item' }, el('span', { className: `dot ${w.state}` }),
    el('div', { className: 'what' }, el('strong', { textContent: w.title }), el('span', { textContent: facts.join(' · '), title: facts.join(' · ') })),
    el('div', { className: 'do' }, ...buttons));
}

const EFFECT = {
  world: '', login: 'Nobody can log in until it is back.', website: 'The website is away until it is back, and this app with it.',
  bots: 'The bots cannot chat until it is back.',
};

function act(button, w, action) {
  return working(button, '…', 'realms-error', async () => {
    const send = (force) => invoke('act', { action, namespace: w.namespace, name: w.name, force });
    const verb = action;
    if (action !== 'start') {
      if (w.role === 'website' && action === 'stop' && isLive()) throw 'This app needs the live website to check your login, so it cannot stop it.';
      const sure = await ask(`${verb[0].toUpperCase() + verb.slice(1)} ${w.title} on ${where()}? ${EFFECT[w.role]}`, { title: 'Forever Control', kind: 'warning' });
      if (!sure) return;
    }
    let out = await send(false);
    if (out.confirm) {
      if (!await ask(`${out.confirm}\n\n${verb[0].toUpperCase() + verb.slice(1)} anyway?`, { title: w.title, kind: 'warning' })) return;
      out = await send(true);
    }
    if (out.done) toast(`${w.title}: ${action} requested.`);
    await loadRealms();
  });
}

// ---- deploy

function closeReview() {
  reviewing = null;
  $('review').hidden = true;
  $('apply').disabled = true;
}

async function loadDeploy() {
  closeReview();
  let d;
  try {
    d = await invoke('deploys');
  } catch (e) {
    $('targets').replaceChildren();
    $('checkout').textContent = '';
    $('blockers').hidden = true;
    return showError('deploy-error', e);
  }
  showError('deploy-error', null);
  $('checkout').textContent = `${d.repo} · ${d.checkout.branch} ${d.checkout.commit.slice(0, 7)} · ${d.checkout.subject}`;
  $('blockers').textContent = d.checkout.blockers.join('\n');
  $('blockers').hidden = !d.checkout.blockers.length;
  $('targets').replaceChildren(...d.targets.map((t) => {
    const b = el('button', { className: 'btn small', type: 'button', textContent: 'Show changes' });
    const row = el('div', { className: 'item' }, el('div', { className: 'what' }, el('strong', { textContent: t.title }), el('span', { textContent: t.detail })),
      el('div', { className: 'do' }, b));
    b.addEventListener('click', () => review(b, row, t, d.checkout.blockers.length > 0));
    return row;
  }));
}

function diffLines(text) {
  return text.split('\n').filter((l) => !/^(diff |--- \/|== )/.test(l)).map((l) => {
    if (l.startsWith('+++ /')) return el('span', { className: 'obj', textContent: `\n${l.split('\t')[0].split('/').pop()}\n` });
    const kind = l.startsWith('+') ? 'add' : l.startsWith('-') ? 'del' : '';
    return el('span', { className: kind, textContent: `${l}\n` });
  });
}

function review(button, row, target, blocked) {
  return working(button, 'Comparing…', 'deploy-error', async () => {
    closeReview();
    for (const r of $('targets').children) r.classList.toggle('on', r === row);
    const d = await invoke('diff', { id: target.id });
    reviewing = target;
    $('review').hidden = false;
    $('review-title').textContent = target.title;
    $('review-summary').textContent = d.empty ? `Nothing to apply: ${where()} already matches this checkout.`
      : d.objects.length ? `${d.objects.length} changed: ${d.objects.map((o) => `${o.kind} ${o.name}`).join(', ')}` : 'This is new on the cluster.';
    $('review-restart').hidden = !d.restarts;
    $('review-pull').hidden = !d.objects.some((o) => o.kind === 'ConfigMap');
    $('diff').hidden = d.empty;
    $('diff').replaceChildren(...diffLines(d.text));
    $('apply').disabled = d.empty || blocked;
    $('review').scrollIntoView({ behavior: 'smooth' });
  });
}

$('apply').addEventListener('click', () => working($('apply'), 'Applying…', 'deploy-error', async () => {
  const target = reviewing;
  if (!await ask(`Apply these changes to ${target.title} on ${where()}?`, { title: 'Forever Control', kind: 'warning' })) return;
  $('diff').replaceChildren();
  $('apply').disabled = true;
  const send = (force) => invoke('apply', { id: target.id, force });
  let out = await send(false);
  if (out.confirm) {
    if (!await ask(`${out.confirm}\n\nApply anyway?`, { title: target.title, kind: 'warning' })) return closeReview();
    out = await send(true);
  }
  if (out.done) {
    $('review-summary').textContent = `Applied to ${where()}.`;
    $('review-restart').hidden = $('review-pull').hidden = true;
    toast(`${target.title} applied.`);
  }
}));

listen('deploy-line', ({ payload }) => {
  $('diff').append(`${payload}\n`);
  $('diff').scrollTop = $('diff').scrollHeight;
});

$('choose-repo').addEventListener('click', async () => {
  const repo = await open({ directory: true, title: 'Your ForeverDeploy checkout' });
  if (repo) await working($('choose-repo'), '…', 'deploy-error', async () => { await invoke('set_repo', { repo }); await loadDeploy(); });
});

// ---- accounts

async function loadAccounts() {
  let r;
  try {
    r = await invoke('accounts', { query: $('query').value });
  } catch (e) {
    $('accounts').replaceChildren();
    $('accounts-more').hidden = true;
    return showError('accounts-error', e);
  }
  showError('accounts-error', r.accounts.length ? null : 'No account matches.');
  $('accounts-more').hidden = !r.more;
  $('accounts').replaceChildren(...r.accounts.map((a) => accountRow(a, r.realms)));
}

function options(list, chosen) {
  return list.map(([value, text]) => el('option', { value, textContent: text, selected: value === chosen }));
}

function accountRow(account, realms) {
  const name = (id) => (id === -1 ? 'All realms' : (realms.find((r) => r.id === id) || { name: `Realm ${id}` }).name);
  const own = account.email.toLowerCase() === $('email').textContent.toLowerCase();
  const lines = account.gameAccounts.map((g) => {
    const said = g.levels.map((l) => `${LEVELS[l.security] || l.security} (${name(l.realm)})`).join(', ') || 'Player';
    const level = el('select', { ariaLabel: 'Level', disabled: own }, ...options(LEVELS.map((t, i) => [i, t]), g.levels[0]?.security ?? 0));
    const realm = el('select', { ariaLabel: 'Realm', disabled: own }, ...options([-1, ...realms.map((r) => r.id)].map((id) => [id, name(id)]), g.levels[0]?.realm ?? -1));
    const set = el('button', { className: 'btn small', type: 'submit', textContent: own ? 'You' : 'Set', disabled: own });
    const form = el('form', {}, el('span', { textContent: `${g.name}: ${said}` }), level, realm, set);
    form.addEventListener('submit', (ev) => {
      ev.preventDefault();
      setLevel(set, account, g, Number(level.value), Number(realm.value), name);
    });
    return form;
  });
  return el('div', { className: 'item account' },
    el('div', { className: 'what' }, el('strong', { textContent: account.battleTag || account.email }), el('span', { textContent: account.battleTag ? account.email : 'No BattleTag' })),
    el('div', { className: 'levels' }, ...lines));
}

function setLevel(button, account, game, security, realm, name) {
  return working(button, '…', 'accounts-error', async () => {
    // the server drops these (docs/ADMIN_API.md in ForeverLauncher)
    const lost = game.levels.filter((l) => (realm === -1 ? l.realm !== -1 : l.realm === -1));
    const who = account.battleTag || account.email;
    const text = [`Make ${who} (${game.name}) ${LEVELS[security].toLowerCase()} on ${name(realm).toLowerCase() === 'all realms' ? 'all realms' : name(realm)}?`];
    if (lost.length) text.push(`This removes: ${lost.map((l) => `${LEVELS[l.security] || l.security} on ${name(l.realm)}`).join(', ')}.`);
    if (security === 3 && realm === -1) text.push('They will be able to log in to this app.');
    if (!await ask(text.join('\n\n'), { title: 'Forever Control', kind: 'warning' })) return;
    await invoke('set_level', { account: game.id, security, realm });
    await new Promise((done) => setTimeout(done, 1200));   // the server writes it a moment later
    await loadAccounts();
    toast(`${who} changed.`);
  });
}

$('search').addEventListener('submit', (ev) => { ev.preventDefault(); if (!busy) loadAccounts(); });

// ---- the window

const LOAD = { realms: loadRealms, deploy: loadDeploy, accounts: loadAccounts };

function show(name) {
  tab = name;
  for (const b of document.querySelectorAll('.tab')) b.classList.toggle('on', b.dataset.tab === name);
  for (const key of Object.keys(LOAD)) $(`view-${key}`).hidden = key !== name;
  return LOAD[name]();
}

for (const b of document.querySelectorAll('.tab')) b.addEventListener('click', () => show(b.dataset.tab));
$('realms-refresh').addEventListener('click', () => working($('realms-refresh'), '…', 'realms-error', loadRealms));
$('logout').addEventListener('click', () => invoke('logout'));
$('context').addEventListener('change', async () => {
  $('cluster').classList.toggle('live', isLive());
  $('realms-list').replaceChildren();
  closeReview();
  try {
    await invoke('set_context', { context: $('context').value });
  } catch (e) {
    const s = await invoke('start');
    $('context').value = s.context;   // what Rust still uses
    $('cluster').classList.toggle('live', isLive());
    toast(String(e));
  }
  show(tab);
});

async function begin() {
  const s = await invoke('start');
  if (!s.email) return invoke('show_login');
  $('email').textContent = s.email;
  $('context').value = s.context;
  $('cluster').classList.toggle('live', isLive());
  return show(tab);
}

listen('logged-in', begin);
listen('logged-out', () => {
  for (const id of ['realms-list', 'targets', 'accounts', 'diff']) $(id).replaceChildren();
  closeReview();
  invoke('show_login');
});
setInterval(() => { if (tab === 'realms' && !busy && !document.hidden && $('email').textContent) loadRealms(); }, 15000);
begin();
