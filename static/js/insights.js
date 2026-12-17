(function(root){
'use strict';

function months(data,rate){
 const ledger=new Map();
 const row=day=>{
   const month=day.slice(0,7);
   if(!ledger.has(month))ledger.set(month,{month,spent:null,traffic:null,runtime:0,idle:0,days:new Set(),parts:{},nodes:new Map()});
   return ledger.get(month);
 };
 for(const i of data.traffic){
   const m=row(i.day);m.runtime+=i.runtime/3600;m.idle+=(i.stopped||0)/3600;
   if(Number.isFinite(i.total))m.nodes.set(i.node,Math.max(m.nodes.get(i.node)||0,i.total));
 }
 for(const m of ledger.values())if(m.nodes.size)m.traffic=[...m.nodes.values()].reduce((a,b)=>a+b,0);
 for(const i of data.costs){
   const m=row(i.day),factor=i.currency==='USD'?rate:i.currency==='CNY'?1:null;
   if(!factor||!Number.isFinite(i.amount))continue;
   m.spent=(m.spent??0)+i.amount*factor;
   m.days.add(i.day);
   for(const [k,v]of Object.entries(i.parts))m.parts[k]=(m.parts[k]||0)+v*factor;
 }
 return [...ledger.values()].sort((a,b)=>b.month.localeCompare(a.month));
}
function download(blob,name){
 const a=document.createElement('a');a.download=name;a.href=URL.createObjectURL(blob);a.click();setTimeout(()=>URL.revokeObjectURL(a.href),20000);
}
function csv(rows){
 return '\uFEFF'+rows.map(r=>r.map(v=>{
   const s=String(v??'');return '"'+(typeof v==='string'&&/^[\s]*[=+@\-\t\r]/.test(s)?"'":'')+s.replaceAll('"','""')+'"';
 }).join(',')).join('\r\n');
}
function sampleChange(o,mins){
 const pts=o?.window||[],end=pts.at(-1);
 if(!end||Date.now()/1000-end.At>180)return '—';
 const p=pts.findLast(i=>i.At<=end.At-60*mins+10&&i.Source===end.Source);
 return p&&end.At-p.At<=60*mins+35&&p.GB<=end.GB?(end.GB-p.GB).toFixed(3)+' GB':'—';
}
async function exportSnapshot(rows,summary,bill,dark,pools,portrait){
 // Whitelisted numeric values only. Never copy DOM, account names, IPs, identifiers or the site logo.
 const w=portrait?615:1100,top=portrait?304:218,step=portrait?98:60,h=top+step*rows.length+64;
 if(h>8000)throw new Error('请按流量池分批导出');
 const canvas=document.createElement('canvas');canvas.width=w*2;canvas.height=h*2;
 const c=canvas.getContext('2d');c.scale(2,2);
 const ink=dark?'#eef3ff':'#342c31',muted=dark?'#b2bbcf':'#726467',accent=dark?'#ffbd80':'#ac4514',panel=dark?'#232939':'#fffdf9';
 function box(x,y,w,h,r,color){c.beginPath();c.roundRect(x,y,w,h,r);c.fillStyle=color;c.fill()}
 const label=(text,x,y,size=16,color=ink,bold=false,maxWidth=250)=>{c.font=(bold?'650 ':'400 ')+size+'px "PingFang SC",sans-serif';c.fillStyle=color;c.fillText(text,x,y,maxWidth)};
 const numeric=(n,suffix='')=>Number.isFinite(n)?n.toFixed(2)+suffix:'—';
 box(0,0,w,h,0,dark?'#151a29':'#fff0dd');
 const icon=new Image();icon.src='static/img/umaru/play.webp';try{await icon.decode();c.drawImage(icon,26,14,68,68)}catch{}
 label('ECS  /  本月概览',108,56,26,ink,true);
 label(new Date().toLocaleDateString('zh-CN',{timeZone:'Asia/Shanghai'}),w-150,54,16,muted);
 box(22,92,w-44,portrait?164:94,22,panel);
 const stats=[['已用流量',numeric(summary.used,' GB')],['剩余流量',numeric(summary.remaining,' GB')],['本月总消费',bill.enabled?root.ECSDashboard.costLabel(bill.total):'—'],['平均每台',bill.enabled?root.ECSDashboard.costLabel(bill.average):'—']];
 stats.forEach(([k,v],i)=>{const x=43+(i%(portrait?2:4))*(portrait?275:260),y=(portrait?120:125)+(portrait?Math.floor(i/2)*76:0);label(k,x,y,15,muted);label(v,x,y+34,26,accent,true,239)});
 ['节点','地域','状态','带宽上限','本月出站','共享池用量'].forEach((k,i)=>{if(!portrait||i<3)label(k,(portrait?[42,160,440]:[42,159,405,558,725,908])[i],top-10,15,muted)});
 rows.forEach((r,i)=>{
   const y=top+i*step,p=pools.find(p=>p.members.includes(r.groupKey));
   box(22,y,w-44,step-5,14,panel);
   const status=({Running:'运行中',Stopped:'已停机',Starting:'启动中',Stopping:'停止中'})[r.status]||'待确认';
   const region=/^[a-z]{2}-[a-z]+(?:-[a-z]+)?(?:-\d)?$/.test(r.regionId)?r.regionId:'—';
   label('节点 '+String(i+1).padStart(2,'0'),42,y+34,17,ink,true);
   label(region,160,y+34,16,ink,false,232);
   label(status,portrait?440:405,y+34,16,r.status==='Running'?(dark?'#72dfb1':'#177655'):muted);
   const gb=r.trafficStatus==='error'&&!r.probe?.online?null:(r.effectiveTrafficUsed??r.trafficUsed);
   const vals=[Number.isFinite(r.internetMaxBandwidthOut)?r.internetMaxBandwidthOut+' Mbps':'—',numeric(gb,' GB'),p?.available?numeric(p.used)+' / '+numeric(p.max)+' GB':'—'];
   vals.forEach((v,n)=>label((portrait?['带宽 ','出站 ','池 '][n]:'')+v,(portrait?[42,209,373]:[558,725,908])[n],y+(portrait?71:34),portrait?14:16,ink,false,portrait?193:154));
 });
 label('已脱敏   /   共享额度不重复累计，费用按关联账号均摊',35,h-24,14,muted,false,w-70);
 const blob=await new Promise(resolve=>canvas.toBlob(resolve,'image/png'));if(!blob)throw new Error('图片导出失败');
 download(blob,'ECS-月度概览.png');
}
function setup({API,activeTab,loggedIn,notifyToast,askConfirm,fetchConfig,fetchStatusData,summary,billingSummary,scopeInstances,isDark,config,pools}){
 const {ref,reactive,computed,watch}=root.Vue;
 const insights=reactive({days:90,traffic:[],costs:[],options:{},rate:{},pending:0,failed:0,loaded:false,loading:false,error:''});
 const preferences=ref({}),maintenanceTime=ref(30),exportShape=ref(false);
 let serial=0;
 async function loadInsights(reset=false){
   const id=++serial;insights.loading=true;insights.error='';
   try{
    const res=await API.getJSON('get_insights',{days:insights.days});
    if(id!==serial||!loggedIn.value||!res.options)return;
    if(reset||!insights.loaded)preferences.value={...res.options};
    Object.assign(insights,res,{loaded:true});
   }catch(e){insights.error=e.message}finally{if(id===serial)insights.loading=false}
 }
 watch(loggedIn,logged=>{
    if(!logged){
      serial++;
      preferences.value={};
      Object.assign(insights,{traffic:[],costs:[],options:{},rate:{},loaded:false,loading:false,error:''});
    }
 });
 watch(activeTab,v=>{if(loggedIn.value&&(v==='settings'||v==='accounts'||v==='rotation'))loadInsights(!optionsDirty.value)});
 const projectedCost=computed(()=>{
   const now=new Date(Date.now()+8*3600000),elapsed=now.getUTCDate()-1+now.getUTCHours()/24;
   const spend=billingSummary.value.total;
   return elapsed>=2&&Number.isFinite(spend)?spend*new Date(Date.UTC(now.getUTCFullYear(),now.getUTCMonth()+1,0)).getUTCDate()/elapsed:null;
 });
 const monthly=computed(()=>months(insights,insights.rate.usd||6.7088));
 const ownerConflicts=computed(()=>{
   const owners=new Map();
   for(const g of config.value.Accounts)if(g.ownerKey){if(!owners.has(g.ownerKey))owners.set(g.ownerKey,new Set());owners.get(g.ownerKey).add(g.AccessKeyId)}
   return [...owners.values()].filter(keys=>keys.size>1).length;
 });
 const optionsDirty=computed(()=>JSON.stringify(insights.options)!==JSON.stringify(preferences.value));
 const saveInsights=async()=>{
   if(!optionsDirty.value)return;
   if(preferences.value.spot_failover==='1'&&insights.options.spot_failover!=='1' || preferences.value.dry_run==='0'&&insights.options.dry_run==='1'){
     if(!(await askConfirm({title:'确认启用自动控制',message:'已启用的策略将可以操作云端实例和域名，请核对编排和保护设置。',danger:true})).ok)return;
   }
   try{await API.postJSON('save_insights',Object.fromEntries(Object.entries(preferences.value).map(([k,v])=>[k,String(v)])));await loadInsights(true);await fetchConfig(true);notifyToast('已保存','success')}catch(e){notifyToast(e.message,'error')}
 };
 function toggleRoute(kind,ch){
   const key='route_'+kind,selected=new Set((preferences.value[key]||'').split(',').filter(c=>c&&c!=='off'));
   if(selected.has(ch))selected.delete(ch);else selected.add(ch);
   preferences.value[key]=[...selected].join(',');
 }
 const sampleMessage=computed(()=>(preferences.value.event_format||'{text}').replace(/\{(title|summary|text|account)\}/g,(_,k)=>({title:'流量预警',summary:'已用 80%',text:'节点 01 已使用 160 GB，剩余 40 GB。',account:'节点 01'})[k]));
 const takeOver=async a=>{
   const minutes=Number(maintenanceTime.value);
   if(!(await askConfirm({title:minutes?'暂停此实例自动控制':'恢复此实例自动控制',message:minutes?'维护期间仍采集数据，自动停机保护、保活与换班均暂停。可能产生额外费用。':'恢复原有策略，手动停机标记仍保留。',danger:true})).ok)return;
   try{await API.postJSON('set_maintenance',{id:a.id,minutes});await fetchStatusData();notifyToast('维护状态已更新','success')}catch(e){notifyToast(e.message,'error')}
 };
 const saveCSV=()=>{
    const rows=[['日期','区域','面板序号','归档','当日出站 GB','累计 GB','运行秒','已观察秒','币种','日账单','分类']];
    for(const a of insights.traffic)rows.push([a.day,a.region,a.node,a.archived?'是':'否',a.gb,a.total,a.runtime,a.observed]);
    for(const b of insights.costs)rows.push([b.day,'','','','','','','',b.currency,b.amount,JSON.stringify(b.parts)]);
    download(new Blob([csv(rows)],{type:'text/csv;charset=utf-8'}),'ECS-用量费用.csv')
 };
 const savePNG=async portrait=>{
   try{await exportSnapshot(scopeInstances.value,summary.value,billingSummary.value,isDark.value,pools.value,portrait);notifyToast('已导出脱敏图片','success')}catch(e){notifyToast(e.message,'error')}
 };
 return {projectedCost,insights,preferences,optionsDirty,monthly,ownerConflicts,maintenanceTime,exportShape,saveCSV,savePNG,loadInsights,saveInsights,toggleRoute,sampleMessage,takeOver,sampleChange};
}
const result={setup,months,sampleChange,csv};if(typeof module==='object')module.exports=result;else root.ECSInsights=result;
})(globalThis);
