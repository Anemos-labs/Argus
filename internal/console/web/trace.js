import {h, icon, button, field, select, note, fmt, hash} from './ui.js';

const hops = n => n + (n === 1 ? ' hop' : ' hops');
const count = (n, word) => fmt(n) + ' ' + word + (n === 1 ? '' : 's');
const pathText = path => h('code', 'trace-path', path.split('/').map((part,i) => i ? ['/', h('wbr'), part] : part));
const exactPath = path => path.trim() && new TextEncoder().encode(path).length <= 320 &&
  /^[\p{L}\p{M}\p{N}\p{P}\p{S} ]+$/u.test(path) && !path.includes('\\') &&
  path.split('/').every(part => part && part !== '.' && part !== '..');

// Route order starts at the focus in both modes. Preserve the original
// consumer-to-dependency direction of each arrow when walking backwards.
function routeView(result, center) {
  const reverse = result.direction === 'callers';
  const steps = [result.from, ...result.route.map(link => reverse ? link.from : link.to)];
  return h('div', 'trace-shortest',
    h('h4', {class:'inline', tabindex:-1}, icon('check', 15), 'Shortest route · ' + hops(result.route.length)),
    h('ol', 'trace-route', steps.map((path, i) => {
      const link = result.route[i-1];
      return h('li', '',
        link && h('div', {class:'trace-via ' + (reverse ? 'up' : 'down'),
          role:'img', 'aria-label':link.from + ' ' + link.kind + ' ' + link.to}, icon('arrow', 16), link.kind),
        h('div', 'trace-step', h('span', 'trace-index', String(i)),
          i ? center(path) : pathText(path),
          !i && h('small', '', steps.length === 1 ? 'Start and target' : 'Start'),
          i > 0 && i === steps.length-1 && h('small', '', 'Target')));
    })),
    h('small', '', reverse ? 'Each caller points back to the file it uses.' : 'Each file points to the dependency it uses.'));
}

function nearbyFiles(result, center, routeTo) {
  const levels = [];
  for (let depth = 1; depth <= result.depth; depth++) {
    const nodes = result.nodes.filter(node => node.depth === depth);
    if (!nodes.length) continue;
    const shown = h('span', '', count(nodes.length, 'file'));
    const rows = nodes.map(node => h('li', '',
      h('div', 'stack', center(node.path), h('small', '',
        count(node.incoming,'caller') + ' · ' + fmt(node.outgoing) + (node.outgoing === 1 ? ' dependency' : ' dependencies'))),
      h('button', {type:'button', class:'button small', 'aria-label':'Find route to ' + node.path,
        onclick:() => routeTo(node.path)}, icon('branch', 15), 'Route')));
    const group = h('details', {class:'trace-level', open:depth === 1 && !result.reached},
      h('summary', '', hops(depth), shown), h('ul', 'trace-list', rows));
    levels.push({group, shown, nodes, rows});
  }
  if (!levels.length) return null;
  const filter = h('input', {type:'search', 'aria-label':'Filter traced files', placeholder:'Filter traced files…',
    autocomplete:'off', spellcheck:'false'});
  const status = h('small', {role:'status'});
  filter.addEventListener('input', () => {
    const term = filter.value.trim().toLowerCase();
    let total = 0;
    for (const level of levels) {
      const {nodes, rows, group, shown} = level;
      let hits = 0;
      rows.forEach((row,i) => {
        row.hidden = !nodes[i].path.toLowerCase().includes(term);
        if (!row.hidden) hits++;
      });
      total += hits;
      shown.textContent = count(hits,'file');
      group.hidden = !hits;
      if (term && level.beforeSearch == null) level.beforeSearch = group.open;
      group.open = term ? Boolean(hits) : (level.beforeSearch ?? group.open);
      if (!term) delete level.beforeSearch;
    }
    status.textContent = !term ? '' : total ? fmt(total) + (total === 1 ? ' match' : ' matches') : 'No matches in the sample.';
  });
  return h('div', 'trace-levels',
    h('small', '', 'Select a path to center the map. Caller and dependency counts use the full index.'),
    result.nodes.length > 10 && h('div', 'trace-filter', filter, status), levels.map(level => level.group));
}

function traceResults(result, recenter, routeTo, extend) {
  const center = path => h('button', {type:'button', class:'trace-center', 'aria-label':'Center map on ' + path,
    title:'Center map on this file', onclick:() => recenter(path)}, pathText(path), icon('map', 15));
  const levels = nearbyFiles(result, center, routeTo);
  const sampled = result.nodes.length < result.totalNodes || result.links.length < result.totalLinks;
  const warnings = [
    result.partial && 'The underlying map has incomplete coverage.',
    sampled && 'Only a sample is shown. The totals include all reachable files and links within this depth.',
    result.depthLimited && 'More files are reachable beyond ' + hops(result.depth) + '.'
  ].filter(Boolean);
  if (result.truncated && !warnings.length) warnings.push('The map omitted some files or links.');
  const target = result.target && !result.reached;
  return h('div', 'trace-results',
    warnings.length > 0 && note([warnings.join(' '), result.depthLimited && result.depth < 6 &&
      button('Extend to ' + hops(result.depth + 1), extend, 'plus', 'small')], 'amber'),
    result.reached && routeView(result, center),
    target && note(['No route to ', pathText(result.target), ' within ' + hops(result.depth) +
      ' in this direction. Check the opposite direction or verify the source.']),
    !levels && !result.target && note('No ' +
      (result.direction === 'callers' ? 'callers' : 'dependencies') + ' found for this file in the saved map.'),
    levels,
    result.links.length > 0 && h('details', 'trace-links',
      h('summary', '', 'Source links · ' + fmt(result.links.length)),
      h('ul', {class:'trace-list', tabindex:0, 'aria-label':'Source links'}, result.links.map(link =>
        h('li', '', pathText(link.from), h('span', '', '→ ', link.kind), pathText(link.to))))));
}

function validResult(data) {
  if (!Array.isArray(data.nodes) || !Array.isArray(data.links) || !Array.isArray(data.route) ||
      ![data.reached,data.partial,data.truncated,data.depthLimited].every(flag => typeof flag === 'boolean') ||
      !data.nodes.length || data.nodes.length > 80 || data.links.length > 160 || data.route.length > data.depth ||
      data.nodes[0]?.path !== data.from || data.nodes[0].depth !== 0 ||
      !Number.isSafeInteger(data.totalNodes) || data.totalNodes < data.nodes.length ||
      !Number.isSafeInteger(data.totalLinks) || data.totalLinks < data.links.length) return false;
  const distance = new Map();
  for (const node of data.nodes) {
    if (typeof node?.path !== 'string' || !exactPath(node.path) || distance.has(node.path) ||
        ![node.incoming,node.outgoing].every(n => Number.isSafeInteger(n) && n >= 0) ||
        !Number.isInteger(node.depth) || node.depth < 0 || node.depth > data.depth) return false;
    distance.set(node.path, node.depth);
  }
  if (data.reached !== distance.has(data.target) ||
      !data.links.every(link => distance.has(link?.from) && distance.has(link.to) && typeof link.kind === 'string')) return false;
  let current = data.from;
  for (const [i,link] of data.route.entries()) {
    if (!data.links.some(e => e.from === link?.from && e.to === link.to && e.kind === link.kind)) return false;
    const reverse = data.direction === 'callers';
    if (current !== (reverse ? link.to : link.from)) return false;
    current = reverse ? link.from : link.to;
    if (distance.get(current) !== i+1) return false;
  }
  return data.reached ? Boolean(data.target) && current === data.target : !data.route.length;
}

export function traceExplorer(ctx, project, report, from, paths, recenter, markStale) {
  if (ctx.demo || !exactPath(from)) return null;
  const previous = ctx.view.trace;
  const state = ctx.view.trace = previous?.project === project.id && previous.base === report.base && previous.from === from ?
    previous : {project:project.id, base:report.base, from, depth:3, direction:'callers', target:''};
  let generation = 0, stale = false;
  const hint = h('small', '');
  const direction = select('Trace direction', [['callers','Callers'],['dependencies','Dependencies']], state.direction, edited);
  const depth = select('Maximum hops', Array.from({length:6}, (_, i) => [String(i+1),hops(i+1)]), String(state.depth), edited);
  const options = h('datalist', {id:'trace-targets'});
  const target = h('input', {type:'text', class:'mono', placeholder:'Exact path or leave blank', value:state.target,
    list:options.id, autocomplete:'off', spellcheck:'false', autocapitalize:'off', oninput:edited, 'aria-describedby':'trace-error'});
  const submit = h('button', {type:'submit', class:'button primary'}, icon('branch'), 'Trace paths');
  const status = h('div', {role:'status', class:'trace-status', tabindex:-1});
  const error = h('div', {role:'alert', class:'trace-error', id:'trace-error', tabindex:-1});
  const output = h('div', 'trace-output');
  const form = h('form', {class:'trace-form', method:'post', onsubmit:event => {event.preventDefault(); run();}},
    field('Direction', direction), field('Maximum hops', depth), field('Target path (optional)', target), submit, options);
  const section = h('section', {class:'trace', 'aria-label':'Multi-hop explorer'},
    h('div', 'trace-heading', h('div', 'stack', h('h4', '', 'Multi-hop explorer'), hint),
      h('small', 'inline', icon('commit', 14), hash(report.base))),
    form, error, status, output);

  const active = () => section.isConnected && !stale && ctx.view.trace === state && ctx.view.node === from;
  const suggest = nodes => options.replaceChildren(...[...new Set([...paths, ...nodes.map(n => n.path)])]
    .filter(p => p !== from).map(value => h('option', {value})));
  function busy(value) {
    submit.disabled = value;
    submit.replaceChildren(icon('branch'), value ? 'Tracing…' : 'Trace paths');
    output.setAttribute('aria-busy', String(value));
  }
  function edited() {
    if (stale) return;
    generation++;
    Object.assign(state, {depth:Number(depth.value), direction:direction.value, target:target.value, result:null});
    hint.textContent = direction.value === 'callers' ? 'Follow files that use the selected file.' : 'Follow files the selection depends on.';
    busy(false);
    target.removeAttribute('aria-invalid');
    error.replaceChildren();
    status.replaceChildren();
    output.replaceChildren();
  }
  function show(data) {
    const total = (n, all, name) => (n === all ? '' : fmt(n) + ' of ') + count(all, name);
    status.replaceChildren(icon('map', 16), total(data.nodes.length, data.totalNodes, 'file') + ' · ' +
      total(data.links.length, data.totalLinks, 'link') + ' · within ' + hops(data.depth));
    suggest(data.nodes);
    const current = () => active() && state.result === data;
    output.replaceChildren(traceResults(data,
      path => { if (current()) recenter(path); },
      path => { if (current()) { target.value = path; run(); } },
      () => { if (current()) { depth.value = String(data.depth + 1); run(); } }));
  }
  function expired() {
    stale = true;
    markStale();
    for (const control of [direction, depth, target, submit]) control.disabled = true;
    error.textContent = 'This map changed or is unavailable. Refresh the console and select a file again.';
    if (document.activeElement === document.body) error.focus();
  }
  async function run() {
    if (!active() || submit.disabled) return;
    edited();
    if (state.target && !exactPath(state.target)) {
      error.textContent = 'Enter an exact repository path up to 320 bytes, or leave the target blank.';
      target.setAttribute('aria-invalid','true');
      target.focus();
      return;
    }
    const current = generation;
    const query = {base:state.base, from, direction:state.direction, depth:state.depth};
    if (state.target) query.target = state.target;
    busy(true);
    status.textContent = 'Tracing the saved map…';
    try {
      const data = await ctx.post('projects/' + encodeURIComponent(project.id) + '/map/trace', query);
      if (!active() || current !== generation) return;
      status.replaceChildren();
      busy(false);
      if (data?.base !== query.base || data.from !== from || data.direction !== query.direction ||
          data.depth !== query.depth || data.target !== state.target) return expired();
      if (!validResult(data)) throw new Error('Incomplete map response');
      state.result = data;
      show(data);
      // A submitted button may be gone. Never move someone who has
      // already moved to another field while the request was in flight.
      if (document.activeElement === document.body || document.activeElement === submit)
        (output.querySelector('.trace-shortest h4') || status).focus();
    } catch (err) {
      if (!active() || current !== generation) return;
      status.replaceChildren();
      busy(false);
      if (err.status === 409) return expired();
      error.textContent = err.status === 404 ? 'A path is missing from this map. Check spelling and capitalization.' :
        err.status === 400 ? 'Check the exact paths, direction and hop count.' :
        err.status === 429 ? err.message : 'The trace could not be loaded. Refresh and try again.';
      if (document.activeElement === document.body) error.focus();
    }
  }
  const result = state.result;
  edited();
  if (result) {
    state.result = result;
    show(result);
  } else suggest([]);
  return section;
}
