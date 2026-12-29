import {h, icon, anchor, button, badge, modal, note, panel, fmt, table} from './ui.js';

const commit = /^[0-9a-f]{40}([0-9a-f]{24})?$/i;
const endpoint = project => 'projects/' + encodeURIComponent(project.id);
const restriction = 'Public, forked, bot or unverified contributions require manual, file-only review. ' +
  'Project memory is excluded. Findings stay local. GitHub can receive a generic merge check.';
export const pendingSupply = run => run.supplyChain?.length > 0 && !run.supplyReviewed;

function supplyReport(runs,id,project,revision) {
  if (!id || !revision.baseRef) return null;
  return runs.find(r => r.id === id && r.projectId === project.id && r.repo === project.repo &&
    r.number === revision.number && r.head === revision.head && r.base === revision.base && r.baseRef === revision.baseRef &&
    Boolean(r.restricted) === Boolean(revision.restricted) && r.finishedAt && r.status === 'completed' && pendingSupply(r));
}

function safeguards(rows) {
  return h('ul','findings',rows.map(row => h('li','',icon('warning'),
    h('div','stack',h('strong','',row.name),h('code','',row.path),h('p','',row.reason)))));
}

function dependencyChanges(result) {
  if (!result) return null;
  const rows = result.changes ?? [];
  return h('section','dependency-delta',
    h('strong','inline',icon('branch'),'Dependency changes',badge(fmt(rows.length) + ' shown','neutral',false)),
    h('p','panel-copy','Selected npm and Go declarations from the compared commits. Filenames omit directory names. Verify each package against an independent source before confirming.'),
    result.partial && note('Partial list. Some declarations could not be displayed. Inspect the complete change independently.', 'amber'),
    rows.length ? table(['Package','Before','After','File and evidence'],rows.map(change => [
      h('div','stack',h('code','',change.package),h('small','',change.section)),
      change.before ? h('code','',change.before) : 'Added',
      change.after ? h('code','',change.after) : 'Removed',
      h('div','stack',h('code','',change.path),
        change.checksumChanged && badge('Checksum changed','amber',false),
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
    run.supplyReviewed && h('p','panel-copy','An operator confirmed independent supply-chain verification for this revision. ',
      previous ? anchor('reviews/' + encodeURIComponent(previous.id),'View prior review','text-link') :
        h('span','','Prior run ',h('code','',run.supplyReviewed))),
    rows.length > 0 && h('div','',h('p','panel-copy',fmt(rows.length) +
      (rows.length === 1 ? ' supply-chain finding' : ' supply-chain findings') +
      (pendingSupply(run) ? '. Independently check provenance, source, publisher and lockfile before recording verification. An enabled merge check requires action until verified. Other checks still apply.' : '.')),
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
  let permit, timer;
  function discard() {
    permit = '';
    clearTimeout(timer);
  }
  dialog.addEventListener('close',discard,{once:true});
  function render({preview,expires}) {
    discard();
    permit = preview.permit;
    delete preview.permit;
    const changed = previous && ['head','base','baseRef'].some(key => previous[key] && previous[key] !== preview[key]);
    previous = {head:preview.head,base:preview.base,baseRef:preview.baseRef};
    const restricted = preview.restricted || !preview.private;
    const needsIsolation = restricted && ctx.system.runtime !== 'file-only';
    const allowed = preview.allowed && !needsIsolation;
    const prior = supplyReport(ctx.runs,preview.supplyRun,project,preview);
    const status = h('div',{class:'form-error',role:'alert',hidden:true});
    const revision = h('div','revision-details',
      h('strong','inline',icon('reviews'),project.repo + ' #' + number),
      h('div','inline',badge(preview.private ? 'Private' : 'Public','neutral',false),
        restricted && badge('Restricted','amber',false),preview.draft && badge('Draft','neutral',false)),
      h('small','','Head commit'), h('code','',preview.head),
      h('small','inline','Base commit · ',h('bdi','',preview.baseRef)), h('code','',preview.base));
    const approve = h('input',{type:'checkbox',required:true,onchange:() => {start.disabled = !approve.checked || !permit;}});
    const verify = h('input',{type:'checkbox'});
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
      allowed && preview.supplyRun && (prior ? h('div','supply-approval',
        h('strong','inline','Previous supply-chain findings',badge('Optional','neutral',false)),safeguards(prior.supplyChain),dependencyChanges(prior.dependencies),
        h('label','check-field',verify,h('span','',
          h('strong','','I independently verified provenance, source, publisher and lockfile for these exact commits.'),
          h('small','','Optional. Leave unchecked to review without recording verification for run ',h('code','',prior.id),'.')))) :
        note('The prior supply-chain report is unavailable here. Refresh the dashboard to inspect it before recording verification.','amber')));
    // Keep the required approval next to Start, even when the optional
    // verification and its evidence extend beyond the first screen.
    const footer = h('div','revision-footer',
      allowed && h('label','check-field',approve,h('span','',
        h('strong','','I approve reviewing PR #' + number + ' at the head and base shown above.'),
        h('small','','Single use · Expires within five minutes. Changed commits require a fresh preview.'))),
      status,actions);
    content.replaceChildren(body,footer);
    dialog.scrollTop = 0;
    if (allowed) timer = setTimeout(() => invalidate('This preview expired.'),Math.max(0,expires-Date.now()));
    else discard();

    function invalidate(message) {
      discard();
      if (!dialog.open) return;
      approve.checked = verify.checked = false;
      approve.disabled = verify.disabled = true;
      status.textContent = message + ' Request a fresh preview to continue.';
      status.hidden = false;
      actions.replaceChildren(cancel,refresh);
      status.scrollIntoView({block:'nearest'});
    }
    async function reload() {
      if (dialog.hasAttribute('aria-busy')) return;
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
      if (!dialog.open || !allowed || !permit || !approve.checked || dialog.hasAttribute('aria-busy')) return;
      if (Date.now() >= expires) return invalidate('This preview expired.');
      const data = {number,permit};
      if (prior && verify.checked) data.supplyRun = prior.id;
      discard();
      dialog.setAttribute('aria-busy','true');
      cancel.disabled = approve.disabled = verify.disabled = start.disabled = true;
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
