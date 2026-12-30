import {recordedCheck} from './revision.js';
import {h, icon, button, select, fmt, capitalize, reportURL} from './ui.js';

export const severity = ['critical','high','medium','low','other'];
export const findingLevel = finding => severity.includes(finding.severity) ? finding.severity : 'other';
export const findingPath = (run,index) => 'reviews/'+encodeURIComponent(run.id)+'?finding='+(index+1);

// Match what we can actually link to on this PR. Keep the original index
// even when a higher severity finding appears first in a list.
export function savedThreads(run) {
  const report=run.githubReport;
  const entries=new Map();
  const synced=Number.isFinite(Date.parse(report?.syncedAt));
  let open=0, resolved=0, outdated=0;
  const threads=Array.isArray(report?.threads)?report.threads:[];
  for (const thread of threads) {
    if (!Number.isSafeInteger(thread?.index) || thread.index<0 || !run.findings?.[thread.index] ||
        entries.has(thread.index) || !reportURL(run,thread.url,true)) continue;
    if (synced) {
      if (thread.resolved) resolved++;
      else open++;
      if (thread.outdated) outdated++;
    }
    entries.set(thread.index,{url:thread.url,resolved:!!thread.resolved,outdated:!!thread.outdated,replies:thread.replies ?? 0});
  }
  return {entries,synced,open,resolved,outdated,incomplete:entries.size!==threads.length};
}

// Rows are sorted by severity but the server, ratings, comparisons and GitHub
// threads all use the original index. Filtering must never renumber a finding.
export function findingFilters(ctx, run, findings, discussions, comparison, plan) {
  const {entries,synced,open,resolved,outdated} = discussions;
  if (!entries.size && findings.length < 2) return {};
  const saved = ctx.view.findingFilters ||= {};
  const attrs = {'aria-controls':'saved-findings'};
  const search = h('input',{type:'search','aria-label':'Search findings',...attrs,
    placeholder:'Find a title, file or category',value:saved.query || '',oninput:apply});
  const levels = severity.map(key => [key,capitalize(key),findings.filter(item => findingLevel(item.finding)===key).length]);
  const options = items => items.filter(([, ,count]) => count > 0)
    .map(([value,label,count]) => [value,label+' · '+fmt(count)]);
  const check=recordedCheck(run);
  // The list contains only confirmed findings. Offer a shortcut when a
  // subset met the rule, preserving original indices for plans and ratings.
  const blocks=check && ['finding','rules'].includes(check.reason) ?
    findings.filter(item=>check.includes(item.finding.severity)).length : 0;
  const subset=blocks>0 && blocks<findings.length;
  if (subset) levels.unshift(['blocking','Blocking findings',blocks]);
  const level = select('Finding severity',[['','All severities'], ...options(levels)],saved.level,apply,attrs);
  const ratings = new Map((run.feedback || []).map(entry => [entry.index,entry.outcome]));
  // Removing the last rating also removes the selector. A hidden filter
  // must never hide the entire report after that refresh.
  const showRating = findings.length > 1 && ratings.size > 0;
  const rating = select('Private rating', [['','All ratings'],['unrated','Unrated'],
    ['follow_up','Follow-up'],['helpful','Helpful'],['incorrect','Incorrect'],['duplicate','Duplicate']],
    showRating ? saved.rating : '',apply,attrs);
  const choices = [['all','All findings',findings.length],['linked','All discussions',entries.size]];
  if (synced) choices.push(['open','Open',open],['resolved','Resolved',resolved],['outdated','Outdated',outdated]);
  const selector = select('Filter findings by GitHub discussions',options(choices),saved.discussion,apply,
    {id:'discussion-state',...attrs});
  const hint = h('small','finding-hint');
  const count = h('small',{role:'status','aria-atomic':'true'});
  function showOnly(value,focus) {
    search.value = rating.value = '';
    level.value = value;
    selector.value = 'all';
    comparison?.reset();
    apply();
    focus.focus({preventScroll:true});
    (control.closest('section') || control).scrollIntoView({block:'start'});
  }
  const clear=button('Clear finding filters',()=>showOnly('',findings.length>1?search:selector),'close','quiet small');
  const blocking=subset && h('button',{type:'button',...attrs,onclick:()=>showOnly('blocking',level)},
    icon('warning',15),'Show '+fmt(blocks)+(blocks===1?' blocking finding':' blocking findings'),icon('down',13));
  const empty = h('p','panel-copy');
  const control = h('div',{class:'finding-filters',role:'group','aria-label':'Filter saved findings'},
    findings.length > 1 && [search,level,showRating && rating],
    entries.size>0 && h('div','github-filter',h('label',{for:selector.id},'GitHub discussions'),selector),
    count,clear,hint);

  function apply() {
    const discussion = selector.value;
    Object.assign(saved,{query:search.value,level:level.value,rating:rating.value,discussion});
    const terms = search.value.trim().toLowerCase().split(/\s+/).filter(Boolean);
    let visible = 0;
    const comparing = comparison?.filtered();
    for (const {row,index,finding} of findings) {
      const thread = entries.get(index);
      const skipThread = discussion!=='all' && (!thread || (discussion==='open' && thread.resolved) ||
        (discussion==='resolved' && !thread.resolved) || (discussion==='outdated' && !thread.outdated));
      const text = [finding.title,finding.path,finding.category,finding.line].join(' ').toLowerCase();
      const skipComparison = comparison?.markers[index]?.classList.contains('delta-filtered');
      const skipLevel=level.value==='blocking' ? !check.includes(finding.severity) :
        level.value && findingLevel(finding)!==level.value;
      row.hidden = Boolean(skipThread || skipComparison || skipLevel ||
        (rating.value && (ratings.get(index)||'unrated')!==rating.value) || !terms.every(term => text.includes(term)));
      if (!row.hidden) visible++;
    }
    plan?.refresh();
    const active = [comparing,terms.length,level.value,rating.value,discussion!=='all'].filter(Boolean).length;
    clear.hidden = !active;
    count.textContent = active ? fmt(visible)+' of '+fmt(findings.length)+' shown' : '';
    empty.hidden = visible>0;
    empty.textContent = active===2 ? 'No findings match both filters.' : 'No findings match these filters.';
    hint.textContent = discussion==='outdated' ? 'These lines changed after the comment. A discussion can still be open.' :
      discussion==='open' ? 'Includes unresolved discussions on outdated lines.' :
      rating.value==='follow_up' ? 'Only private follow-ups are shown. Clear finding filters to see the whole report.' : '';
  }
  comparison?.content.addEventListener('filterchange',apply);
  apply();
  const jump = entries.size>0 && button(open ? 'View open findings' : 'View discussions',() => {
    selector.value = open ? 'open' : 'linked';
    apply();
    selector.focus({preventScroll:true});
    control.scrollIntoView({block:'start'});
  },'down','small');
  return {control,jump,empty,blocking};
}
