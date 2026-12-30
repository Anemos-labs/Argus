// Keep repository names, paths, findings and model output in text nodes. This
// console never interprets server data as markup, CSS or executable code.
export function h(name, attrs, ...children) {
  const item = document.createElement(name);
  if (typeof attrs === 'string') item.className = attrs;
  else for (const [key, value] of Object.entries(attrs || {})) {
    if (value == null || value === false) continue;
    if (key.startsWith('on')) item.addEventListener(key.slice(2), value);
    else item.setAttribute(key, value === true ? '' : value);
  }
  item.append(...children.flat(Infinity).filter(c => c !== false && c != null));
  return item;
}

export function svg(name, attrs, ...children) {
  const item = document.createElementNS('http://www.w3.org/2000/svg', name);
  for (const [key, value] of Object.entries(attrs)) item.setAttribute(key, value);
  item.append(...children.flat(Infinity).filter(c => c !== false && c != null));
  return item;
}

// Small line icons use a common stroke and inherit the text color.
const paths = {
  sidebar: 'M3 4h18v16H3zM9 4v16m7-11-3 3 3 3',
  theme: 'M12 2a10 10 0 1 0 0 20 10 10 0 1 0 0-20ZM12 2v20m3-19v18m3-16v14',
  overview: 'M3 3h7v7H3z M14 3h7v7h-7z M3 14h7v7H3z M14 14h7v7h-7z',
  reviews: 'M6 8v8 M4 5a2 2 0 1 0 4 0 2 2 0 1 0-4 0 M4 19a2 2 0 1 0 4 0 2 2 0 1 0-4 0 M16 19a2 2 0 1 0 4 0 2 2 0 1 0-4 0 M18 16v-6q0-5-5-5h-1m3-3-3 3 3 3',
  projects: 'M6 3h14v18H6a3 3 0 0 1-3-3V6a3 3 0 0 1 3-3z M3 18a3 3 0 0 1 3-3h14 M8 3v7l2.6-2 2.5 2V3',
  map: 'M10 5a2.5 2.5 0 1 0 5 0 2.5 2.5 0 1 0-5 0 M2 18a2.5 2.5 0 1 0 5 0 2.5 2.5 0 1 0-5 0 M17 18a2.5 2.5 0 1 0 5 0 2.5 2.5 0 1 0-5 0 M7 18h10 M6 16l5-9m3 0 4.5 9',
  memory: 'M2 7l10-5 10 5-10 5z M2 12l10 5 10-5 M2 17l10 5 10-5',
  scan: 'M3 9V5a2 2 0 0 1 2-2h4 M15 3h4a2 2 0 0 1 2 2v4 M21 15v4a2 2 0 0 1-2 2h-4 M9 21H5a2 2 0 0 1-2-2v-4 M3 12h18 M8 8h5 M8 16h8',
  settings: 'M3 6h10m4 0h4 M3 12h3m4 0h11 M3 18h10m4 0h4 M13 6a2 2 0 1 0 4 0 2 2 0 1 0-4 0 M6 12a2 2 0 1 0 4 0 2 2 0 1 0-4 0 M13 18a2 2 0 1 0 4 0 2 2 0 1 0-4 0',
  org: 'M2 21h20 M4 21V3h11v18 M15 9h5v12 M8 7h.2m3 0h.2M8 11h.2m3 0h.2M8 15h.2m3 0h.2',
  search: 'M3 10.5a7.5 7.5 0 1 0 15 0 7.5 7.5 0 1 0-15 0 M16 16l5 5',
  refresh: 'M20 10a8.5 8.5 0 0 0-14.5-4L3 9m0-5v5h5 M4 14a8.5 8.5 0 0 0 14.5 4l2.5-3m0 5v-5h-5',
  logout: 'M11 3H4v18h7 M9 12h12 M16 7l5 5-5 5',
  external: 'M14 4h6v6m0-6L10 14m0-9H4v15h15v-6',
  plus: 'M12 5v14M5 12h14',
  down: 'M6 9l6 6 6-6',
  right: 'M9 6l6 6-6 6',
  left: 'M15 6l-6 6 6 6',
  arrow: 'M4 12h16M14 6l6 6-6 6',
  menu: 'M3 5h18M3 12h18M3 19h18',
  close: 'M6 6l12 12M18 6 6 18',
  check: 'M4 12l5 5L20 6',
  warning: 'M10.2 4.5q1.8-3 3.6 0l8 14q1.4 2.5-1.6 2.5H3.8q-3 0-1.6-2.5z M12 9v5m0 3v.2',
  info: 'M2 12a10 10 0 1 0 20 0 10 10 0 1 0-20 0M12 11v6M12 7v.2',
  clock: 'M2 12a10 10 0 1 0 20 0 10 10 0 1 0-20 0M12 6v6l3.5 2',
  shield: 'M12 2l8.5 3.5V11q0 7-8.5 11Q3.5 18 3.5 11V5.5zM8 12l3 3 5-6',
  branch: 'M5 4v12 M2 19a3 3 0 1 0 6 0 3 3 0 1 0-6 0 M15 6a3 3 0 1 0 6 0 3 3 0 1 0-6 0 M18 9q0 7-10 10',
  engine: 'M5 5h14v14H5z M9 9h6v6H9z M9 2v3m6-3v3M9 19v3m6-3v3M2 9h3m-3 6h3M19 9h3m-3 6h3',
  lock: 'M5 10h14v11H5z M8 10V7a4 4 0 1 1 8 0v3 M12 15v2',
  key: 'M13 8a5 5 0 1 0 10 0 5 5 0 1 0-10 0 M14 11 3 22H1v-4L13 7 M5 14l4 4',
  commit: 'M7 12a5 5 0 1 0 10 0 5 5 0 1 0-10 0 M2 12h5m10 0h5',
  play: 'M6 3l15 9-15 9z',
  stop: 'M5 5h14v14H5z',
  calendar: 'M3 5h18v16H3z M7 3v4m10-4v4 M3 10h18',
  file: 'M5 2h9l5 5v15H5z M14 2v6h5 M9 13h6m-6 4h4',
  activity: 'M2 12h4l4-9 4 18 4-9h4',
  operations: 'M3 17V5 M3 19H21 M7 15l4-5 4 2 5-7 M16 5h4v4',
  copy: 'M8 8h13v13H8z M3 16V3h13',
  download: 'M12 2v13m-5-5 5 5 5-5M3 16v5h18v-5',
  eye: 'M1 12Q12-4 23 12 12 28 1 12ZM8.5 12a3.5 3.5 0 1 0 7 0 3.5 3.5 0 1 0-7 0',
  caret: 'M8 9l4-4 4 4m0 6-4 4-4-4'
};

export function icon(name, size = 17) {
  return svg('svg', {width: size, height: size, class: 'icon', viewBox: '0 0 24 24',
    fill: 'none', stroke: 'currentColor', 'stroke-width': 1.75, 'stroke-linecap': 'round',
    'stroke-linejoin': 'round', 'aria-hidden': 'true'}, svg('path', {d: paths[name]}));
}

export const anchor = (path, label, cls = '', glyph) =>
  h('a', {href: '#/' + path, class: cls}, glyph && icon(glyph), label);
// Build links to the exact reviewed object. A branch name, partial commit,
// malformed path or non-positive line should render as plain text instead.
export function sourceURL(repo,commit,path,line) {
  if (typeof repo!=='string' || !/^[a-z0-9_-]+\/[a-z0-9_.-]+$/i.test(repo) ||
      ['.','..'].includes(repo.split('/')[1]) || typeof commit!=='string' || !/^[a-f0-9]{40}([a-f0-9]{24})?$/i.test(commit) ||
      typeof path!=='string' || /[\\\p{C}]/u.test(path) || path.split('/').some(part=>!part || part==='.' || part==='..') ||
      line!==undefined && (!Number.isSafeInteger(line) || line<1)) return null;
  return 'https://github.com/'+repo+'/blob/'+commit+'/'+path.split('/').map(encodeURIComponent).join('/')+(line?'#L'+line:'');
}
export function pullURL({repo,number}) {
  if (typeof repo!=='string' || !/^[a-z0-9_-]+\/[a-z0-9_.-]+$/i.test(repo) ||
      ['.','..'].includes(repo.split('/')[1]) || !validCount(number) || number===0) return null;
  return 'https://github.com/'+repo+'/pull/'+number;
}

export function reportURL(run,url,discussion=false) {
  if (typeof url!=='string' || typeof run?.repo!=='string') return null;
  const match=/^https:\/\/github\.com\/([a-zA-Z0-9_-]+\/[a-zA-Z0-9_.-]+)\/pull\/([1-9][0-9]*)#(issuecomment-|discussion_r)[1-9][0-9]*$/.exec(url);
  if (!match || match[1].toLowerCase()!==run.repo.toLowerCase() || match[2]!==String(run.number) ||
      match[3] !== (discussion?'discussion_r':'issuecomment-') || ['.','..'].includes(match[1].split('/')[1])) return null;
  return url;
}
export function reportLink(run,url,discussion=false) {
  if (!reportURL(run,url,discussion)) return null;
  return h('a',{href:url,target:'_blank',rel:'noopener noreferrer',class:'text-link'},
    discussion?'Open discussion':'View GitHub comment',icon('external',14));
}

export const button = (label, action, glyph, cls = '') =>
  h('button', {type: 'button', class: 'button ' + cls, onclick: action}, glyph && icon(glyph), label);
export const iconButton = (name, label, action, cls = '') =>
  h('button', {type: 'button', class: 'icon-button ' + cls, 'aria-label': label, title: label, onclick: action}, icon(name, 18));
export const muted = (...children) => h('span', 'muted', children);
export const actions = (...children) => h('div', 'actions', children);
export const heading = (title, text, ...controls) =>
  h('div', 'heading', h('div', '', h('h1', '', title), text && h('p', '', text)), controls.some(Boolean) && actions(controls));
export const panel = (title, control, ...content) =>
  h('section', 'panel', title && h('div', 'panel-top', h('h2', '', title), control), ...content);
export const badge = (label, tone = 'neutral', dot = true) =>
  h('span', 'badge ' + tone, dot && h('span', 'dot'), label);
export const empty = (glyph, title, text, ...controls) =>
  h('div', 'empty', h('div', 'symbol', icon(glyph, 24)), h('h3', '', title), h('p', '', text), controls.some(Boolean) && actions(controls));
export const note = (text, tone = 'blue') =>
  h('div', 'note ' + tone, icon(tone === 'amber' || tone === 'red' ? 'warning' : 'info'), h('div', '', text));
export const field = (label, input, hint) =>
  h('label', 'field', h('span', 'field-name', label),
    input instanceof HTMLSelectElement ? h('span','select-frame',input) : input, hint && h('small', '', hint));

export function select(label, options, value, change, attrs = {}) {
  return h('select', {'aria-label': label, onchange: change, ...attrs},
    options.map(([id, name]) => h('option', {value: id, selected: id === value}, name)));
}

export function table(headers, rows, cls = '') {
  return h('div', {class:'table-scroll',tabindex:0}, h('table', cls,
    h('thead', '', h('tr', '', headers.map(title => h('th', {scope:'col'}, title)))),
    h('tbody', '', rows.map(row => h('tr', '', row.map((cell, i) => h('td', {'data-label':headers[i]}, cell)))))));
}

export const validCount = value => Number.isSafeInteger(value) && value >= 0;
export const fmt = num => Number.isFinite(num) ? num.toLocaleString('en-US', {maximumFractionDigits: 2}) : '—';
export const pct = value => Number.isFinite(value) ? fmt(Math.round(value * 1000) / 10) + '%' : '—';
export const hash = sha => sha ? h('code', {title: sha}, sha.slice(0, 8)) : '—';
export const capitalize = text => text ? text.slice(0, 1).toUpperCase() + text.slice(1) : '—';
export const runtimeLabel = runtime => runtime === 'docker' ? 'Docker' : runtime === 'file-only' ? 'File-only' :
  runtime === 'evidence-only' ? 'Evidence-only' : runtime === 'offline' ? 'Offline' : 'Unknown runtime';
export const fileOnlyInfo = 'Read-only source review with shell execution disabled.';
export const date = iso => iso && Number.isFinite(Date.parse(iso)) ?
  new Date(iso).toLocaleString(undefined, {dateStyle: 'medium', timeStyle: 'short'}) : '—';

function relativeText(iso) {
  if (!iso || !Number.isFinite(Date.parse(iso))) return '—';
  const seconds = (new Date(iso).getTime() - Date.now()) / 1000;
  const [size, unit] = [[86400, 'day'], [3600, 'hour'], [60, 'minute'], [1, 'second']]
    .find(([scale]) => Math.abs(seconds) >= scale) || [1, 'second'];
  return Math.abs(seconds) < 10 ? 'Just now' :
    new Intl.RelativeTimeFormat(undefined, {style: 'short'}).format(Math.trunc(seconds / size), unit);
}

export function relative(iso) {
  if (!iso || !Number.isFinite(Date.parse(iso))) return '—';
  return h('time', {datetime: iso, 'data-relative':true, title: date(iso)}, relativeText(iso));
}

// Update changing labels even when a conditional request returns no new data.
export function tick() {
  for (const el of document.querySelectorAll('time[data-relative],time[data-timer]')) {
    const next = el.hasAttribute('data-timer') ?
      duration((Date.now() - Date.parse(el.dateTime))/1000) : relativeText(el.dateTime);
    if (el.textContent !== next) el.textContent = next;
  }
}

export function duration(seconds) {
  if (!Number.isFinite(seconds) || seconds < 0) return '—';
  if (seconds < 60) return Math.floor(seconds) + 's';
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return minutes + 'm ' + Math.floor(seconds % 60) + 's';
  return Math.floor(minutes / 60) + 'h ' + minutes % 60 + 'm';
}

export function toast(message) {
  const notices = document.querySelector('#notices');
  const item = h('div', 'toast', icon('check'), message);
  notices.replaceChildren(item);
  setTimeout(() => item.remove(), 4500);
}

// Share one exit path for Escape, the close icon and Cancel. A dialog
// submitting a mutation waits for the server to respond before dismissal.
function requestDismiss(dialog,dismiss) {
  if (dialog.hasAttribute('aria-busy')) return;
  if (dismiss) dismiss(dialog);
  else dialog.close();
}

export function saveJSON(data, name, parent=document.body) {
  const url = URL.createObjectURL(new Blob([JSON.stringify(data,null,2)+'\n'],{type:'application/json'}));
  const link = h('a',{href:url,download:name});
  try {
    parent.append(link);
    link.click();
  } finally {
    link.remove();
    setTimeout(()=>URL.revokeObjectURL(url),30000);
  }
}

export function modal(title, content, cls = '', dismiss = null) {
  const close = () => requestDismiss(dialog,dismiss);
  const dialog = h('dialog', {class: cls, 'aria-label': title,
    onclose: () => dialog.remove(),
    oncancel: event => {
      if (dismiss || dialog.hasAttribute('aria-busy')) event.preventDefault();
      if (dismiss) close();
    }},
    h('div', 'dialog-heading', h('h2', '', title), iconButton('close', 'Close dialog', close)), content);
  document.body.append(dialog);
  dialog.showModal();
  return dialog;
}

export function formDialog(title, contents, submit, run, {danger = false, cls = '', dismiss = null} = {}) {
  const cancel = button('Cancel', () => requestDismiss(dialog,dismiss));
  const confirm = h('button', {class: 'button ' + (danger ? 'danger' : 'primary'), type: 'submit'}, submit);
  const error = h('div', {role: 'alert', class: 'form-error', hidden: true});
  const form = h('form', {method: 'post', class: 'dialog-form'}, h('div', 'dialog-content', contents, error),
    h('div', 'dialog-actions', cancel, confirm));
  const dialog = modal(title, form, cls, dismiss);
  form.addEventListener('submit', async event => {
    event.preventDefault();
    if (confirm.disabled) return;
    const data = new FormData(form);
    const controls = [...dialog.querySelectorAll('button:enabled, input:enabled, select:enabled, textarea:enabled')];
    controls.forEach(el => el.disabled = true);
    dialog.setAttribute('aria-busy', 'true');
    error.hidden = true;
    confirm.textContent = 'Working…';
    try {
      await run(data);
      dialog.close();
    } catch (err) {
      error.textContent = err.message;
      error.hidden = false;
      error.scrollIntoView({block:'nearest'});
    } finally {
      controls.forEach(el => el.disabled = false);
      confirm.textContent = submit;
      dialog.removeAttribute('aria-busy');
    }
  });
  return dialog;
}
