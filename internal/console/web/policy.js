import {h, icon, button, badge, select, fmt, capitalize, modal} from './ui.js';
import {automaticUsage, savedLimit, providerChanging} from './automation.js';

export const reviewModes = {manual:'Manual', polling:'Check GitHub automatically', signed:'Signed webhooks'};
export const savedMode = project => project.automatic ? (project.polling ? 'polling' : 'signed') : 'manual';
export const thresholdOf = gate => (gate || 'off').replace(/-strict$/,'');
export const strictGate = gate => gate === 'high-strict' || gate === 'all-strict';
export const validModelID = value => typeof value === 'string' && value.length <= 200 &&
  /^heimdallm\/[a-z0-9]+([._-][a-z0-9]+)*\/[a-z0-9]+([._-][a-z0-9]+)*$/.test(value);
export const validRoster = models => models.length >= 1 && models.length <= 8 &&
  new Set(models).size === models.length && models.every(validModelID);

const depths = {
  survey:'Focus on changed lines and their immediate requirements. Findings need two confirmations.',
  standard:'Check relevant callers, tests and edge cases. Findings need two confirmations.',
  deep:'Trace affected behavior and look for counterexamples. Findings need three confirmations.'
};

export function depthGuide(depth) {
  const hint = h('small',{id:'depth-guide'});
  depth.setAttribute('aria-describedby',hint.id);
  function explain() { hint.textContent = depths[depth.value]; }
  depth.addEventListener('change',explain);
  explain();
  return hint;
}

const examples = [
  ['ready','New PR ready for review'],
  ['existing','Open PR when checks start'],
  ['draft','New draft PR'],
  ['command','Signed command on a draft'],
  ['restricted','Fork, bot or outside author']
];

// Explain settings, never grant eligibility. Only the service can check the
// actual repository, author, delivery, commits, limits and current policy.
function trigger(system, p, example) {
  const restricted = example==='restricted';
  const held = (title,detail) => ({title,detail,held:true});
  const manual = detail => ({title:'Approval needed',detail});
  if (!p.enabled) return held('Project paused','Enable the project to accept review requests.');
  if (system.offline || !system.github) return held('GitHub unavailable','A live GitHub connection is required.');
  if (system.modelPause?.paused) return held('Model work paused','An administrator must resume model work in Settings.');
  if (providerChanging(system)) return held('Provider setup in progress','Wait for setup to finish in Settings.');
  if (p.external ? !system.heimdallm : !system.engine) return held('Provider unavailable','Connect the selected provider in Settings.');
  if (!p.valid) return held('Check the settings','Complete the required fields and check the selected limits before saving.');
  if (p.invalidRoster) return held('Check the models','Add 1–8 distinct model IDs in the form heimdallm/author/model.');
  if (restricted) {
    if (system.runtime!=='file-only') return held('File-only worker needed','This PR needs a file-only deployment.');
    return manual('Approve this revision once. Argus excludes project memory.');
  }
  const command = example==='command';
  if (command && !p.allowCommands) return manual('Signed commands are off. You can still select the PR in Argus.');
  if (example==='draft') return manual(p.allowCommands ?
    'Drafts skip automatic review. A trusted user can also request a review by signed command.' :
    'Drafts skip automatic review. Select the PR manually or wait until it is ready.');
  if (!command && p.mode==='manual') return manual('Select the PR in Argus and confirm its commits.' +
    (p.allowCommands ? ' A trusted user can also request a review by signed command.' : ''));
  if ((command || p.mode==='signed') && !system.webhook) {
    return held('Delivery inactive','GitHub must send signed events to an active webhook handler.');
  }
  if (!command && example==='existing') return manual(p.mode==='polling' ?
    'The first scan records existing PRs. A new head commit can qualify on a later scan.' :
    'Existing PRs need a new eligible GitHub event or a manual request.');
  if (!command && p.mode==='polling' && system.runtime!=='file-only') return held('Checks unavailable','Outbound checks require a file-only worker.');
  if (!command && !['polling','signed'].includes(p.mode)) return held('Select a review mode','Choose a supported trigger before saving.');
  const detail = command ? 'A trusted user can request this draft through a signed comment.' :
    p.mode==='polling' ? 'After the first scan, Argus checks for eligible changes about every three minutes.' :
      'GitHub must deliver a signed pull request event.';
  return {title:command?'Command eligible':'Automatic review eligible',detail,unattended:true};
}

function describe(system,project,p,example) {
  const result=trigger(system,p,example);
  const restricted=example==='restricted';
  const usage=automaticUsage(project);
  const step = (glyph,title,detail) => h('li','',icon(glyph,16),
    h('div','stack',h('strong','',title),h('p','',detail)));
  const limit=Number(p.dailyLimit);
  const reserved = result.unattended && usage && (usage.used + usage.pending>=limit || (limit===usage.limit && usage.blocked));
  const cap = result.unattended && Number.isInteger(limit) && limit>=1 && limit<=100 &&
    h('p','preview-limit',fmt(limit)+(limit===1?' start':' starts')+' per UTC day for automatic reviews and commands combined.',
      usage && ' Last reported '+fmt(usage.used)+' started and '+fmt(usage.pending)+' pending.');
  const check = p.gate==='high' ? 'Confirmed high and critical findings fail the check.' :
    p.gate==='all' ? 'Any confirmed finding fails the check.' : 'Argus sends no check result.';
  const concerns = p.strict ? ' Unconfirmed concerns at that threshold also block.' :
    ' Unconfirmed concerns are advisory.';
  const share = !restricted ? 'Argus can post a walkthrough and confirmed findings on GitHub.' :
    !p.githubReports ? 'Findings stay in Argus unless you approve a separate report.' :
      system.githubThreads ? 'Approval allows a summary and eligible inline discussions.' : 'Approval allows a summary on GitHub.';
  const readers = p.external && system.runtime==='file-only' ? 'Up to '+fmt(Number(p.team))+' at once · 8 max per file' : '8 workers per pass';
  const spending = p.external ? 'Heimdallm · $'+Number(p.budget).toFixed(2)+' budget per review. In-flight requests can exceed it.' :
    'Uses your ChatGPT plan. No dollar cap applies.';
  return [
    h('div','preview-verdict',badge(reserved?'No free starts at last check':result.title,result.held || reserved?'amber':result.unattended?'blue':'neutral'),
      h('p','',result.detail),cap),
    !result.held && h('ol','preview-steps',
      step('engine',capitalize(p.depth)+' · '+readers+' · '+fmt(Number(p.timeoutMinutes))+' min',spending),
      p.earlierCode && step('file','Source history on','The provider may receive older code, including deleted lines.'),
      p.discussionContext && step('reviews','Discussion context on',p.mergedDiscussions ?
        'The provider may receive explanations from this PR and matching edits in merged PRs.' :
        'The provider may receive short explanations from resolved Argus threads on this PR.'),
      step(restricted && !p.githubReports ? 'lock':'reviews',restricted && !p.githubReports ? 'No automatic PR comments':'GitHub comments',share),
      step('shield',p.gate==='off'?'Merge check off':p.strict?'Strict merge check':'Merge check on',check+
        (p.gate==='off'?'':concerns+' Coverage, rules and discussion requirements still apply.'))),
    h('small','',restricted?'Approval covers only the selected commits.' :
      'Assumes a trusted contributor in the same private, non-fork repository.',
      ' Actual requests still require GitHub verification.')
  ];
}

export function readDiscussionScope(data,project={}) {
  const scope=data.get('discussionScope');
  const current=scope==='current' || scope==='merged';
  return {
    ...(current || project.discussionContext ? {discussionContext:current} : {}),
    ...(scope==='merged' || project.mergedDiscussions ? {mergedDiscussions:scope==='merged'} : {})
  };
}

function values(form) {
  const data=new FormData(form);
  const external=data.get('provider')==='heimdallm';
  const valid=!form.querySelector('input:invalid, select:invalid, textarea:invalid');
  return {
    enabled:data.has('enabled'),mode:data.get('reviewMode'),allowCommands:data.has('allowCommands'),
    dailyLimit:data.get('dailyLimit'),external,valid,depth:data.get('depth'),team:data.get('team'),
    invalidRoster:external && !validRoster(data.getAll('model').map(value=>value.trim())),
    timeoutMinutes:data.get('timeoutMinutes'),budget:data.get('budget'),gate:data.get('gate'),strict:data.has('strictGate'),
    githubReports:data.has('githubReports'),earlierCode:data.has('earlierCode'),...readDiscussionScope(data)
  };
}

// The example selector deliberately has no form name. Changing it neither
// edits the policy nor starts a preview, a provider request or a GitHub read.
export function policyPreview(ctx,project,form) {
  const choices=project.private===true ? examples : [['restricted',project.private===false?'Public pull request':'Unverified repository']];
  const saved=ctx.view.policyExample;
  const selected=saved?.id===project.id && choices.some(([value])=>value===saved.value) ? saved.value : choices[0][0];
  const example=select(form?'Example pull request':'Example with saved settings',choices,selected,()=>{
    if (!form) ctx.view.policyExample={id:project.id,value:example.value};
    refresh();
  });
  const output=h('div',{class:'preview-output',role:'status','aria-atomic':'true'});
  const wide=matchMedia('(min-width: 940px)');
  const opened=form ? wide.matches : ctx.view.policyOpen ?? wide.matches;
  const panel=h('details',{class:form?'policy-preview':'policy-preview saved-preview panel',open:opened},
    h('summary','',icon('eye',18),form?'Policy preview':'How this policy works'),
    h('div','preview-body',
      h('p','',form?'Preview your edits. No review starts.':'Uses saved settings. No review starts.'),
      choices.length>1 ? example : h('strong','',choices[0][1]),output));
  if (!form) panel.addEventListener('toggle',()=>{ if (panel.isConnected) ctx.view.policyOpen=panel.open; });
  function refresh() {
    const plan=form ? values(form) : {...project,mode:savedMode(project),external:Boolean(project.models?.length),
      valid:true,dailyLimit:savedLimit(project),gate:thresholdOf(project.gate),strict:strictGate(project.gate)};
    const rows=describe(ctx.system,project,plan,example.value);
    // Keep live announcements quiet when an unrelated edit changes nothing.
    if (rows.filter(Boolean).map(el=>el.textContent).join('')!==output.textContent) output.replaceChildren(...rows.filter(Boolean));
  }
  if (form) {
    form.addEventListener('input',refresh);
    form.addEventListener('change',refresh);
    form.addEventListener('policychange',refresh);
  }
  refresh();
  return panel;
}

// Compare only successful controls in each section. Sample paths, the policy
// scenario and the template selector are unnamed and never part of a save.
function sectionValues(section) {
  return JSON.stringify([...section.querySelectorAll('[name]:enabled')]
    .filter(el=>!['checkbox','radio'].includes(el.type) || el.checked)
    .map(el=>[el.name,el.value]));
}

export function dismissPolicy(dialog,afterClose) {
  function leave() {
    dialog.close();
    afterClose?.();
  }
  const changed=[...dialog.querySelectorAll('.policy-sections [data-edited]')].map(el=>el.textContent);
  if (!changed.length) return leave();
  const keep=button('Keep editing',()=>prompt.close());
  const discard=button('Discard changes',()=>{ prompt.close(); leave(); },null,'danger');
  const prompt=modal('Discard changes?',[
    h('div','dialog-content',h('p','','You have unsaved changes in ',h('strong','',changed.join(', ')),'.')),
    h('div','dialog-actions',keep,discard)
  ],'policy-discard');
  keep.focus();
}

export function sectionNavigation(dialog,sections,preview,startAt) {
  const nav=h('div',{class:'policy-sections',role:'group','aria-label':'Settings sections'});
  const header=dialog.querySelector('.dialog-heading');
  function jump(target,focus) {
    // At the rule limit the Add button is disabled. Focus the first rule
    // instead, including after a rule has been added or removed in this form.
    const control=focus?.type==='radio' ? target.querySelector('input[type=radio]:checked:enabled') :
      focus?.disabled ? target.querySelector('input:enabled, select:enabled, textarea:enabled') : focus;
    control?.focus({preventScroll:true});
    target.scrollIntoView({block:'start'});
    highlight();
  }
  for (const [label,section,target] of sections) nav.append(button(label,()=>jump(section,target),null,'small quiet'));
  const previewJump=button('Preview',()=>{
    preview.open=true;
    jump(preview,preview.querySelector('select,summary'));
  },'eye','small quiet preview-jump');
  const status=h('span',{class:'policy-edits',role:'status'});
  const title=h('div','policy-title',header.querySelector('h2'),status,previewJump);
  header.prepend(title,nav);
  const initial=sections.map(([,section])=>sectionValues(section));
  function markEdits() {
    let dirty=false;
    sections.forEach(([,section],i)=>{
      const edited=sectionValues(section)!==initial[i];
      const el=nav.children[i];
      el.toggleAttribute('data-edited',edited);
      if (edited) el.setAttribute('aria-description','Unsaved changes');
      else el.removeAttribute('aria-description');
      dirty ||= edited;
    });
    const label=dirty?'Unsaved':'';
    if (status.textContent!==label) status.textContent=label;
  }
  for (const event of ['input','change','policychange']) dialog.addEventListener(event,markEdits);
  function highlight() {
    const edge=header.getBoundingClientRect().bottom+30;
    let current=0;
    for (let i=1;i<sections.length;i++) {
      if (sections[i][1].getBoundingClientRect().top<=edge) current=i;
    }
    if (dialog.scrollTop>0 && dialog.scrollHeight-dialog.clientHeight-dialog.scrollTop<2) {
      // Short sections can share the end of the scroll area. Keep the
      // shortcut the user chose active while its controls are in view.
      const focused=sections.findIndex(([,section])=>section.contains(document.activeElement));
      current=focused>=0 && document.activeElement.getBoundingClientRect().top>=header.getBoundingClientRect().bottom ?
        focused : sections.length-1;
    }
    for (const [i,el] of [...nav.children].entries()) {
      if (i===current) el.setAttribute('aria-current','location');
      else el.removeAttribute('aria-current');
    }
  }
  dialog.addEventListener('scroll',highlight,{passive:true});
  dialog.addEventListener('focusin',highlight);
  highlight();
  const destination=sections.find(([label])=>label===startAt);
  if (destination) jump(destination[1],destination[2]);
}
