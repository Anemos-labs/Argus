import {h, button, modal, badge, note, runtimeBadge, duration, fmt, hash} from './ui.js';

const lifetime = 5 * 60 * 1000;
const expired = 'This preview expired. Preview the plan again before launching.';
const changed = 'The plan or model status changed. Check the current settings and preview again.';
const refresh = 'Model status changed. Close this dialog, refresh Evaluations and preview again.';
const invalid = 'The server returned an incomplete or inconsistent plan. Preview again before launching.';
const modes = {new:'New plan', resume:'Resume plan', repeat:'Repeat plan', replace:'Replace plan'};
const counts = {planned:'Plan size', completed:'Completed', retryable:'Retryable', exhausted:'Exhausted',
  unattempted:'Unattempted', eligible:'Eligible'};
const id = value => typeof value === 'string' && /^[a-f0-9]{64}$/.test(value);
const natural = value => Number.isSafeInteger(value) && value >= 0;

export function liveCorpus(system, corpus) {
  return system.benchmark === true && system.engine === true && !system.offline && !system.benchmarkRunning &&
    !system.modelPause?.paused && ['docker','file-only'].includes(system.runtime) &&
    (system.corpora === undefined ? system.planCorpora === undefined && corpus === 'fixtures' :
      Array.isArray(system.corpora) && system.corpora.includes(corpus));
}

// A repeat describes the old, exhausted checkpoint. Its next batch comes
// from a fresh plan, never from the zero eligible trials in that checkpoint.
function valid(plan, request, system) {
  if (!plan || !id(plan.planId) || typeof plan.mode !== 'string' || !Object.hasOwn(modes, plan.mode) ||
      typeof plan.launchable !== 'boolean' ||
      !(plan.launchable ? id(plan.previewId) : plan.previewId === '') ||
      !['file-only','docker','evidence-only'].includes(plan.runtime) ||
      (plan.runtime === 'evidence-only') !== Boolean(request.restricted) ||
      (system.runtime !== 'offline' && plan.runtime !== (request.restricted ? 'evidence-only' : system.runtime))) return false;
  const {planned, completed, retryable, exhausted, unattempted, eligible, selected, selectedRetries} = plan;
  if (![...Object.keys(counts), 'selected','selectedRetries','trialSeconds','wallSeconds'].every(k => natural(plan[k])) ||
      !plan.trialSeconds || !plan.wallSeconds || !planned || !selected || selected > request.maxNewTrials ||
      planned !== completed + retryable + exhausted + unattempted || eligible !== retryable + unattempted ||
      selectedRetries > Math.min(retryable, selected)) return false;
  const size = planned / request.configs.split(',').length;
  if (!Number.isInteger(size) || (request.limit && request.limit !== size)) return false;
  if (plan.mode === 'repeat') return eligible === 0 && selected <= planned;
  if (plan.mode !== 'resume' && unattempted !== planned) return false;
  return selected <= eligible && selected - selectedRetries <= unattempted;
}

// Keep seconds for nonintegral hours even on deployments with custom budgets.
const budget = seconds => seconds >= 3600 && seconds % 60 ?
  duration(seconds) + ' ' + seconds % 60 + 's' : duration(seconds);

function summary(plan, request, corpus, canLaunch, paused) {
  const {mode, selected, selectedRetries} = plan;
  const subtitle = {
    new:'The first batch starts a new plan.',
    resume:'Completed trials stay in place. Exhausted trials have no retries left.',
    repeat:'The previous plan has no eligible trials left. Repeating starts over with every trial available.',
    replace:'Launching archives a different plan. You will lose the option to resume it in the console.'
  };
  const scope = request.split === 'dev' ? 'Development' : 'Holdout';
  return [
    h('div','plan-overview',
      h('div','inline',h('h3','',modes[mode]),runtimeBadge(plan.runtime)),
      h('p','',corpus + ' · ' + scope + ' · ' + (request.limit || 'All') + ' cases per configuration'),
      h('div','inline',h('strong','','Configurations ' + request.configs.replaceAll(',', ', ')),
        badge('Trial limit ' + fmt(request.maxNewTrials), 'neutral',false))),
    h('div','plan-batch',
      h('div','eyebrow',canLaunch ? 'Next batch' : 'Preview only'),
      h('strong','',fmt(selected) + (selected === 1 ? ' trial selected' : ' trials selected')),
      h('span','',fmt(selectedRetries) + (selectedRetries === 1 ? ' retry' : ' retries') + ' · ' +
        fmt(selected * 8) + ' requested workers and ' + fmt(selected) + (selected === 1 ? ' coordinator' : ' coordinators')),
      h('span','',budget(plan.trialSeconds) + ' per trial · ' + budget(plan.wallSeconds) + ' batch limit')),
    h('div','stack',h('div','inline',h('h4','',mode === 'repeat' ? 'Previous plan' : 'Plan before launch'),
      h('small','','ID ',hash(plan.planId))),
      h('p','',subtitle[mode])),
    h('dl','plan-stats',Object.entries(counts).map(([key, label]) =>
      h('div','',h('dt','',label),h('dd','',fmt(plan[key]))))),
    canLaunch ? note('Launching uses live Astra 6.3 Medium capacity. Failed attempts count toward the trial limit. This limit does not cap token use or provider charges.', 'amber') :
      note(paused ? 'Model work is paused. Previewing does not start any trials.' :
        'Live evaluation is unavailable. Previewing does not start any trials.'),
    canLaunch && h('p','plan-footnote','Preview valid for up to five minutes. A pause or another run requires a fresh preview.')
  ];
}

// The form only ever previews. Launch is a separate button bound to the
// exact selection and one successful, short-lived server response.
export function planDialog(ctx, controls, readSelection, corpusLabel) {
  if (ctx.demo) return;
  const route = location.hash;
  const editor = h('fieldset',{class:'plan-editor dialog-content','aria-label':'Evaluation settings'},controls);
  const result = h('div',{class:'dialog-content',hidden:true});
  const error = h('div',{class:'form-error plan-issue',role:'alert',tabindex:-1,hidden:true});
  const cancel = button('Cancel', () => dialog.close());
  const preview = h('button',{class:'button primary',type:'submit'},'Preview plan');
  const edit = button('Edit selection',() => reset());
  const launchLabel = h('span','','Launch evaluation');
  const launch = button(launchLabel,start,'play','primary');
  launch.hidden = edit.hidden = true;
  const form = h('form',{method:'post',onsubmit:inspect},editor,result,error,
    h('div','dialog-actions plan-actions',cancel,edit,preview,launch));
  const dialog = modal('Configure evaluation',form,'evaluation-dialog');
  const heading = dialog.querySelector('h2');
  heading.tabIndex = -1;
  let approval, timer;
  const current = () => dialog.open && dialog.isConnected && location.hash === route;
  const selection = () => readSelection(new FormData(form));
  const pauseChanged = () => {
    const initial = ctx.system.modelPause;
    const now = ctx.currentModelPause?.();
    return now === null || now?.paused !== initial?.paused || now?.revision !== initial?.revision ||
      now?.persisted !== initial?.persisted;
  };

  function clear() {
    clearTimeout(timer);
    approval = null;
  }
  function leave() {
    clear();
    if (!dialog.hasAttribute('aria-busy')) dialog.close();
  }
  window.addEventListener('hashchange',leave);
  dialog.addEventListener('close',() => {
    clear();
    window.removeEventListener('hashchange',leave);
  },{once:true});

  function screen(reviewing) {
    result.hidden = edit.hidden = !reviewing;
    editor.hidden = preview.hidden = reviewing;
    launch.hidden = !approval;
    cancel.hidden = Boolean(approval);
    heading.textContent = reviewing ? 'Plan preview' : 'Configure evaluation';
    dialog.setAttribute('aria-label',heading.textContent);
    dialog.scrollTop = 0;
    heading.focus({preventScroll:true});
  }
  function reset(message) {
    clear();
    result.replaceChildren();
    screen(false);
    error.hidden = !message;
    if (message) {
      error.textContent = message;
      error.focus();
      error.scrollIntoView({block:'nearest'});
    }
  }
  function unchanged(request) {
    try { return JSON.stringify(request) === JSON.stringify(selection()); }
    catch { return false; }
  }

  async function inspect(event) {
    event.preventDefault();
    if (!current() || preview.disabled || preview.hidden) return;
    if (pauseChanged()) return reset(refresh);
    let request;
    try { request = selection(); }
    catch (err) { return reset(err.message); }
    error.hidden = true;
    editor.disabled = preview.disabled = true;
    preview.textContent = 'Previewing…';
    const expires = Date.now() + lifetime;
    let plan;
    try {
      plan = await ctx.post('evaluations/preview', request);
    } catch (err) {
      if (current()) reset(err.status === 409 ? changed : 'Could not preview this plan. Check availability and try again.');
      return;
    } finally {
      editor.disabled = preview.disabled = false;
      preview.textContent = 'Preview plan';
    }
    if (!current()) return;
    if (!valid(plan, request, ctx.system)) return reset(invalid);
    if (pauseChanged()) return reset(refresh);
    if (!unchanged(request)) return reset(changed);
    if (expires <= Date.now()) return reset(expired);
    const canLaunch = plan.launchable && liveCorpus(ctx.system,request.corpus || 'fixtures');
    result.replaceChildren(...summary(plan,request,corpusLabel(),canLaunch,ctx.system.modelPause?.paused).filter(Boolean));
    if (canLaunch) {
      const transition = ['repeat','replace'].includes(plan.mode);
      const checks = [];
      const consent = text => {
        const input = h('input',{type:'checkbox',autocomplete:'off',onchange:() => {
          launch.disabled = !checks.every(box => box.checked);
        }});
        checks.push(input);
        return h('label','check-field',input,h('span','',text));
      };
      if (transition || request.maxNewTrials > 1) result.append(h('div','plan-confirm',
        transition && consent(plan.mode === 'repeat' ? 'I agree to repeat this plan from the beginning.' :
          'I agree to archive and replace the previous plan. I cannot resume it in the console.'),
        request.maxNewTrials > 1 && consent('I authorize multiple live trials for this batch.')));
      launch.disabled = checks.length > 0;
      approval = {request,checks,transition,expires,previewId:plan.previewId};
      timer = setTimeout(() => { if (current()) reset(expired); },expires - Date.now());
    }
    screen(true);
  }

  async function start() {
    if (!current() || !approval || launch.disabled || launch.hidden) return;
    const {request,checks,transition,expires,previewId} = approval;
    if (!checks.every(box => box.isConnected && box.checked)) return;
    if (Date.now() >= expires) return reset(expired);
    if (pauseChanged()) return reset(refresh);
    if (!unchanged(request)) return reset(changed);
    clear();
    dialog.setAttribute('aria-busy','true');
    launch.disabled = edit.disabled = cancel.disabled = true;
    checks.forEach(box => box.disabled = true);
    launchLabel.textContent = 'Launching…';
    try {
      const body = {...request,previewId};
      if (transition) body.confirmTransition = true;
      await ctx.change('evaluations/run',body,'Evaluation requested');
      dialog.close();
    } catch (err) {
      if (current()) reset(err.status === 409 ? changed :
        'Could not confirm the launch. Check evaluation status before previewing again.');
      else dialog.close();
    } finally {
      launchLabel.textContent = 'Launch evaluation';
      edit.disabled = cancel.disabled = false;
      dialog.removeAttribute('aria-busy');
    }
  }
}
