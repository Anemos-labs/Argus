import {h, button, field, fmt, formDialog, sourceURL, validCount} from './ui.js';
import {commandLine} from './localreport.js';

// Read only an explicit local CLI report. Never accept links, display
// names, a dependency graph or ranking from the chosen file. Return just
// numeric observations for non-test IDs in this exact service scan.
function measurements(scan, json) {
  if (json?.version!==1 || json.scope!=='scan' || !Array.isArray(json.coverage?.files))
    throw new Error('Choose a JSON file from argus scan with --coverage. Raw test results need the CLI first.');
  if (json.head!==scan.base)
    throw new Error('Different revision. Run the scan at '+scan.base.slice(0,12)+' or refresh the code map.');
  const invalid=()=>new Error('Unexpected measurements. Generate a fresh JSON scan with the Argus CLI.');
  const rows=json.coverage.files;
  if (rows.length>12000) throw invalid();
  const ids=new Map(scan.files.map((f,i)=>[f.path,i]));
  const seen=new Set(), data=new Map(), misses=[];
  let total=0;
  for (const row of rows) {
    if (typeof row?.path!=='string' || seen.has(row.path)) throw invalid();
    seen.add(row.path);
    const id=ids.get(row.path);
    if (id===undefined || scan.files[id].test) continue;
    if (['missing','no_overlap','out_of_range'].includes(row.state)) continue;
    const counts=[row.lines?.hit,row.lines?.missed,row.blocks?.hit,row.blocks?.missed];
    if (row.state!=='measured' || !counts.every(validCount)) throw invalid();
    const amount=counts.reduce((sum,n)=>sum+n,0);
    total+=amount;
    if (!amount || total>500000) throw invalid();
    const lines=row.lines.missed, blocks=row.blocks.missed;
    let first;
    if (lines || blocks) {
      misses.push(id);
      const regions=row.regions || [];
      if (!Array.isArray(regions) || regions.length>256) throw invalid();
      first=regions.find(p=>p?.hit===false)?.start;
      if (first!==undefined && (!validCount(first) || !first)) throw invalid();
    }
    data.set(id,{lines,blocks,first});
  }
  if (!data.size) throw new Error('No matching measurements. Check the paths, test scope and revision in your scan.');
  return {data,misses};
}

async function readResults(scan, file) {
  if (!file?.size || file.size>24*1024*1024) throw new Error('Choose a JSON scan up to 24 MiB.');
  let json;
  try {
    json=JSON.parse(await file.text());
  } catch {
    throw new Error('Couldn’t read that file. Choose a JSON scan made with the command above.');
  }
  return measurements(scan,json);
}

function openScan(scan,signal,host,apply) {
  let result;
  const input=h('input',{type:'file',name:'scan',accept:'.json',required:true});
  const status=h('small',{role:'status'});
  const dialog=formDialog('Use local test results',[
    h('div','stack',
      h('p','','Run your tests with coverage on commit ',h('code','',scan.base.slice(0,12)),'. Argus checks the scan commit but cannot verify which code your tests ran.'),
      h('p','','Replace ',h('code','','coverage.xml'),' with your LCOV, Cobertura or Go report. Use a new output filename.'),
      commandLine('argus scan --coverage coverage.xml --json > scan.json','Copy command',status),status,
      field('Local scan JSON',input,'Up to 24 MiB. The file stays in this tab.'),
      h('small','','Only measurements for files in this scan are used. Your saved map and downloads stay unchanged.'))
  ],'Show results',async form=>{
    const parsed=await readResults(scan,form.get('scan'));
    if (dialog.open && host.isConnected) result=parsed;
  });
  const close=()=>dialog.close();
  signal.addEventListener('abort',close,{once:true});
  window.addEventListener('hashchange',close);
  dialog.addEventListener('close',()=>{
    signal.removeEventListener('abort',close);
    window.removeEventListener('hashchange',close);
    if (result && !signal.aborted && host.isConnected) apply(result);
  },{once:true});
}

export function coverageTools(scan,signal,update) {
  const host=h('div','scan-coverage');
  const summary=h('small',{role:'status'});
  const choose=button('Use local test results',()=>openScan(scan,signal,host,apply),'file','small');
  const clear=button('Remove results',()=>apply(null),'close','small quiet');
  clear.hidden=true;
  host.append(summary,choose,clear);
  function apply(result) {
    clear.hidden=!result;
    choose.hidden=Boolean(result);
    summary.textContent=result?fmt(result.data.size)+' measured · '+fmt(result.misses.length)+' with misses · This tab only':'';
    update(result);
    (result?clear:choose).focus();
  }
  return host;
}

export function missedSummary(project,report,id,record) {
  const {lines,blocks,first}=record;
  const text=[lines && fmt(lines)+(lines===1?' line':' lines'),blocks && fmt(blocks)+(blocks===1?' block':' blocks')].filter(Boolean);
  const url=first && sourceURL(project.repo,report.base,report.files[id].path,first);
  return h('div','inline scan-missed','Missed '+text.join(' and '),
    url && h('a',{class:'text-link',href:url,target:'_blank',rel:'noopener noreferrer'},'See line '+fmt(first)));
}
