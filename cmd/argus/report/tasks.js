// Apply all filters before paging and keep the CLI order. A test can
// be both a review target and context for another file in the same task.
function agentTasks($,tasks) {
  const open=$('prepare'),dialog=$('task'),text=$('task-text'),copy=$('task-copy');
  const previous=$('task-back'),next=$('task-next'),message=$('task-message');
  const available=new Map();
  for (const raw of tasks.records||[]) {
    const {path,test}=JSON.parse(raw);
    available.set(path,{path,raw,test});
  }
  const size=tasks.size;
  let selected=[],index=0,revision=0,lastRows,label;
  open.hidden=!available.size;

  function page() {
    revision++;
    const pages=Math.ceil(selected.length/size);
    const rows=selected.slice(index*size,(index+1)*size);
    const included=new Set(rows.map(row=>row.path));
    // Filtering may have hidden a test or moved it into a different
    // task. Keep only references to edits still present on this page.
    const part=rows.map(({raw,test})=>{
      if (!test || !available.has(test) || included.has(test)) return raw;
      const row=JSON.parse(raw);
      delete row.test;
      return JSON.stringify(row);
    });
    const title='Review task '+(index+1)+' of '+pages;
    const heading=pages===1?amount(part.length,'file')+' to review':'Task '+(index+1)+' of '+pages;
    $('task-position').textContent=heading;
    const scope=$('task-scope');
    scope.textContent=selected.length<available.size?'Current view includes '+selected.length+' of '+available.size+' eligible files.':'';
    if (tasks.omitted) scope.textContent+=' Argus excluded '+amount(tasks.omitted,'file')+' from tasks.';
    scope.hidden=!scope.textContent;
    const list=$('task-files');
    list.replaceChildren(...part.map(raw=>{
      const r=JSON.parse(raw);
      const at=r.linkedLine || r.afterLines?.[0] || r.plan?.[0]?.current;
      const hint=[r.removed?'Removed':at?'Line '+at:'',...(r.check||[])].filter(Boolean);
      const row=element('li','',element('code','',r.path));
      if (hint.length) row.append(element('small','',hint.join(' · ')));
      if (r.caller) row.append(element('small','','Caller · '+r.caller));
      if (r.test) row.append(element('small','','Test · '+r.test));
      return row;
    }));
    list.scrollTop=0;
    previous.hidden=next.hidden=pages===1;
    previous.disabled=!index;
    next.disabled=index+1===pages;
    text.value=title+'\n'+tasks.intro+part.join('\n')+'\n';
    text.scrollTop=0;
    message.textContent='';
    copy.disabled=false;
  }
  open.addEventListener('click',()=>{
    if (!selected.length) return;
    index=0;
    $('task-preview').open=false;
    page();
    dialog.showModal();
  });
  previous.addEventListener('click',()=>{ index--; page(); if (previous.disabled) next.focus(); });
  next.addEventListener('click',()=>{ index++; page(); if (next.disabled) previous.focus(); });
  $('task-close').addEventListener('click',()=>dialog.close());
  dialog.addEventListener('close',()=>{
    if (dialog.open) return;
    revision++;
    text.value='';
    $('task-files').replaceChildren();
  });
  copy.addEventListener('click',async()=>{
    const at=revision;
    copy.disabled=true;
    try {
      await navigator.clipboard.writeText(text.value);
      if (revision===at) message.textContent=selected.length>size?'Copied task '+(index+1)+'.':'Task copied.';
    } catch {
      if (revision!==at) return;
      $('task-preview').open=true;
      text.focus();
      text.select();
      message.textContent='Text selected. Copy it manually.';
    } finally {
      if (revision===at) copy.disabled=false;
    }
  });
  return rows=>{
    if (open.hidden) return '';
    if (rows===lastRows) return label;
    lastRows=rows;
    const matches=new Set(rows.map(row=>row.path));
    selected=[];
    for (const row of available.values()) if (matches.has(row.path)) selected.push(row);
    open.disabled=!selected.length;
    label=selected.length===rows.length?'':' · '+selected.length+' for the task';
    return label;
  };
}
