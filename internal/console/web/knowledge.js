import {h, svg, icon, anchor, button, heading, panel, badge, empty, note, field, select, muted, hash,
  capitalize, date, relative, fmt, formDialog} from './ui.js';
import {connectButton, runControl, projectSelector} from './projects.js';
import {memoryHealth} from './memoryhealth.js';
import {traceExplorer} from './trace.js';

const getProject = (ctx, id) => id ? ctx.projects.find(p => p.id === id) : ctx.projects[0];
const noProject = page => empty('projects','Project unavailable','Select a project from the current organization.',
  anchor(page, 'Choose a project', 'button', 'projects'));
const memoryPath = project => 'projects/' + encodeURIComponent(project.id) + '/memory';
const numBytes = text => new TextEncoder().encode(text).length;
const statuses = {active:'green', pending:'blue', stale:'amber', expired:'red'};

const validEvidence = path => typeof path === 'string' && numBytes(path) <= 256 && !/[\\\u0000-\u001f\u007f]/.test(path) &&
  path.split('/').every(part => part && part !== '.' && part !== '..');

// Deliberately accept only a path. An operator must write a fresh note,
// verify the file on the default branch and save it for this project.
export function projectNoteButton(ctx, project, path) {
  if (ctx.demo || !project || !validEvidence(path)) return null;
  return button('Write project memory', () => addMemory(ctx,project,path,true),'memory','small quiet');
}

function addMemory(ctx, project, path = '', projectOnly = false) {
  const owner = project.repo.split('/')[0];
  const text = h('textarea', {name:'text', rows:4, maxlength:1024, required:true, autofocus:true,
    placeholder:'State one review convention and when it applies.'});
  const paths = h('textarea', {name:'paths', rows:3, required:true, placeholder:'src/handler.go', spellcheck:'false', class:'mono'}, path);
  const evidence = field('Evidence files', paths, 'One exact, repository-relative path per line. Use 1–8 regular files on the default branch.');
  const prompt = note('This policy applies to every project in the same GitHub App installation for ' + owner +
    '. It becomes active immediately and requires periodic human renewal.', 'amber');
  const explain = note('A project note stays pending until Argus checks its files on the default branch. Changed evidence makes it stale.');
  const scope = select('Scope', [['project','Project · ' + project.repo],['org','Organization · ' + owner]], 'project', () => {
    const org = scope.value === 'org';
    evidence.hidden = paths.disabled = explain.hidden = org;
    prompt.hidden = !org;
  }, {name:'scope'});
  prompt.hidden = true;
  const bytes = h('small', '', '0 / 1,024 bytes');
  text.addEventListener('input', () => bytes.textContent = fmt(numBytes(text.value)) + ' / 1,024 bytes');
  formDialog('Add memory', [
    projectOnly ? h('div','stack',h('strong','inline',icon('projects'),project.repo),
      h('small','','Only the file path was copied. Check the default branch and write a project note in your own words.')) :
      field('Scope', scope),
    !projectOnly && prompt, explain,
    field('Review note', text, bytes), evidence,
    field('Expires after (days)', h('input', {type:'number', name:'ttlDays', min:1, max:90, required:true, value:project.memoryDays}))],
    'Save memory', async data => {
      const org = !projectOnly && data.get('scope') === 'org';
      const text = data.get('text').trim();
      if (!text || numBytes(text) > 1024) throw new Error('Enter 1–1,024 UTF-8 bytes of text.');
      const paths = org ? [] : data.get('paths').split(/\r?\n/).filter(line => line.length);
      if (!org && (!paths.length || paths.length > 8 || new Set(paths).size !== paths.length ||
          !paths.every(validEvidence))) {
        throw new Error('Enter 1–8 distinct, repository-relative file paths of at most 256 bytes each.');
      }
      await ctx.change(memoryPath(project), {text, org, paths, ttlDays:Number(data.get('ttlDays'))}, 'Memory saved');
    });
}

function modifyMemory(ctx, project, entry, revoke) {
  const action = revoke ? 'Revoke' : 'Reconfirm';
  const owner = project.repo.split('/')[0];
  const scope = entry.org ? 'all ' + owner + ' projects in this installation' : project.repo;
  const info = revoke ? 'Remove this memory from ' + scope + '?' :
    entry.org ? 'Renew this policy for ' + scope + ' for ' + entry.ttlDays + ' days.' :
    'Reconfirmation clears prior evidence. This note will stay pending until a fresh default-branch check. If the claim or paths changed, revoke it and add a replacement.';
  formDialog(action + ' memory', [
    h('blockquote', '', entry.text), h('p', '', info),
    !entry.org && !revoke && evidenceList(entry),
    !revoke && h('label', 'check-field', h('input', {type:'checkbox', required:true}),
      entry.org ? 'I verified this policy is still current.' : 'I checked the current default branch and these files still support the note.')
  ], action + ' memory', () => ctx.change(memoryPath(project) + '/' + encodeURIComponent(entry.id) +
      (revoke ? '/revoke' : '/reconfirm'), {}, revoke ? 'Memory revoked' : 'Memory reconfirmed'), {danger:revoke});
}

function evidenceList(entry) {
  return h('ul', 'file-list', (entry.paths || []).map(path => {
    const item = entry.evidence?.find(e => e.path === path);
    return h('li', '', icon('file', 15), h('code', '', path), entry.changedPaths?.includes(path) && badge('Changed', 'amber'), item && muted(item.mode + ' · ', hash(item.blob)));
  }));
}

function memoryRow(ctx, project, entry) {
  const details = h('details', 'memory-details',
    h('summary', '', entry.org ? 'Policy dates' : 'Evidence · ' + (entry.paths?.length || 0) + (entry.paths?.length === 1 ? ' file' : ' files')),
    !entry.org && evidenceList(entry),
    h('div', 'memory-dates',
      h('span', '', 'Confirmed ', date(entry.confirmedAt || entry.createdAt)),
      entry.verifiedAt && h('span', '', 'Verified ', date(entry.verifiedAt), ' · ', hash(entry.baseSHA)),
      entry.checkedSHA && h('span', '', 'Checked at ', hash(entry.checkedSHA)),
      h('span', '', 'Expires ', date(entry.expiresAt))));
  return h('li', 'memory-entry',
    h('div', 'memory-content',
      h('div', 'inline', badge(capitalize(entry.status), statuses[entry.status] || 'neutral'),
        h('small', 'inline', icon(entry.org ? 'org' : 'projects', 14), entry.org ? 'Organization policy' : 'Project'),
        h('small', '', entry.status === 'expired' ? 'Expired ' : 'Expires ', relative(entry.expiresAt))),
      h('p', '', entry.text), entry.reason && h('small', '', entry.reason), details),
    !ctx.demo && h('div', 'actions', button('Reconfirm', () => modifyMemory(ctx, project, entry, false), 'refresh','small'),
      button('Revoke', () => modifyMemory(ctx, project, entry, true), null, 'small quiet danger-text')));
}

function health(ctx, project) {
  const info = project.memoryHealth;
  const overdue = info?.verificationDue > 0;
  const renewal = info?.expiringSoon > 0;
  return h('div', 'memory-info', h('div', 'stack', h('strong', '', 'Evidence checks'),
    muted('Only active memories are eligible. Rebuild the code map to check evidence on the default branch.'),
    info && h('small', 'health-detail', fmt(info.evidencePaths) + (info.evidencePaths === 1 ? ' evidence path · ' : ' evidence paths · ') + fmt(info.shared) + (info.shared === 1 ? ' shared policy' : ' shared policies'),
      info.nextExpiry && [' · Next expiry ', relative(info.nextExpiry)]),
    overdue && h('small', 'amber', fmt(info.verificationDue) +
      (info.verificationDue === 1 ? ' project note' : ' project notes') + ' last checked at least seven days ago.'),
    renewal && h('small', 'amber', fmt(info.expiringSoon) + (info.expiringSoon === 1 ? ' memory' : ' memories') + ' nearing expiry. Verify before reconfirming.')),
    runControl(ctx, project, true, overdue || info?.pending ? 'primary' : ''));
}

export function memory(ctx, id) {
  const project = getProject(ctx, id);
  if (id && !project) return noProject('memory');
  const title = heading('Memory', 'Keep review context tied to current evidence.',
    project && projectSelector(ctx, project, 'memory'), project && !ctx.demo && button('Add memory', () => addMemory(ctx, project), 'plus','primary'));
  if (!project) return [title, panel(null, null, empty('memory', 'Choose a repository first',
    'Each project keeps its own notes. You can also share policies across one organization’s installation.', connectButton(ctx)))];
  const entries = project.memories || [];
  const list = h('div', '');
  const search = h('input', {type:'search', placeholder:'Search notes and paths', 'aria-label':'Search memory', value:ctx.view.query || ''});
  const controls = new Map();
  const status = select('Memory status', [['', 'All statuses'], ...Object.keys(statuses).map(key => [key, capitalize(key)])],
    ctx.view.status || '', filter);
  const healthView = memoryHealth(ctx, project, {status, search, list, filter});
  function filter() {
    ctx.view.query = search.value;
    ctx.view.status = status.value;
    for (const [key,control] of controls) control.setAttribute('aria-pressed', String(key === status.value));
    const term = search.value.trim().toLowerCase();
    const filtered = entries.filter(e => healthView.matches(e) && (!status.value || e.status === status.value) &&
      [e.text, ...(e.paths || [])].join(' ').toLowerCase().includes(term));
    list.replaceChildren(filtered.length ? h('ul', 'memory-list', filtered.map(e => memoryRow(ctx, project, e))) :
      empty('search', 'No matching memories', 'Try another status or search term.'));
    healthView.sync(filtered.length);
  }
  search.addEventListener('input', filter);
  filter();
  return [title,
    entries.length > 0 && h('div', 'status-filters',
      Object.keys(statuses).map(key => {
        const control = button([h('span', 'dot ' + statuses[key]), capitalize(key), h('strong', '', fmt(entries.filter(e => e.status === key).length))],
          () => {status.value = status.value === key ? '' : key; filter();}, null, 'status-filter');
        controls.set(key,control);
        control.setAttribute('aria-pressed', String(key === status.value));
        return control;
      })),
    health(ctx, project),
    healthView.element,
    entries.length ? panel(null, null, h('div', 'filters', search, status), list) :
      panel(null, null, empty('memory', 'No memories yet',
        'Add a project note with supporting files, or share a time-limited policy with this installation.'))
  ];
}

const nameOf = path => path.split('/').at(-1);
const shorten = (path, limit) => path.length > limit ? '…' + path.slice(1-limit) : path;

// Draw the actual one-hop neighborhood, oriented consumer → dependency.
// The lower list keeps every sampled edge reachable even at high fan-out.
function neighborhood(file, incoming, outgoing, kind, choose) {
  const shown = 5;
  const neighbors = list => [...new Set(list)].slice(0, shown);
  const before = neighbors(incoming.map(link => link.from));
  const after = neighbors(outgoing.map(link => link.to));
  const rows = Math.max(2, before.length, after.length);
  const height = rows * 56 + 54;
  const mid = 32 + rows * 28;
  const node = (x,y,path,center,width = 178) => {
    const choosePath = () => choose(path);
    const controls = center ? {} : {role:'button', tabindex:0, 'aria-label':'Inspect ' + path};
    const g = svg('g', {class:'file-node ' + kind(path) + (center ? ' selected' : ''), ...controls, transform:'translate(' + x + ' ' + y + ')'},
      svg('title', {}, path),
      svg('rect', {x:-width/2,y:-19,width,height:38,rx:7}),
      svg('circle', {cx:15-width/2, cy:0, r:3.5}),
      svg('text', {x:26-width/2, y:4}, shorten(nameOf(path), Math.floor((width-37)/7.3))));
    if (!center) {
      g.addEventListener('click', choosePath);
      g.addEventListener('keydown', event => {
        if (['Enter',' '].includes(event.key)) { event.preventDefault(); choosePath(); }
      });
    }
    return g;
  };
  const lines = [], nodes = [];
  for (const [items, left] of [[before,true],[after,false]]) items.forEach((path, index) => {
    const y = mid + (index - (items.length-1)/2)*56;
    const [x1,y1,x2,y2] = left ? [189,y,281,mid] : [459,mid,551,y];
    lines.push(svg('path', {class:'edge', d:'M' + x1 + ' ' + y1 + ' C' + (x1+44) + ' ' + y1 + ' ' + (x2-44) + ' ' + y2 + ' ' + x2 + ' ' + y2}),
      svg('path', {class:'arrow-tip', d:'M' + (x2-8) + ' ' + (y2-4) + ' l8 4 -8 4z'}));
    nodes.push(node(left ? 100 : 640, y, path, false));
  });
  const group = {role:'group', 'aria-label':'Direct connections of ' + file};
  const wide = svg('svg', {class:'wide-graph', viewBox:'0 0 740 ' + height, ...group},
    svg('text',{x:100,y:20}, 'Consumers'), svg('text',{x:370,y:20}, 'Selected file'), svg('text',{x:640,y:20}, 'Dependencies'),
    lines, nodes, node(370,mid,file,true));

  // Narrow panes route both groups through a central vertical channel.
  // This keeps the selected node and labels visible without sideways scrolling.
  const topRows = Math.ceil(before.length/2);
  const bottomRows = Math.ceil(after.length/2);
  const center = topRows * 47 + (topRows ? 68 : 28);
  const size = center + (bottomRows ? 83 + bottomRows*47 : 28);
  const compact = svg('svg', {class:'compact-graph', viewBox:'0 0 364 ' + size, ...group});
  const level = (paths, direction) => {
    if (!paths.length) return;
    const up = direction < 0;
    const first = up ? 48 : center + 78;
    const last = first + (Math.ceil(paths.length/2)-1)*47;
    compact.append(svg('text', {x:182, y:up ? 17 : last + 40}, up ? 'Consumers' : 'Dependencies'),
      svg('path',{class:'edge', d:'M182 ' + center + ' V' + (up ? first : last)}));
    if (up) compact.append(svg('path',{class:'arrow-tip',d:'M178 ' + (center-27) + ' l4 8 4 -8z'}));
    paths.forEach((path,i) => {
      const right = i % 2;
      const y = first + Math.floor(i/2)*47;
      const single = paths.length === 1;
      const x = single ? 182 : right ? 280 : 84;
      if (!single) {
        compact.append(svg('path',{class:'edge', d:'M182 ' + y + ' H' + x}));
        if (!up) compact.append(svg('path',{class:'arrow-tip',d:'M' + (right ? 193 : 171) + ' ' + (y-4) +
          (right ? 'l8 4 -8 4z' : 'l-8 4 8 4z')}));
      } else if (!up) compact.append(svg('path',{class:'arrow-tip',d:'M178 ' + (y-27) + 'l4 8 4 -8z'}));
      compact.append(node(x, y, path, false, 158));
    });
  };
  level(before,-1);
  level(after,1);
  compact.append(node(182, center, file, true, 204));
  return h('div', 'graph-scroll', wide, compact);
}

function explorer(ctx, project, report, canSearch) {
  const changed = new Set(report.changed_paths || []);
  const impacted = new Set(report.impacted_paths || []);
  const links = report.links || [];
  const tests = report.test_paths || [];
  const paths = [...new Set([...changed, ...impacted, ...(report.paths || []), ...tests, ...links.flatMap(link => [link.from,link.to])])];
  if (!paths.length && !canSearch) return empty('map','No files in the sample','This report did not return any file paths or links.');
  const kind = path => changed.has(path) ? 'changed' : impacted.has(path) ? 'impacted' : 'indexed';
  const search = h('input', {type:'search', 'aria-label':'Find file', placeholder:'Find file…', value:ctx.view.query || ''});
  const files = h('div', 'map-files');
  const detail = h('div', 'map-inspector');
  const status = h('small', {role:'status'});
  const submit = button('Search full index', () => lookup(search.value), 'search','small');
  const reset = button('Show sample', () => {search.value = ''; filter();}, null,'quiet small');
  let seq = 0, cached = null, trace = null, stale = false;
  const markStale = () => { stale = true; delete ctx.view.trace; };
  const pathOption = path => h('button', {type:'button', title:path, class:'file-option',
    'aria-pressed':String(path === ctx.view.node), onclick:() => choose(path)},
    h('span', 'dot ' + kind(path)), h('span', '', path));
  const edgeRow = (link, consumer) => h('li', '', icon(consumer ? 'left' : 'right', 14), pathOption(consumer ? link.from : link.to),
    h('small', '', link.kind));

  function showFiles() {
    const term = search.value.trim().toLowerCase();
    const filtered = cached ? cached.matches || [] : paths.filter(path => path.toLowerCase().includes(term));
    const top = files.scrollTop;
    files.replaceChildren(...filtered.map(pathOption));
    files.scrollTop = top;
    if (!filtered.length) files.append(h('small', '', cached ? 'No matching paths.' : 'No matches in the sample.'));
    reset.hidden = !cached;
    status.textContent = cached ? fmt(filtered.length) + ' of ' + fmt(cached.total) + ' matches' : 'Sample · ' + fmt(filtered.length) + ' files';
  }

  function filter() {
    ctx.view.query = search.value;
    cached = ctx.view.lookup = null;
    const match = paths.find(path => path.toLowerCase().includes(search.value.trim().toLowerCase()));
    inspect(match);
  }

  async function lookup(query, mode = 'search') {
    if (!query || !canSearch || !files.isConnected) return;
    if (numBytes(query) > 320) {
      status.textContent = 'Use a query up to 320 bytes.';
      return;
    }
    const current = ++seq;
    // An exact lookup changes the focus asynchronously. Retire any trace
    // controls immediately so late responses cannot act on the old file.
    trace?.remove();
    delete ctx.view.trace;
    status.textContent = 'Searching…';
    submit.disabled = true;
    try {
      const result = await ctx.get('projects/' + encodeURIComponent(project.id) + '/map?' + new URLSearchParams({q:query}));
      if (current !== seq || !files.isConnected) return;
      if (result.base !== report.base || (mode !== 'search' && result.focus !== query)) {
        markStale();
        throw new Error('The map changed. Refresh before searching.');
      }
      if (mode === 'neighbor' && cached) {
        result.matches = cached.matches;
        result.total = cached.total;
      }
      cached = ctx.view.lookup = result;
      if (mode === 'center') search.value = ctx.view.query = query;
      inspect(result.focus);
      if (mode === 'center') detail.querySelector('h3')?.focus();
    } catch (err) {
      if (current === seq && files.isConnected) {
        if (err.status === 409) markStale();
        inspect(ctx.view.node);
        status.textContent = err.message;
      }
    }
  }

  function choose(path) {
    if (cached) lookup(path, 'neighbor');
    else inspect(path);
  }

  function inspect(path) {
    seq++;
    submit.disabled = !search.value.trim();
    if (path !== ctx.view.node) delete ctx.view.trace;
    ctx.view.node = path;
    const focused = detail.contains(document.activeElement);
    const selected = files.contains(document.activeElement);
    showFiles();
    if (!path) {
      detail.replaceChildren(empty('search', 'No matching file',
        canSearch && !cached ? 'Search the full index to include files beyond the sample.' : 'Try a different file or path.'));
      return;
    }
    const incoming = cached ? cached.incoming || [] : links.filter(link => link.to === path);
    const outgoing = cached ? cached.outgoing || [] : links.filter(link => link.from === path);
    const heading = h('h3', {tabindex:-1}, path);
    trace = canSearch && report.base && !ctx.failure && (!report.head || report.head === report.base) ?
      stale ? note('The saved map changed. Refresh the console to trace files again.', 'amber') :
        traceExplorer(ctx, project, report, path, paths, next => lookup(next, 'center'), markStale) : null;
    const list = (name, edges, consumer) => h('div', '', h('h4', '', name + ' · ' + edges.length),
      edges.length ? h('ul', '', edges.map(link => edgeRow(link, consumer))) : muted(cached ? 'None returned' : 'None in this sample'));
    detail.replaceChildren(h('div', 'inspector-title', heading, badge(capitalize(kind(path)), kind(path))),
      cached?.truncated || cached?.partial ? note('Some files or links are omitted. Verify in source.', 'amber') : '',
      incoming.length + outgoing.length > 0 ? neighborhood(path, incoming, outgoing, kind, choose) :
        h('p', 'panel-copy', cached ? 'No direct links returned for this file.' : 'No direct links to this file in the sample.'),
      trace ?? '',
      h('div', 'edge-lists', list('Used by', incoming, true), list('Depends on', outgoing, false)),
      !ctx.demo && !changed.has(path) ? button('Add memory for file', () => addMemory(ctx, project, path), 'plus', 'small') : '');
    if (focused) heading.focus({preventScroll:true});
    if (selected) files.querySelector('[aria-pressed=true]')?.focus({preventScroll:true});
  }

  search.addEventListener('input', filter);
  search.addEventListener('keydown', event => {
    if (event.key === 'Enter' && canSearch && !submit.disabled) {
      event.preventDefault();
      lookup(search.value);
    }
  });
  submit.disabled = !search.value.trim();
  if (canSearch && ctx.view.lookup?.base === report.base) cached = ctx.view.lookup;
  inspect(cached ? cached.focus : paths.includes(ctx.view.node) ? ctx.view.node : [...changed][0] || links[0]?.from || paths[0]);
  return [tests.length > 0 && h('details', 'guide test-hints',
    h('summary', '', 'Suggested tests · ' + fmt(tests.length)),
    h('small', '', 'Ranked by static connections to the change. Listing a test does not mean it ran.'),
    h('div', 'test-options', tests.map(path => button(path, () => {
      search.value = '';
      ctx.view.query = '';
      cached = ctx.view.lookup = null;
      inspect(path);
      detail.scrollIntoView({block:'nearest'});
      detail.querySelector('h3')?.focus({preventScroll:true});
    }, 'file', 'small')))),
    h('div', 'map-layout', h('div', 'map-browser', search,
      canSearch && h('div', 'map-search', submit, reset), status, files), detail)];
}

export function codeMap(ctx, id) {
  const run = id.startsWith('run:') ? ctx.runs.find(item => item.id === id.slice(4)) : null;
  if (id.startsWith('run:') && !run?.map) return [anchor('reviews', 'All runs', 'back','left'),
    empty('map','Map unavailable','That run has no map in the selected organization.')];
  const project = run ? ctx.projects.find(p => p.id === run.projectId) : getProject(ctx, id);
  if (id && !project) return noProject('map');
  const report = run?.map || project?.map;
  const title = heading(run ? 'Impact map' : 'Code map',
    run ? run.repo + (run.number ? ' #' + run.number : ' · Default branch') : 'Explore which files depend on a change.',
    project && !run && projectSelector(ctx, project, 'map'), project && !run && runControl(ctx, project, true));
  if (!project) return [title, panel(null, null, empty('map','Add a project to build its map',
    'Index a default branch once and reuse unchanged files across review runs.', connectButton(ctx)))];
  if (!report) return [title, panel(null,null,empty('map','No code map yet',
    'Build a map of ' + project.branch + ' to trace dependencies. Future scans reuse unchanged files.'))];
  const metric = (name, number, caption) => h('div', 'metric', h('div', 'metric-label', name),
    h('strong', '', fmt(number)), h('small', '', caption));
  const types = Object.entries(report.languages || {}).sort((a,b) => b[1]-a[1]);
  return [
    run && anchor('reviews/' + encodeURIComponent(run.id), 'Back to run', 'back', 'left'), title,
    h('div', 'inline map-meta', icon('commit'), 'Base ', hash(report.base),
      report.head && [' Head ', hash(report.head)], !run && project.mapAt && [' Updated ', relative(project.mapAt)]),
    h('div', 'metrics',
      metric('Indexed files', report.files, fmt(report.edges) + ' links'),
      metric('Reused files', report.reused, fmt(report.parsed) + ' parsed'),
      metric('Changed files', report.changed, fmt(report.head_parsed || 0) + ' parsed at head'),
      metric('Impacted files', report.impacted, 'Up to 3 reverse hops')),
    (report.truncated || report.partial) && note([
      report.partial && 'Coverage is incomplete. ' + fmt(report.skipped) + ' files skipped. ',
      report.truncated && 'This sample reached the path, link or traversal limit. ',
      'Verify relationships in source.'], 'amber'),
    panel('File explorer', h('div', 'inline', badge('Changed','changed'), badge('Impacted','impacted'), badge('Indexed','indexed')),
      explorer(ctx, project, report, !ctx.demo && !run),
      h('p', 'panel-copy', 'Arrows point from consumers to dependencies. Up to five neighbors per side are drawn. Select a path to follow its sampled links.')),
    types.length > 0 && panel('Languages', null, h('div', 'language-list', types.map(([language, count]) =>
      h('div', 'inline', h('strong', '', language), muted(fmt(count))))))];
}
