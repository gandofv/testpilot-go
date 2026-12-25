'use strict';

const sample = 'GET /api/health 200 ok\nGET /api/not-found 404';
let lab;
function resetAgent(){
  lab={probe:'',tab:'design',spec:'',base:'',task:0,suite:0,goal:'',drafts:[],notes:[],selected:new Set(),useAI:false,autoBug:true,retry:false,busy:false};
}
resetAgent();
const checked = v => v?'checked':'';
const opt = (id,label,selected)=>`<option value="${safe(id)}" ${id===selected?'selected':''}>${safe(label)}</option>`;
const switchBox = (key,label) => `<label class="ag-check"><input type="checkbox" data-lab="${key}" ${checked(lab[key])}>${safe(label)}</label>`;
const agButton=(key,label,icon)=>`<button class="btn primary" data-action="agent-${key}" ${lab.busy?'disabled':''}>${ico(icon,15)} ${lab.busy?'处理中…':label}</button>`;

function agent(){
  const {tasks,suites,agent:cfg}=state.data;
  const task=tasks.find(t=>t.id===lab.task)||tasks[0];
  if(!canEdit())return section('测试 Agent','当前账号可在执行记录中查阅诊断和工单。');
  if(!task)return section('测试 Agent','请先创建测试任务。',button('create-task','新建任务'));
  lab.task=task.id;
  lab.base ||= cfg.targets?.[0]||'';
  const sets=suites.filter(s=>s.projectId===task.projectId);
  if(!sets.some(s=>s.id===lab.suite))lab.suite=sets[0]?.id||0;
  const tabs=[['design','生成用例'],['run','自主执行']];
  const model=cfg.model&&lab.useAI;
  return `${section('测试 Agent','从接口定义生成草稿，审核后执行并追踪失败原因。',`<button class="btn" data-nav="bugs">${ico('layers')} Bug 工单</button>`)}
  <div class="ag" ${lab.busy?'inert':''}>
    <div class="panel ag-bar">
      <label>测试任务<select data-lab="task">${tasks.map(t=>opt(t.id,projectName(t.projectId)+' / '+t.name+' · '+t.environment,lab.task)).join('')}</select></label>
      <div class="ag-mode">
        <b>${cfg.model?safe(cfg.model):'本地规则模式'}</b>
        ${cfg.model?`<div class="ag-line">${switchBox('useAI','使用模型服务')}
          <button type="button" class="btn secondary tiny" data-action="agent-check" title="向已配置的模型发送一次固定测试请求">测试连接</button></div>
          <small role="status">${safe(lab.probe || '尚未验证 · 测试连接消耗 1 次请求')}</small>`:
          '<small>启动时设置 GROQ_API_KEY 即可启用模型 · <a href="https://console.groq.com/keys" target="_blank" rel="noopener noreferrer">获取密钥 ↗</a></small>'}
      </div>
    </div>
    ${model?'<div class="ag-note">生成时会将输入文档发送至模型。执行时会发送目标、用例名和结果摘要，请使用脱敏测试数据。</div>':''}
    <div class="ag-tabs">${tabs.map(([k,label])=>`<button data-action="agent-${k}" class="${lab.tab===k?'active':''}">${label}</button>`).join('')}</div>
    ${lab.tab==='design'?designView(sets,model):runView(sets,task,model)}
  </div>`;
}

function designView(sets,model){
  const title=model?'测试需求或接口文档':'接口定义';
  return `<div class="ag-grid">
  ${panel(title,model?'可描述业务流程、边界条件与预期返回值':'支持 OpenAPI JSON 或每行一条接口定义',`
    <div class="ag-form">
    <label>导入到用例集<select data-lab="suite">${sets.map(s=>opt(s.id,s.name,lab.suite)).join('')||'<option>请先为该项目创建用例集</option>'}</select></label>
    <label>测试地址<input data-lab="base" value="${safe(lab.base)}"></label>
    <label>${model?'需求描述':'方法 /路径 状态码 [包含文本]'}<textarea rows="7" data-lab="spec" placeholder="${safe(sample)}">${safe(lab.spec)}</textarea></label>
    <div class="ag-line"><button class="btn tiny" data-action="agent-sample">填入示例</button>
    <label class="btn tiny">读取本地文件<input id="ag-file" type="file" accept=".txt,.json,.md" hidden></label></div>
    ${agButton('generate','生成草稿','bolt')}</div>`)}
  ${panel('审核草稿',`${lab.drafts.length} 条 · 导入前可修改任一字段`,`
    ${lab.notes.map(n=>`<div class="ag-note">${safe(n)}</div>`).join('')}
    ${lab.drafts.length?`<div class="ag-scroll">${lab.drafts.map(draftRow).join('')}</div>
    ${agButton('import','导入勾选项并查看计划','check')}`:empty('等待生成','生成和导入均不会发出测试请求')}`)}
  </div>`;
}

function draftRow(c,i){
  const fields=[['name','用例名'],['priority','优先级'],['method','方法'],['expectedStatus','预期 HTTP'],['url','URL'],['expectContains','响应包含'],['alias','输出别名'],['bearerRef','Bearer 引用'],['body','请求体'],['description','说明与假设']];
  return `<div class="ag-draft">
  <label class="ag-check"><input type="checkbox" data-pick="${i}" ${checked(c.pick)}>${safe(c.name)}</label>
  <details ${i===0?'open':''}><summary>${safe(c.url)} → ${safe(c.expectedStatus)}</summary>
  <div class="ag-fields">${fields.map(([key,label])=>`<label class="${['url','body','description'].includes(key)?'wide':''}">${label}
  ${key==='body'||key==='description'?`<textarea data-field="${key}" data-index="${i}">${safe(c[key])}</textarea>`:`<input data-field="${key}" data-index="${i}" value="${safe(c[key])}">`}</label>`).join('')}</div>
  </details></div>`;
}

function runView(sets,task,model){
  const cases=state.data.cases.filter(c=>sets.some(s=>s.id===c.suiteId));
  return `<div class="ag-grid run">${panel('执行范围','仅运行已勾选的用例，最多 30 条',`
  <div class="ag-scroll">${cases.map(c=>`<div class="ag-draft">
    <label class="ag-check"><input type="checkbox" data-case="${c.id}" ${checked(lab.selected.has(c.id))}>${badge(c.priority)} ${safe(c.name)}</label>
    <div class="ag-url"><strong>${safe(c.method)}</strong> ${safe(c.url)} → ${c.expectedStatus}</div>
    <details><summary>请求与断言</summary>
    <pre>${safe(JSON.stringify({body:c.body,contains:c.expectContains,alias:c.alias,bearerRef:c.bearerRef,description:c.description},null,2))}</pre></details>
    </div>`).join('')||empty('当前项目还没有用例','请先生成或导入用例')}</div>`)}
  ${panel('执行策略',model?'模型按目标与中间结果选择下一步':'按依赖关系和优先级执行',`<div class="ag-form">
    ${model?`<label>测试目标<textarea data-lab="goal" placeholder="优先验证订单查询和状态变化">${safe(lab.goal)}</textarea></label>`:''}
    ${switchBox('retry','对超时、连接失败和 5xx 进行只读复测')}
    ${switchBox('autoBug','失败后自动创建或更新站内 Bug 工单')}
    <div class="ag-note">缺失依赖将跳过。复测仅限 GET / HEAD，每条最多一次，每轮最多三次。首次失败始终保留。</div>
    ${agButton('start','运行所选用例','play')}
    <small>${safe(task.environment)} · 请求发往各用例的实际 URL</small></div>`)}
  </div>`;
}

function workflowFallback(reason){
 return ({unavailable:'未配置模型',invalid_decision:'拒绝无效选择',model_error:'模型服务异常',diagnosis_error:'模型诊断不可用'})[reason]||reason||'无';
}
function diagnosis(e){
  if(!e.results?.length)return '';
  const failures=e.results.filter(r=>r.kind&& !['skipped','blocked','request'].includes(r.kind));
  return `<div class="ag ag-results">${panel('执行诊断',`${e.agent?'Agent 调度':'常规执行'} · ${e.skipped||0} 条跳过 · 诊断为排查建议`,`
    ${e.workflow?`<div class="ag-note"><b>执行可靠性</b> · 调度请求 ${safe(e.workflow.plannerAttempts)} 次，拒绝无效选择 ${safe(e.workflow.plannerInvalid)} 次，模型服务异常 ${safe(e.workflow.plannerErrors)} 次 · 降级：${safe(workflowFallback(e.workflow.fallback))} · 复测恢复 ${safe(e.workflow.retryRecovered)}/${safe(e.workflow.retryAttempts)} · ${safe(e.workflow.elapsedMs)} ms（首次结果不变）</div>`:''}
    ${e.summary?`<div class="ag-note"><b>模型分析</b><br>${safe(e.summary)}</div>`:''}
    ${e.results.map(r=>`<div class="ag-draft"><div class="ag-line">${badge(r.kind==='skipped'?'跳过':r.kind?'failed':'passed')}<b>#${r.caseId} ${safe(r.name)}</b>
    <small>${safe(r.method)} · 预期 ${r.expected} / 实际 ${r.actual||'—'} · ${r.elapsedMs} ms ${r.contentType?` · ${safe(r.contentType)} · ${r.bytes} B`:''}</small></div>
    ${r.kind?`<p>${safe(r.diagnosis)} ${safe(r.history)} ${safe(r.retry)}</p>`:''}</div>`).join('')}
    <div class="ag-line">${failures.length&&canEdit()?`<button class="btn secondary" data-action="agent-file" data-id="${e.id}">补建失败工单</button>`:''}
    <button class="btn" data-nav="bugs">查看 Bug 工单</button></div>`)}</div>`;
}

function bugs(){
  const rows=filtered(state.data.agent.bugs||[],['title','evidence','advice']);
  return `${section('Bug 工单','按任务、用例和失败特征合并。复现后自动重新打开。',button('reload','刷新','','pulse'))}
    <div class="ag">${rows.map(b=>`<article class="panel ag-ticket"><div class="ag-line">
    <b>#${b.id} · ${safe(b.title)}</b><small>出现 ${b.count} 次 · ${humanDate(b.updated)}</small>
    <select aria-label="工单状态" data-bug="${b.id}" ${canEdit()?'':'disabled'}>${[['open','待处理'],['investigating','处理中'],['closed','已关闭']].map(([v,l])=>opt(v,l,b.status)).join('')}</select></div>
    <p>${safe(b.evidence)}</p><div class="ag-note">${safe(b.advice)}</div>
    <button class="btn tiny" data-action="open-run" data-id="${b.runId}">查看最近执行 #${b.runId}</button></article>`).join('')||empty('暂无匹配工单','在 Agent 运行时勾选自动建单，或在执行详情中补建')}</div>`;
}

document.addEventListener('input',ev=>{
  const el=ev.target,d=el.dataset;
  if(d.lab){
    lab[d.lab]=el.type==='checkbox'?el.checked:['task','suite'].includes(d.lab)?Number(el.value):el.value;
    if(d.lab==='task'){lab.goal='';lab.selected.clear();lab.drafts=[];lab.notes=[];render()}
    if(d.lab==='useAI')render();
  }
  if(d.field)lab.drafts[d.index][d.field]=d.field==='expectedStatus'?Number(el.value):el.value;
  if(d.pick!==undefined)lab.drafts[d.pick].pick=el.checked;
  if(d.case)lab.selected[el.checked?'add':'delete'](Number(d.case));
});
document.addEventListener('change',async ev=>{
  const el=ev.target;
  try{
    if(el.id==='ag-file'&&el.files[0]){
      if(el.files[0].size>131072)throw Error('文件不能超过 128 KiB');
      lab.spec=await el.files[0].text();render();
    }
    if(el.dataset.bug){
      await api('/api/agent/bugs/'+el.dataset.bug,{method:'PUT',body:{status:el.value}});
      await refresh();render();notify('工单已更新');
    }
  }catch(e){notify(e.message,'error');render()}
});

async function agentAction(action,id){
  if(lab.busy)return;
  const post=(path,body)=>api('/api/agent/'+path,{method:'POST',body});
  if(action==='agent-design'||action==='agent-run'){lab.tab=action.slice(6);render();return}
  if(action==='agent-sample'){lab.spec=lab.useAI?'生成两条独立的 GET 用例。/api/health 应返回 200 且包含 ok，/api/not-found 应返回 404。不要添加其他接口。':sample;render();return}
  const current=lab;
  lab.busy=true;
  try{
    if(action==='agent-check'){
      current.probe='正在验证连接…';render();
      try{
        const check=await post('check',{});
        current.probe=check.status==='ok'?'连接成功 · 已验证模型响应':'测试未通过';
      }catch(err){current.probe=err.message}
      return;
    }
    if(action==='agent-file'){
      const result=await post('bugs/'+id,{});
      await refresh();navigate('bugs');notify(`新增或更新 ${result.updated} 张工单`);return;
    }
    const {spec,base,useAI,goal,retry,autoBug,task,suite}=lab;
    if(action==='agent-import'||action==='agent-generate')document.querySelectorAll('.ag select,.ag input,.ag textarea').forEach(el=>el.disabled=true);
    if(action==='agent-generate'){
      lab.drafts=[];lab.notes=[];render();
      const res=await post('generate',{spec,base,useAI});
      current.drafts=res.cases.map(c=>({...c,pick:true}));current.notes=res.notes||[];
    }
    if(action==='agent-import'){
      const cases=lab.drafts.filter(c=>c.pick).map(({pick,...c})=>c);
      if(!suite||!cases.length)throw Error('请选择用例集和要导入的草稿');
      const added=await post('import',{suiteId:suite,cases});
      current.selected=new Set(added.map(c=>c.id));current.drafts=[];current.notes=[];current.tab='run';
      await refresh();notify(`已导入 ${added.length} 条用例`);
    }
    if(action==='agent-start'){
      const cases=state.data.cases.filter(c=>lab.selected.has(c.id));
      if(!cases.length)throw Error('请先勾选用例');
      const writes=cases.filter(c=>!['GET','HEAD'].includes(c.method));
      if(writes.length&&!confirm('以下写请求将实际发送，请确认测试环境和数据：\n'+writes.map(c=>c.method+' '+c.url).join('\n')))return;
      const run=await post('run/'+task,{cases,goal,useAI,retry,autoBug,allowWrites:writes.length>0});
      await showRun(run.id);
    }
  }finally{current.busy=false;if(state.page==='agent'&&current===lab)render()}
}

// The execution suite measures the real scheduler with injected fixtures.
// Keep results distinct from diagnosis scores and external model accuracy.
function workflowEvaluation(w){
 if(!w)return '<div class="ag-note">此历史记录早于执行可靠性评测，重新运行可获取新数据。</div>';
 const ratio=w.plannerAttempts?Math.round(100*w.plannerInvalid/w.plannerAttempts)+'%':'—';
 const notes=(xs)=>safe((xs||[]).join(' → ')||'—');
 return `<h2>执行可靠性 · ${safe(w.suite)}</h2>
 <div class="ag-note">固定合成链路，真实执行调度器与本地 HTTP；模型输出为确定性模拟，不是实际模型能力。通过指行为与独立预期相符，故意失败的用例不计为评测失败。真实请求仅发往临时回环服务。</div>
 <div class="stats-grid">
 ${stat('场景通过',w.correct+'/'+w.total,'check','green','独立预期检查')}
 ${stat('无效选择率',ratio,'test','orange',w.plannerInvalid+'/'+w.plannerAttempts+' 次模拟调度；服务异常 '+w.plannerErrors+' 次')}
 ${stat('复测恢复',w.retryRecovered+'/'+w.retryAttempts,'pulse','indigo','首次失败保留')}
 ${stat('执行套件耗时',w.elapsedMs+' ms','clock','blue','含本地 HTTP、日志和复测')}
 </div>
 <p class="muted">所选用例：${safe(w.casesPassed)} 通过 · ${safe(w.casesFailed)} 失败 · ${safe(w.casesSkipped)} 跳过（含预设故障）</p>
 ${tablePanel('逐条执行证据','预期与实际请求、结果、降级及复测均独立核对',['场景','结果','降级 / 复测','证据'],(w.rows||[]).map(row=>`<tr><td>${safe(row.id)} · ${safe(row.name)}</td><td>${row.passed?'✓ 通过':'✗ 失败'}</td><td>${safe(workflowFallback(row.metrics.fallback))} · ${safe(row.metrics.retryRecovered)}/${safe(row.metrics.retryAttempts)}</td><td><details><summary>查看证据</summary><div>预期：${notes(row.expected)}</div><div>实际：${notes(row.actual)}</div><div>预期 HTTP：${notes(row.expectedRequests)}</div><div>实际 HTTP：${notes(row.requests)}</div><div>调度：${safe(row.metrics.plannerAttempts)} 次；无效 ${safe(row.metrics.plannerInvalid)} 次；异常 ${safe(row.metrics.plannerErrors)} 次</div><div>${notes(row.checks)}</div></details></td></tr>`))}
 `;
}
let evalBusy=false;
function evaluation(){
 const runs=state.data.evaluations||[], r=runs[0], configured=state.data.agent?.model;
 const actions=canEdit()? `<button class="btn secondary" data-action="eval-run" ${evalBusy?'disabled':''}>运行规则评测</button>
 <button class="btn primary" data-action="eval-ai" ${evalBusy||!configured?'disabled':''}>${ico('play')} 对照评测</button>`:'';
 const pct=(n,d)=>d?Math.round(100*n/d)+'%':'—';
 const cards=(m,title,ms)=>m?`<div class="stats-grid">${stat(title+' 分类准确率',pct(m.correct,m.total),'chart','indigo',m.correct+'/'+m.total)}
 ${stat('故障检测准确率',pct(m.detectionCorrect,m.total),'check','green','包含正常样本')}
 ${stat('漏报 / 误报',m.falseNegative+' / '+m.falsePositive,'test','orange','已知标签对照')}
 ${stat('分类阶段耗时',ms+' ms','clock','blue','不含 HTTP 采集')}</div>`:'';
 return `${section('Agent 评测中心','分类评测 + 完整执行链路 · 独立预期，真实测量',actions)}
 <div class="ag-note">10 条固定的合成 HTTP 场景（8 故障 + 2 正常）。两种模式共用实际 HTTP 观测，比较分类和检测，不代表自主探索或真实生产缺陷发现率。不会执行外部业务接口。另附 9 条完整执行可靠性场景，采用本地模拟模型响应。</div>
 ${evalBusy?'<div role="status" class="ag-note">评测进行中，请等待实际结果…</div>':''}
 ${!configured?'<div class="ag-note">未配置真实模型。诊断仅运行规则；执行可靠性仍使用本地确定性场景，不产生真实 AI 分数。</div>':''}
 ${r?`<h2>最近一次 · ${safe(humanDate(r.createdAt))}</h2>
 <p>套件 ${safe(r.suite)} · HTTP 观测采集 ${safe(r.httpMs)} ms · 模型状态：${safe(({completed:'完成',failed:'失败',unavailable:'不可用',not_requested:'未请求'})[r.modelStatus]||r.modelStatus)} ${safe(r.modelName||'')}</p>
 ${r.modelError?`<div class="ag-note">${safe(r.modelError)}</div>`:''}
 ${cards(r.ruleMetrics,'规则',r.ruleMs)}${cards(r.modelMetrics,'AI',r.modelMs)}
 <div class="ag-note">成本与 Token：暂未采集，不能据此推断花费。规则标签按现有诊断分支归类；AI 输出由固定标签评分。</div>
 ${tablePanel('逐条评测证据','Truth 独立于模型，结果按固定标签精确匹配',['场景','观测 HTTP / 类型','标准标签','规则','AI'],r.rows.map(row=>`<tr><td>${safe(row.observation.id)} · ${safe(row.name)}</td><td>${safe(row.observation.actual)} / ${safe(row.observation.kind||'pass')}</td><td>${safe(row.truth)}</td><td>${safe(row.rule)} ${row.rule===row.truth?'✓':'✗'}</td><td>${row.model?safe(row.model)+(row.model===row.truth?' ✓':' ✗'):'—'}</td></tr>`))}
 ${workflowEvaluation(r.workflow)}
 `:empty('等待第一次评测','执行规则评测或配置模型后执行对照评测')}
 ${tablePanel('评测历史','最多保留最近 30 次',['时间','套件','规则准确率','模型准确率','执行场景','状态'],runs.map(v=>`<tr><td>${safe(humanDate(v.createdAt))}</td><td>${safe(v.suite)}</td><td>${safe(pct(v.ruleMetrics.correct,v.ruleMetrics.total))}</td><td>${v.modelMetrics?safe(pct(v.modelMetrics.correct,v.modelMetrics.total)):'—'}</td><td>${v.workflow?safe(v.workflow.correct+'/'+v.workflow.total):'—'}</td><td>${safe(v.modelStatus)}</td></tr>`))}
 `;
}
async function runEvaluation(useAI){
 if(evalBusy)return;
 evalBusy=true;render();
 try{
 const run=await api('/api/agent/evaluation',{method:'POST',body:{useAI}});
 state.data.evaluations=[run,...(state.data.evaluations||[])].slice(0,30);
 notify('评测已保存');
 }catch(err){notify(err.message,'error')}
 finally{evalBusy=false;if(state.page==='evaluation')render();}
}
