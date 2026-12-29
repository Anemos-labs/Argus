import {h, button, badge} from './ui.js';

// A request spans page and organization changes, but never a new session.
// Neither a revision nor a human confirmation belongs in browser storage.
let pending;
const changed = 'The pause changed. Check the latest status before confirming again.';

async function changePause(ctx, action) {
  if (ctx.demo || ctx.failure || pending) return;
  // A background poll can update the snapshot while the checkbox has focus.
  // Recheck the displayed state without blocking on unrelated project edits.
  const current = ctx.currentModelPause();
  const state = ctx.system.modelPause;
  if (!current || current.paused !== state.paused || current.revision !== state.revision ||
      current.persisted !== state.persisted) {
    ctx.update({pauseError:changed});
    return;
  }
  const request = pending = {epoch:ctx.sessionEpoch,action,
    focusView:document.activeElement.id === 'model-pause-control' ? ctx.view : null};
  const resume = action === 'resume';
  delete ctx.view.pauseError;
  ctx.update({});
  try {
    if (resume) await ctx.change('model/resume',{revision:state.revision},'Resume request accepted');
    else await ctx.change('model/pause',{},'Pause request accepted');
  } catch (err) {
    if (pending !== request || err.status === 401) return;
    ctx.view.pauseError = resume && err.status === 409 ? changed :
      (resume ? 'Could not confirm the resume request. ' : 'Could not confirm the pause request. ') + err.message;
    // A failed save can leave the process paused. Read its actual status
    // before offering another action. Never repeat a write automatically.
    await ctx.refreshState();
  } finally {
    if (pending === request) {
      pending = undefined;
      request.redraw?.();
    }
  }
}

export function emergencyPause(ctx) {
  if (ctx.demo) return null;
  if (pending && pending.epoch !== ctx.sessionEpoch) pending = undefined;
  const state = ctx.system.modelPause;
  const paused = state?.paused === true;
  const unavailable = ctx.failure || typeof state?.paused !== 'boolean';
  const retry = paused && state.persisted === false;
  const resume = paused && !retry;
  const valid = paused && state.persisted === true && typeof state.revision === 'string' && state.revision.trim().length > 0;
  const busy = Boolean(pending);
  const status = busy ? badge('Request pending','blue') :
    unavailable ? badge('Status unavailable') : retry ? badge('Pause not saved','red') :
    paused ? badge('Paused','amber') : badge('Not paused');
  const action = retry ? 'retry' : resume ? 'resume' : 'pause';
  const label = busy ? (pending.action === 'resume' ? 'Resuming…' : 'Pausing…') :
    retry ? 'Retry pause' : resume ? 'Resume model work' : 'Pause model work';
  const confirm = resume && valid && !unavailable && !busy ?
    h('input',{type:'checkbox',autocomplete:'off',id:'model-resume-confirm',
      onchange:() => { control.disabled = !confirm.checked; }}) : null;
  const control = button(label, () => {
    if (!control.isConnected || control.disabled || unavailable || busy) return;
    if (resume && (!valid || !confirm?.checked || !confirm.isConnected || confirm.disabled)) return;
    changePause(ctx,action);
  },busy || retry ? 'refresh' : resume ? 'play' : 'stop', resume ? '' : 'danger');
  control.id = 'model-pause-control';
  control.disabled = Boolean(unavailable || busy || resume);
  control.setAttribute('aria-describedby','model-pause-effect');
  if (busy) control.setAttribute('aria-busy','true');

  const warning = unavailable ? 'Refresh the console to get the current model status before making changes.' :
    retry ? 'The pause is active in this process but could not be saved. A restart may allow model work again. Retry the pause before restarting Argus.' :
    resume && !valid ? 'The current pause revision is unavailable. Refresh before resuming.' :
    ctx.view.pauseError;
  const section = h('section',{id:'model-pause',class:'panel model-pause',tabindex:-1,
    'aria-labelledby':'model-pause-title','aria-describedby':'model-pause-effect'},
    h('div','stack',
      h('div','inline',h('h2',{id:'model-pause-title'},'Emergency pause'),h('span',{role:'status'},status)),
      h('p',{id:'model-pause-effect'},paused ?
        'New reviews and evaluations are paused for all organizations and providers. Canceled work will not restart automatically. Preview manual reviews again for a fresh approval.' :
        'Pause reviews and evaluations for every project across all organizations and providers. This blocks new runs, requests cancellation of work in progress and clears pending manual review approvals.'),
      h('small','','Code maps are unaffected. Requests already sent to a provider may still finish.'),
      warning && !busy && h('p',{class:'model-pause-warning',role:'alert'},warning),
      confirm && h('label','check-field',confirm,
        h('span','','I understand that resuming allows new model work for all organizations and providers.'))),
    control);
  // Return keyboard focus to the outcome without focusing a new action or
  // moving someone who navigated elsewhere while the request was pending.
  if (busy) {
    const restore = pending.focusView === ctx.view;
    pending.redraw = () => {
      if (!section.isConnected) return;
      const focus = restore && document.activeElement === document.body;
      ctx.update({});
      if (focus) document.getElementById('model-pause')?.focus({preventScroll:true});
    };
  }
  return section;
}
