import {h, fmt, validCount} from './ui.js';
import {relatedEdits} from './patterns.js';

// Use fixed explanations for known categories. The raw response and the
// names requested by the model are never part of this report.
const searchIssues=new Map([
  ['format','The reply did not fit the required format or size.'],
  ['shape','The reply used unsupported fields.'],
  ['review','Argus ignored review votes submitted during search.'],
  ['missing','The reply had no lookup list.'],
  ['limit','The model requested more than four lookups in a pass.'],
  ['provider','The provider did not complete the search.']
]);

// Earlier runs saved only the total number that added an excerpt.
// Never infer why one was missing, even if other search data is present.
function lookupReasons(s,missing) {
  if (!missing) return [];
  const rows=[
    [s.includedLookups,'Already included','An excerpt in this pass already contained a matching line.'],
    [s.repeatedLookups,'Repeated request','The same request appeared twice in a pass.'],
    [s.unavailableLookups,'No eligible match','Argus couldn’t find the exact name or line in the searchable files.'],
    [s.limitedLookups,'No room','The remaining space couldn’t fit a whole excerpt.']
  ].filter(([n])=>n!==undefined && n!==0);
  if (!rows.every(([n])=>validCount(n)) || rows.reduce((sum,[n])=>sum+n,0)!==missing) return [];
  return rows.map(([n,label,help])=>h('li','',
    h('strong','',fmt(n)),h('div','',h('b','',label),h('p','result-reasons',help))));
}

function searchSummary(s) {
  const {searchPlans:plans,searchUnavailable:failed=0,searchIssue:issue,lookups=0,matched=0,skippedLookups:skipped=0}=s;
  if (![plans,failed,lookups,matched,skipped].every(validCount) || !plans || failed>plans ||
      matched>lookups || lookups+skipped>4*plans) return null;
  const reasons=lookupReasons(s,lookups-matched);
  const result=lookups===1 ? (matched?'One lookup added context':'One lookup added no new context') :
    lookups ? fmt(matched)+' of '+fmt(lookups)+' lookups added new excerpts' :
    failed===plans || skipped ? 'Argus used the automatic selection alone.' : 'The model requested no additional excerpts.';
  const notes=[
    failed>0 && ' No usable search response for '+fmt(failed)+(failed===1?' pass.':' passes.'),
    failed>0 && searchIssues.has(issue) && ' '+searchIssues.get(issue),
    skipped>0 && ' Argus skipped '+fmt(skipped)+(skipped===1?' unsupported request.':' unsupported requests.')];
  if (!reasons.length) return h('p','result-reasons',result,lookups>0 && '.',notes);
  return [h('details','live-map lookup-summary',
    h('summary','',result),
    h('ul',{'aria-label':'Lookups without new excerpts'},reasons),
    h('p','result-reasons','Argus saves lookup counts without the requested names or source text.')),
    (failed>0 || skipped>0) && h('p','result-reasons',notes)];
}

export function discussionSummary(s) {
  if (s?.discussionEnabled!==true || (s.decisions!==undefined && !validCount(s.decisions))) return '';
  if (s.discussionUnavailable===true) return 'Argus couldn’t check previous discussions. The review continued without them.';
  if (s.decisions>0) return 'Argus included '+fmt(s.decisions)+(s.decisions===1?' maintainer reply':' maintainer replies')+' from resolved discussions on this PR.';
  return s.mergedEnabled===true ? 'No replies from this PR were included.' : 'Discussion context was on. No replies were included.';
}

function earlierDiscussions(s) {
  if (s.mergedEnabled!==true || s.discussionEnabled!==true || s.discussionUnavailable) return null;
  const {priorPRsChecked:checked=0,mergedDecisions:used=0}=s;
  if (!validCount(checked) || !validCount(used) || (!checked && used)) return null;
  return h('p','result-reasons',s.mergedUnavailable ?
    'Argus couldn’t verify older discussions. No replies from merged PRs were included.' :
    !checked ? 'No earlier PRs were checked for matching lines.' :
    'Argus checked '+fmt(checked)+(checked===1?' earlier PR':' earlier PRs')+' for matching lines. '+
      (used ? fmt(used)+(used===1?' reply from a merged PR was included.':' replies from merged PRs were included.') :
        'No replies from merged PRs were included.'),
    s.priorPRLimit===true && ' The earlier PR search reached its limit.');
}

// Only saved counts can describe the context prepared for this revision.
// The map can include many more files and says nothing about provider input.
export function reviewSources(run) {
  const {sources:s,number}=run;
  if (!number || !s || !validCount(s.searchable)) return null;
  if ([s.changed,s.source,s.tests,s.docs,s.guidance].some(n=>n!==undefined && !validCount(n))) return null;
  const groups=[['Edited code',s.changed],['Related code',s.source],['Tests',s.tests],['Documentation',(s.docs||0)+(s.guidance||0)]];
  const total=groups.reduce((sum,[,n])=>sum+(n||0),0);
  if (!validCount(total)) return null;
  const discussions=discussionSummary(s);
  return h('section',{class:'review-result panel review-context','aria-label':'Supporting context'},
    h('div','result-heading',h('h2','','Supporting context'),
      h('span','',fmt(s.searchable)+(s.searchable===1?' searchable file':' searchable files'))),
    total>0 && h('dl',{'class':'result-numbers','aria-label':'Excerpts by source'},
      groups.map(([label,n])=>h('div','',h('dt','',label),h('dd','',fmt(n||0))))),
    h('p','result-reasons',total>0 ?
      fmt(total)+(total===1?' excerpt prepared':' excerpts prepared')+' from the PR revision. Counts can repeat across passes. Only verified changes count toward coverage.' :
      'Argus prepared no extra excerpts from the PR revision.',
      s.limited===true && ' Some files exceeded search limits.',
      s.clipped===true && ' Only a selection fit alongside the changes.'),
    searchSummary(s),
    validCount(s.together) && s.together>0 && s.together<=(s.source||0)+(s.tests||0) && h('p','result-reasons',
      'Current code includes '+fmt(s.together)+(s.together===1?' excerpt':' excerpts')+
      ' from files often edited alongside this change.'),
    relatedEdits(run),
    s.guidance>0 && h('p','result-reasons',
      'Documentation includes '+fmt(s.guidance)+(s.guidance===1?' excerpt':' excerpts')+
      ' from project guidance near the edits. These describe expected behavior. They cannot change the merge rules.'),
    s.earlierEnabled===true && (s.earlier===undefined || validCount(s.earlier)) && h('p','result-reasons',
      s.earlier>0 ? 'Source history added '+fmt(s.earlier)+(s.earlier===1?' earlier excerpt.':' earlier excerpts.') :
        'Source history was on. No earlier excerpts were included.',
      s.earlierLimited===true && ' The history search reached its limit.'),
    discussions && h('p','result-reasons',discussions,
        s.discussionLimited===true && ' Some replies exceeded the context limit.'),
    earlierDiscussions(s));
}
