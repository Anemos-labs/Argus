import {h, button, field, fmt, formDialog, sourceURL, validCount} from './ui.js';
import {commandLine} from './localreport.js';

// Read only an explicit local CLI report. Never accept links, display
// names, a dependency graph or ranking from the chosen file. Return just
// numeric observations for IDs in this exact service scan.
function measurements(scan, json) {
  if (json?.version!==1 || json.scope!=='scan' || !Array.isArray(json.coverage?.files))
    throw new Error('Choose a JSON file from argus scan with --coverage. Raw test results need the CLI first.');
  if (json.head!==scan.base)
    throw new Error('Different revision. Run the scan at '+scan.base.slice(0,12)+' or refresh the code map.');
  const invalid=()=>new Error('Unexpected measurements. Generate a fresh JSON scan with the Argus CLI.');
  const rows=json.coverage.files;
  if (rows.length>12000) throw invalid();
  const ids=new Map(scan.files.map((f,i)=>[f.path,i]));
  const paths=json.coverage.testPaths ?? [];
  if (!Array.isArray(paths) || paths.length>12000 || new Set(paths).size!==paths.length) throw invalid();
  const tests=paths.map(path=>{
    if (typeof path!=='string' || !path || path.length>4096) throw invalid();
    const i=ids.get(path);
    // Project exclusions can leave a CLI test outside the saved map.
    return scan.files[i]?.test ? i : undefined;
  });
  const reached=new Map();
  const seen=new Set(), data=new Map(), misses=[];
  let total=0,linked=0;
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
    const hits=row.tests ?? [];
    if (!Array.isArray(hits) || hits.length>tests.length) throw invalid();
    const unique=new Set(),byTest=[];
    for (const h of hits) {
      if (!validCount(h?.test) || h.test>=tests.length || unique.has(h.test) ||
          ![h.first,h.lines,h.blocks].every(validCount) || !h.first || h.first>2147483647 ||
          h.lines>row.lines.hit || h.blocks>row.blocks.hit || !(h.lines+h.blocks)) throw invalid();
      unique.add(h.test);
      linked+=h.lines+h.blocks;
      if (linked>500000) throw invalid();
      const test=tests[h.test];
      if (test===undefined) continue;
      const hit={id,test,first:h.first,lines:h.lines,blocks:h.blocks};
      byTest.push(hit);
      if (!reached.has(test)) reached.set(test,[]);
      reached.get(test).push(hit);
    }
    data.set(id,{lines,blocks,first,byTest});
  }
  if (!data.size) throw new Error('No matching measurements. Check the paths, test scope and revision in your scan.');
  const observed=[...reached.keys()].sort((a,b)=>reached.get(b).length-reached.get(a).length || a-b);
  return {data,misses,reached,observed};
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
      h('p','','Replace ',h('code','','coverage.xml'),' with your LCOV, Cobertura, coverage.py JSON or Go report. Use a new output filename.'),
      commandLine('argus scan --coverage coverage.xml --json > scan.json','Copy command',status),status,
      h('details','scan-hits',h('summary','','Which tests reached each file?'),
        h('p','','For pytest-cov, run tests with ',h('code','','--cov-context=test'),' and export with ',
          h('code','','coverage json --show-contexts'),'. Give the JSON report to Argus using ',h('code','','--coverage'),'.'),
        h('p','','For a report from just one test file, replace ',h('code','','--coverage coverage.xml'),
          ' with ',h('code','','--test-coverage tests/cart.test.js=cart.info'),'. Use your own test and report paths.')),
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

export function coverageTools(scan,signal,update,showTests) {
  const host=h('div','scan-coverage');
  const summary=h('small',{role:'status'});
  const choose=button('Use local test results',()=>openScan(scan,signal,host,apply),'file','small');
  const clear=button('Remove results',()=>apply(null),'close','small quiet');
  const tests=button('Recorded tests',showTests,'file','small');
  clear.hidden=tests.hidden=true;
  host.append(summary,choose,tests,clear);
  function apply(result) {
    clear.hidden=!result;
    choose.hidden=Boolean(result);
    summary.textContent=result?fmt(result.data.size)+' measured · '+fmt(result.misses.length)+' with misses'+
      (result.observed.length?' · '+fmt(result.observed.length)+(result.observed.length===1?' test file':' test files'):'')+' · This tab only':'';
    update(result);
    if (!host.hidden) (result?clear:choose).focus();
  }
  return {host,tests};
}

// Only render a page of relationships. One integration test can touch
// thousands of files. Always construct links from the saved scan.
export function recordedHits(project,report,hits,link,byTest=false,total=hits?.length) {
  if (!hits?.length) return null;
  const count=(n,unit)=>fmt(n)+' '+unit+(n===1?'':'s');
  const label=hits.length!==total ? count(hits.length,'matching file')+' of '+fmt(total) :
    byTest ? 'Reached '+count(hits.length,'file') : 'Reached by '+count(hits.length,'test file');
  const body=h('div','scan-hit-list');
  const disclosure=h('details','scan-hits',h('summary','',label),body);
  function draw(start) {
    const end=Math.min(start+8,hits.length);
    const rows=hits.slice(start,end).map(hit=>{
      const source=report.files[hit.id];
      const url=sourceURL(project.repo,report.base,source.path,hit.first);
      const text=[hit.lines && count(hit.lines,'line'),hit.blocks && count(hit.blocks,'block')].filter(Boolean).join(' and ');
      return h('div','scan-pair',link(byTest?hit.id:hit.test),
        h('div','inline',text,url && h('a',{class:'text-link',href:url,target:'_blank',rel:'noopener noreferrer',
          'aria-label':'First hit at line '+fmt(hit.first)+' in '+source.path},
          'First hit at line '+fmt(hit.first))));
    });
    if (hits.length>8) {
      const move=delta=>{draw(start+delta);(body.querySelector('a') || disclosure.firstChild).focus();};
      rows.push(h('div','inline',start>0 && button('Previous hits',()=>move(-8),'left','small'),
        fmt(start+1)+'–'+fmt(end)+' of '+fmt(hits.length),end<hits.length && button('Next hits',()=>move(8),'right','small')));
    }
    body.replaceChildren(...rows);
  }
  disclosure.addEventListener('toggle',()=>draw(0),{once:true});
  return disclosure;
}

export function missedSummary(project,report,id,record) {
  const {lines,blocks,first}=record;
  const text=[lines && fmt(lines)+(lines===1?' line':' lines'),blocks && fmt(blocks)+(blocks===1?' block':' blocks')].filter(Boolean);
  const url=first && sourceURL(project.repo,report.base,report.files[id].path,first);
  return h('div','inline scan-missed','Missed '+text.join(' and '),
    url && h('a',{class:'text-link',href:url,target:'_blank',rel:'noopener noreferrer'},'See line '+fmt(first)));
}
