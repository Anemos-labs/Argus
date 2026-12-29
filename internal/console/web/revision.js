import {h, icon, anchor, button, badge, modal, note, panel, fmt, table} from './ui.js';
import {verificationChecklist, recordedChecks} from './supplyverify.js';

const commit = /^[0-9a-f]{40}([0-9a-f]{24})?$/i;
const endpoint = project => 'projects/' + encodeURIComponent(project.id);
const restriction = 'Public, forked, bot or unverified contributions require manual, file-only review. ' +
  'Project memory is excluded. Findings stay local. GitHub can receive a generic merge check.';
export const pendingSupply = run => Array.isArray(run.supplyChain) && run.supplyChain.length > 0 && !run.supplyReviewed;

function supplyReport(runs,id,project,revision) {
  if (typeof id !== 'string' || !id || id.trim() !== id || new TextEncoder().encode(id).length > 128 || !revision.baseRef) return null;
  const candidates = runs.filter(r => r.id === id);
  if (candidates.length !== 1) return null;
  const r = candidates[0];
  if (r.projectId !== project.id || r.repo !== project.repo || r.number !== revision.number ||
      r.head !== revision.head || r.base !== revision.base || r.baseRef !== revision.baseRef ||
      (r.restricted !== undefined && typeof r.restricted !== 'boolean') ||
      Boolean(r.restricted) !== Boolean(revision.restricted) || r.status !== 'completed' ||
      typeof r.finishedAt !== 'string' || !Number.isFinite(Date.parse(r.finishedAt)) || !pendingSupply(r) ||
      (r.supplyChecks != null && (!Array.isArray(r.supplyChecks) || r.supplyChecks.length))) return null;
  return r;
}

function safeguards(rows) {
  return h('ul','findings',rows.map(row => h('li','',icon('warning'),
    h('div','stack',h('strong','',row.name),row.path && h('code','',row.path),h('p','',row.reason)))));
}

function dependencyChanges(result) {
  if (!result) return null;
  const rows = Array.isArray(result.changes) ? result.changes : [];
  const shown = fmt(rows.length) + (result.total > rows.length ? ' of ' + fmt(result.total) : '') + ' shown';
  return h('section','dependency-delta',
    h('strong','inline',icon('branch'),'Dependency changes',badge(shown,'neutral',false)),
    h('p','panel-copy','Selected declarations include npm, Go and Python requirements, plus supported Dockerfile and Containerfile ',
      h('code','','FROM'),' instructions and literal GitHub Actions steps. File labels are sanitized and may differ from actual filenames. Verify sources in the full diff.',
      rows.some(row => row.section === 'uses') && [' For action steps, ',h('code','','commit'),
        ' denotes a full commit reference. A changed reference does not verify the publisher or the commit.'],
      rows.some(row => row.section === 'FROM') && [' Digest-only images show ',h('code','','sha256'),
        '. Registry and checksum flags indicate metadata changes. Check the original digest independently.']),
    result.partial && note('Partial list. Some declarations could not be displayed. Inspect the complete change independently.', 'amber'),
    rows.length ? table(['Dependency','Before','After','File label and changes'],rows.map(change => [
      h('div','stack',h('code','',change.package),h('small','',change.section)),
      change.before ? h('code','',change.before) : 'Added',
      change.after ? h('code','',change.after) : 'Removed',
      h('div','stack',h('code','',change.path),
        change.checksumChanged && badge(change.section === 'uses' ? 'Commit reference changed' : 'Checksum changed','amber',false),
        change.registryChanged && badge('Registry changed','amber',false),
        change.count > 1 && h('small','',fmt(change.count) + ' entries'))
    ]), 'delta-table') :
      h('p','panel-copy','No version details to display. The manual check still applies.')
  );
}

export function reviewSafety(ctx, run) {
  const rows = run.supplyChain || [];
  if (!run.restricted && !run.supplyReviewed && !rows.length) return null;
  const previous = supplyReport(ctx.runs,run.supplyReviewed,{id:run.projectId,repo:run.repo},run);
  return panel('Review safeguards', run.restricted ? badge('Restricted','amber') : null,
    run.restricted && h('p','panel-copy',restriction),
    run.supplyReviewed && h('div','panel-copy','An operator recorded supply-chain verification for this revision. ',
      previous ? anchor('reviews/' + encodeURIComponent(previous.id),'View prior review','text-link') :
        h('span','','Prior run ',h('code','',run.supplyReviewed)),recordedChecks(run)),
    rows.length > 0 && h('div','',h('p','panel-copy',fmt(rows.length) +
      (rows.length === 1 ? ' supply-chain finding' : ' supply-chain findings') +
      (pendingSupply(run) ? '. Inspect the full diff and verify each category independently. An enabled merge check requires action until verified. Other checks still apply.' : '.')),
      safeguards(rows)), dependencyChanges(run.dependencies));
}

async function requestPreview(ctx,project,number) {
  const expires = Date.now() + 5 * 60 * 1000;
  const preview = await ctx.post(endpoint(project) + '/preview',{number});
  if (preview?.number !== number || !commit.test(preview.head) || !commit.test(preview.base) ||
      typeof preview.baseRef !== 'string' || !preview.baseRef || typeof preview.private !== 'boolean' || typeof preview.draft !== 'boolean' ||
      typeof preview.restricted !== 'boolean' || typeof preview.allowed !== 'boolean' ||
      (preview.allowed && (!preview.permit || typeof preview.permit !== 'string'))) {
    throw new Error('The server could not confirm this revision. Request a fresh preview.');
  }
  return {preview,expires};
}

// The approval is confined to this dialog. A click consumes it before the
// first asynchronous operation, including when the response is lost.
export async function previewReview(ctx,project,number,sourceDialog,previous) {
  const initial = await requestPreview(ctx,project,number);
  if (!sourceDialog.open) return;
  const content = h('div','');
  const dialog = modal('Confirm review',content,'revision-dialog');
  let retire;
  dialog.addEventListener('close',() => retire?.(),{once:true});
  function render({preview,expires}) {
    retire?.();
    let permit = preview.permit, timer;
    delete preview.permit;
    const changed = previous && ['head','base','baseRef'].some(key => previous[key] && previous[key] !== preview[key]);
    previous = {head:preview.head,base:preview.base,baseRef:preview.baseRef};
    const restricted = preview.restricted || !preview.private;
    const needsIsolation = restricted && ctx.system.runtime !== 'file-only';
    const allowed = preview.allowed && !needsIsolation;
    const prior = allowed && restricted === preview.restricted && supplyReport(ctx.runs,preview.supplyRun,project,preview);
    const verification = prior && verificationChecklist(prior,preview.supplyChecks,update);
    const offered = preview.supplyRun != null || preview.supplyChecks != null;
    const status = h('div',{class:'form-error',role:'alert',hidden:true});
    const revision = h('div','revision-details',
      h('strong','inline',icon('reviews'),project.repo + ' #' + number),
      h('div','inline',badge(preview.private ? 'Private' : 'Public','neutral',false),
        restricted && badge('Restricted','amber',false),preview.draft && badge('Draft','neutral',false)),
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
      restricted && note(restriction,'amber'),
      !allowed && note(needsIsolation ? 'Review blocked. This project needs an available file-only worker.' :
        'Review blocked. Check the project settings and recheck the review provider in Settings before requesting a new preview.','red'),
      allowed && !restricted && note('This review uses the displayed commits and can publish comments on GitHub. Eligible project memories may be included.'),
      allowed && project.models?.length > 0 && note('Heimdallm will receive source context. External charges may apply.','amber'),
      allowed && offered && (verification ? h('div','supply-approval',
        h('strong','inline','Previous supply-chain findings',badge('Verification optional','neutral',false)),
        h('p','supply-scope','Run ',h('code','',prior.id),' shows at most one example per category. Verify every relevant file independently. An ordinary review leaves this safeguard pending. Verification applies only to these commits. Other checks still apply.'),
        safeguards(prior.supplyChain),dependencyChanges(prior.dependencies),verification.fields) :
        note('The prior supply-chain report is unavailable or its checklist does not match. You can review without verification. Refresh the dashboard before recording a decision.','amber')));
    // Keep the required approval next to Start, even when the optional
    // verification and its evidence extend beyond the first screen.
    const footer = h('div','revision-footer',
      verification && verification.summary,
      allowed && h('label','check-field',approve,h('span','',
        h('strong','','I approve reviewing PR #' + number + ' at the head and base shown above.'),
        h('small','','Single use · Expires within five minutes. Changed commits require a fresh preview.'))),
      status,actions);
    content.replaceChildren(body,footer);
    retire = discard;
    if (verification) verification.update();
    dialog.scrollTop = 0;
    if (allowed) timer = setTimeout(() => invalidate('This preview expired.'),Math.max(0,expires-Date.now()));
    else discard();

    function update() {
      start.disabled = !approve.checked || !permit || !allowed || (verification && verification.selection() === null);
    }
    function discard() {
      permit = '';
      clearTimeout(timer);
      if (verification) verification.discard();
      approve.checked = false;
      approve.disabled = start.disabled = true;
    }
    function invalidate(message) {
      discard();
      if (!dialog.open) return;
      status.textContent = message + ' Request a fresh preview to continue.';
      status.hidden = false;
      actions.replaceChildren(cancel,refresh);
      status.scrollIntoView({block:'nearest'});
    }
    async function reload() {
      if (!dialog.open || !refresh.isConnected || dialog.hasAttribute('aria-busy')) return;
      dialog.setAttribute('aria-busy','true');
      cancel.disabled = refresh.disabled = true;
      try {
        const next = await requestPreview(ctx,project,number);
        if (dialog.open) render(next);
      } catch (err) {
        status.textContent = err.message;
      } finally {
        cancel.disabled = refresh.disabled = false;
        dialog.removeAttribute('aria-busy');
      }
    }
    async function submit() {
      if (!dialog.open || !start.isConnected || !allowed || !permit || !approve.checked || approve.disabled || dialog.hasAttribute('aria-busy')) return;
      if (Date.now() >= expires) return invalidate('This preview expired.');
      const checks = verification ? verification.selection() : [];
      if (!checks) return update();
      const data = {number,permit};
      if (checks.length) {
        data.supplyRun = prior.id;
        data.supplyChecks = checks;
      }
      discard();
      dialog.setAttribute('aria-busy','true');
      cancel.disabled = true;
      start.textContent = 'Queueing…';
      try {
        await ctx.change(endpoint(project) + '/run',data,'Review queued','reviews');
        dialog.close();
      } catch (err) {
        if (dialog.open) invalidate(err.message);
      } finally {
        data.permit = '';
        cancel.disabled = false;
        dialog.removeAttribute('aria-busy');
      }
    }
  }
  render(initial);
}
