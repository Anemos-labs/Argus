// Only these fixed imports can be triggered by navigation. Keep the
// sign-in shell independent from review, provider and visualization code.
export const pages={
  overview:['Overview',()=>import('./overview.js')],
  reviews:['Reviews',()=>import('./reviews.js')],
  operations:['Performance',()=>import('./operations.js')],
  projects:['Projects',()=>import('./projects.js')],
  map:['Code map',()=>import('./knowledge.js'),'codeMap'],
  scan:['Repository scan',()=>import('./scan.js'),'repositoryScan'],
  memory:['Memory',()=>import('./knowledge.js')],
  settings:['Settings',()=>import('./readiness.js')]
};

const loaded=new Map();

async function load(name) {
  const [,fetchModule,entry=name]=pages[name];
  const activity=name==='overview' || name==='reviews';
  const scene=activity || name==='map' || name==='memory';
  const [page,live,graphics]=await Promise.all([
    fetchModule(),
    activity ? import('./live.js') : null,
    scene ? import('./constellation.js') : null
  ]);
  const build=(ctx,detail,query)=>name==='reviews' && detail ? page.reviewDetail(ctx,detail,query) : page[entry](ctx,detail);
  loaded.set(name,{
    live,
    build:scene ? (...args)=>graphics.reserveScene(()=>build(...args)) : build
  });
}

// Cached pages must still render synchronously. Back and Forward restore
// the selected row and focus immediately after the page has been built.
// The cache holds only module functions, never the context of a session.
export function pageLoader(start,ready,failed) {
  let pending;
  function cancel() { pending=undefined; }
  function select(name,navigated) {
    const page=loaded.get(name);
    if (page) {
      cancel();
      return page;
    }
    if (pending?.name===name) {
      pending.navigated ||= navigated;
      return;
    }
    const request={name,navigated};
    pending=request;
    start(name);
    load(name).then(()=>{
      if (request!==pending) return;
      cancel();
      ready(request.navigated);
    },()=>{
      if (request!==pending) return;
      failed(name);
    });
  }
  return {select,cancel};
}
