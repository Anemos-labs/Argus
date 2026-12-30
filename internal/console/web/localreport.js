import {h,button,modal} from './ui.js';

export function commandLine(command,label,status) {
  const code=h('code','',command);
  const copy=button(label,async()=>{
    status.textContent='';
    try {
      await navigator.clipboard.writeText(command);
      status.textContent='Command copied.';
    } catch {
      if (!code.isConnected) return;
      const selection=window.getSelection();
      selection?.selectAllChildren(code);
      status.textContent=selection?.toString()===command?'Command selected. Use your device’s copy command.':'Select the command to copy it.';
    }
  },'copy','small');
  return h('div','local-command',code,copy);
}

// The commit pair is the only variable part of this shell command. Never
// include branch names, project paths, a title or a pasted URL.
function localSteps({base,head}) {
  const full=id=>typeof id==='string' && (id.length===40 || id.length===64) &&
    !/[^0-9a-f]/i.test(id) && !/^0+$/.test(id);
  if (!full(base) || !full(head) || base.length!==head.length) return null;
  const command='argus check --base '+base.toLowerCase()+' --head '+head.toLowerCase();
  const status=h('small',{role:'status'});
  return h('div','stack',
    h('p','','Find tests, callers and files Argus may skip. No upload or model credits.'),
    commandLine(command,'Copy local check',status),status,
    h('small','','Run with the Argus CLI in a checkout that has both commits. Your branch and edits stay untouched. Add ',
      h('code','','--tests'),' for the test plan only.'));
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

// The console only describes offline commands. Keep shell text independent
// of repository, branch, model output and arbitrary paths in findings.
export function localReport(kind='check',filename='') {
  const plan=kind==='plan', scan=kind==='scan';
  if (plan && !/^argus-[1-9][0-9]*-[a-f0-9]{8}\.json$/.test(filename)) return null;
  const output=plan?filename.replace(/\.json$/,'.html'):scan?'scan.html':'review.html';
  const command='argus '+(plan?'check --plan '+filename:scan?'scan':'check');
  const status=h('small',{role:'status'});
  return h('details','local-report',
    h('summary','',plan?'Open the plan as an offline report':scan?'Scan a local checkout':'Check changes before opening a PR'),
    h('div','stack',
      h('p','',scan?'Explore the committed files and edit history at your local HEAD.':
        plan?'Save the plan first. Use its actual path to recheck the selected lines and find nearby tests.':
          'Find tests, callers and review gaps for tracked edits. Stage new files to include them.'),
      h('p','','Run in your checkout with the Argus CLI. No upload or model call.'),
      commandLine(command+' --html '+output,'Copy command',status),
      scan ? [
        h('p','','Compare checks and test links since the branch split from ',h('code','','main'),'. Replace main with your local base branch.'),
        commandLine('argus scan --base main --html branch.html','Copy comparison',status),
        h('p','','To decide where to add or extend tests, start with test priorities.'),
        commandLine('argus scan --tests','Copy test command',status)
      ] : [
        h('p','','To see which tests to run first in the terminal, use this command. It runs no tests.'),
        commandLine(command+' --tests','Copy test command',status)
      ],
      status,
      h('small','','Have test results? Add ',h('code','','--coverage coverage.xml'),' using the path to your Cobertura, LCOV or Go report for this revision.'),
      h('small','','Open ',h('code','',output),scan && [' or ',h('code','','branch.html')],' in your browser. Use a new filename each time. Keep project paths and Git IDs private.')));
}
