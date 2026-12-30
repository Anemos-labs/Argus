import {h,button} from './ui.js';

// The console only describes an offline command. Keep shell text independent
// of repository, branch, model output and arbitrary paths in findings.
export function localReport(kind='check',filename='') {
  const plan=kind==='plan', scan=kind==='scan';
  if (plan && !/^argus-[1-9][0-9]*-[a-f0-9]{8}\.json$/.test(filename)) return null;
  const output=plan?filename.replace(/\.json$/,'.html'):scan?'scan.html':'review.html';
  const command='argus '+(plan?'check --plan '+filename:scan?'scan':'check')+' --html '+output;
  const code=h('code','',command);
  const status=h('small',{role:'status'});
  const copy=button('Copy command',async()=>{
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
  return h('details','local-report',
    h('summary','',plan?'Open the plan as an offline report':scan?'Scan a local checkout':'Check changes before opening a PR'),
    h('div','stack',
      h('p','',scan?'Explore the committed files and edit history at your local HEAD.':
        plan?'Save the plan first. Use its actual path to recheck the selected lines and find nearby tests.':
          'Find tests, callers and review gaps for tracked edits. Stage new files to include them.'),
      h('p','','Run in your checkout with the Argus CLI. No upload or model call.'),
      h('div','local-command',code,copy),status,
      h('small','','Have test results? Add ',h('code','','--coverage coverage.xml'),' using the path to your Cobertura, LCOV or Go report for this revision.'),
      h('small','','Open ',h('code','',output),' in your browser. Use a new filename each time. Keep project paths and Git IDs private.')));
}
