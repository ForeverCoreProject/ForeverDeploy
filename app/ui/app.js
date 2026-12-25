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

// ---- menus: every <select> is shown as the launcher's dropdown; the select stays, hidden, and holds the value

function closeMenus(except) {
  for (const d of document.querySelectorAll('.dropdown.open')) {
    if (d === except) continue;
    d.classList.remove('open');
    d.querySelector('.dropdown-menu').hidden = true;
    d.querySelector('.dropdown-button').setAttribute('aria-expanded', 'false');
  }
}

function menu(select) {
  if (select.dataset.menu) return;
  select.dataset.menu = '1';
  const label = el('span');
  const button = el('button', { className: 'dropdown-button', type: 'button', ariaHasPopup: 'listbox', ariaExpanded: 'false', ariaLabel: select.ariaLabel || '' }, label);
  const list = el('div', { className: 'dropdown-menu', role: 'listbox', hidden: true });
  const box = el('div', { className: `dropdown ${select.className}` }, button, list);
  select.after(box);
  select.hidden = true;
  const show = () => { label.textContent = select.selectedOptions[0]?.textContent ?? ''; };
  button.addEventListener('click', () => {
    const opening = !box.classList.contains('open');
    closeMenus(box);
    if (!opening) return closeMenus();
    list.replaceChildren(...[...select.options].map((o) => {
      const item = el('button', { className: `dropdown-item${o.selected ? ' on' : ''}`, type: 'button', role: 'option', textContent: o.textContent });
      item.addEventListener('click', () => {
        closeMenus();
        if (select.value === o.value) return;
        select.value = o.value;
        select.dispatchEvent(new Event('change', { bubbles: true }));
        select.dispatchEvent(new Event('input', { bubbles: true }));
      });
      return item;
    }));
    box.classList.add('open');
    list.hidden = false;
    button.setAttribute('aria-expanded', 'true');
    list.querySelector('.on')?.scrollIntoView({ block: 'nearest' });
  });
  // the label follows the select however its value changes: a pick, code, a form reset, new options
  const own = Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, 'value');
  Object.defineProperty(select, 'value', { get: () => own.get.call(select), set: (v) => { own.set.call(select, v); show(); } });
  select.addEventListener('change', show);
  select.form?.addEventListener('reset', () => setTimeout(show));
  new MutationObserver(show).observe(select, { childList: true, subtree: true, attributes: true });
  show();
}

document.addEventListener('click', (ev) => { if (!ev.target.closest('.dropdown')) closeMenus(); });
document.addEventListener('keydown', (ev) => { if (ev.key === 'Escape') closeMenus(); });
new MutationObserver(() => document.querySelectorAll('select:not([data-menu])').forEach(menu)).observe(document.body, { childList: true, subtree: true });
document.querySelectorAll('select').forEach(menu);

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
  $('realms-title').textContent = isLive() ? 'Realms on the live server' : 'Realms on this Mac';
  const managed = r.workloads.find((w) => w.managed);
  $('realms-players').textContent = r.players && managed
    ? `${managed.title}: ${r.players.length ? `${r.players.length} online (${r.players.join(', ')})` : 'no players online'}, ${r.botsOnline} bots`
    : 'Who is online is not known here.';
  groups = r.groups;
  $('realm-new').hidden = !Object.keys(groups).length;
  $('realms-list').replaceChildren(...realmSections(r));
  if (!r.workloads.length) showError('realms-error', 'Nothing of the server runs in this cluster.');
}

function rowButton(text, run) {
  const b = el('button', { className: 'btn small', type: 'button', textContent: text });
  b.addEventListener('click', (ev) => { ev.preventDefault(); run(b); });
  return b;
}

function row(state, title, facts, ...buttons) {
  return el('div', { className: 'item' }, el('span', { className: `dot ${state}` }),
    el('div', { className: 'what' }, el('strong', { textContent: title }), el('span', { textContent: facts, title: facts })),
    el('div', { className: 'do' }, ...buttons));
}

const opened = new Set();   // the rows someone opened, kept open across refreshes

// one realm or service: a line to scan, and its details and actions when opened
function card(key, state, title, summary, badges, facts, buttons) {
  const details = el('details', { className: 'realm-card', open: opened.has(key) },
    el('summary', {}, el('span', { className: `dot ${state}` }), el('strong', { textContent: title }),
      ...badges.map(([kind, text]) => el('span', { className: `badge ${kind}`, textContent: text })),
      el('span', { className: 'sum', textContent: summary })),
    el('dl', {}, ...facts.filter(([, v]) => v !== '' && v != null).flatMap(([k, v]) => [el('dt', { textContent: k }), el('dd', { textContent: String(v) })])),
    el('div', { className: 'do' }, ...buttons));
  details.addEventListener('toggle', () => (details.open ? opened.add(key) : opened.delete(key)));
  return details;
}

const STATE = { running: 'Running', starting: 'Starting', stopped: 'Stopped' };

function workloadCard(w, gone, players) {
  const key = `${w.namespace}/${w.name}`;
  const badges = [];
  const left = gone.find((id) => id === `${w.namespace}/${w.name.replace(/^world-/, '')}`);
  if (left) badges.push(['warn', 'not in the checkout']);
  if (w.pinned && w.version !== w.pinned) badges.push(['warn', 'test build']);
  if (w.restarts > 4) badges.push(['bad', `${w.restarts} restarts`]);
  const summary = [STATE[w.state], w.state !== 'stopped' && w.since ? `up ${ago(w.since)}` : null,
    w.managed && players ? `${players.length} online` : null].filter(Boolean).join(' · ');
  const buttons = (w.state === 'stopped' ? ['start'] : ['restart', 'stop']).map((action) =>
    rowButton(action[0].toUpperCase() + action.slice(1), (b) => act(b, w, action)));
  if (left) buttons.push(rowButton('Delete from cluster…', () => retire(left)));
  else if (w.role === 'world' && w.realm.includes('/')) buttons.push(rowButton('Remove…', () => removeRealm(w)));
  const facts = [
    ['Runs', w.version], ['Repo pins', w.pinned && w.pinned !== w.version ? w.pinned : ''],
    ['Players', w.managed && players ? (players.join(', ') || 'nobody') : ''],
    ['Realm', w.realm], ['Workload', `${w.namespace}/${w.name}`], ['Restarts', w.restarts],
    ['Started', w.since ? new Date(w.since).toLocaleString() : ''],
  ];
  return card(key, w.state, w.title, summary, badges, facts, buttons);
}

// in the checkout, not in this cluster: its databases first, then two ordinary deploys
function missingCard(r) {
  return card(`missing:${r.id}`, '', r.name, 'Not deployed here', [['', 'new']], [['Realm', r.id], ['Version', r.version]], [
    rowButton('Create databases', (b) => working(b, 'Creating…', 'realms-error', async () => {
      if (!await ask(`Create the databases of ${r.name} on ${where()}? Databases that exist are left as they are.`, { title: 'Forever Control' })) return;
      await invoke('ruleset_databases', { realm: r.id });
      toast(`The databases are there. Now deploy ${r.namespace}, then ${r.name}.`);
    })),
    rowButton('Deploy…', () => show('deploy'))]);
}

const SHARED = { login: 'Shared by every realm', website: 'Shared by every realm', bots: 'Shared by every realm' };

// realms by group, then what they share
function realmSections(r) {
  const sections = new Map();
  const add = (name, node) => { if (!sections.has(name)) sections.set(name, []); sections.get(name).push(node); };
  const groupName = (ns) => (ns.startsWith('wow-') ? ns.replace(/^wow-/, '').replace(/-/g, ' ') : 'Realms');
  for (const m of r.missing) add(groupName(m.namespace), missingCard(m));
  for (const w of r.workloads.filter((x) => x.role === 'world')) add(groupName(w.namespace), workloadCard(w, r.gone, r.players));
  for (const w of r.workloads.filter((x) => SHARED[x.role])) add('Shared', workloadCard(w, r.gone, r.players));
  const order = ([a], [b]) => (a === 'Shared') - (b === 'Shared') || a.localeCompare(b);
  return [...sections].sort(order).map(([name, cards]) => el('section', { className: 'group' },
    el('h3', { textContent: name[0].toUpperCase() + name.slice(1) }), ...cards));
}

// ---- adding and removing a realm

let groups = {};
let planned = null;   // the wish the plan on screen is for

for (const b of document.querySelectorAll('[data-close]')) b.addEventListener('click', () => b.closest('dialog').close());

function fillSources() {
  $('add-source').replaceChildren(...groups[$('add-group').value].map((r) => el('option', { value: r, textContent: r })));
}

// what was checked no longer holds once a field changes
function unplan() {
  planned = null;
  $('add-go').textContent = 'Check';
  $('add-plan').textContent = '';
  $('add-room').hidden = true;
  showError('add-error', null);
}

$('realm-new').addEventListener('click', () => {
  $('add-form').reset();
  $('add-group').replaceChildren(...Object.keys(groups).map((g) => el('option', { value: g, textContent: g })));
  fillSources();
  unplan();
  $('adding').showModal();
});
$('add-group').addEventListener('change', fillSources);
$('add-form').addEventListener('input', unplan);

$('add-form').addEventListener('submit', (ev) => {
  ev.preventDefault();
  const wish = planned || {
    group: $('add-group').value, ruleset: $('add-ruleset').value, kind: $('add-kind').value, name: $('add-name').value.trim(),
    source: $('add-source').value, open: !!$('add-open').value,
  };
  working($('add-go'), planned ? 'Opening…' : 'Checking…', 'add-error', async () => {
    if (planned) {
      await invoke('ruleset_add', { wish });
      $('adding').close();
      toast('The pull request is open on your site repo. Merge it, then pull your site and create the realm\'s databases.');
      return;
    }
    const p = await invoke('ruleset_plan', { wish });
    planned = wish;
    $('add-plan').textContent = `Realm ${p.id}, port ${p.port}, version ${p.version}, databases ${p.characters} and ${p.playerbot}.`;
    $('add-room').textContent = p.room;
    $('add-room').hidden = !p.room;
  }).then(() => { $('add-go').textContent = planned ? 'Open pull request' : 'Check'; });
});

let typing = null;   // what the open question does once its word is typed

function askTyped(title, text, word, button, run) {
  $('type-title').textContent = title;
  $('type-text').textContent = text;
  $('type-word').textContent = word;
  $('type-go').textContent = button;
  $('type-go').disabled = true;
  $('typed').value = '';
  showError('type-error', null);
  typing = { word, run };
  $('typing').showModal();
}

$('typed').addEventListener('input', () => { $('type-go').disabled = $('typed').value.trim() !== typing.word; });
$('type-form').addEventListener('submit', (ev) => {
  ev.preventDefault();
  if ($('type-go').disabled) return;
  working($('type-go'), 'Working…', 'type-error', async () => {
    const said = await typing.run($('typed').value);
    if (!said) return;
    $('typing').close();
    toast(said);
    await loadRealms();
  });
});

function removeRealm(w) {
  askTyped(`Remove ${w.title}`, 'This opens a pull request that takes the realm out of the realm list in your site repo. It keeps running until that is merged and you delete it from the cluster.',
    w.realm, 'Open pull request', async (typed) => {
      await invoke('ruleset_remove', { realm: w.realm, typed });
      return 'The pull request is open on your site repo. Merge it, then pull your site.';
    });
}

function retire(realm) {
  askTyped(`Delete ${realm} from ${where()}`, 'This stops its world server, takes it off the realm list and deletes its settings and bot chat data. Its characters stay in their databases.',
    realm, 'Delete', async (typed) => {
      let out = await invoke('ruleset_retire', { realm, typed, force: false });
      if (out.confirm) {
        if (!await ask(`${out.confirm}\n\nDelete anyway?`, { title: realm, kind: 'warning' })) return null;
        out = await invoke('ruleset_retire', { realm, typed, force: true });
      }
      return `${realm} is deleted. Check that it is gone from the launcher.`;
    });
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
    $('review-replaces').textContent = d.replaces.join('\n');
    $('review-replaces').hidden = !d.replaces.length;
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
    $('review-restart').hidden = $('review-pull').hidden = $('review-replaces').hidden = true;
    toast(`${target.title} applied.`);
  }
}));

listen('deploy-line', ({ payload }) => {
  $('diff').append(`${payload}\n`);
  $('diff').scrollTop = $('diff').scrollHeight;
});

$('update-checkout').addEventListener('click', () => working($('update-checkout'), 'Updating…', 'deploy-error', async () => {
  await invoke('update_checkout');
  await loadDeploy();
}));

$('choose-repo').addEventListener('click', async () => {
  const repo = await open({ directory: true, title: 'Your ForeverDeploy checkout' });
  if (repo) await working($('choose-repo'), '…', 'deploy-error', async () => { await invoke('set_repo', { repo }); await loadDeploy(); });
});

// ---- players

async function loadPlayers() {
  let p;
  try {
    p = await invoke('players');
  } catch (e) {
    $('players').replaceChildren();
    $('players-summary').textContent = '';
    $('players-info').hidden = true;
    return showError('players-error', e);
  }
  showError('players-error', null);
  $('players-summary').textContent = `${p.realm.name || 'The live realm'}, live: ${p.realm.online ? `${p.players.length} online, ${p.botsOnline} bots` : 'not running'}`;
  $('players').replaceChildren(...p.players.map((name) => row('running', name, 'online',
    rowButton('Kick…', () => moderate('kick', name)), rowButton('Ban…', () => moderate('ban', name)))));
  $('players-info').hidden = !p.info;
  $('players-info-text').textContent = p.info || '';
}

const order = (values) => invoke('order', { order: values });

let moderating = null;

function moderate(what, player) {
  moderating = { do: what, player };
  const ban = what === 'ban';
  $('moderate-form').reset();
  $('moderate-title').textContent = `${ban ? 'Ban' : 'Kick'} ${player}`;
  $('moderate-text').textContent = ban ? 'Bans the whole account this character is on, and disconnects it.' : 'Disconnects this player. They can log in again at once.';
  $('moderate-duration-row').hidden = !ban;
  $('moderate-go').textContent = ban ? 'Ban' : 'Kick';
  showError('moderate-error', null);
  $('moderate').showModal();
}

$('moderate-form').addEventListener('submit', (ev) => {
  ev.preventDefault();
  working($('moderate-go'), '…', 'moderate-error', async () => {
    const values = { ...moderating, reason: $('moderate-reason').value };
    if (values.do === 'ban') values.duration = $('moderate-duration').value;
    const said = await order(values);
    $('moderate').close();
    toast(said || `${values.player} was ${values.do === 'ban' ? 'banned' : 'kicked'}.`);
    await loadPlayers();
  });
});

function onOrder(form, run) {
  $(form).addEventListener('submit', (ev) => {
    ev.preventDefault();
    working($(form).querySelector('[type=submit]'), '…', 'players-error', run);
  });
}

onOrder('announce', async () => {
  await order({ do: 'announce', text: $('announce-text').value });
  $('announce-text').value = '';
  toast('Sent.');
});

onOrder('countdown', async () => {
  const minutes = Number($('countdown-minutes').value);
  if (!await ask(`Restart the live realm in ${minutes === 60 ? '1 hour' : `${minutes} minute${minutes === 1 ? '' : 's'}`}? Everyone online is disconnected then.`, { title: 'Forever Control', kind: 'warning' })) return;
  await order({ do: 'restart', minutes, reason: $('countdown-reason').value });
  toast('The countdown has started.');
  await loadPlayers();
});

$('countdown-cancel').addEventListener('click', () => working($('countdown-cancel'), '…', 'players-error', async () => {
  toast(await order({ do: 'cancel_restart' }) || 'No restart was counting down.');
  await loadPlayers();
}));

onOrder('unban', async () => {
  toast(await order({ do: 'unban', player: $('unban-player').value }) || 'The ban is lifted.');
  $('unban-player').value = '';
});

$('players-refresh').addEventListener('click', () => working($('players-refresh'), '…', 'players-error', loadPlayers));

// ---- versions

let pinned = null;   // what the repo pins and what is released, as last read

async function loadVersions() {
  pinned = null;
  $('versions-go').disabled = true;
  $('versions-back').hidden = $('versions-launcher').hidden = $('versions-notes').hidden = true;
  $('versions').replaceChildren(el('p', { className: 'muted', textContent: 'Reading the releases…' }));
  try {
    pinned = await invoke('versions');
  } catch (e) {
    $('versions').replaceChildren();
    return showError('versions-error', e);
  }
  showError('versions-error', null);
  $('versions').replaceChildren(...pinned.parts.map((p) => {
    const list = pinned.releases[p.source];
    const option = (tag, text) => el('option', { value: tag, textContent: text, selected: tag === p.version });
    const select = el('select', { ariaLabel: `Version of ${p.title}` }, ...list.map((r, i) => option(r.tag, i ? r.tag : `${r.tag} (newest)`)));
    // a pin that is no release (yet, or any more) stays until another is chosen
    if (!list.some((r) => r.tag === p.version)) select.prepend(option(p.version, p.version));
    select.dataset.part = p.id;
    select.addEventListener('change', showMoves);
    const behind = list.findIndex((r) => r.tag === p.version);
    const facts = [/^(world|bridge):/.test(p.id) ? p.id.replace(/^\w+:/, '') : null, p.version,
      behind > 0 ? `${behind} release${behind === 1 ? '' : 's'} behind` : behind === 0 ? 'newest' : 'not a release'];
    return el('div', { className: 'item' }, el('div', { className: 'what' }, el('strong', { textContent: p.title }),
      el('span', { textContent: facts.filter(Boolean).join(' · ') })), select);
  }));
}

function chosen() {
  return [...$('versions').querySelectorAll('select')].map((s) => ({ part: pinned.parts.find((p) => p.id === s.dataset.part), tag: s.value }))
    .filter((m) => m.tag !== m.part.version);
}

// the notes of every release between what is pinned and what is chosen, once each
function showMoves() {
  const moves = chosen();
  const notes = new Map();
  let serverBack = false;
  let launcherBack = false;
  for (const { part, tag } of moves) {
    const list = pinned.releases[part.source];
    const at = (t) => list.findIndex((r) => r.tag === t);
    const [from, to] = [at(part.version), at(tag)];
    if (from < 0) continue;
    if (to > from && part.source === 'ForeverCore') serverBack = true;
    if (to > from && part.id === 'launcher') launcherBack = true;
    for (const r of list.slice(Math.min(from, to), Math.max(from, to))) notes.set(`${part.source} ${r.tag}`, { undone: to > from, text: r.notes });
  }
  $('versions-go').disabled = !moves.length;
  $('versions-back').hidden = !serverBack;
  $('versions-launcher').hidden = !launcherBack;
  $('versions-notes').hidden = !notes.size;
  $('versions-text').replaceChildren(...[...notes].flatMap(([name, n]) => [
    el('span', { className: 'obj', textContent: `${name}${n.undone ? ' (taken out again)' : ''}\n` }), `${n.text || 'No notes.'}\n\n`]));
}

$('versions-go').addEventListener('click', () => {
  const moves = chosen();
  const list = moves.map((m) => `${m.part.title}: ${m.part.version} → ${m.tag}`).join('\n');
  working($('versions-go'), 'Checking images…', 'versions-error', async () => {
    if (!await ask(`Open a pull request with these versions?\n\n${list}`, { title: 'Forever Control' })) return;
    const urls = await invoke('propose_versions', { wishes: Object.fromEntries(moves.map((m) => [m.part.id, m.tag])) });
    // a realm's versions are a pull request on the site repo, the rest one here
    toast(urls.split('\n').length > 1
      ? 'The pull requests are open, one on your site repo for the realms and one here. Merge them, then update the checkout and your site on Deploy.'
      : 'The pull request is open. Merge it, then update the checkout (or your site, for a realm) on Deploy.');
  });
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

const LOAD = { realms: loadRealms, players: loadPlayers, versions: loadVersions, deploy: loadDeploy, accounts: loadAccounts };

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
