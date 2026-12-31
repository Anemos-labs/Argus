import {h, icon, fmt, hash} from './ui.js';

const integer=(n,max)=>Number.isInteger(n) && n>=0 && n<=max;
const flag=value=>value===undefined || typeof value==='boolean';
const count=(n,label)=>fmt(n)+' '+label+(n===1?'':'s');
const kinds={new:'Added',moved:'Moved',edited:'Edited','':'Unchanged code'};

// A scan may predate comparisons or have only a current map. Never pair
// reports in the browser. The service resolves all IDs in the current scan.
export function scanChanges(report,demo) {
  const d=report.changes, files=report.files;
  const revision=demo?/^[a-f0-9]{8}$/:/^(?:[a-f0-9]{40}|[a-f0-9]{64})$/;
  if (!d || typeof d.base!=='string' || !revision.test(d.base) ||
      d.base.length!==report.base.length || d.base===report.base || !integer(d.files,12000) ||
      !integer(d.tests,d.files) || !integer(d.links,100000) || !flag(d.partial) || !flag(d.uncertain) ||
      !Array.isArray(d.rows) || d.rows.length>files.length) return null;
  const partial=Boolean(report.partial || report.skipped || report.parseGaps || d.partial);
  const rows=new Map(), groups=new Map();
  const add=(key,id)=>{
    if (!groups.has(key)) groups.set(key,[]);
    groups.get(key).push(id);
  };
  let last=-1;
  for (const item of d.rows) {
    if (!item || !integer(item.file,files.length-1) || item.file<=last ||
        item.kind!==undefined && (typeof item.kind!=='string' || !Object.hasOwn(kinds,item.kind)) ||
        !integer(item.consumers ?? 0,d.links) || !integer(item.testDistance ?? 0,Math.min(d.links,Math.max(0,d.files-1))) ||
        !flag(item.test) || !flag(item.testViaEmbed) || item.testViaEmbed && !item.testDistance ||
        item.testDistance && (!d.tests || item.test) ||
        item.kind==='new' && (item.consumers || item.test || item.testDistance)) return null;
    const {file:id,kind='',testDistance:distance=0,consumers=0,earlierCaller:caller}=item;
    const f=files[id], comparable=kind!=='new' && !item.test && !f.test;
    const lost=comparable && distance>0 && !item.testViaEmbed && !f.testDistance && !partial;
    const gained=comparable && !distance && f.testDistance>0 && !f.testViaEmbed && !partial;
    if (caller!==undefined && (!integer(caller,files.length-1) || caller===id || !comparable || !distance || f.testDistance)) return null;
    last=id;
    const change=lost?'lost':gained?'gained':null;
    if (change) add(change,id);
    if (kind!=='new' && consumers!==f.consumers) add('callers',id);
    if (kind!=='new' && !change && (Boolean(f.test)!==Boolean(item.test) ||
        (f.testDistance || 0)!==distance || Boolean(f.testViaEmbed)!==Boolean(item.testViaEmbed))) add('other',id);
    add(kind || 'unchanged',id);
    rows.set(id,{kind,consumers,distance,caller,change,test:item.test,embed:item.testViaEmbed});
  }
  const absent=d.files-files.length+(groups.get('new')?.length || 0);
  if (absent<0) return null;

  // Follow one earlier route until a step is absent in today's graph.
  // Cache its endpoint so a long shared chain costs one walk for all rows.
  const lost=groups.get('lost') || [];
  for (const id of lost) {
    let current=id;
    const path=[];
    let gap;
    while (true) {
      const row=rows.get(current);
      if ('gap' in row) {gap=row.gap;break;}
      path.push(row);
      const start=row.caller;
      if (start===undefined || !files[current].callers?.includes(start)) {
        gap={start,end:current,size:0};break;
      }
      const next=rows.get(start);
      if (next?.change!=='lost' || next.distance!==row.distance-1) break;
      current=start;
    }
    if (gap) gap.size+=path.length;
    for (const row of path) row.gap=gap;
  }
  // Put unchanged files that lost their last link first. Keep a stable
  // order across pages and filters. Categories can overlap.
  const rank=id=>{
    const r=rows.get(id);
    return r.change==='lost'?(r.kind?1:0):r.change==='gained'?2:3;
  };
  const order=[...rows.keys()];
  const compare=(a,b)=>rank(a)-rank(b) || files[b].consumers-files[a].consumers || a-b;
  order.sort(compare);
  // Keep rows that share a missing step adjacent, even with a filter.
  const position=new Map();
  for (const id of order) {
    const key=rows.get(id).gap || id;
    if (!position.has(key)) position.set(key,position.size);
  }
  const grouped=(a,b)=>position.get(rows.get(a).gap || a)-position.get(rows.get(b).gap || b) || compare(a,b);
  for (const group of groups.values()) group.sort(grouped);
  order.sort(grouped);
  groups.set('all',order);
  const filters=[
    ['all','All changes'],['lost','Lost test link'],['gained','Gained test link'],
    ['other','Other test changes'],['callers','Caller count changed'],['unchanged','Unchanged code'],
    ['new','Added'],['edited','Edited'],['moved','Moved']
  ].filter(([key])=>groups.has(key)).map(([key,label])=>[key,label+' ('+fmt(groups.get(key).length)+')']);
  const totals=['files','tests','links'].map((key,i)=>['Files','Tests','Links'][i]+' '+fmt(d[key])+' → '+
    fmt(i?report[key]:files.length)).join(' · ');
  const caution=partial?' A map is incomplete. Lost and gained links are hidden.':
    d.uncertain || report.tentative || report.unresolved?' Some imports were unresolved or tentative.':'';
  return {rows,order,filters,absent,groups,base:d.base,partial,
    description:[totals+'.', missing(absent), caution.trim(), 'Test links are estimates. No tests ran.'].filter(Boolean).join(' ')};
}

const missing=n=>n?count(n,'earlier file')+(n===1?' is':' are')+' absent from this map.':'';

export function changeSummary(changes,attrs) {
  const {order,groups,base,absent,partial}=changes;
  const lost=groups.get('lost')?.length,gained=groups.get('gained')?.length;
  const since=h('span',{class:'scan-since',id:'scan-since'},'Since ',hash(base));
  if (!order.length) return h('div','scan-before',since,
    missing(absent) || (partial?'Comparison limited by an incomplete map.':'No file, caller count or test distance changes on the map.'));
  return h('button',{...attrs,class:'scan-compare','aria-describedby':'scan-since scan-tally'},
    since,h('span',{class:'scan-tally',id:'scan-tally'},
      h('b','',count(order.length,'file')+' to review'),
      lost && h('span','scan-lost',count(lost,'lost test link')),
      gained && h('span','scan-gained',count(gained,'gained test link')),
      partial && h('span','scan-lost','Limited comparison')),
    h('span','scan-view','Compare scans',icon('right',15)));
}

function previousTest(row) {
  if (row.test) return 'Previously a test file';
  if (!row.distance) return 'Previously unlinked';
  if (row.embed) return 'Previously linked only by Go embed';
  return row.distance===1?'Had a direct test':'Was '+count(row.distance,'link')+' from a test';
}

export function changeDetails(changes,f,i) {
  const row=changes.rows.get(i);
  const callerChange=row.kind!=='new' && row.consumers!==f.consumers;
  const labels=[kinds[row.kind],callerChange?'Callers '+fmt(row.consumers)+' → '+fmt(f.consumers):count(f.consumers,'caller')];
  if (row.kind!=='new' && (Boolean(row.test)!==Boolean(f.test) || row.distance!==(f.testDistance || 0) ||
      Boolean(row.embed)!==Boolean(f.testViaEmbed))) labels.push(previousTest(row));
  return h('small','',labels.join(' · '));
}

export function changeRows(changes,ids,link,fileRow) {
  const items=[];
  let previous;
  for (const id of ids) {
    const {gap}=changes.rows.get(id);
    if (gap && gap!==previous) {
      items.push(h('div','scan-break',
        h('h2','',gap.start===undefined?'Earlier caller missing from this map':'Missing connection',
          h('small','',count(gap.size,'affected file'))),
        h('div','scan-pair',gap.start===undefined?link(gap.end):
          [link(gap.start),icon('arrow',14),link(gap.end)])));
    }
    items.push(fileRow(id));
    previous=gap;
  }
  return items;
}
