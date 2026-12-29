// Aggregate only the redacted events already sent to the owner dashboard.
export function summarize(events,by,since){
  const groups=new Map()
  for(const e of events){
    if(e.At<since)continue
    const name=e[by]||'Unknown'
    if(!groups.has(name))groups.set(name,{name,attempts:0,failed:0,input:0,output:0,cached:0,spend:0,held:0,times:[]})
    const row=groups.get(name)
    row.attempts++
    row.input+=e.Input
    row.output+=e.Output
    row.cached+=e.Cached
    if(e.Status==='unresolved'||e.Status==='pending')row.held+=e.Cost
    else row.spend+=e.Cost
    if(e.Outcome==='failed'||e.Status==='interrupted'||e.Status.startsWith('HTTP '))row.failed++
    if(e.Status!=='pending')row.times.push(e.MS)
  }
  return [...groups.values()].map(({times,...row})=>{
    times.sort((a,b)=>a-b)
    row.mean=times.length?Math.round(times.reduce((a,b)=>a+b,0)/times.length):null
    row.p95=times[Math.ceil(times.length*.95)-1]??null
    return row
  }).sort((a,b)=>b.spend-a.spend||b.attempts-a.attempts)
}
