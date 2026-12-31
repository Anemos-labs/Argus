// Assignments refer to the report's original change order. A file can
// belong to several passes when its edits needed multiple sections.
function indexPasses(report,files,groups,all) {
  const plan=report.review?.groups;
  if (!plan?.passes?.length) return [];
  const edits=report.changes.map(change=>files.get(change.path));
  const samples=new Map(report.review.context?.passes?.map(p=>[p.number,p]));
  const passes=plan.passes.map((p,i)=>{
    const n=i+1;
    const rows=p.changes.map(index=>edits[index]);
    const {excerpts,suggestions}=samples.get(n)||{};
    const group={id:'pass-'+n,label:'Pass '+n,rows,n,reason:p.noExcerpts,otherFilesOnly:p.otherFilesOnly,samples:excerpts?.length,
      suggestions,
      outside:excerpts?.filter(e=>!files.get(e.path).changed) || []};
    for (const file of rows) (file.passes??=[]).push(group);
    if (plan.passes.length>1) groups.set(group.id,group);
    return group;
  });
  for (const [source,target] of plan.links) {
    const caller=edits[source],dependency=edits[target];
    const across=caller.passes[0]!==dependency.passes[0];
    (caller.relatedEdits??=[]).push({peer:dependency,direction:'Depends on',across});
    (dependency.relatedEdits??=[]).push({peer:caller,direction:'Used by',across});
  }
  const split=all.filter(file=>file.relatedEdits?.some(link=>link.across));
  if (split.length) groups.set('across',{id:'across',label:'Across passes',rows:split});
  return passes;
}

function excerptStatus(pass) {
  if (pass.otherFilesOnly) return 'Excerpts from other files only';
  if (pass.reason==='screened') return 'Privacy filter · No optional excerpts';
  if (pass.reason==='size') return 'Large change · No room for excerpts';
  if (pass.samples===undefined) return 'No excerpt preview';
  return amount(pass.samples,'excerpt')+' in preview';
}

function passOverview(parent,report,model,choose) {
  const {passes}=model;
  if (!passes.length) return;
  const grouped=passes.length>1 || passes[0].reason || passes[0].otherFilesOnly;
  const outside=model.groups.get('outside').rows.length;
  const suggested=model.groups.get('suggested').rows.length;
  if (!grouped && !outside && !suggested) return;
  const {across,limited,links}=report.review.groups;
  const extra=amount(outside,'file')+' outside your edits';
  const more=suggested?amount(suggested,'file')+' to inspect next':'';
  const heading=element('summary','',element('strong','',grouped?'Review groups':'Context preview'),
    element('span','',[grouped?amount(passes.length,'pass','passes')+(across?' · '+amount(across,'link')+' across passes':''):extra,more].filter(Boolean).join(' · ')));
  const body=element('div','pass-overview');
  parent.hidden=false;
  parent.append(heading,body);
  function show(id) {
    choose(id);
    const group=document.getElementById('group');
    group.focus({preventScroll:true});
    group.scrollIntoView({block:'nearest'});
  }
  if (outside) {
    const sample=report.review.context;
    const f=sample.files;
    const summary=f && f.source+f.tests+f.docs===outside ?
      'Code '+f.source+' · Tests '+f.tests+' · Docs and guides '+f.docs:'';
    body.append(element('div','pass-summary',
      element('small','',grouped && summary?extra+' · '+summary:summary||extra),button('Show other files',()=>show('outside'),'text')));
    const partial=sample.passes.length<passes.length;
    body.append(element('p','',(partial?'Only the first '+sample.passes.length+' of '+passes.length+' passes are shown. ':'')+
      'Each file counts once. The live review may pick different lines.'));
  }
  if (suggested) body.append(element('div','pass-summary',
    element('small','','Related locations outside the sample for each pass.'),button('Show more locations',()=>show('suggested'),'text')));
  if (!grouped) return;
  body.append(element('p','','A pass is a set of edits reviewers read together. Live settings, the code map and retries can change the groups.'));
  if (links.length || limited) {
    body.append(element('div','pass-summary',element('small','',
      amount(links.length-across,'direct link')+' within passes · '+across+' across. Only files in a single pass count.'+
      (limited?' The map or link sample is incomplete.':'')),
      across?button('Show across passes',()=>show('across'),'text'):null));
  }
  list(body,passes,pass=>{
    const open=passes.length>1?button('Show '+pass.label.toLowerCase(),()=>show(pass.id)):element('strong','',pass.label);
    const name=element('bdi','',pass.rows[0].path);
    name.title=pass.rows[0].path;
    return element('div','pass-entry',open,
      element('div','pass-example',name,pass.rows.length>1?element('small','','+'+amount(pass.rows.length-1,'file')):null),
      element('span','',excerptStatus(pass)));
  });
}

function passDetails(file,model,block,visit,selection) {
  const passes=file.passes;
  if (!passes || model.passes.length===1 && !passes[0].reason && !passes[0].otherFilesOnly && !file.relatedEdits?.length) return;
  const section=block('Review group');
  if (passes.length>1) section.append(element('p','','This file spans '+amount(passes.length,'pass','passes')+'. Check every section.'));
  list(section,passes,pass=>element('div','pass-summary',
    model.passes.length>1 && selection!==pass.id ? button('Open '+pass.label.toLowerCase(),()=>visit(file,pass.id),'text'):element('strong','',pass.label),
    element('small','',amount(pass.rows.length,'file')+' · '+excerptStatus(pass))));
  if (file.relatedEdits?.length) {
    const links=file.relatedEdits.toSorted((a,b)=>Number(b.across)-Number(a.across));
    list(section,links,({peer,direction,across})=>{
      const group=peer.passes[0];
      const sample=across && peer.context.find(c=>c.pass===passes[0].n && c.relatedTo===file.path);
      const jump=button(peer.path,()=>visit(peer,model.passes.length>1?group.id:null),'text path-link');
      jump.setAttribute('aria-label',direction+' '+peer.path+' in pass '+group.n);
      return element('div','line-item',jump,element('small','',direction+' · '+(across?'Pass '+group.n:'Same pass')+
        (sample?' · Line '+sample.changedLine+' in this preview':'')));
    });
  }
}
