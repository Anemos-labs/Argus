import {badge, button, fmt, h, icon, modal, muted, relative} from './ui.js';
import {discussionStatus} from './outcome.js';

// Keep root IDs as decimal strings, including values above MAX_SAFE_INTEGER.
// The endpoint returns only App discussions with at least one task. An
// inconsistent list cannot establish that the PR has no outstanding replies.
function complete(result,minimum) {
  if (!result || discussionStatus(result).unavailable || result.total<minimum ||
      result.total>10000 || !Array.isArray(result.pending) || result.pending.length>result.total) return false;
  const roots=new Set();
  let open=0,missing=0;
  for (const item of result.pending) {
    if (typeof item?.root!=='string' || !/^[1-9][0-9]{0,18}$/.test(item.root) ||
        BigInt(item.root)>9223372036854775807n || roots.has(item.root) ||
        typeof item.open!=='boolean' || typeof item.missingReason!=='boolean' ||
        typeof item.outdated!=='boolean' || !(item.open || item.missingReason)) return false;
    roots.add(item.root);
    if (item.open) open++;
    if (item.missingReason) missing++;
  }
  return open===result.open && missing===result.missingReasons;
}

function threadList(url,pending) {
  const list=h('ol',{class:'thread-tasks','aria-label':'Threads needing attention'});
  let shown=0;
  const more=button('Show more threads',()=>{
    const first=shown;
    append();
    list.children[first].querySelector('a')?.focus();
  },'down','small');
  function append() {
    const end=Math.min(shown+10,pending.length);
    for (;shown<end;shown++) {
      const task=pending[shown];
      let action='Resolve the thread';
      if (task.missingReason) action=task.open ? 'Reply with a reason and resolve' : 'Reply with a reason';
      const label='Thread '+fmt(shown+1);
      const id='thread-action-'+shown;
      list.append(h('li','',h('div','inline',url ?
        h('a',{class:'text-link',href:url+'#discussion_r'+task.root,target:'_blank',rel:'noopener noreferrer',
          'aria-describedby':id},label,icon('external',14)) : h('strong','',label),
        badge(task.open?'Open':'Resolved',task.open?'blue':'neutral',false),
        task.outdated && badge('Outdated','neutral',false)),h('span',{id},action)));
    }
    more.hidden=shown===pending.length;
  }
  append();
  return [list,more];
}

export function replyHelp() {
  return h('div','reply-help',
    h('p','','A repository owner, member or collaborator must reply in the same thread. ',
      'Start with one of these labels and explain why in at least three meaningful words. Repeats, links and acknowledgements do not count.'),
    h('div','inline',['Fixed:','Intentional:','False positive:','Not applicable:'].map(label=>h('code','',label))));
}

function showThreads(ctx,run,url) {
  const controller=new AbortController();
  const summary=h('strong',{role:'status','aria-atomic':'true'});
  const results=h('div','thread-results');
  const refresh=button('Check again',load,'refresh','small');
  const dialog=modal('Current PR discussions',[
    h('div','dialog-content',
      h('div','stack',h('strong','',h('bdi','',run.repo),' #'+run.number),
        muted(ctx.demo?'Sample threads · Read-only':'All revisions · Read-only GitHub lookup')),
      summary,results),
    h('div','dialog-actions',!ctx.demo && refresh,button('Done',()=>dialog.close(),null,'primary small'))
  ],'thread-check');
  window.addEventListener('hashchange',()=>dialog.close(),{signal:controller.signal});
  dialog.addEventListener('close',()=>controller.abort(),{once:true});
  async function load() {
    refresh.disabled=true;
    results.replaceChildren();
    summary.textContent='Checking GitHub…';
    try {
      const data=ctx.demo ? run.exampleThreads :
        await ctx.post('runs/'+encodeURIComponent(run.id)+'/discussions/check',{},controller.signal);
      if (!dialog.open) return;
      if (!complete(data,run.discussionGate.total)) throw new Error();
      const n=data.pending.length;
      const total=fmt(data.total)+(data.total===1?' thread':' threads');
      summary.textContent=n ? fmt(n)+' of '+total+(n===1?' needs':' need')+' attention' :
        'No open threads or missing reasons found.';
      const detail=n ? 'Open a thread on GitHub to reply or resolve it. This lookup leaves the saved check unchanged.' :
        'Argus rechecks automatically. Other requirements still apply.';
      results.append(ctx.demo ? muted('A resolved thread can still need an explanation.') :
        muted(relative(new Date().toISOString()),' · ',detail));
      if (data.missingReasons) results.append(h('details','thread-help',h('summary','','How to write a valid reply'),replyHelp()));
      if (n) results.append(...threadList(url,data.pending));
    } catch {
      if (!dialog.open) return;
      results.replaceChildren();
      summary.textContent='Could not verify all Argus threads. Check the PR on GitHub or try again.';
    } finally {
      refresh.disabled=false;
    }
  }
  load();
}

export function checkThreads(ctx,project,run,url) {
  if (ctx.demo) return run.exampleThreads && button('View sample threads',()=>showThreads(ctx,run,null),'branch','small');
  if (!url || !ctx.system.discussionChecks || !ctx.system.github || ctx.system.offline || !project?.enabled ||
      project.repo!==run.repo || !['completed','partial'].includes(run.status) || ['merged','closed'].includes(run.pullState)) return null;
  return button('Check current threads',()=>showThreads(ctx,run,url),'branch','small');
}
