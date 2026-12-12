function bytes(n){
 if(n==null)return '—';let i=0;while(n>=1024&&i<4){n/=1024;i++}
 return `${n.toFixed(i?1:0)} ${['B','KiB','MiB','GiB','TiB'][i]}`
}
function drawHardware(m){
 if(!byId('metrics'))return;
 const text=(id,value)=>byId(id).textContent=value??'—';
 for(const k of ['model','arch','cores','system','load'])text('host-'+k,k==='load'?m.load?.join(' / '):m[k]);
 function meter(key,pct,caption){
  text(key+'Pct',pct==null?'—':pct.toFixed(1)+'%');
  byId(key+'Bar').style.width=(pct||0)+'%';text(key+'Caption',caption)
 }
 meter('cpu',m.cpu,`${m.cores||'—'} 个逻辑核心`);
 for(const [key,used,total] of [['memory',m.memory,m.ram],['disk',m.used,m.disk],['swap',m.swap_used,m.swap]]){
  meter(key,total?100*used/total:null,total?bytes(used)+' / '+bytes(total):total===0?'未启用':'暂无数据');
 }
 if(m.uptime!=null)text('uptime',`已运行 ${Math.floor(m.uptime/86400)} 天 ${Math.floor(m.uptime/3600)%24} 小时 ${Math.floor(m.uptime/60)%60} 分钟`);
 const max=Math.max(1,...m.history.flat());
 if(m.history.length){text('peak',bytes(max)+'/s');text('plotHint',`已采样 ${m.history.length} 次`)}
 for(const [i,k] of ['rx','tx'].entries()){
  text(k+'Rate',m[k]==null?'—':bytes(m[k])+'/s');
  byId(k+'Line').setAttribute('points',m.history.map((pt,j)=>`${590-10*(m.history.length-j-1)},${136-132*pt[i]/max}`).join(' '))
 }
}
function initHardware(){if(byId('metrics'))drawHardware(JSON.parse(byId('metrics').textContent))}
initHardware();
async function refreshHardware(){
 if(!byId('metrics')||document.hidden)return;
 try{const r=await fetch('/api/hardware',{cache:'no-store',signal:AbortSignal.timeout(4500)});if(r.ok)drawHardware(await r.json())}catch{}
}
setInterval(refreshHardware,5000);
