import {h, icon, anchor, fmt} from './ui.js';
import {pendingSupply} from './revision.js';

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

function verdict(run,newer,urgent) {
  if (['merged','closed'].includes(run.pullState)) return ['Archived report',
    'This pull request is '+run.pullState+'. The report describes the revision reviewed at the time.','neutral'];
  if (newer || run.pullState==='outdated') return ['Earlier review',
    'These findings belong to an earlier run. Check the latest revision before acting on them.','neutral'];
  if (terminal.has(run.status)) return terminal.get(run.status);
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

export function reviewOutcome(run,newer,sections) {
  const findings = run.findings || [];
  const urgent = findings.filter(item => ['high','critical'].includes(item.severity)).length;
  const [title,instruction,tone] = verdict(run,newer,urgent);
  const glyph = tone==='green' ? 'check' : ['blue','neutral'].includes(tone) ? 'info' : 'warning';
  const c = run.coverage;
  const measured = c?.paths>0 && Number.isSafeInteger(c.paths) && Number.isSafeInteger(c.verified) &&
    c.verified>=0 && c.verified<=c.paths;
  const historical = newer || ['closed','merged','outdated'].includes(run.pullState);
  const rules = run.policyFailures?.length;
  return h('section',{class:'outcome panel '+tone,'aria-label':'Review outcome'},
    h('div','outcome-heading',h('span','outcome-icon',icon(glyph,20)),
      h('div','stack',h('h2','',title),h('p','',instruction)),
      newer && anchor('reviews/'+encodeURIComponent(newer.id),'View latest review','button small','reviews')),
    h('div','outcome-jumps',
      findings.length>0 && jump(sections.findings,'reviews',count(findings.length,'saved finding')+(urgent?' · '+fmt(urgent)+' high or critical':'')),
      jump(sections.concerns,'warning',count(run.unresolved,'unconfirmed concern')),
      rules>0 && jump(sections.rules,'shield',count(rules,'unmet rule')),
      !historical && pendingSupply(run) && jump(sections.safety,'shield','Verify changes'),
      run.discussionGate && discussionStatus(run.discussionGate).blocked && jump(sections.gate,'branch','Discussion requirements'),
      measured && jump(sections.coverage || sections.details,'activity',fmt(c.verified)+' of '+fmt(c.paths)+' paths verified'),
      jump(sections.details,'clock','Run details and usage')));
}
