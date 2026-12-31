import {h, icon, anchor, sourceURL, button, badge, modal, note, panel, fmt, table, field, relative} from './ui.js';
import {changeSize, pastUsage, priorWorkload, reviewerPlan} from './workload.js';
import {reviewStartHint} from './automation.js';
import {localComparison} from './localreport.js';

const commit = /^[0-9a-f]{40}([0-9a-f]{24})?$/i;
const endpoint = project => 'projects/' + encodeURIComponent(project.id);
const restriction = 'Approval covers this revision. Project memory is excluded.';
const localFindings = 'Findings stay local. GitHub can receive a generic merge check.';
function restrictedReportHelp(threads) {
  const scope = threads ?
    'Argus updates one PR summary. Each screened finding gets a discussion on the diff with its title and file link. Argus groups new threads in one review and reuses matches without reopening them. ' :
    'Argus updates one report in the GitHub PR conversation with screened finding titles and file links. ';
  return scope + 'The report flags partial coverage and excludes source code and raw model responses.';
}
const archived = new Map([['merged','PR merged'],['closed','PR closed'],['outdated','Earlier revision']]);
const hasRemovedTests = run => Number.isSafeInteger(run.removedTestCount) && run.removedTestCount > 0;
const ruleNames = new Map([
  ['all','Any confirmed finding'],['high','Confirmed high or critical findings'],
  ['all-strict','Strict · Any severity'],['high-strict','Strict · High or critical']
]);
const decisions = new Map([
  ['passed',['success','Check passed']],
  ['incomplete',['neutral','Not blocking']],
  ['interrupted',['neutral','Not blocking']],
  ['rules',['failure','Rule failed']],
  ['finding',['failure','Finding blocked check']],
  ['strict',['action_required','Strict mode blocked check']],
  ['discussion_access',['action_required','Threads unverified']],
  ['discussions',['action_required','Check discussions']]
]);

// Show the decision recorded on delivery. Settings, discussion syncs and
// hypothetical comparisons can all change after the check finishes.
export function recordedCheck(run) {
  const {mode,reason}=run.checkDecision || {};
  const rule=ruleNames.get(mode);
  const result=decisions.get(reason);
  if (!['completed','failed','partial'].includes(run.status) || !rule || !result || result[0]!==run.gateConclusion) return null;
  if (reason==='passed' && run.status!=='completed' || reason==='incomplete' && run.status!=='partial' ||
      reason==='interrupted' && run.status!=='failed') return null;
  const strict=mode.endsWith('-strict');
  if (reason==='strict' && !strict) return null;
  const any=mode==='all' || mode==='all-strict';
  const includes=level=>['critical','high'].includes(level) || (any && ['medium','low'].includes(level));
  return {mode,reason,rule,strict,includes,label:result[1]};
}

// Keep GitHub delivery separate from the review's findings and coverage.
// An actual conclusion always takes precedence over a delivery warning.
export function checkProblem(run) {
  if (!run.number || run.gateConclusion || !['completed','partial','failed'].includes(run.status)) return null;
  if (run.checkProblem==='start' && run.status==='failed') return {
    label:'Check start not confirmed',
    action:'Look for Argus / review on GitHub. If it’s missing, check that the GitHub App can write checks.'
  };
  if (run.checkProblem==='finish') return {
    label:'GitHub check not confirmed',
    action:'Open Checks on GitHub before retrying. If Argus / review finished for this commit, follow that result.'
  };
  return null;
}

export function checkLabel(run) {
  const decision=recordedCheck(run);
  if (decision) return decision.label;
  const label = {success:'Check passed', neutral:'Not blocking', failure:'Check failed', action_required:'Action required', cancelled:'Check canceled'};
  return label[run.gateConclusion] || checkProblem(run)?.label ||
    (run.policyFailures?.length ? 'Safeguard failed' : '');
}
// A completed set of passes can still leave unsupplied files.
export function finishedWithGaps(run) {
  const c=run.coverage;
  return run.status==='partial' && c?.completed>0 && c.completed===c.planned-(c.repacked||0) &&
    c.verified<c.paths && !c.stop;
}

const omissionReasons = new Map([
  ['binary','Binary or non-UTF-8 file'],
  ['size','File or PR exceeded the byte limit'],
  ['lines','Change exceeded the line limit'],
  ['wide','One required line is too long for the reviewer to see in full'],
  ['missing','Git listed this file but couldn’t return its contents'],
  ['diff','Git diff exceeded the review limit'],
  ['unsupported','Unsupported file type, such as a symbolic link'],
  ['withheld','Withheld by the privacy filter'],
  ['redacted','Possible credential hidden. Check this line and the rest of the file locally.'],
  ['incomplete','Incomplete change evidence'],
  ['unverified','Review did not verify this path']
]);
const gapReasons = new Map([
  ['search','The review stopped while looking for supporting code'],
  ['review','The independent review stopped before Argus could verify the answers'],
  ['panel','Too few valid independent reviews to run the final check'],
  ['final','Reviewers returned answers, but the final check failed'],
  ['readers','Too few independent reviewers checked this file'],
  ['wrong_path','The final reviewer named a different file. A new review can try again.'],
  ['lead','The final reviewer didn’t confirm this file'],
  ['line','Argus couldn’t verify a cited line'],
  ['outside_edit','Argus read the change, but a reviewer cited a line outside the reviewed edits.'],
  ['blank_quote','Argus read the change, but a reviewer cited a blank line.'],
  ['long_quote','Argus read the change, but a reviewer cited a line too long to quote.']
]);

export const reviewTimedOut=run=>run?.status==='partial' && run.coverage?.stop==='Argus reached the review time limit.';

export function partlyReviewed(c) {
  return Number.isSafeInteger(c?.reviewedInPart) && c.reviewedInPart>0 &&
    Number.isSafeInteger(c.redacted) && c.reviewedInPart<=c.redacted &&
    c.redacted<=c.paths-c.verified ? c.reviewedInPart : 0;
}

export function privacySummary(c) {
  const count=partlyReviewed(c);
  if (!count) return '';
  return 'Argus reviewed '+fmt(count)+(count===1?' file':' files')+' in part. The privacy filter hid lines that may contain credentials.';
}

export function binarySummary(c) {
  if (!Number.isSafeInteger(c?.binary) || c.binary<=0 || !Number.isSafeInteger(c.paths) ||
      !Number.isSafeInteger(c.verified) || c.verified<0 || c.paths-c.verified!==c.binary || c.excluded!==0 || c.stop) return '';
  if (c.previewFiles===c.binary && (c.desktopFiles??0)===0) {
    const files=c.binary===1?'one binary file. Its name suggests an image or PDF':fmt(c.binary)+' binary files. Their names suggest images or PDFs';
    return 'Argus skipped '+files+'. Check the previews in Files changed. A retry skips the same content.';
  }
  if (c.desktopFiles!==c.binary || (c.previewFiles??0)!==0) return '';
  return 'Argus skipped '+fmt(c.binary)+(c.binary===1?' binary file that looks':' binary files that look')+
    ' like desktop metadata. Check whether '+(c.binary===1?'it belongs':'they belong')+' in this PR.';
}

export function missingSourceSummary(c) {
  if (!Number.isSafeInteger(c?.paths) || !Number.isSafeInteger(c.verified) || c.verified<0 ||
      !Number.isSafeInteger(c.missing) || c.missing<=0 || c.missing!==c.paths-c.verified ||
      c.missing!==c.excluded || c.redacted || c.withheld || c.binary || c.unsupported || c.overLimit) return '';
  return 'Git couldn’t return '+fmt(c.missing)+(c.missing===1?' file.':' files.')+' You can retry the review to fetch the missing code.';
}

// A fresh approval never transfers coverage from the previous run. Only
// describe gaps supported by a partial report's own evidence.
export function coverageCaution(run) {
  const c=run?.coverage;
  if (run?.status!=='partial' || !Number.isSafeInteger(c?.paths) || !Number.isSafeInteger(c.verified) ||
      c.verified<0 || c.verified>=c.paths) return '';
  const reasons=new Set(Array.isArray(c.omissions)?c.omissions.map(item=>item?.reason):[]);
  const missing=binarySummary(c) || missingSourceSummary(c);
  if (missing) return missing;
  const problem=privacySummary(c) || (reasons.has('withheld') || reasons.has('redacted') || c.withheld>0 || c.redacted>0 ?
    'Argus withheld content that looks like a credential from the model.' :
    c.overLimit>0 || ['size','lines','diff','wide'].some(reason=>reasons.has(reason)) ? 'Part of the change exceeded a review limit.' :
    c.unsupported>0 || reasons.has('unsupported') ? 'Argus skipped unsupported file types.' :
    c.binary>0 || reasons.has('binary') ? 'Argus skipped binary or non-UTF-8 files.' :
    c.excluded>0 || reasons.has('incomplete') ? 'Some changes could not be supplied in full.' : '');
  if (problem) return problem+' Check the diff. A retry on the same revision may leave the same gaps.';
  if (c.finalFailures>0 && c.finalFailures<=c.rejected) return 'Reviewers returned answers, but a final check failed. A new review can try again.';
  return reviewTimedOut(run) ? 'Argus ran out of time. A new review starts over.' : '';
}

// Show only the local, screened path labels and fixed reason text. The server
// can omit labels even when it counted the corresponding paths.
export function omittedPaths(coverage) {
  if (!Array.isArray(coverage?.omissions)) return [];
  return coverage.omissions.filter(item => omissionReasons.has(item?.reason) &&
    typeof item.path === 'string' && item.path.length && item.path.length <= 512 &&
    !/[<>:\\\p{C}]/u.test(item.path) && !/www\./i.test(item.path) &&
    item.path.split('/').every(part=>part && part!=='.' && part!=='..'));
}
const screeningReasons=new Map([
  ['assignment','A field appeared to set a password or token. The AI skipped this file.'],
  ['boundary','Argus couldn’t tell where a private value ended. The AI skipped this file.'],
  ['private_path','A privacy rule matched. Argus can’t review just part of a file at this path.'],
  ['file_type','A privacy rule matched. Argus can’t review just part of this file type.'],
  ['example','Argus can only hide whole code examples in new Markdown files. The AI skipped this file.'],
  ['additional_match','Other text still matched a privacy rule after Argus hid the flagged lines. The AI skipped this file.'],
  ['format','A value matched a credential format. The AI skipped this file.'],
  ['removed','A removed line may contain a credential. The AI skipped this file.']
]);
const hiddenReasons=new Map([
  ['blocks','Argus hid a whole declaration or code example starting here. Other edits were available for review.'],
  ['tail','Argus couldn’t tell where a private value ended. It hid this line and everything after it.'],
  ['rows','Argus hid lines that appeared to set passwords or tokens. Reviewers could still see other edits.']
]);
const binaryReasons=new Map([
  ['image','Looks like an image. Check the preview for changes to size, cropping and color.'],
  ['pdf','Looks like a PDF. Compare the page count and layout in the previews.'],
  ['finder','This looks like macOS folder settings. Argus skipped the binary contents.'],
  ['thumbnails','This looks like a Windows thumbnail cache. Argus skipped the binary contents.']
]);
export function omissionReason(item) {
  const reasons=item.reason==='unverified'?gapReasons:item.reason==='withheld'?screeningReasons:
    item.reason==='redacted'?hiddenReasons:item.reason==='binary'?binaryReasons:null;
  return reasons?.get(item.cause) || omissionReasons.get(item.reason);
}

export function coverageOmissions(run) {
  const coverage = run.coverage;
  const items = omittedPaths(coverage);
  if (!items.length) return null;
  const total = coverage.paths - coverage.verified;
  const shown = fmt(items.length) + (total > items.length ? ' of ' + fmt(total) : '');
  const screened=item=>item.reason==='withheld' || item.reason==='redacted';
  const withheld=items.some(screened);
  function location(item) {
    const line=screened(item) && Number.isSafeInteger(item.line) && item.line>0 && item.line<=400000 ? item.line : 0;
    const path=h('code','',item.path+(line?':'+line:''));
    if (item.reason==='unsupported') return path;
    const whole=['size','lines','diff','wide','missing'].includes(item.reason);
    const source=whole && item.source===undefined ? run.head : item.source;
    const file=whole || item.reason==='unverified' || Boolean(item.source);
    const href=file ? sourceURL(run.repo,source,item.path) : sourceURL(run.repo,run.head,item.path,line);
    if (!href) return path;
    const title=!file?'Open line in the reviewed revision':source===run.head?'Open file in the reviewed revision':'Open file before deletion';
    return h('a',{href,
      class:'omission-link',target:'_blank',rel:'noopener noreferrer',title},path);
  }
  const inline=run.status==='partial' && run.number>0 && items.length===total && total<=3 &&
    items.every(item=>['size','lines','diff','wide','missing','unsupported','binary'].includes(item.reason) ||
      item.reason==='unverified' && (item.source || gapReasons.has(item.cause)));
  const list=h('ul',{class:'revision-categories',tabindex:inline?undefined:0,'aria-label':'Paths without verified coverage'},
    items.map(item=>h('li','',location(item),h('span','',omissionReason(item)))));
  if (inline) return {inline:h('div','coverage-omissions inline-gaps',list)};
  return {details:h('details','coverage-omissions discussion-details',
    h('summary','','Paths without verified coverage · ' + shown + ' shown'),
    withheld && h('p','result-reasons',
      'Argus could read the file. The privacy filter kept a possible credential away from the AI. ',
      'Check the diff locally. Variable names and test data can also trigger this rule. Retrying the same change won’t reveal hidden text.'),
    list)};
}

export const validRunId = id => typeof id === 'string' && id && id.trim() === id && new TextEncoder().encode(id).length <= 128;

function priorResult(run) {
  const problem=checkProblem(run);
  if (problem) return problem.label;
  if (run.status === 'completed') return checkLabel(run) || 'Completed';
  if (run.gateConclusion==='neutral') return (run.status==='partial'?'Partial review':'Review failed')+' · Not blocking';
  if (recordedCheck(run)) return checkLabel(run);
  return {failed:'Review failed',partial:'Partial coverage',
    cancelled:'Review canceled',canceled:'Review canceled'}[run.status] || 'Earlier review';
}

// The dashboard lists runs newest first. Only a finished report can claim a
// revision match. A running job may still be reading the base from GitHub.
// Neither hint grants approval.
export function reviewHistoryFor(runs,project,revision) {
  if (!project) return [];
  const samePull = runs.filter(r => r.projectId === project.id && r.repo === project.repo &&
    r.number === revision.number && validRunId(r.id));
  const running = samePull.find(r=>r.status==='running');
  const queued = samePull.find(r=>r.status==='queued');
  const prior = commit.test(revision.head) && commit.test(revision.base) && revision.baseRef &&
    samePull.find(r => r.status!=='running' && r.status!=='queued' &&
      r.head===revision.head && r.base===revision.base && r.baseRef===revision.baseRef);
  return [
    running && {run:running,label:'PR review',result:'In progress',action:'View progress'},
    queued && {run:queued,label:'PR review',result:'Queued',action:'View queued job'},
    prior && {run:prior,label:'Same commits',result:priorResult(prior),action:'Open report'}
  ].filter(Boolean);
}

function reviewHistory(history,paid,dialog,leave) {
  const caution=coverageCaution(history.find(({run})=>run.status==='partial')?.run);
  function entry({run,label,result,action}) {
    const link = anchor('reviews/'+encodeURIComponent(run.id),action,'text-link');
    link.addEventListener('click',event => {
      if (dialog.hasAttribute('aria-busy')) return event.preventDefault();
      if (!event.ctrlKey && !event.metaKey && !event.shiftKey && !event.altKey && event.button === 0) leave();
    });
    return h('div','',
      h('strong','inline',icon('clock',16),label,badge(result,'neutral',false)),
      h('div','inline',link,relative(run.createdAt)),
      run.finishedAt && pastUsage(run));
  }
  return h('div','revision-history',
    history.map(entry),
    caution && h('p','',caution),
    history.some(({run})=>run.status==='queued'||run.status==='running') &&
      h('p','','Starting again replaces any waiting review for this PR. A running review can finish first.'),
    h('p','',paid ? 'Another review can incur new charges.' : 'Another review can use more Astra quota.',
      ' Settings may have changed.'));
}

// Old checks still have their recorded GitHub result. Only a new review
// can publish a decision under the current rules.
export function oldBuildCheck(run) {
  return run.status === 'completed' && run.gateConclusion === 'action_required' && !run.supplyReviewed &&
    !run.policyFailures?.length && run.supplyChain?.length > 0 &&
    (run.supplyInventory === true || run.message?.includes('Independent supply chain verification is required.'));
}

const earlierChecks = new Map([
  ['full_diff','Full revision'], ['publishers','Package publishers'], ['versions_integrity','Versions and integrity'],
  ['registries','Registry configuration'], ['build_sources','Build and release sources'],
  ['imported_code','Imported code'], ['path_list','Complete path list']
]);

function previousDecision(run) {
  if (!run.supplyReviewed) return null;
  const checks = run.supplyChecks;
  const known = Array.isArray(checks) && checks.length > 0 && checks.length <= earlierChecks.size &&
    new Set(checks).size === checks.length && checks.every(id => earlierChecks.has(id));
  return h('details','discussion-details',
    h('summary','','Earlier manual verification'),
    h('p','','Recorded for this review only. Prior run ',h('code','',run.supplyReviewed)),
    known ? h('ul',{class:'supply-record','aria-label':'Recorded verification checks'},
      checks.map(id => h('li','',icon('check',15),earlierChecks.get(id)))) :
      h('small','','Details are unavailable for this record.'));
}

function declarationHelp(rows) {
  return h('p','panel-copy','Selected declarations include npm, Go and Python requirements, plus supported Dockerfile and Containerfile ',
      h('code','','FROM'),' instructions and literal GitHub Actions steps. File labels may differ from the original names.',
      rows.some(row => row.section === 'uses') && [' For action steps, ',h('code','','commit'),
        ' denotes a full commit reference. A changed reference does not verify the publisher or the commit.'],
      rows.some(row => row.section === 'FROM') && [' Digest-only images show ',h('code','','sha256'),
        '. Registry and checksum flags indicate metadata changes. See the diff for the original digest.']);
}

function declarationRows(rows) {
  return rows.map(change => [
      h('div','stack',h('code','',change.package),h('small','',change.section)),
      change.before ? h('code','',change.before) : 'Added',
      change.after ? h('code','',change.after) : 'Removed',
      h('div','stack',h('code','',change.path),
        change.checksumChanged && badge(change.section === 'uses' ? 'Commit reference changed' : 'Checksum changed','amber',false),
        change.registryChanged && badge('Registry changed','amber',false),
        change.count > 1 && h('small','',fmt(change.count) + ' entries'))
    ]);
}

// A test reference counts only when its deletion was confirmed in the same
// commits. Other script changes appear separately.
function removedTestNote(run,ctx,history = archived.has(run.pullState)) {
  if (!hasRemovedTests(run)) return null;
  const count = run.removedTestCount;
  const current = !history;
  return h('p','panel-copy revision-scripts',
    'The npm test script changed only to remove references to ' + fmt(count) +
      (count === 1 ? ' deleted JavaScript test file.' : ' deleted JavaScript test files.'),
    current && ' Check whether other tests cover the same behavior. ',
    current && ctx && !run.supplyChain?.length && revisionDiff(ctx,run));
}

function declarationSummary(run) {
  const result = run.dependencies;
  const count = run.scriptOnlyCount;
  const messages = [];
  if (Number.isSafeInteger(count) && count > 0) {
    const files = fmt(count) + (count === 1 ? ' package.json file' : ' package.json files');
    messages.push(hasRemovedTests(run) ? 'Other npm script edits in ' + files + ' count as build automation.' :
      'Only npm scripts changed in ' + files + '. These changes count as build automation.');
  }
  if (result && !result.changes?.length) {
    if (result.total > 0) messages.push('No version details to display.');
    else if (!hasRemovedTests(run)) messages.push('No dependency version changes were parsed.');
    if (result.partial) messages.push('Some declarations could not be compared.');
  }
  return messages.length ? h('p','panel-copy revision-scripts',messages.join(' ')) : null;
}

// A saved comparison must keep pointing at the two commits reviewed here,
// even if the branch moved. Never link a sample path as the entire change.
function revisionDiff(ctx,run) {
  if (ctx.demo || !/^[a-z0-9_-]+\/[a-z0-9_.-]+$/i.test(run.repo) || !commit.test(run.head) || !commit.test(run.base)) return null;
  return h('a',{class:'text-link',target:'_blank',rel:'noopener noreferrer',
    href:'https://github.com/'+run.repo+'/compare/'+run.base+'...'+run.head},
    'Compare commits',icon('external',14));
}

function categoryList(rows) {
  // Older category descriptions contained retired instructions. Only show
  // the saved category and example path, which are stable across versions.
  return h('ul',{class:'revision-categories','aria-label':'Dependency and build files'},
    rows.map(row => h('li','',h('strong','',row.name),row.path && h('code','',row.path))));
}

function declarationDetails(ctx,run,historical = false) {
  const result=run.dependencies;
  const rows=Array.isArray(result?.changes) ? result.changes : [];
  if (!rows.length) return declarationSummary(run);
  // Make metadata changes and incomplete coverage visible without expanding
  // an extensive table on every run. Keep short diffs immediately readable.
  const order = row => row.registryChanged ? 0 : row.checksumChanged ? 1 : 2;
  const sorted=[...rows].sort((a,b)=>order(a)-order(b));
  const count=fn=>rows.filter(fn).length;
  const registries=count(r=>r.registryChanged);
  const digests=count(r=>r.checksumChanged && r.section!=='uses');
  const refs=count(r=>r.checksumChanged && r.section==='uses');
  const flag=(n,label)=>n>0 && h('span','',fmt(n)+' '+label+(n===1?'':'s'));
  const limit=rows.length>5;
  const open=limit && ctx.view.expandedDependencies===run.id;
  const body=h('div',{hidden:limit && !open},
    table(['Dependency','Before','After','File label and changes'],declarationRows(sorted),'delta-table'),
    !historical && declarationHelp(sorted));
  const toggle=limit && button(open?'Hide changes':'Show changes',()=>{
    body.hidden=!body.hidden;
    toggle.textContent=body.hidden?'Show changes':'Hide changes';
    toggle.setAttribute('aria-expanded',String(!body.hidden));
    ctx.view.expandedDependencies=body.hidden ? null : run.id;
  },null,'small quiet');
  if (toggle) toggle.setAttribute('aria-expanded',String(open));
  return h('section','dependency-delta revision-changes',
    declarationSummary(run),
    h('div','revision-summary',h('strong','inline','Dependency changes',
      badge(fmt(rows.length)+(result.total>rows.length?' of '+fmt(result.total):'')+' parsed','neutral',false)),
      toggle),
    (registries+digests+refs)>0 && h('p','revision-flags',flag(registries,'registry change'),flag(digests,'checksum change'),flag(refs,'commit reference change')),
    result.partial && h('p','revision-partial','Partial list. Some declarations could not be displayed.'),
    body);
}

// Historical notices reflect the report for this run, even if the project
// policy has changed since the review.
function reportNotice(report) {
  if (report?.failed) return 'Argus could not confirm delivery of the GitHub report.';
  if (report?.threadFailure) return 'GitHub received the summary. Argus could not confirm all inline discussions.';
  if (report?.mode === 'threads') {
    return report.shown > 0 ? 'GitHub discussions include screened titles and file links. Resolving a discussion does not verify a fix.' :
      'Argus posted the summary without new inline discussions.';
  }
  if (report?.mode === 'summary') return 'This update sent counts only and kept existing GitHub discussions.';
  if (report?.mode === 'findings') {
    return report.shown > 0 ? 'Argus shared screened finding titles and file links on the GitHub PR. Source code and raw model responses stay out of the report.' :
      'This update sent no finding titles and kept existing GitHub discussions.';
  }
  return localFindings;
}

export function reviewSafety(ctx, run) {
  const rows = run.supplyChain || [];
  const inputs = rows.length > 0 || hasRemovedTests(run) || run.dependencies?.changes?.length > 0 || run.scriptOnlyCount > 0;
  if (!run.restricted && !run.supplyReviewed && !inputs) return null;
  const history = archived.get(run.pullState);
  const mode=run.restricted && h('div','revision-mode',
    h('strong','inline',icon('shield',15),'Manual approval'),
    h('span','','Approval covers this revision. Project memory is excluded. ',reportNotice(run.githubReport)));
  return panel(inputs ? 'Dependencies and builds' : 'Review scope',
    history && badge('Historical · '+history,'neutral',false),
    rows.length > 0 && h('div','revision-summary revision-next',
      h('p','','One example per category. These files follow the same review rules as other changes.'),
      !history && revisionDiff(ctx,run)),
    rows.length > 0 && categoryList(rows),
    removedTestNote(run,ctx,history), declarationDetails(ctx,run,!!history), previousDecision(run), mode);
}

export function validFixturePaths(paths) {
  return Array.isArray(paths) && paths.length <= 16 && paths.every(path => {
    if (typeof path !== 'string' || path.length > 256 || !path.endsWith('/**')) return false;
    return path.slice(0,-3).split('/').every((part,index) =>
      (index > 0 && part === '*') || (part !== '.' && part !== '..' && /^[A-Za-z0-9._-]+$/.test(part)));
  });
}

function fixtureNotice(paths) {
  if (!paths?.length) return null;
  return note(h('div','stack',
    h('strong','','Excluded from model coverage · '+paths.length+(paths.length===1?' fixture pattern':' fixture patterns')),
    paths.map(path=>h('code','',path)),
    h('span','','Confirm these directories contain only intentional examples. Argus still inventories every change and applies project rules. GitHub reports omit these patterns.')),'amber');
}

async function requestPreview(ctx,project,number,passes = 1,cancel) {
  const expires = Date.now() + 5 * 60 * 1000;
  const preview = await ctx.post(endpoint(project) + '/preview',passes === 1 ? {number} : {number,passes},cancel);
  if (preview?.number !== number || (preview.passes === undefined ? 1 : preview.passes) !== passes ||
      !commit.test(preview.head) || !commit.test(preview.base) ||
      typeof preview.baseRef !== 'string' || !preview.baseRef || typeof preview.private !== 'boolean' || typeof preview.draft !== 'boolean' ||
      typeof preview.restricted !== 'boolean' || typeof preview.allowed !== 'boolean' ||
      (preview.earlierCode !== undefined && typeof preview.earlierCode !== 'boolean') ||
      (preview.discussionContext !== undefined && typeof preview.discussionContext !== 'boolean') ||
      (preview.mergedDiscussions !== undefined && typeof preview.mergedDiscussions !== 'boolean') ||
      (preview.mergedDiscussions && !preview.discussionContext) ||
      (preview.githubReports !== undefined && typeof preview.githubReports !== 'boolean') ||
      (preview.githubThreads !== undefined && typeof preview.githubThreads !== 'boolean') ||
      (preview.fixturePaths != null && !validFixturePaths(preview.fixturePaths)) ||
      (preview.allowed && (!preview.permit || typeof preview.permit !== 'string'))) {
    throw new Error('The server could not confirm this revision. Request a fresh preview.');
  }
  // A settings edit in another tab can change the provider, budget or scope
  // while this dialog holds the original project snapshot.
  if (Boolean(project.earlierCode)!==Boolean(preview.earlierCode) ||
      Boolean(project.discussionContext)!==Boolean(preview.discussionContext) ||
      Boolean(project.mergedDiscussions)!==Boolean(preview.mergedDiscussions) ||
      (project.policyRevision !== undefined || preview.policyRevision !== undefined) &&
      (typeof preview.policyRevision !== 'string' || !preview.policyRevision.trim() ||
       preview.policyRevision !== project.policyRevision)) {
    throw new Error('Project settings changed. Close this dialog, refresh the dashboard and check the latest settings before previewing again.');
  }
  return {preview,expires,passes};
}

// The approval is confined to this dialog. A click consumes it before the
// first asynchronous operation, including when the response is lost.
export async function previewReview(ctx,project,number,sourceDialog,previous,{signal,returnToQueue}={}) {
  const initial = await requestPreview(ctx,project,number,1,signal);
  if (!sourceDialog.open) return;
  const content = h('div','');
  const dialog = modal('Confirm review',content,'revision-dialog');
  let retire;
  const leave = () => {
    retire?.();
    retire = null;
    dialog.close();
  };
  window.addEventListener('hashchange',leave);
  window.addEventListener('pagehide',leave);
  dialog.addEventListener('close',() => {
    retire?.();
    window.removeEventListener('hashchange',leave);
    window.removeEventListener('pagehide',leave);
    returnToQueue?.();
  },{once:true});
  function render({preview,expires,passes}) {
    retire?.();
    let permit = preview.permit, timer;
    delete preview.permit;
    const changed = previous && ['head','base','baseRef'].some(key => previous[key] && previous[key] !== preview[key]);
    previous = {head:preview.head,base:preview.base,baseRef:preview.baseRef};
    const restricted = preview.restricted || !preview.private;
    // A project can change while the PR picker is open. Show the policy
    // attached to this single-use preview instead of the earlier snapshot.
    const publish = restricted && preview.githubReports === true;
    const threads = publish && preview.githubThreads === true;
    const scope = threads ? 'GitHub summary and inline discussions' : 'GitHub report';
    const needsIsolation = restricted && ctx.system.runtime !== 'file-only';
    const allowed = preview.allowed && !needsIsolation;
    const paid = project.models?.length > 0;
    const history = reviewHistoryFor(ctx.runs,project,preview);
    const hint=allowed && !history.length && project.automatic && preview.private && reviewStartHint(ctx,project,preview);
    const provider = paid ? 'Heimdallm · $' + fmt(project.budget) + ' budget' : 'Astra · ChatGPT subscription';
    const limit = allowed && !paid && h('input',{type:'number',min:1,max:1000,step:1,value:passes,
      required:true,inputmode:'numeric',autocomplete:'off','aria-label':'Maximum review passes',
      'aria-describedby':'revision-pass-hint',oninput:editPasses,onchange:editPasses});
    const status = h('div',{class:'form-error',role:'alert',hidden:true});
    const revision = h('div','revision-details',
      h('div','inline',h('strong','inline',icon('reviews'),project.repo + ' #' + number),
        badge(preview.private ? 'Private' : 'Public','neutral',false),
        restricted && badge('Approval required','neutral',false),preview.draft && badge('Draft','neutral',false)),
      changeSize(preview),
      allowed && h('strong','inline revision-audience',icon(restricted?'shield':'eye',16),
        restricted ? publish ? scope : 'Local findings' : 'GitHub comments',
        publish && !preview.private && badge('Publicly visible','amber',false)),
      h('small','','Head commit'), h('code','',preview.head),
      h('small','inline','Base commit · ',h('bdi','',preview.baseRef)), h('code','',preview.base));
    const approve = h('input',{type:'checkbox',required:true,autocomplete:'off',onchange:update});
    const cancel = button('Cancel',() => dialog.close());
    const start = button('Start review',submit,'play','primary');
    const refresh = button('Refresh preview',reload,'refresh','primary');
    start.disabled = true;
    const actions = h('div','dialog-actions',cancel,allowed && start);
    const body = h('div','dialog-content',revision,
      changed && note('The target branch or commits changed since your last view. Check the new head and base before approving.','amber'),
      !ctx.demo && localComparison(preview),
      history.length>0 && reviewHistory(history,paid,dialog,leave),
      hint && note(hint.label+' · '+hint.detail,hint.tone==='amber'?'amber':'blue'),
      !allowed && note(needsIsolation ? 'Review blocked. This project needs an available file-only worker.' :
        'Review blocked. Check the project settings and recheck the review provider in Settings before requesting a new preview.','red'),
      h('div','revision-policy',
        allowed && h('div','',
          h('strong','inline',icon('engine',16),provider+' · '+fmt(project.timeoutMinutes)+' min limit'),
          h('p','','Argus sends the changes and selected code, tests and documentation from this revision to the provider.'),
          preview.earlierCode && h('p','','Source history is on. The provider may also receive earlier versions of changed files, including deleted code.'),
          preview.discussionContext && h('p','','Discussion context is on. The provider may receive earlier Argus titles and short maintainer replies from resolved threads on this PR',
            preview.mergedDiscussions?' and matching lines in merged PRs in this repository. Argus can follow unchanged code to a new line number.':'.'),
          paid && ctx.system.runtime === 'file-only' && reviewerPlan(project,preview),
          paid ? h('p','','Heimdallm automatically runs as many passes as needed. All passes share one budget. Requests in flight can exceed it.') :
            field('Maximum review passes',limit,h('span',{id:'revision-pass-hint'},
              '1–1,000 passes. Large changes may need more than one. Astra uses quota per pass and has no dollar limit.')),
          priorWorkload(ctx,project,preview)),
        restricted ? h('div','',
          h('p','',restriction),h('p','',publish ? restrictedReportHelp(threads) : localFindings)) :
          allowed && h('div','',
            h('p','','Argus can publish comments on GitHub. Eligible project memories may be included.'))),
      allowed && restricted && fixtureNotice(preview.fixturePaths));
    const footer = h('div','revision-footer',
      allowed && h('label','check-field',approve,h('span','',
        h('strong','','I approve reviewing PR #' + number + ' at the head and base shown above.'),
        h('small','',publish && (preview.private ? 'Includes a ' : 'Anyone can read the ') + scope + '. ',
          passes > 1 && 'Up to ' + fmt(passes) + ' Astra passes · ',
          'Single use · Expires by ',h('time',{datetime:new Date(expires).toISOString()},
            new Date(expires).toLocaleTimeString()),'. Changed commits require a fresh preview.'))),
      status,actions);
    content.replaceChildren(body,footer);
    retire = discard;
    dialog.scrollTop = 0;
    if (allowed) timer = setTimeout(() => invalidate('This preview expired.'),Math.max(0,expires-Date.now()));
    else discard();

    function update() {
      start.disabled = !approve.checked || !permit || !allowed;
    }
    function selectedPasses() {
      if (!limit) return 1;
      return /^[0-9]+$/.test(limit.value) && limit.validity.valid ? limit.valueAsNumber : 0;
    }
    function editPasses() {
      if (!dialog.open || !limit.isConnected || dialog.hasAttribute('aria-busy')) return;
      const selected = selectedPasses();
      if (permit && selected === passes) return;
      refresh.disabled = !selected;
      invalidate(selected ? 'The pass limit changed.' : 'Enter a whole number from 1 to 1,000.',false);
    }
    function discard() {
      permit = '';
      clearTimeout(timer);
      approve.checked = false;
      approve.disabled = start.disabled = true;
    }
    function invalidate(message,scroll = true) {
      if (permit) discard();
      if (!dialog.open) return;
      status.textContent = message + ' Request a fresh preview to continue.';
      status.hidden = false;
      if (!refresh.isConnected) actions.replaceChildren(cancel,refresh);
      if (scroll) status.scrollIntoView({block:'nearest'});
    }
    async function reload() {
      if (!dialog.open || !refresh.isConnected || dialog.hasAttribute('aria-busy')) return;
      const selected = selectedPasses();
      if (!selected) return editPasses();
      dialog.setAttribute('aria-busy','true');
      cancel.disabled = refresh.disabled = true;
      if (limit) limit.disabled = true;
      try {
        const next = await requestPreview(ctx,project,number,selected);
        if (dialog.open) render(next);
      } catch (err) {
        status.textContent = err.message;
      } finally {
        cancel.disabled = refresh.disabled = false;
        if (limit) limit.disabled = false;
        dialog.removeAttribute('aria-busy');
      }
    }
    async function submit() {
      if (!dialog.open || !start.isConnected || !allowed || !permit || !approve.checked || approve.disabled || dialog.hasAttribute('aria-busy')) return;
      if (selectedPasses() !== passes) return editPasses();
      if (Date.now() >= expires) return invalidate('This preview expired.');
      const data = {number,permit};
      discard();
      dialog.setAttribute('aria-busy','true');
      cancel.disabled = true;
      if (limit) limit.disabled = true;
      start.textContent = 'Queueing…';
      try {
        await ctx.change(endpoint(project) + '/run',data,'Review queued',returnToQueue ? null : 'reviews');
        dialog.close();
      } catch (err) {
        if (dialog.open) invalidate(err.message);
      } finally {
        data.permit = '';
        cancel.disabled = false;
        if (limit) limit.disabled = false;
        dialog.removeAttribute('aria-busy');
      }
    }
  }
  render(initial);
}
