import {h, badge, fmt, icon, sourceURL} from './ui.js';

export function fileLink(repo, revision, path) {
  const text=h('code','scan-path',path);
  const url=sourceURL(repo,revision,path);
  if (!url) return text;
  return h('a',{href:url,target:'_blank',rel:'noopener noreferrer',class:'scan-link',title:'View this revision on GitHub'},
    text,icon('external',13));
}

// A historical suggestion can never create an import, a path to a test,
// or a claim about a resolution. Older servers omit the entire section.
function parsePatterns(p) {
  if (!p || !Number.isInteger(p.compared) || p.compared<1 || p.compared>64 ||
      !Number.isInteger(p.broad) || p.broad<0 || p.broad>p.compared) return null;
  const {often=[],together=[]}=p;
  if (!Array.isArray(often) || !Array.isArray(together) || often.length>24 || together.length>24) return null;
  const counts=new Map();
  const eligible=x=>{
    if (!x || typeof x.path!=='string' || !x.path || x.path.length>320 ||
        !Number.isInteger(x.edits) || x.edits<3 || x.edits>p.compared-p.broad ||
        x.test!==undefined && typeof x.test!=='boolean') return false;
    const previous=counts.get(x.path);
    if (previous && (x.edits!==previous.edits || Boolean(x.test)!==Boolean(previous.test))) return false;
    counts.set(x.path,x);
    return true;
  };
  if (!often.every(eligible)) return null;
  for (const pair of together) {
    if (!pair || !eligible(pair.file) || !eligible(pair.other) || pair.file.path===pair.other.path ||
        !Number.isInteger(pair.shared) || pair.shared<3 || pair.shared>Math.min(pair.file.edits,pair.other.edits) ||
        pair.shared*2<pair.file.edits || pair.shared*4<pair.other.edits ||
        pair.file.edits+pair.other.edits-pair.shared>p.compared-p.broad) return null;
  }
  return {counts,together,compared:p.compared,broad:p.broad,limited:p.limited===true};
}

export function sampleSize(p) {
  const skipped=p.broad?' Skipped '+fmt(p.broad)+' with more than 32 paths.':'';
  return 'Compared '+fmt(p.compared)+(p.compared===1?' recent commit.':' recent commits.')+skipped+
    (p.limited?' Showing a selection of the strongest matches.':'');
}

export function scanHistory(report) {
  const p=parsePatterns(report.patterns);
  if (!p || !p.counts.size) return null;
  const ids=new Map(report.files.map((f,i)=>[f.path,i]));
  const edits=new Map(), together=new Map();
  for (const f of p.counts.values()) {
    const id=ids.get(f.path);
    if (id===undefined || Boolean(report.files[id].test)!==Boolean(f.test)) return null;
    edits.set(id,f.edits);
    together.set(id,[]);
  }
  // A whole scan includes eligible edit counts beyond the smaller list
  // of co-change suggestions. Keep older snapshots usable too.
  for (const [id,file] of report.files.entries()) {
    const n=file.recentEdits;
    if (n===undefined) continue;
    if (!Number.isInteger(n) || n<3 || n>p.compared-p.broad ||
        edits.has(id) && n!==edits.get(id)) return null;
    edits.set(id,n);
    together.set(id,[]);
  }
  const order=[...edits.keys()].sort((a,b)=>edits.get(b)-edits.get(a) || a-b);
  for (const {file,other,shared} of p.together) {
    const a=ids.get(file.path), b=ids.get(other.path);
    together.get(a).push({id:b,shared});
    together.get(b).push({id:a,shared});
  }
  return {order,edits,together,description:sampleSize(p)};
}

// Don't re-suggest a selection or any file already present in a route.
// Evaluate the fraction from the selected side in either direction.
export function historySuggestions(history,selected,plan) {
  if (!history) return [];
  const candidates=new Map();
  for (const from of [...selected].sort((a,b)=>a-b)) {
    const edits=history.edits.get(from);
    for (const {id,shared} of history.together.get(from)||[]) {
      if (plan.routes.has(id) || shared*2<edits) continue;
      const previous=candidates.get(id);
      if (!previous || shared>previous.shared || shared===previous.shared && edits<previous.edits) {
        candidates.set(id,{id,from,shared,edits});
      }
    }
  }
  return [...candidates.values()].sort((a,b)=>b.shared-a.shared || a.edits-b.edits || a.id-b.id);
}

export function relatedEdits(run) {
  const m=run.map;
  if (run.status!=='completed' || !run.number || !m || !run.head || m.head!==run.head ||
      !run.base || m.base!==run.base || m.pr_index?.overlay) return null;
  const p=parsePatterns(m.patterns);
  if (!p?.together.length) return null;
  const link=f=>fileLink(run.repo,run.head,f.path);
  return h('details','review-patterns',
    h('summary','','Often changed together · '+fmt(p.together.length)),
    h('p','result-reasons',sampleSize(p)+' Check these files for related behavior. Past edits alone cannot establish a dependency.'),
    h('ul','paired-paths',p.together.map(({file,other,shared})=>h('li','',
      h('div','paired-detail',link(file),
        h('small','',fmt(shared)+' of '+fmt(file.edits)+' edits also changed')),
      h('div','paired-detail',link(other),
        h('small','',other.test && badge('Test','indexed'),fmt(other.edits)+' edits overall'))))));
}
