import {h,button,field,select,modal,icon,anchor,fmt,hash,validCount,pullURL,sourceURL} from './ui.js';

export function commandLine(command,label,status,showLabel='') {
  // Keep --worktree and similar flags together on narrow screens. The
  // selectable text must still exactly match the clipboard contents.
  const code=h('code','',command.split(/(--[a-z-]+)/g).map((word,i)=>i%2?h('span','',word):word));
  const disclosure=showLabel && h('details','command-source',h('summary','',showLabel),code);
  const copy=button(label,async()=>{
    status.textContent='';
    try {
      await navigator.clipboard.writeText(command);
      if (code.isConnected) status.textContent='Command copied.';
    } catch {
      if (!code.isConnected) return;
      if (disclosure) disclosure.open=true;
      const selection=window.getSelection();
      selection?.selectAllChildren(code);
      status.textContent=selection?.toString()===command?'Command selected. Use your device’s copy command.':'Select the command to copy it.';
    }
  },'copy','small');
  return h('div','local-command',disclosure || code,copy);
}

// The commit pair is the only variable part of this shell command. Never
// include branch names, project paths, a title or a pasted URL.
function commitCommand({base,head},scan=false) {
  const full=id=>typeof id==='string' && (id.length===40 || id.length===64) &&
    !/[^0-9a-f]/i.test(id) && !/^0+$/.test(id);
  if (!full(base) || !full(head) || base.length!==head.length) return null;
  return (scan?'argus scan':'argus check')+' --base '+base.toLowerCase()+' --head '+head.toLowerCase();
}

function localSteps(pair,focus=null) {
  const command=commitCommand(pair);
  if (!command) return null;
  return h('div','stack',
    focus && h('p','',focus.outside>0 && fmt(focus.outside)+(focus.outside===1?' test file is ':' test files are ')+'outside this PR. ',
      'Argus found these links without running tests.'),
    h('p','','Use a clone with both commits and their shared history.',!focus && ' Your branch and edits stay untouched.'),
    localOutput({command,testList:!!focus && pair.status==='completed'}).view);
}

// Only the review service compares history. Check that the exact earlier
// report is still in this project before showing a saved comparison.
export function reviewUpdate(ctx,run) {
  const update=run.sinceReview;
  if (!update || !pullURL(run) || !['completed','partial'].includes(run.status)) return null;
  const {from,files,changed,dropped,paths=[]}=update;
  const command=commitCommand({base:from,head:run.head});
  if (!command || from.toLowerCase()===run.head.toLowerCase() ||
      ![files,changed,dropped].every(validCount) || !files || changed>files ||
      !Array.isArray(paths) || paths.length>Math.min(8,changed) || new Set(paths).size!==paths.length ||
      paths.some(p=>!sourceURL(run.repo,run.head,p))) return null;
  const index=ctx.runs.indexOf(run);
  if (index<0) return null;
  const prior=ctx.runs.slice(index+1).find(p=>p.projectId===run.projectId && p.number===run.number);
  if (!prior || prior.status!=='completed' || prior.head!==from || !prior.id || prior.id!==update.runId || prior.id===run.id ||
      prior.repo!==run.repo || !prior.baseRef || prior.baseRef!==run.baseRef || !!prior.restricted!==!!run.restricted) return null;

  const count=changed?(files===1?'1 file changed':fmt(changed)+' of '+fmt(files)+' files changed'):'';
  const restored=dropped?fmt(dropped)+(dropped===1?' file reverted':' files reverted'):'';
  const title=[count,restored].filter(Boolean).join(' · ') || 'No file changes';
  const status=h('small',{role:'status'});
  const steps=h('div','stack',
    h('div','inline',hash(from),'→',hash(run.head),
      anchor('reviews/'+encodeURIComponent(prior.id),'Previous report','text-link'),
      !ctx.demo && h('a',{class:'text-link',target:'_blank',rel:'noopener noreferrer',
        href:'https://github.com/'+run.repo+'/compare/'+from+'..'+run.head},
        'View changes on GitHub',icon('external',14))),
    h('p','','Each review starts from the full PR.',
      run.status==='partial' && ' See coverage for gaps.',dropped>0 && ' Reverted files match the base again.'),
    paths.length>0 && h('ul',{'aria-label':'Updated files'},paths.map(p=>h('li','',h('code','',p)))),
    paths.length>0 && paths.length<changed && h('small','','Showing '+fmt(paths.length)+' of '+fmt(changed)+' updated files.'),
    !ctx.demo && (changed>0 || dropped>0) && [
      h('strong','','Find tests for just this update'),
      commandLine(command+' --tests=first','Copy test command',status,'Show test command'),status,
      h('small','','Shows up to eight tests to try. Requires both commits and their shared history.')
    ]);
  return comparison(ctx,run,'updateRun','review-update local-report','Since the previous review',title,steps);
}

function comparison(ctx,run,key,kind,label,title,steps) {
  const details=h('details',{class:'review-comparison '+kind,open:ctx.view[key]===run.id},
    h('summary','',label,h('span','',title)),steps);
  details.addEventListener('toggle',()=>{
    if (details.isConnected) ctx.view[key]=details.open?run.id:null;
  });
  return details;
}

// The old route belongs to the merge base, which can differ from both
// the PR's target tip and its previous reviewed commit.
export function lostTestLinks(ctx,run) {
  if (!run.lostTests || !pullURL(run) || !['completed','partial'].includes(run.status)) return null;
  const {files,outside,base,examples=[]}=run.lostTests;
  const command=commitCommand({base,head:run.head},true);
  if (!command || base.toLowerCase()===run.head.toLowerCase() || !validCount(files) || !files ||
      !validCount(outside) || outside>files || !Array.isArray(examples) || examples.length>Math.min(files,6)) return null;
  const seen=new Set();
  let untouched=0;
  for (const e of examples) {
    if (!e || !sourceURL(run.repo,run.head,e.path) || seen.has(e.path) ||
        e.outside!==undefined && typeof e.outside!=='boolean' ||
        !Array.isArray(e.route) || e.route.length<2 || e.route.length>7 || new Set(e.route).size!==e.route.length ||
        e.route.some(p=>!sourceURL(run.repo,base,p))) return null;
    if (e.outside) untouched++;
    seen.add(e.path);
  }
  if (untouched>outside || examples.length-untouched>files-outside) return null;
  const link=(path,earlier=false)=>ctx.demo?h('code','',path):
    h('a',{class:'text-link','aria-label':path+(earlier?' before this PR':' in this PR'),
      href:sourceURL(run.repo,earlier?base:run.head,path),target:'_blank',rel:'noopener noreferrer'},h('code','',path));
  const output='test-links-'+run.head.slice(0,8)+'.html';
  const title=fmt(files)+(files===1?' file':' files')+(outside?' · '+fmt(outside)+' outside the diff':'');
  const status=h('small',{role:'status'});
  const steps=h('div','stack',
    h('p','','Argus could trace a test to '+(files===1?'this file':'these files')+' before the PR. Another test may still cover the same behavior.'),
    examples.length>0 && h('ul',{'aria-label':'Files that lost a test link'},examples.map(e=>
      h('li','',h('div','inline',link(e.path),e.outside && h('small','','Outside the diff')),
        h('div','earlier-test',h('span','','Before this PR'),
          e.route.map((p,i)=>[i>0 && h('span',{'aria-hidden':'true'},'→'),link(p,true)]))))),
    examples.length<files && h('small','',examples.length?'Showing '+fmt(examples.length)+' of '+fmt(files)+' files.':'No short paths to show.'),
    !ctx.demo && examples.length<files && [
      commandLine(command+' --html '+output,'Copy scan command',status,'Show scan command'),status,
      h('small','','Run in your checkout. Open ',h('code','',output),' and choose Lost test links.')
    ]);
  return comparison(ctx,run,'lostTestsRun','lost-tests local-report','Lost test links',title,steps);
}

// The local command covers the full PR. Never use the previous review's
// commit pair, proposed file names or counts from another revision.
export function linkedTests(ctx,run) {
  const f=run.testFocus, c=run.coverage;
  if (!f || !c || !['completed','partial'].includes(run.status) ||
      f.base!==run.base || f.head!==run.head || !commitCommand(run) ||
      f.base.toLowerCase()===f.head.toLowerCase() ||
      ![c.paths,c.verified,f.tests,f.edits,f.outside].every(validCount) ||
      !f.tests || !f.edits || f.tests>48 || f.edits>48 || f.outside>f.tests ||
      c.verified>c.paths || f.edits+f.tests-f.outside>c.verified) return null;
  const title=fmt(f.tests)+(f.tests===1?' test file':' test files')+' linked to '+
    fmt(f.edits)+(f.edits===1?' edited file':' edited files');
  return comparison(ctx,run,'linkedTestsRun','linked-tests local-report','Tests for this PR',title,localSteps(run,f));
}

export function localComparison(pair,panel=false) {
  const steps=localSteps(pair);
  return steps && h('details',panel?'local-report commit-report panel':'local-report',
    h('summary','','Check these commits locally'),steps);
}

// The PR list already has a pair. A provider and an approval preview
// aren't prerequisites for checking that snapshot locally.
export function localAction(item) {
  const steps=localSteps(item);
  return steps && h('button',{class:'text-link',type:'button','aria-haspopup':'dialog',onclick:()=>{
    steps.querySelector('[role=status]').textContent='';
    const dialog=modal('Check locally',h('div','dialog-content local-report',
      h('strong','',item.repo+' #'+item.number),
      h('p','','Uses the commits from this list. Refresh the list if the PR has changed.'),steps));
    const leave=()=>dialog.close();
    window.addEventListener('hashchange',leave);
    dialog.addEventListener('close',()=>window.removeEventListener('hashchange',leave),{once:true});
  }},'Check locally');
}

// Only these constants may become command options. The picker has no
// form name and cannot change the settings of a GitHub review.
const changeTargets=[
  ['edits','All tracked edits','', 'Staged and unstaged changes together. Stage new files to include them.'],
  ['staged','Next commit',' --staged','Only what you staged. Later edits stay out.'],
  ['unstaged','Edits since staging',' --unstaged','Only changes to tracked files since you last staged them.'],
  ['last','Last commit',' --base HEAD~1','Compare the last commit with its first parent. Both must be available locally.'],
  ['branch','Branch commits',' --base main','Committed changes since the branch split from main.'],
  ['next','Branch and next commit',' --base main --staged','Branch commits and staged changes. Later edits stay out.'],
  ['working','Branch and all edits',' --base main --worktree','Branch commits and all tracked edits. Stage new files to include them.']
];
const scanTargets=[
  ['head','Current commit','','Scan the project at your local HEAD.'],
  ['staged','Next commit',' --staged','Scan the project as it would look after you commit the staged changes.'],
  ['working','All tracked edits',' --worktree','Include staged and unstaged edits. Stage new files to include them.']
];

// Keep the format selection independent of the local Git scope. Only
// render one command, including during manual clipboard fallback.
function localOutput({scan=false,filename='',command='',testList=false}) {
  const target=h('p'), controls=h('div',{class:scan?'local-output scan-output':'local-output',role:'group','aria-label':'Local output'});
  const result=h('div','stack local-options');
  const view=h('div','stack local-options',target,controls,result);
  const formats=[command?'Summary':'Offline report','Test list','Agent task'];
  if (scan) formats.push('Compare branch');
  let flags='', selected=testList?'Test list':formats[0];
  const buttons=formats.map(name=>h('button',{type:'button',onclick:()=>{
    selected=name;
    render();
  }},name));
  controls.append(...buttons);
  function render() {
    buttons.forEach((b,i)=>b.setAttribute('aria-pressed',String(formats[i]===selected)));
    const status=h('small',{role:'status'});
    const prefix=command || 'argus '+(filename?'check --plan '+filename:scan?'scan':'check')+flags;
    let value=prefix, label='Copy local check', note;
    switch (selected) {
    case 'Summary':
      note='Find tests, callers and files Argus may skip. No upload or model call.';
      break;
    case 'Test list':
      value+=scan?' --tests':' --tests=first';
      label='Copy test command';
      note=scan?'See where to add tests.':'See up to eight tests to try and which edits they reach. Use --tests for the full list.';
      break;
    case 'Agent task':
      value+=' --task';
      label='Copy task command';
      note='Run locally, then paste the result into your coding agent. It includes paths and Git IDs. Argus sends nothing.';
      break;
    default: {
      const compare=selected==='Compare branch';
      const output=compare?'branch.html':filename?filename.replace(/\.json$/,'.html'):scan?'scan.html':'review.html';
      value=(compare?'argus scan --base main'+flags:prefix)+' --html '+output;
      label=compare?'Copy comparison':'Copy command';
      note=[compare && 'Replace main with your local base branch if needed. ', 'Open ',h('code','',output),
        ' in a browser. Use a new filename each time and keep reports private.'];
    }
    }
    result.replaceChildren(commandLine(value,label,status),status,h('small','',note));
  }
  target.hidden=!!command;
  render();
  return {view,setTarget(choice) {
    if (!choice) return;
    flags=choice[2];
    target.textContent=choice[3]+(flags.startsWith(' --base main')?' Replace main with your local base branch if needed.':'');
    render();
  }};
}

// The console only describes offline commands. Keep shell text independent
// of repository, branch, model output and arbitrary paths in findings.
export function localReport(kind='check',filename='') {
  const plan=kind==='plan', scan=kind==='scan';
  if (plan && !/^argus-[1-9][0-9]*-[a-f0-9]{8}\.json$/.test(filename)) return null;
  const targets=scan?scanTargets:changeTargets;
  const commands=localOutput({scan,filename:plan?filename:''});
  commands.setTarget(plan?['plan','','','Save the plan first. Use its actual path to check the selected lines.']:targets[0]);
  const title=scan?'Version to scan':'What to check locally';
  const picker=!plan && select(title,targets,targets[0][0],event=>{
    commands.setTarget(targets.find(([id])=>id===event.target.value));
  });
  return h('details','local-report',
    h('summary','',plan?'Open the plan as an offline report':scan?'Scan a local checkout':'Check changes before opening a PR'),
    h('div','stack',
      h('p','','Run in your project. Argus keeps the code local. No tests or models run.'),
      picker && field(title,picker),
      commands.view,
      h('small','','Have test results? Add ',h('code','','--coverage coverage.xml'),' using your report for this version.'),
      h('details','cli-help',h('summary','','Need the CLI?'),
        h('p','','In a trusted Argus checkout, run ',h('code','','go install ./cmd/argus'),
          '. Then run ',h('code','',scan?'argus help scan':'argus help check'),' in your project.'))));
}
