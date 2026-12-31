import {h, fmt, validCount} from './ui.js';
import {relatedEdits} from './patterns.js';

// Use fixed explanations for known categories. The raw response and the
// names requested by the model are never part of this report.
const searchIssues=new Map([
  ['format','The reply did not fit the required format or size.'],
  ['shape','The reply used unsupported fields.'],
  ['review','Argus ignored review votes submitted during search.'],
  ['missing','The reply had no lookup list.'],
  ['limit','The initial search requested more than four lookups.'],
  ['cutoff','The search reply hit its length limit. Argus kept the automatic selection.'],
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

function locationSummary(s) {
  const {suggestedLocations:shown,chosenLocations:chosen=0,includedLocations:used=0,
    searchPlans:plans,lookups=0,matched=0,includedLookups:prior=0}=s;
  if (![shown,chosen,used,prior].every(validCount) || !shown || shown>12*plans ||
      chosen>Math.min(shown,lookups) || used>Math.min(chosen,matched+prior)) return null;
  const places=fmt(shown)+(shown===1?' location':' locations');
  const result=!chosen?'None were requested by file and line.':
    'The AI requested '+fmt(chosen)+' by file and line. Argus included code for '+fmt(used)+'.';
  return h('p','result-reasons','Argus suggested '+places+' outside this PR. '+result);
}

function searchSummary(s) {
  const {searchPlans:plans,searchUnavailable:failed=0,searchIssue:issue,lookups=0,matched=0,skippedLookups:skipped=0,
    readerLookups:later=0,readerMatches:added=0}=s;
  if (![plans,failed,lookups,matched,skipped,later,added].every(validCount) || !plans || failed>plans ||
      later>Math.min(lookups,4*plans) || added>Math.min(later,matched) ||
      matched-added>lookups-later || lookups-later+skipped>4*plans) return null;
  const reasons=lookupReasons(s,lookups-matched);
  const result=lookups===1 ? (matched?'One lookup added context':'One lookup added no new context') :
    lookups ? fmt(matched)+' of '+fmt(lookups)+' lookups added new excerpts' :
    failed===plans || skipped ? 'Argus used the automatic selection alone.' : 'The model requested no additional excerpts.';
  const notes=[
    later>0 && ' Reviewers asked for '+fmt(later)+(later===1?' follow-up lookup. ':' follow-up lookups. ')+fmt(added)+' added code for the next round.',
    failed>0 && ' No usable search response for '+fmt(failed)+(failed===1?' pass.':' passes.'),
    failed>0 && searchIssues.has(issue) && ' '+searchIssues.get(issue),
    skipped>0 && ' Argus skipped '+fmt(skipped)+(skipped===1?' unsupported request.':' unsupported requests.')];
  if (!reasons.length) return [h('p','result-reasons',result,lookups>0 && '.',notes),locationSummary(s)];
  return [h('details','live-map lookup-summary',
    h('summary','',result),
    h('ul',{'aria-label':'Lookups without new excerpts'},reasons),
    h('p','result-reasons','Argus saves lookup counts without the requested names or source text.')),
    (later>0 || failed>0 || skipped>0) && h('p','result-reasons',notes),locationSummary(s)];
}

export function discussionSummary(s) {
  if (s?.discussionEnabled!==true || (s.decisions!==undefined && !validCount(s.decisions))) return '';
  if (s.discussionUnavailable===true) return 'Argus couldn’t check previous discussions. The review continued without them.';
  if (s.decisions>0) return 'Argus included '+fmt(s.decisions)+(s.decisions===1?' maintainer reply':' maintainer replies')+' from resolved discussions on this PR.';
  return s.mergedEnabled===true ? 'No replies from this PR were included.' : 'Discussion context was on. No replies were included.';
}

function earlierDiscussions(s) {
  if (s.mergedEnabled!==true || s.discussionEnabled!==true || s.discussionUnavailable) return null;
  const {priorPRsChecked:checked=0,mergedDecisions:used=0,shiftedDecisions:shifted=0}=s;
  if (!validCount(checked) || !validCount(used) || (!checked && used)) return null;
  const moved=validCount(shifted) && shifted>0 && shifted<=used && !s.mergedUnavailable;
  return h('p','result-reasons',s.mergedUnavailable ?
    'Argus couldn’t verify older discussions. No replies from merged PRs were included.' :
    !checked ? 'No earlier PRs were checked for matching lines.' :
    'Argus checked '+fmt(checked)+(checked===1?' earlier PR':' earlier PRs')+' for matching lines. '+
      (used ? fmt(used)+(used===1?' reply from a merged PR was included.':' replies from merged PRs were included.') :
        'No replies from merged PRs were included.'),
    moved && (shifted===1?' One reply matched after the line number changed.':
      ' '+fmt(shifted)+' replies matched after line numbers changed.'),
    s.priorPRLimit===true && ' The earlier PR search reached its limit.',
    !s.mergedUnavailable && s.shiftLimited===true && ' Argus couldn’t check every line shift.');
}

function citedFiles({citations:c,files},outside) {
  if (!c || ![c.edits,c.source,c.tests,c.docs].every(validCount) || !c.edits || c.edits>1_000_000 ||
      c.source>files.source || c.tests>files.tests || c.docs>files.docs) return null;
  const cited=c.source+c.tests+c.docs;
  if (!cited) return null;
  return h('p','result-reasons','Reviewers cited ',h('strong','',fmt(cited)+' of '+fmt(outside)),
    outside===1?' outside file':' outside files',' in predictions about '+fmt(c.edits),
    c.edits===1?' edited line.':' edited lines.',' Argus checked the references without running tests.');
}

// One path can supply several excerpts and appear in multiple passes.
// Neither old excerpt counts nor the dependency map can recover this split.
function fileSummary(s,total) {
  if (!s.files) return null;
  const {edited,source,tests,docs,lookupOnly=0,linkedEdits=0}=s.files;
  if (![edited,source,tests,docs,lookupOnly].every(validCount)) return null;
  const outside=source+tests+docs;
  const count=edited+outside;
  if (!validCount(count) || count>s.searchable || count>total || (!count && total) || outside>total-(s.changed||0) ||
      source>(s.source||0) || tests>(s.tests||0) || docs>(s.docs||0)+(s.guidance||0) ||
      (s.changed && !edited) || lookupOnly>outside ||
      (lookupOnly && (!validCount(s.matched) || lookupOnly>2*s.matched))) return null;
  const other=fmt(outside)+(outside===1?' other file':' other files');
  const label=outside?'Context from '+other:edited?'Context from edited files only':'No extra files';
  const groups=[['Related code',source],['Tests',tests],['Docs & guides',docs]];
  const edits=fmt(edited)+(edited===1?' edited file':' edited files');
  const body=total>0 && [
    h('p','context-lead',outside ?
      ['Argus prepared extra lines from ',h('strong','',fmt(outside)+(outside===1?' file':' files')+' outside this PR'),'.'] :
      'All extra lines came from '+edits+' in this PR.',
      lookupOnly>0 && (outside===1?' An AI follow-up search found it.':' AI follow-up searches found '+fmt(lookupOnly)+' of them.')),
    outside>0 && h('dl',{class:'context-files','aria-label':'Files outside this PR'},
      groups.map(([name,n])=>h('div','',h('dt','',name),h('dd','',fmt(n))))),
    outside>0 && citedFiles(s,outside),
    h('p','result-reasons',
      outside>0 && edited>0 && 'Argus also included extra lines from '+edits+'. ',
      validCount(linkedEdits) && linkedEdits>0 && linkedEdits<=edited &&
        'Argus shared changes from '+fmt(linkedEdits)+(linkedEdits===1?' file':' files')+' across review groups. ',
      'Each file counts once.')
  ];
  return {body,label};
}

// Only saved counts can describe the context prepared for this revision.
export function reviewSources(run,view) {
  const {sources:s,number}=run;
  if (!number || !s || !validCount(s.searchable)) return null;
  if ([s.changed,s.source,s.tests,s.docs,s.guidance].some(n=>n!==undefined && !validCount(n))) return null;
  const groups=[['Edited code',s.changed],['Related code',s.source],['Tests',s.tests],['Documentation',(s.docs||0)+(s.guidance||0)]];
  const total=groups.reduce((sum,[,n])=>sum+(n||0),0);
  if (!validCount(total)) return null;
  const discussions=discussionSummary(s);
  const files=fileSummary(s,total);
  const oversized=validCount(s.oversized) && s.oversized>0;
  const missing=validCount(s.missingObjects) && s.missingObjects>0;
  const selection=[
    total>0 && h('dl',{'class':'result-numbers','aria-label':'Excerpts by source'},
      groups.map(([label,n])=>h('div','',h('dt','',label),h('dd','',fmt(n||0))))),
    h('p','result-reasons',total>0 ?
      fmt(total)+(total===1?' excerpt prepared':' excerpts prepared')+' from the PR revision. Counts can repeat across passes. Only verified changes count toward coverage.' :
      'Argus prepared no extra excerpts from the PR revision.',
      s.limited===true && oversized &&
        ' Argus skipped '+fmt(s.oversized)+(s.oversized===1?' file':' files')+' over 8 MiB in the search for related code.',
      s.limited===true && missing &&
        ' Git couldn’t supply '+fmt(s.missingObjects)+(s.missingObjects===1?' file':' files')+' for the search.',
      s.limited===true && !oversized && !missing && ' Some files exceeded search limits.',
      s.clipped===true && ' Only a selection fit alongside the changes.'),
    validCount(s.onDemand) && s.onDemand>0 && s.onDemand<=s.searchable && h('p','result-reasons',
      'The search includes '+fmt(s.onDemand)+(s.onDemand===1?' file':' files')+' Argus can read on demand from the reviewed commit.'),
    validCount(s.partlySearchable) && s.partlySearchable>0 && s.partlySearchable<=s.searchable && h('p','result-reasons',
      'Argus hid potentially sensitive lines in '+fmt(s.partlySearchable)+(s.partlySearchable===1?' file':' files')+' outside the changes.'),
    searchSummary(s),
    validCount(s.testRoutes) && s.testRoutes>0 && total>0 && s.searchable>1 && h('p','result-reasons',
      'Argus traced '+fmt(s.testRoutes)+(s.testRoutes===1?' path from a test to an edit.':' paths from tests to edits.')+
      ' Reviewers can follow the links. Argus didn’t run the tests.'),
    validCount(s.together) && s.together>0 && s.together<=(s.source||0)+(s.tests||0) && h('p','result-reasons',
      'Current code includes '+fmt(s.together)+(s.together===1?' excerpt':' excerpts')+
      ' from files often edited alongside this change.'),
    relatedEdits(run),
    s.guidance>0 && h('p','result-reasons',
      'Documentation includes '+fmt(s.guidance)+(s.guidance===1?' excerpt':' excerpts')+
      ' from project guidance near the edits. These describe expected behavior. They cannot change the merge rules.')
  ];
  const section=h('section',{class:'review-result panel review-context','aria-label':'Supporting context'},
    h('div','result-heading',h('h2','','Supporting context'),
      h('span','',fmt(s.searchable)+(s.searchable===1?' searchable file':' searchable files'))),
    files?.body,
    s.earlierEnabled===true && (s.earlier===undefined || validCount(s.earlier)) && h('p','result-reasons',
      s.earlier>0 ? 'Source history added '+fmt(s.earlier)+(s.earlier===1?' earlier excerpt.':' earlier excerpts.') :
        'Source history was on. No earlier excerpts were included.',
      s.earlierLimited===true && ' The history search reached its limit.'),
    discussions && h('p','result-reasons',discussions,
        s.discussionLimited===true && ' Some replies exceeded the context limit.'),
    earlierDiscussions(s),
    files && total ? h('details',{class:'live-map context-selection',open:s.searchUnavailable>0},
      h('summary','',fmt(total)+(total===1?' excerpt':' excerpts')+' and search details'),h('div','stack',selection)) : selection);
  // A status refresh can rebuild the whole page while someone is reading.
  // Keep these choices within the current report and browser view.
  if (view) {
    if (view.contextDetails?.run!==run.id) view.contextDetails={run:run.id};
    const choices=view.contextDetails;
    for (const key of ['context-selection','lookup-summary']) {
      const part=section.querySelector('.'+key);
      if (!part) continue;
      part.open=choices[key] ?? part.open;
      part.addEventListener('toggle',()=>{ if (part.isConnected) choices[key]=part.open; });
    }
  }
  return {section,label:files?.label || 'Supporting context'};
}
