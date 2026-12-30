import {h, icon, anchor, fmt} from './ui.js';
import {pendingSupply,coverageCaution} from './revision.js';

// These are the PR-wide counts captured by the merge check. The per-finding
// discussion sync describes a different scope and can be more recent.
export function discussionStatus(gate) {
  const {total,open,missingReasons} = gate;
  const unavailable = gate.unavailable || ![total,open,missingReasons].every(n => Number.isSafeInteger(n) && n>=0) ||
    open>total || missingReasons>total;
  return {unavailable,blocked:unavailable || open>0 || missingReasons>0};
}

const count = (n, noun) => fmt(n)+' '+noun+(n===1?'':'s');
const terminal = new Map([
  ['failed', ['Review failed','Read the error before retrying. The review did not finish.','red']],
  ['partial', ['Some changes still need review','Check the reported coverage and inspect the remaining changes.','amber']],
  ['canceled', ['Review canceled','This run stopped before it could finish.','neutral']],
  ['skipped', ['Review skipped','Check the run details to see why Argus skipped this review.','neutral']]
]);

// The earlier single-pass reviewer required its entire roster to return
// parseable answers. Parallel reviews use per-file agreement instead.
export function replyShortfall(run) {
  if (run.status!=='failed' || run.message!=='A model group returned too few usable independent reviews.' ||
      run.panel || run.coverage?.parallel || run.coverage?.started!==1 || run.coverage.verified!==0 ||
      !Array.isArray(run.teams) || !run.teams.length) return '';
  let expected=0, replies=0, usable=0;
  for (const team of run.teams) {
    if (!team || ![team.requested,team.responded,team.usable].every(Number.isSafeInteger) ||
        team.requested<1 || team.responded>team.requested || team.usable<0 || team.usable>team.responded) return '';
    expected+=team.requested;
    replies+=team.responded;
    usable+=team.usable;
  }
  if (!Number.isSafeInteger(expected) || expected<8 || expected!==run.team || usable>=expected) return '';
  const received=replies===expected ? 'All '+fmt(expected)+' reviewers replied.' :
    fmt(replies)+' of '+fmt(expected)+' reviewers replied.';
  return received+' Argus could use '+fmt(usable)+' of the '+fmt(expected)+' assessments required for this pass.'+
    (usable<replies ? ' This run didn’t save individual rejection reasons.' : '');
}

function verdict(run,newer,urgent,sections) {
  if (['merged','closed'].includes(run.pullState)) return ['Archived report',
    'This pull request is '+run.pullState+'. The report describes the revision reviewed at the time.','neutral'];
  if (newer || run.pullState==='outdated') return ['Earlier review',
    'These findings belong to an earlier run. Check the latest revision before acting on them.','neutral'];
  if (sections.shortfall) return ['Too few usable reviews',sections.canRerun ?
    'Check the diff or choose Run again to preview a new review.' : 'Check the unverified changes manually.','red'];
  if (terminal.has(run.status)) {
    const [title,next,tone]=terminal.get(run.status);
    const c=run.coverage;
    const rejected=run.status==='partial' && c?.parallel && !c.stop && Number.isSafeInteger(c.rejected) &&
      c.rejected>0 && c.rejected<=c.started && c.verified<c.paths;
    return [title,coverageCaution(run) || (rejected ?
      fmt(c.rejected)+(c.rejected===1?' pass':' passes')+' fell short of independent verification. Check the remaining changes and the worker replies.' : next),tone];
  }
  if (run.status!=='completed') return ['Review status unavailable','Check the run details for this revision.','neutral'];

  const gate = run.discussionGate && discussionStatus(run.discussionGate);
  const failed = run.gateConclusion==='failure';
  const blocked = failed || run.gateConclusion==='action_required';
  const rules = run.policyFailures?.length;
  const next = rules ? 'Check '+(rules===1?'the unmet path rule':'the unmet path rules')+' against the changed files.' :
    pendingSupply(run) ? 'Verify the dependency or build changes for these commits.' :
    gate?.unavailable ? 'Check GitHub access and rerun the review to verify discussion status.' :
    gate?.blocked ? 'Check the required replies and resolutions across all revisions.' :
    run.gateConclusion==='action_required' && run.unresolved>0 ?
      'Inspect the unconfirmed concerns and rerun the review. Resolving GitHub threads alone cannot clear this check.' :
    urgent ? 'Start with the high or critical findings and verify the cited lines.' :
    run.unresolved ? 'Inspect the locations that lacked independent agreement.' :
    run.findings?.length ? 'Check the findings against the reviewed commit.' :
    'Check the saved result and the branch rules on GitHub.';
  if (blocked) return [failed?'Merge check failed':'Merge check needs action',next,failed?'red':'amber'];
  if (rules || pendingSupply(run) || gate?.blocked) return ['Manual checks remain',next,'amber'];
  if (run.gateConclusion==='cancelled') return ['Merge check canceled','Confirm whether this revision needs a new check.','amber'];
  if (run.gateConclusion==='success' && (run.findings?.length || run.unsavedFindings || run.unresolved)) {
    return ['Merge check passed',run.unresolved ?
      'Unconfirmed concerns were advisory for this check. Inspect the cited lines before merging.' :
      'This check passed with findings below the threshold. Review the remaining findings.', 'blue'];
  }
  if (run.findings?.length || run.unsavedFindings || run.unresolved) return ['Review the evidence',next,urgent?'orange':'blue'];
  if (!Array.isArray(run.findings)) return [run.gateConclusion==='success'?'Merge check passed':'Review finished',
    'Finding details are unavailable. Check the reviewed revision and coverage before relying on this report.','neutral'];
  if (run.gateConclusion==='success') return ['Merge check passed','This result covers the reviewed revision. Check the other branch requirements on GitHub.','green'];
  return ['Review finished','Argus recorded no findings. Check coverage and the latest GitHub revision.','neutral'];
}

// Jump without changing the hash route, losing filters or requesting a new report.
function jump(target, glyph, text) {
  if (!target) return null;
  const go = () => {
    if (target.matches('details')) target.open = true;
    target.tabIndex = -1;
    target.focus({preventScroll:true});
    target.scrollIntoView({block:'start'});
  };
  return h('button',{type:'button',onclick:go},icon(glyph,15),text,icon('down',13));
}

const simulated=new Map([
  ['success',['Pass','green']],['failure',['Fail','red']],['action_required',['Needs action','amber']]
]);

// A comparison is available only when the service retained enough evidence.
// The historical verdict always comes from the stored GitHub conclusion.
function compareChecks(run,view) {
  const values=run.checkComparison;
  if (!values || !simulated.has(run.gateConclusion) || run.status!=='completed' ||
      !['all','high','all-strict','high-strict'].every(k=>simulated.has(values[k]))) return null;
  const cell=mode=>{
    const [text,tone]=simulated.get(values[mode]);
    return h('td','',h('span',{class:'badge '+tone},text));
  };
  const row=(label,mode)=>h('tr','',h('th',{scope:'row'},label),cell(mode),cell(mode+'-strict'));
  const canPass=values.all==='success' || values.high==='success';
  const guidance=run.gateConclusion!=='success' && canPass ?
    'A passing example leaves the original result unchanged. Run a new review to check the current revision.' :
    !canPass ? 'Every option still needs attention. Check the findings, safeguards and discussions.' :
    'Comparing options leaves the project and the original GitHub result unchanged.';
  const details=h('details',{class:'check-comparison',open:view?.comparedRun===run.id},
    h('summary','','Compare merge rules'),
    h('div','comparison-grid',
      h('div','stack',
        h('strong','','Same review, different thresholds'),
        h('p','','These examples apply today’s checks to the saved evidence and discussions. Strict mode also blocks on unconfirmed concerns at the selected severity.'),
        h('p','',guidance)),
      h('table',{'aria-label':'Merge check examples'},
        h('thead','',h('tr','',['Severity','Confirmed only','Strict'].map(label=>h('th',{scope:'col'},label)))),
        h('tbody','',row('Any severity','all'),row('High or critical','high')))));
  details.addEventListener('toggle',()=>{
    if (details.isConnected && view) view.comparedRun=details.open?run.id:null;
  });
  return details;
}

export function reviewOutcome(run,newer,sections,view) {
  const findings = run.findings || [];
  const urgent = findings.filter(item => ['high','critical'].includes(item.severity)).length;
  const [title,instruction,tone] = verdict(run,newer,urgent,sections);
  const glyph = tone==='green' ? 'check' : ['blue','neutral'].includes(tone) ? 'info' : 'warning';
  const c = run.coverage;
  const measured = c?.paths>0 && Number.isSafeInteger(c.paths) && Number.isSafeInteger(c.verified) &&
    c.verified>=0 && c.verified<=c.paths;
  const historical = newer || ['closed','merged','outdated'].includes(run.pullState);
  const rules = run.policyFailures?.length;
  const knownEmpty=run.status==='completed' && Array.isArray(run.findings) &&
    !findings.length && !run.unsavedFindings;
  return h('section',{class:'outcome panel '+tone,'aria-label':'Review outcome'},
    h('div','outcome-heading',h('span','outcome-icon',icon(glyph,20)),
      h('div','stack',h('h2','',title),
        sections.shortfall && h('p','',sections.shortfall),
        h('p','',instruction),sections.timing),
      newer && anchor('reviews/'+encodeURIComponent(newer.id),'View latest review','button small','reviews')),
    h('div','outcome-jumps',
      findings.length>0 && jump(sections.findings,'reviews',count(findings.length,'saved finding')+(urgent?' · '+fmt(urgent)+' high or critical':'')),
      knownEmpty && run.unresolved>0 && jump(sections.findings,'reviews','0 confirmed findings'),
      jump(sections.concerns,'warning',count(run.unresolved,'unconfirmed concern')),
      rules>0 && jump(sections.rules,'shield',count(rules,'unmet rule')),
      !historical && pendingSupply(run) && jump(sections.safety,'shield','Verify changes'),
      run.discussionGate && discussionStatus(run.discussionGate).blocked && jump(sections.gate,'branch','Discussion requirements'),
      run.status!=='completed' && run.gateConclusion==='action_required' && jump(sections.check,'branch','GitHub · Action required'),
      measured && jump(sections.omissions || sections.coverage || sections.details,'activity',
        (c.paths===1 ? c.verified===1?'1 file verified':'1 file unverified' : fmt(c.verified)+' of '+fmt(c.paths)+' paths verified')+
        (sections.omissions?' · View gaps':'')),
      jump(sections.sources,'file','Supporting context'),
      jump(sections.details,'clock','Run details and usage')),
    compareChecks(run,view));
}
