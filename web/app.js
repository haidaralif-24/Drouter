import {summarize} from './analytics.mjs'
const $ = selector => document.querySelector(selector)
const dialog = $('dialog')
const view = $('#view')
const panel = $('#panel')
const escapeHTML = value => String(value ?? '').replace(/[&<>"']/g, x => ({
  '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;'
})[x])
const h = escapeHTML
const money = value => '$' + Number(value).toLocaleString('en-US',{maximumFractionDigits:6})
const time = value => value ? new Date(value*1000).toLocaleString() : '—'
const iconPaths = {
  Overview:'M3 3h7v7H3z M14 3h7v7h-7z M3 14h7v7H3z M14 14h7v7h-7z',
  Providers:'M3 4h18v6H3z M3 14h18v6H3z M6 7h2 M6 17h2',
  Models:'M12 2l10 6-10 6L2 8z M2 12l10 6 10-6 M2 16l10 6 10-6',
  Routes:'M5 20V6m-3 3 3-3 3 3 M5 18c0-10 13-2 13-13m-3 3 3-3 3 3',
  Agents:'M8 8a4 4 0 1 0 8 0 4 4 0 1 0-8 0 M4 21a8 7 0 0 1 16 0',
  Logs:'M3 6h3m3 0h12M3 12h3m3 0h12M3 18h3m3 0h12'
}
const pages = Object.keys(iconPaths)
const descriptions = {
  Overview:'Recent traffic and spending across your gateway.',
  Providers:'Select a provider to manage its API keys and sync models.',
  Models:'Published IDs and USD rates per million tokens. Automatic rates expire after 24 hours.',
  Routes:'Group equivalent versions or create a task alias. Order sets priority within each tier.',
  Agents:'Each agent has its own model list, limits and revocable key.',
  Logs:'Most recent attempts first. Pending and unresolved costs are reservations.'
}
const presets = {
  OpenRouter:'https://openrouter.ai/api/v1',TokenHarbor:'https://tokenharbor.ai/v1',
  DeepSeek:'https://api.deepseek.com', Alibaba:'https://dashscope-intl.aliyuncs.com/compatible-mode/v1',
  NVIDIA:'https://integrate.api.nvidia.com/v1', Custom:''
}
let owner = '', state, config, page = 'Overview', providerID = '', noticeTimer
const button = (label,action,style='') => `<button type="button" class="${style}" data-action="${h(action)}">${h(label)}</button>`
const sub = (value,detail) => `${h(value)}<small>${h(detail)}</small>`
const status = (flag,yes='Enabled',no='Disabled') => `<span class="${flag?'good':'muted'}">● ${h(flag?yes:no)}</span>`
const bar = (title,actions='') => `<div class="bar"><h2>${h(title)}</h2><div class="actions">${actions}</div></div>`
function notify(message){
  const el = $('#notice')
  if(dialog.open) dialog.append(el)
  else document.body.append(el)
  el.textContent=message
  el.hidden=false
  clearTimeout(noticeTimer)
  noticeTimer=setTimeout(()=>el.hidden=true,5000)
}
async function api(path,method='GET',body){
  const response=await fetch('/admin/'+path,{
    method, headers:{Authorization:'Bearer '+owner,'Content-Type':'application/json'},
    body:body===undefined?undefined:JSON.stringify(body)
  })
  const data=await response.json()
  if(!response.ok) throw new Error(data.error.message)
  return data
}
async function refresh(){
  state=await api('state')
  config=state.Config
  $('footer span').textContent='Drouter '+state.Version
  $('#login').hidden=true
  $('#shell').hidden=false
  render()
}
function table(head,rows,empty='Nothing here yet.'){
  if(!rows.length)return `<div class="empty">${h(empty)}</div>`
  return `<div class="table"><table><thead><tr>${head.map(x=>`<th>${h(x)}</th>`).join('')}</tr></thead>
    <tbody>${rows.map(row=>`<tr>${row.map(x=>`<td>${x}</td>`).join('')}</tr>`).join('')}</tbody></table></div>`
}
function keyHealth(k){
  const key=state.Health['key/'+k.ID]
  const group=state.Health['group/'+k.Provider+'/'+k.Group]
  const until=group?.Until||key?.Until
  if(!k.Enabled)return 'Disabled'
  if(key?.Invalid)return 'Invalid key'
  if(until>Date.now()/1000)return until
  return 'Ready'
}
function keyStatus(k){
  const health=keyHealth(k)
  if(typeof health==='number')return sub('Cooldown',time(health))
  if(health==='Invalid key')return '<span class="warn">Invalid key</span>'
  return status(health==='Ready','Ready')
}
function logs(limit){
  return table(['Time','Agent','Request → target','Key','Result','In / out','Latency','Cost'],state.Logs.slice(-limit).reverse().map(e=>[
    h(time(e.At)),h(e.Agent),sub(e.Model,e.Target)+(e.Decision?'<small>'+h(e.Decision)+'</small>':''),h(e.Key),
    e.Status==='unresolved'?button('Reconcile','resolve '+e.ID):h(e.Status),
    e.Input+' / '+e.Output,e.MS+' ms',money(e.Cost)
  ]),'No requests recorded.')
}
let breakdown='Target',period=24
function analytics(){
  const label={Target:'Model',Provider:'Provider',Agent:'Agent'}
  const rows=summarize(state.Logs,breakdown,period?Date.now()/1000-period*3600:0)
  const latency=n=>n===null?'—':n.toLocaleString()+' ms'
  const tabs=Object.entries(label).map(([key,name])=>button(name,'group '+key,key===breakdown?'selected':'')).join('')
  const range=`<select id="period" aria-label="Analytics period">${[[24,'Last 24 hours'],[168,'Last 7 days'],[0,'All retained']].map(([n,title])=>
    `<option value="${n}" ${n===period?'selected':''}>${title}</option>`).join('')}</select>`
  return bar('Usage analytics','<div class="segments">'+tabs+'</div>'+range)+
    table([label[breakdown],'Attempts','Failed','Input / out','Cached','Avg / P95','Spend','Held'],rows.map(r=>[
      h(r.name),r.attempts,r.failed||'0',r.input.toLocaleString()+' / '+r.output.toLocaleString(),r.cached.toLocaleString(),
      latency(r.mean)+' / '+latency(r.p95),money(r.spend),money(r.held)
    ]),'No attempts in this period.')+
    '<small class="note">Retained attempts only, including retries. Cached tokens are part of input. Spend includes estimates. Held funds are shown separately.</small>'
}
function overview(){
  const events=state.Logs
  const free=events.filter(e=>e.Rate.Input===0).length
  const day=new Date().toISOString().slice(0,10)
  const spend=Object.entries(state.Spent).filter(([k])=>k.endsWith(' '+day)).reduce((sum,[,x])=>sum+x,0)
  const success=events.filter(e=>e.Outcome?e.Outcome==='completed':['free','confirmed','estimated','reconciled'].includes(e.Status)).length
  const percent=n=>events.length?Math.round(n*100/events.length)+'%':'—'
  const numbers=[['Attempts',events.length],['Free traffic',percent(free)],['Success',percent(success)],['Today · UTC incl. holds',money(spend)]]
  const next=!config.Providers.length?'Providers':!config.Keys.length?'Keys':!config.Models.length?'Models':!config.Agents.length?'Agents':null
  const setup=next==='Keys'?button('Choose provider','go Providers','accent'):
    next?button('Add '+next.slice(0,-1).toLowerCase(),'edit '+next,'accent'):''
  return `<div class="tiles">${numbers.map(([k,n])=>`<article><small>${k}</small><b>${n}</b></article>`).join('')}</div>`+
    (next?`<div class="callout"><div><h2>Set up your gateway</h2><p>Connect a provider, add a key, publish a model and issue an agent key.</p></div>${setup}</div>`:'')+
    analytics()+bar('Provider health',button('Manage','go Providers'))+
    table(['Provider','Status','Keys','Models','Recent average'],config.Providers.map((p,i)=>{
      const keys=config.Keys.filter(k=>k.Provider===p.ID)
      const ready=keys.filter(k=>keyHealth(k)==='Ready').length
      const models=config.Models.filter(m=>m.Provider===p.ID)
      const hits=events.filter(e=>e.Provider===p.ID)
      return [button(p.Name||p.ID,'provider '+i),status(p.Enabled),ready+' / '+keys.length+' ready',models.length,hits.length?Math.round(hits.reduce((n,e)=>n+e.MS,0)/hits.length)+' ms':'—']
    }),'Connect your first cloud provider.')+bar('Latest activity',button('View all','go Logs'))+logs(6)
}
function keyTier(k){
  return k.Free?(k.Paid?'Free + Paid':'Free'):'Paid'
}
function providerCards(){
  if(!config.Providers.length)return '<div class="empty">Add a provider to start.</div>'
  return '<div class="providers">'+config.Providers.map((p,i)=>{
    const keys=config.Keys.filter(k=>k.Provider===p.ID)
    const count=keys.length
    const both=keys.filter(k=>k.Free&&k.Paid).length
    const free=keys.filter(k=>k.Free&&!k.Paid).length
    return `<button type="button" class="provider" data-action="provider ${i}">
      <span class="provider-name">${h(p.Name||p.ID)}<span aria-hidden="true">→</span></span>
      <small>${h(p.ID)} · ${h(p.URL)}</small>
      <span class="key-count">${count} API key${count===1?'':'s'}</span>
      <span class="muted">${free} free · ${count-free-both} paid${both?' · '+both+' both':''}</span>
      ${status(p.Enabled)}
    </button>`
  }).join('')+'</div>'
}
function providerDetails(index){
  const p=config.Providers[index]
  const rows=config.Keys.flatMap((k,i)=>k.Provider!==p.ID?[]:[[
    sub(k.Name||k.ID,k.Name?k.ID:''),`<span class="tier ${k.Paid?'paid':''}">${keyTier(k)}</span>`,
    h(k.Priority),h(k.Group||'—'),keyStatus(k),
    button('Test','test '+i)+button('Sync models','sync '+i)+
    (['OpenRouter','DeepSeek','TokenHarbor'].includes(p.Kind)?button('Balance','balance '+i):'')+button('Edit','edit Keys '+i)
  ]])
  return `<div class="bar">${button('← All providers','go Providers')}<div class="actions">${button('Export credentials','downloadKeys')}${button('Edit provider','edit Providers '+index)}</div></div>
    <div class="provider-details"><h1>${h(p.Name||p.ID)}</h1>${status(p.Enabled)}
    <p>${h(p.ID)} · ${h(p.URL)}</p></div>`+
    bar('API keys ('+rows.length+')',button('+ Add key','edit Keys','accent'))+
    '<div class="provider-keys">'+table(['Label','Tier','Priority','Quota group','Status',''],rows,
      'No API keys yet. Add a key and choose its tier.')+'</div>'
}
function render(){
  $('nav').innerHTML=pages.map(p=>`<button class="${p===page?'current':''}" data-action="go ${p}"><svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7"><path d="${iconPaths[p]}"/></svg>${p}</button>`).join('')
  $('#status').innerHTML=status(!config.Paused&&!state.Failed,'Gateway ready',state.Failed?'Storage error':'Paused')+'　 /　'+(config.AllowPaid?'Paid enabled':'Paid off')
  if(page==='Providers'){
    const index=config.Providers.findIndex(p=>p.ID===providerID)
    if(index>=0){view.innerHTML=providerDetails(index);return}
    providerID=''
  }
  const actions=page==='Overview'?button(config.Paused?'Resume':'Pause all','toggle Paused')+button(config.AllowPaid?'Disable paid':'Allow paid','toggle AllowPaid'):
    page==='Providers'?button('Import credentials','uploadKeys')+(config.Providers.length?button('Export credentials','downloadKeys'):'')+button('+ Add provider','edit Providers','accent'):
    page==='Models'?button('Discover models','discover')+button('+ Add model','edit Models','accent'):
    page==='Logs'?'':button('+ Add '+page.slice(0,-1).toLowerCase(),'edit '+page,'accent')
  const edit=(kind,i)=>button('Edit','edit '+kind+' '+i)
  let html=`<div class="bar"><div><h1>${page}</h1><p>${descriptions[page]}</p></div><div class="actions">${actions}</div></div>`
  if(page==='Overview') html+=overview()
  if(page==='Providers')html+=providerCards()
  if(page==='Models'){
    html+='<input id="search" placeholder="Filter models or providers" aria-label="Filter models">'+table(
      ['Public ID','Provider','Tier','Input / cached / output','Source','Status','Avg latency',''],config.Models.map((m,i)=>{
      const p=m.Price
      const expired=m.Until&&m.Until<Date.now()/1000||!m.Manual&&Date.now()/1000-p.At>=86400
      const hits=state.Logs.filter(e=>e.Target===m.ID&&e.Status!=='pending')
      const latency=hits.length?Math.round(hits.reduce((n,e)=>n+e.MS,0)/hits.length)+' ms':'—'
      return [sub(m.ID,m.Upstream),h(m.Provider),h(m.Tier),p.Source?[p.Input,p.Cached,p.Output].map(money).join(' / '):'—',
        sub(p.Source||'Unknown',time(p.At)),h(m.Blocked)||status(m.Enabled&&!expired,'Published',expired?'Expired':'Disabled'),latency,edit(page,i)]
    }),'Sync models from a provider key or add a listing manually.')
  }
  if(page==='Routes')html+=table(['Alias','Routing','Model order',''],config.Routes.map((r,i)=>[h(r.ID),r.Smart?'Smart':'Ordered',h(r.Models.join(' → ')),edit(page,i)]),'Add a route after publishing models.')
  if(page==='Agents')html+=table(['Agent','Policy','Daily / monthly','State',''],config.Agents.map((u,i)=>[
    sub(u.ID,u.Default),h(u.Policy),money(u.Daily)+' / '+money(u.Monthly),status(u.Enabled,'Active','Revoked'),
    button('OpenCode','export '+i)+edit(page,i)+(u.Enabled?button('Revoke','revoke '+i,'danger'):'')
  ]),'Issue an agent key after configuring your models.')
  if(page==='Logs')html+=logs(500)
  view.innerHTML=html
  if($('#period'))$('#period').onchange=e=>{period=Number(e.target.value);render()}
  if($('#search'))$('#search').oninput=e=>{
    for(const row of view.querySelectorAll('tbody tr'))row.hidden=!row.textContent.toLowerCase().includes(e.target.value.toLowerCase())
  }
}

function show(title,content){
  panel.innerHTML=bar(title,button('Close','close'))+content
  if(!dialog.open)dialog.showModal()
}
function output(title,text,description){
  show(title,`<p>${h(description)}</p><textarea readonly rows="${text.length>100?16:3}" aria-label="${h(title)}">${h(text)}</textarea>${button('Copy','copy','accent')}`)
}
async function save(next){
  const issued=await api('config','PUT',{Revision:state.Revision,Config:next})
  dialog.close()
  const keys=Object.values(issued)
  if(keys.length)output('Agent key',keys.join('\n'),'Copy now. This key is shown only once. Set it as DROUTER_API_KEY in your agent environment.')
  await refresh()
  if(!keys.length)notify('Saved')
}

function edit(kind,index,seed={}){
  const creating=index===undefined
  const item=creating?{Enabled:true,Free:true,Chat:true,Stream:true, ...seed}:{...config[kind][index]}
  if(kind==='Keys'){
    item.Tier=keyTier(item)
    if(creating){
      item.Provider=providerID
      const ids=new Set(config.Keys.map(k=>k.ID))
      let n=1
      do{item.ID=providerID+'-'+String(n++).padStart(2,'0')}while(ids.has(item.ID))
    }
  }
  const providers=config.Providers.map(p=>p.ID)
  const schema={
    Providers:[['Kind','Preset',Object.keys(presets)],['Name','Display name'],['URL','HTTPS base URL','url'],['Enabled']],
    Keys:[['Name','Label'],['Secret',creating?'API key':'API key · leave blank to keep','password'],['Tier','Tier',['Free','Paid','Free + Paid']],['Priority','Priority · lower first','number'],['Group','Shared quota group'],['Enabled'],['Models','Allowed upstream IDs','list']],
    Models:[['Provider','Provider',providers],['Upstream','Exact upstream ID'],['Tier','Tier',['free','paid']],['Context','Context window','number'],['Output','Output limit','number'],['Until','Access expiry · optional','datetime-local'],['Chat'],['Responses'],['Tools'],['Stream'],['Vision'],['Enabled'],['Manual','I verified these USD rates and tier for this account','check'],['Price.Input','Input / million','number'],['Price.Cached','Cache / million','number'],['Price.Output','Output / million','number'],['Bands','Optional discounted rates · JSON array','bands']],
    Routes:[['Models','Ordered public model IDs','list'],['Smart','Smart routing · lightest to strongest within each tier','check']],
    Agents:[['Policy','Exhaustion policy',['free-only','free-first','paid-only']],['Default','Default model or route'],['Providers','Allowed provider IDs','list'],['Models','Allowed listing IDs','list'],['Daily','Daily USD','number'],['Monthly','Monthly USD','number'],['RPM','Requests / min','number'],['TPM','Token allowance / min','number'],['Concurrent','Concurrent calls','number'],['Output','Max output','number'],['Wait','Wait in seconds · 0–60','number'],['Enabled']]
  }
  const fields=[['ID','Stable ID · no spaces'],...schema[kind]]
  const hints={
    Providers:'Check the endpoint against your account and region before adding credentials.',
    Keys:'Choose Paid only for keys with paid access. Separate upstream IDs with commas or leave blank for all models.',
    Models:'Save OpenRouter imports disabled, review the rate, then enable. If a sync is required, use Discover models. Other providers require verified rates. Only mark a listing free if usage cannot generate charges.',
    Routes:'Separate model IDs with commas. Use :free or :paid to pin a tier. Smart routes prefer the last model in each tier for images, high reasoning, requests ≥ 8 KiB or output requests ≥ 2,048 tokens. Free models still go first.',
    Agents:'Comma-separated allowlists. Blank permits all within the policy. Zero request limits are unlimited. Paid agents need both budgets. Disabling revokes the current key.'
  }
  const controls=fields.map(([key,label,type])=>{
    const value=key.startsWith('Price.')?item.Price?.[key.split('.')[1]]:item[key]
    if(type==='bands')return '<label class="wide">Optional discount bands · JSON array, see README<textarea name="Bands" rows="2">'+h(JSON.stringify(value||[]))+'</textarea></label>'
    if(!label||type==='check')return `<label class="check ${label?'wide':''}"><input type="checkbox" name="${key}" ${value?'checked':''}>${h(label||key)}</label>`
    if(Array.isArray(type))return `<label>${h(label)}<select name="${key}" required>${type.map(opt=>`<option ${value===opt?'selected':''}>${h(opt)}</option>`).join('')}</select></label>`
    let val=value??(type==='number'?0:'')
    if(type==='datetime-local')val=value?new Date(value*1000-new Date(value*1000).getTimezoneOffset()*60000).toISOString().slice(0,16):''
    return `<label class="${['list','password','url'].includes(type)?'wide':''}">${h(label)}
    <input name="${key}" type="${type==='list'?'text':type||'text'}" value="${h(val)}" ${key==='ID'?(creating?'required':'readonly'):''} ${type==='number'?'step="any" min="0"':''} autocomplete="off"></label>`
  }).join('')
  const title=(creating?'Add ':'Edit ')+kind.slice(0,-1).toLowerCase()
  show(kind==='Keys'?title+' · '+providerID:title,`<p>${h(hints[kind])}</p><form id="edit"><div class="fields">${controls}</div>
    <div class="actions"><button class="accent">Save</button>${creating?'':button('Delete','delete '+kind+' '+index,'danger')}</div></form>`)
  const form=$('#edit'), inputs=form.elements
  if(kind==='Keys'&&creating)inputs.Secret.required=true
  if(kind==='Models'){
    const {Context,Output,Chat,Responses}=inputs
    for(const field of [Context,Output]){
      field.required=true
      field.min='1'
      field.step='1'
      if(field.valueAsNumber<=0)field.value=''
    }
    Context.max='100000000'
    const validate=()=>{
      Output.max=Context.validity.valid?Context.value:''
      Chat.setCustomValidity(Chat.checked||Responses.checked?'':'Select Chat or Responses.')
    }
    form.addEventListener('input',validate)
    validate()
  }
  if(kind==='Providers'&&creating){
    inputs.Kind.onchange=()=>{inputs.ID.value=inputs.Kind.value;inputs.URL.value=presets[inputs.Kind.value]}
    inputs.Kind.onchange()
  }
  form.onsubmit=async event=>{
    event.preventDefault()
    const next=structuredClone(config),record=creating?{}:structuredClone(item)
    for(const [key,label,type] of fields){
      const input=inputs.namedItem(key)
      let v=input.value.trim()
      if(input.type==='checkbox')v=input.checked
      if(type==='number')v=Number(v)
      if(type==='bands'){
        try{v=JSON.parse(v||'[]');if(!Array.isArray(v))throw Error()}
        catch{notify('Use a JSON array for discount bands');return}
      }
      if(type==='list')v=v.split(',').map(id=>id.trim()).filter(Boolean)
      if(type==='datetime-local')v=v?Math.floor(new Date(v).getTime()/1000):0
      if(key.startsWith('Price.')){record.Price??={};record.Price[key.split('.')[1]]=v}
      else record[key]=v
    }
    if(kind==='Keys'){
      record.Provider=item.Provider
      record.Free=record.Tier==='Free'||record.Tier==='Free + Paid'
      record.Paid=record.Tier==='Paid'||record.Tier==='Free + Paid'
      delete record.Tier
    }
    if(kind==='Models'&&record.Manual)record.Blocked=''
    if(creating)next[kind].push(record)
    else next[kind][index]=record
    try{await save(next)}catch(e){notify(e.message)}
  }
}

function monitorBalance(key){
  show('Balance · '+key.ID,`<div class="transfer">
    <p>Provider figures only. Account balances may be shared by multiple keys. Missing figures are unavailable for this key.</p>
    <div id="balance" role="status"></div><small id="checked"></small>
    <div><button id="check-balance">Refresh balance</button></div>
  </div>`)
  const results=$('#balance'),check=$('#check-balance'),checked=$('#checked')
  let timer
  const update=async()=>{
    clearTimeout(timer)
    check.disabled=true
    results.textContent='Checking balance…'
    checked.textContent=''
    try{
      const lines=await api('balance?key='+encodeURIComponent(key.ID),'POST')
      results.innerHTML=table(['Available','Remaining'],lines.map(v=>[h(v.Label),h(v.Value.toLocaleString('en-US',{maximumFractionDigits:6})+' '+v.Unit)]))
      checked.textContent='Checked '+new Date().toLocaleTimeString()+' · Updates every minute while open'
      if(dialog.open&&results.isConnected)timer=setTimeout(update,60000)
    }catch(e){results.textContent=e.message}
    finally{check.disabled=false}
  }
  dialog.addEventListener('close',()=>clearTimeout(timer),{once:true})
  check.onclick=update
  update()
}

async function exportCredentials(){
  const scope=providerID
  const {Code,File}=await api('credentials/export'+(scope?'?provider='+encodeURIComponent(scope):''),'POST')
  show('Export credentials',`<div class="transfer">
    <p>The encrypted file contains provider settings and API keys for <b>${h(scope||'all providers')}</b>. Anyone with the file and transfer code can use those keys.</p>
    <label>Transfer code<textarea rows="2" id="transfer-code" readonly spellcheck="false">${h(Code)}</textarea></label>
    <p>Save the code before closing. Send it separately from the file. On the other device, open Providers → Import credentials.</p>
    <div class="actions"><button id="copy-code">Copy code</button><button id="download" class="accent">Download file</button></div>
  </div>`)
  $('#copy-code').onclick=async ()=>{
    try{await navigator.clipboard.writeText(Code);notify('Transfer code copied')}
    catch{$('#transfer-code').select();notify('Copy the selected code manually')}
  }
  $('#download').onclick=()=>{
    const link=document.createElement('a')
    link.href=URL.createObjectURL(new Blob([File],{type:'application/octet-stream'}))
    link.download='drouter-credentials-'+new Date().toISOString().slice(0,10)+'.drouter'
    link.click()
    setTimeout(()=>URL.revokeObjectURL(link.href),1000)
  }
}
function importCredentials(){
  show('Import credentials',`<form id="transfer" class="transfer">
    <p>Choose an encrypted export from a Drouter installation you trust. Review the changes before saving.</p>
    <label>Credentials file<input type="file" name="file" accept=".drouter" required></label>
    <label>Transfer code<input type="password" name="code" autocomplete="off" required></label>
    <label class="check"><input type="checkbox" name="replace">Replace matching keys and their permissions</label>
    <p>By default, existing keys are kept. Local providers and keys are never deleted.</p>
    <div><button class="accent">Preview changes</button></div>
  </form><div id="review" class="transfer" hidden></div>`)
  const form=$('#transfer'),review=$('#review')
  form.onsubmit=async e=>{
    e.preventDefault()
    const {file,code,replace}=form.elements
    const selected=file.files[0]
    if(selected.size>6*1024*1024){notify('Select a credentials file smaller than 6 MB');return}
    const submit=form.querySelector('button')
    submit.disabled=true
    try{
      const request={Code:code.value.trim(),Replace:replace.checked,Revision:state.Revision,File:(await selected.text()).trim()}
      const data=await api('credentials/import','POST',request)
      if(!form.isConnected||!dialog.open)return
      $('#notice').hidden=true
      form.hidden=true
      review.hidden=false
      review.innerHTML='<h3>Review changes</h3>'+
        table(['Provider','Endpoint','Action'],data.Providers.map(p=>[
          h(p.ID),h(p.URL),config.Providers.some(v=>v.ID===p.ID)?'Keep local':'Add'
        ]))+
        table(['Key','Incoming tier','Status','Action'],data.Keys.map(k=>[
          sub(k.ID,k.Provider),keyTier(k),status(k.Enabled),h(k.Action)
        ]),'No keys in this file.')+
        (data.Changed?'<p>Enabled keys may immediately serve eligible models. Check the endpoints and tiers before importing.</p>':'<p>No changes to apply.</p>')+
        '<div class="actions"><button id="back">Back</button>'+(data.Changed?'<button id="apply" class="accent">Apply changes</button>':'')+'</div>'
      const back=$('#back'),apply=$('#apply')
      back.onclick=()=>{review.replaceChildren();review.hidden=true;form.hidden=false}
      if(apply)apply.onclick=async ()=>{
        back.disabled=apply.disabled=true
        try{
          await api('credentials/import','POST',{...request,Apply:true})
          if(review.isConnected)dialog.close()
          await refresh()
          notify('Credentials imported')
        }catch(err){back.disabled=apply.disabled=false;notify(err.message)}
      }
    }catch(err){notify(err.message)}
    finally{submit.disabled=false}
  }
}

let discovered=[],source
function showCatalog(catalogs,initial){
  const providers=config.Providers.filter(p=>p.Enabled)
  if(!providers.length){notify('Enable a provider to discover models.');return}
  show('Discover models',`<div class="transfer">
    <p>Catalogs refresh every six hours. Review prices and permissions before enabling a listing.</p>
    <div class="actions"><select id="catalog" aria-label="Provider catalog">${providers.map(p=>
      `<option value="${h(p.ID)}" ${initial===p.ID?'selected':''}>${h(p.Name&&p.Name!==p.ID?p.Name+' · '+p.ID:p.ID)}</option>`).join('')}</select>
      <div id="sync-now"></div></div>
    <small id="catalog-status"></small>
    <input id="filter" placeholder="Filter by upstream ID" aria-label="Filter by upstream ID">
    <div id="results"></div></div>`)
  const filter=()=>{
    const query=$('#filter').value.trim().toLowerCase()
    const registered=new Map()
    config.Models.forEach((m,i)=>{if(m.Provider===source)registered.set(m.Upstream,i)})
    $('#results').innerHTML=discovered.map((m,i)=>{
      if(!m.ID.toLowerCase().includes(query))return ''
      const existing=registered.get(m.ID)
      const action=existing===undefined?'import '+i:'edit Models '+existing
      const price=m.Rate?money(m.Rate.Input)+' in / '+money(m.Rate.Output)+' out per million':'Verify price'
      const details=[m.Context?m.Context.toLocaleString()+' context':'',m.Tools?'Tools':'',m.Vision?'Vision':'',price]
      return `<div class="catalog-row">${button(m.ID,action)}<small>${existing===undefined?'New':'Registered'} · ${details.filter(Boolean).join(' · ')}</small></div>`
    }).join('')||'<p>No matching models.</p>'
  }
  const load=()=>{
    source=$('#catalog').value
    const snapshot=Object.hasOwn(catalogs,source)?catalogs[source]:null
    discovered=snapshot?.Rows||[]
    const idx=config.Keys.findIndex(k=>k.Provider===source&&keyHealth(k)==='Ready')
    const note=idx<0?'Enable a healthy key to refresh.':'No catalog yet. Sync now or check back shortly.'
    const info=snapshot?.At?discovered.length+' models · '+time(snapshot.At)+' · '+snapshot.Key:note
    $('#catalog-status').textContent=snapshot?.Error?'Refresh failed · '+snapshot.Error+' · '+info:info
    $('#sync-now').innerHTML=idx<0?'':button('Sync now','sync '+idx)
    $('#filter').value=''
    filter()
  }
  $('#catalog').onchange=load
  $('#filter').oninput=filter
  load()
}

async function act(action){
  const [verb,arg,index]=action.split(' ')
  const next=structuredClone(config)
  switch(verb){
    case 'group':breakdown=arg;render();break
    case 'go':providerID='';page=arg;render();break
    case 'provider':providerID=config.Providers[arg].ID;page='Providers';render();break
    case 'balance':monitorBalance(config.Keys[arg]);break
    case 'downloadKeys':await exportCredentials();break
    case 'uploadKeys':importCredentials();break
    case 'close':dialog.close();break
    case 'copy':await navigator.clipboard.writeText($('textarea').value);notify('Copied');break
    case 'edit':edit(arg,index);break
    case 'delete':
      if(confirm('Delete this entry?')){next[arg].splice(Number(index),1);await save(next)}
      break
    case 'revoke':
      if(confirm('Revoke this key immediately?')){next.Agents[arg].Enabled=false;await save(next)}
      break
    case 'toggle':
      if(arg==='AllowPaid'&&!next.AllowPaid&&!confirm('Allow budgeted paid traffic for authorized agents?'))return
      next[arg]=!next[arg];await save(next);break
    case 'resolve':{
      const answer=prompt('Verified charge in USD for this attempt')
      if(answer?.trim()&&Number.isFinite(Number(answer))){
        await api('resolve','POST',{ID:arg,Cost:Number(answer)});await refresh()
      }
      break
    }
    case 'export':{
      const data=await api('export?agent='+encodeURIComponent(config.Agents[arg].ID))
      output('OpenCode configuration',JSON.stringify(data,null,2),'Static model list. Set DROUTER_API_KEY separately and adjust the base URL for remote clients.')
      break
    }
    case 'discover':showCatalog(await api('catalogs'));break
    case 'test':case 'sync':{
      const key=config.Keys[arg]
      const rows=await api('sync?key='+encodeURIComponent(key.ID)+'&test='+(verb==='test'?1:0),'POST')
      if(verb==='test'){notify('Catalog accessible · '+rows.length+' models. Inference permission untested.');return}
      await refresh()
      showCatalog(await api('catalogs'),key.Provider)
      break
    }
    case 'import':{
      const m=discovered[arg],tier=m.Rate&&m.Rate.Input===0&&m.Rate.Output===0&&!m.Rate.Cached?'free':'paid'
      edit('Models',undefined,{ID:m.ID.split('/').pop().replace(/:free$/,'')+'-'+source+':'+tier,Provider:source,Upstream:m.ID,
        Context:m.Context,Output:m.Output,Tools:m.Tools,Vision:m.Vision,Tier:tier,Enabled:false,Price:m.Rate||{}})
      break
    }
  }
}
document.addEventListener('click',async event=>{
  const target=event.target.closest('[data-action]')
  if(!target)return
  target.disabled=true
  try{await act(target.dataset.action)}catch(e){notify(e.message)}finally{target.disabled=false}
})
$('#unlock').onsubmit=async e=>{
  e.preventDefault()
  owner=e.target.elements.owner.value.trim()
  try{await refresh();e.target.reset()}catch(err){owner='';notify(err.message)}
}
$('#refresh').onclick=()=>refresh().catch(e=>notify(e.message))
$('#logout').onclick=()=>location.reload()
dialog.onclose=()=>{if(!dialog.open)panel.replaceChildren()}
