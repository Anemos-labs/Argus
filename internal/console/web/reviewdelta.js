import {h, anchor, badge, button, date, fmt, hash, icon} from './ui.js';

// The server alone chooses the prior run. Location matches never carry a
// verdict, a rating or a publication decision from one review to another.
const labels = {
  new: ['New to comparison', 'blue', 'Only this report includes these locations.'],
  same_anchor: ['Same anchor', 'neutral', 'The file, category, source text and line number match.'],
  possible_move: ['Possible move', 'blue', 'The file, category and source text match at a different line. Verify the move.'],
  needs_recheck: ['Needs recheck', 'amber', 'Repeated or conflicting locations prevent a unique match.']
};
const unavailable = {
  no_baseline: 'There is no retained review of an earlier revision of this pull request.',
  incomplete: 'A review or its stored findings are incomplete. Compare again after a complete review of another revision.',
  scope_changed: 'The repository, base revision or review scope changed. These reports cannot be compared.',
  profile_changed: 'The review settings changed between runs. Compare revisions reviewed with the same settings.',
  unavailable: 'These reviews cannot be compared using the retained history.'
};
const at = (items, index) => Number.isInteger(index) && index >= 0 && index < items.length;

// Never use the display sort order for either set of indices. If the local
// snapshot no longer covers the exact response, display no partial matches.
function resolveDelta(ctx, run, delta) {
  const prior = ctx.runs.find(r => r.id === delta?.priorRunId);
  if (!prior || prior.id === run.id || prior.projectId !== run.projectId || prior.number !== run.number ||
      !prior.repo || !run.repo || prior.repo.toLowerCase() !== run.repo.toLowerCase() ||
      !prior.head || !run.head || prior.head.toLowerCase() === run.head.toLowerCase()) return;
  const now = run.findings, then = prior.findings;
  if (![now, then, delta.current, delta.priorOnly, delta.recheckPrior].every(Array.isArray) ||
      delta.current.length !== now.length || delta.priorOnly.length + delta.recheckPrior.length > then.length) return;
  const current = new Map(), used = new Set();
  for (const match of delta.current) {
    if (typeof match?.state !== 'string' || !Object.hasOwn(labels,match.state) ||
        !at(now,match.index) || current.has(match.index)) return;
    const {index, state, priorIndex} = match;
    if (state === 'same_anchor' || state === 'possible_move') {
      if (!at(then,priorIndex) || used.has(priorIndex)) return;
      const a = now[index], b = then[priorIndex];
      if (a.path !== b.path || a.category !== b.category || (a.line === b.line) !== (state === 'same_anchor')) return;
      used.add(priorIndex);
    } else if (priorIndex !== undefined) return;
    current.set(index,match);
  }
  for (const index of [...delta.priorOnly,...delta.recheckPrior]) {
    if (!at(then,index) || used.has(index)) return;
    used.add(index);
  }
  if (used.size === then.length) return {prior,current};
}

function comparisonTag(match, finding, prior) {
  const [label, tone] = labels[match.state];
  const old = prior.findings[match.priorIndex];
  return [
    badge(label,tone,false),
    old && h('small','delta-previous',
      match.state === 'possible_move' && h('code','', 'L' + old.line + ' → L' + finding.line + ' · '),
      'Previously ', old.severity, old.title !== finding.title && [' · ',h('bdi','',old.title)]),
    match.state === 'needs_recheck' && h('small','','No unique pairing')
  ];
}

function earlierFindings(prior, saved) {
  const {delta} = saved;
  const items = [
    ...delta.priorOnly.map(index => ({index, absent:true})),
    ...delta.recheckPrior.map(index => ({index, absent:false}))
  ];
  if (!items.length) return null;
  const list = h('ol','delta-prior-list');
  const range = h('small',{role:'status'});
  const size = 5;
  let offset = 0;
  const previous = button('Previous', () => list.isConnected && page(offset-size), 'left', 'small');
  const next = button('Next', () => list.isConnected && page(offset+size), 'right', 'small');
  previous.id = 'delta-previous';
  next.id = 'delta-next';
  function page(start) {
    offset = Math.max(0, Math.min(start, Math.floor((items.length-1)/size)*size));
    saved.offset = offset;
    const end = Math.min(items.length,offset+size);
    range.textContent = (offset+1) + '–' + end + ' of ' + items.length + ' earlier findings';
    const focused = document.activeElement;
    previous.disabled = offset === 0;
    next.disabled = end === items.length;
    list.start = offset + 1;
    list.replaceChildren(...items.slice(offset,end).map(({index,absent}) => {
      const f = prior.findings[index];
      return h('li','',badge(absent ? 'Not reported this run' : 'Needs recheck',absent ? 'neutral' : 'amber',false),
        h('div','stack',h('strong','',h('bdi','',f.title)),h('small','',f.severity,' · ',h('code','',f.path + ':' + f.line))));
    }));
    if (focused === next && next.disabled) previous.focus();
    if (focused === previous && previous.disabled) next.focus();
  }
  page(saved.offset || 0);
  return h('details',{class:'delta-prior',open:saved.expanded ?? (items.length <= size || !delta.current.length),
    ontoggle:event => {if (event.target.isConnected) saved.expanded = event.target.open;}},
    h('summary','', 'Earlier findings to verify · ' + fmt(items.length)),
    h('p','', 'A missing finding does not prove a fix. Check the change before closing any discussion.'),
    prior.posted > 0 && h('p','', 'The prior run posted ',fmt(prior.posted),prior.posted === 1 ? ' GitHub comment.' : ' GitHub comments.',
      ' These summaries do not identify which findings were posted.'),
    list, items.length > size && h('div','delta-pager',range,h('div','actions',previous,next)));
}

export function reviewDelta(ctx, run) {
  if (ctx.demo || !(run.number > 0) || !run.finishedAt || !ctx.projects.some(p => p.id === run.projectId)) return null;
  const route = location.hash;
  const content = h('section',{id:'review-delta',class:'review-delta','aria-label':'Finding comparison',hidden:true});
  const markers = (run.findings || []).map(() => h('div',{class:'delta-tag',hidden:true}));
  const selected = () => content.isConnected && location.hash === route;
  const toggle = button('Compare revisions', () => {
    if (!selected()) return;
    if (content.hidden) load();
    else close();
  }, 'branch','small delta-toggle');
  toggle.id = 'review-delta-toggle';
  toggle.setAttribute('aria-controls',content.id);
  let request = 0;
  let clearFilter;
  let filtering = false;
  const changed = () => content.dispatchEvent(new Event('filterchange'));
  function expand(open) {
    toggle.setAttribute('aria-expanded',String(open));
    toggle.replaceChildren(icon(open ? 'close' : 'branch',15), open ? 'Hide comparison' : 'Compare revisions');
    content.hidden = !open;
  }
  function close() {
    request++;
    clearFilter = undefined;
    filtering = false;
    delete ctx.view.reviewDelta;
    expand(false);
    content.replaceChildren();
    for (const marker of markers) {
      marker.hidden = true;
      marker.replaceChildren();
      marker.classList.remove('delta-filtered');
    }
    changed();
  }
  function show(saved, {prior,current}) {
    const status = h('small',{class:'delta-status',role:'status'});
    const counts = {};
    for (const {state} of current.values()) counts[state] = (counts[state] || 0) + 1;
    const controls = Object.entries(labels).map(([state,[label,tone]]) => {
      const count = counts[state] || 0;
      return h('button',{type:'button',id:'delta-filter-' + state,class:'delta-count ' + tone,'data-state':state,
        disabled:!count, onclick:event => {
          if (!event.currentTarget.isConnected) return;
          saved.filter = saved.filter === state ? undefined : state;
          filter();
        }},h('strong','',fmt(count)),h('span','',label));
    });
    function filter() {
      const active = saved.filter;
      filtering = Boolean(active);
      for (const el of controls) el.setAttribute('aria-pressed',String(el.dataset.state === active));
      markers.forEach((el,i) => el.classList.toggle('delta-filtered', Boolean(active) && current.get(i).state !== active));
      status.textContent = active ? 'Showing ' + counts[active] + ' of ' + markers.length + ' current findings. ' +
        labels[active][2] + ' Select again to show all.' : 'Select a count to filter current findings.';
      changed();
    }
    clearFilter = () => { saved.filter = undefined; filter(); };
    markers.forEach((el,index) => {
      el.replaceChildren(...comparisonTag(current.get(index),run.findings[index],prior).filter(Boolean));
      el.hidden = false;
    });
    expand(true);
    content.replaceChildren(
      h('div','delta-header',h('h3','','Finding comparison'),
        h('div','delta-revisions',anchor('reviews/'+encodeURIComponent(prior.id),
          ['Prior run ',hash(prior.head)],'text-link','commit'),
          icon('arrow',15), h('span','inline','This run ',hash(run.head)))),
      h('p','delta-info','Compared with the review completed ',date(prior.finishedAt),
        '. A matching line can describe a different issue. “New” means absent from that review. The finding may appear in older reviews and may predate the change.'),
      markers.length > 0 ? h('div',{class:'delta-counts',role:'group','aria-label':'Filter current findings'},controls) :
        h('p','delta-info','No current findings to compare.'),
      status, earlierFindings(prior,saved) || '');
    if (markers.length) filter();
  }
  async function load() {
    const ticket = ++request;
    const current = () => ticket === request && selected();
    expand(true);
    content.replaceChildren(h('p',{role:'status'},'Comparing revisions…'));
    try {
      const delta = await ctx.get('runs/' + encodeURIComponent(run.id) + '/comparison');
      if (!current()) return;
      if (typeof delta?.state === 'string' && Object.hasOwn(unavailable,delta.state)) {
        content.replaceChildren(h('p',{role:'status'},unavailable[delta.state]));
        return;
      }
      const matched = delta?.state === 'available' && resolveDelta(ctx,run,delta);
      if (!matched) throw new Error();
      const comparison = {id:run.id,head:run.head,priorHead:matched.prior.head,delta};
      show(comparison,matched);
      ctx.view.reviewDelta = comparison;
    } catch {
      if (!current()) return;
      content.replaceChildren(h('div','delta-error',
        h('p',{role:'status'},'Comparison unavailable. Refresh the review list if the history changed.'),
        button('Retry comparison',() => {
          if (!current()) return;
          toggle.focus();
          load();
        },'refresh','small')));
    }
  }
  expand(false);
  // This route's in-memory view is discarded on navigation, scope or session
  // change. Refreshing feedback can reuse the same two immutable revisions.
  const saved = ctx.view.reviewDelta;
  if (saved) {
    const matched = saved.id === run.id && saved.head === run.head && resolveDelta(ctx,run,saved.delta);
    if (matched && matched.prior.head === saved.priorHead) show(saved,matched);
    else delete ctx.view.reviewDelta;
  }
  return {toggle,content,markers,reset:() => clearFilter?.(),filtered:() => filtering};
}
