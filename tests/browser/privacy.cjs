const {chromium}=require('playwright-core'),assert=require('node:assert/strict');
// Run from the project root with playwright-core and a local Chromium browser.
// No request reaches the network. Screenshots are opt-in and contain synthetic fixtures.
const root=process.cwd();
(async()=>{
 const browser=await chromium.launch({executablePath:process.env.CHROME_BIN || '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',headless:true,args:['--disable-background-networking','--disable-sync','--no-first-run']});
 try{
 const errors=[],writes=[];
 const page=await browser.newPage({viewport:{width:1366,height:768},colorScheme:'light'});
 page.setDefaultTimeout(6500);
 page.on('console',m=>{if(m.type()==='error')errors.push(m.text().slice(0,200))});
 page.on('pageerror',e=>errors.push(e.message));
 const data=['cn-hongkong','ap-southeast-1','ap-northeast-1','cn-hongkong','us-west-1','eu-central-1'].map((regionId,i)=>({
   id:i+1,regionId,groupKey:'private-key-'+i,instanceName:['香港一号','新加坡节点','东京主机','香港备用','硅谷节点','法兰克福'][i],instanceId:'i-secret-'+i,publicIp:i===1?'2001:db8:0:1::2222':'192.0.2.'+(101+i),privateIp:'10.0.2.'+i,remark:'private-alias-'+i,
   trafficUsed:24.73+8*i,percentageOfUse:20,trafficScope:'instance',maxTraffic:200,status:i===5?'Stopped':'Running',updatedAt:Math.round(Date.now()/1000),internetMaxBandwidthOut:[1000,200,100,500,200,300][i]
 }));
 const Accounts=data.map((a,i)=>({...a,AccessKeyId:'LTAIsecret'+i,AccessKeySecretSet:true,instanceCount:1,usageUsed:a.trafficUsed,usagePercent:21,trafficScope:'account',billing:{enabled:true,balance:31.5,monthly_cost:i%2?3.56:23.98,currency:'CNY',cost_currency:i%2?'USD':'CNY'}}));
 const bars=Accounts.map((a,i)=>({groupKey:a.groupKey,name:a.remark,regionId:a.regionId,members:[a.groupKey],max:200,used:a.trafficUsed,cdt:a.trafficUsed,remaining:200-a.trafficUsed,available:true,headroom:190-a.trafficUsed,percent:a.trafficUsed/2,dailyBudget:(190-a.trafficUsed)/20,today:1.45,yesterday:2.3}));
 const history={history_24h:Array.from({length:24},(_,i)=>({time:('0'+i).slice(-2)+':00',value:246+i*.5+Math.floor(i/5)*1.4+Math.sin(i*.85)*.52+((i>9)?4:0)})),history_30d:Array.from({length:30},(_,i)=>({date:'2026-11-'+('0'+(i+1)).slice(-2),value:10+i*10}))};
 const replies={check_init:{initialized:true},check_login:{logged_in:true},get_config:{Accounts,enable_billing:true,AppBrand:{name:'ECS 控制台',logo_url:''}},get_status:{data},get_overview_charts:{...history,account_bars:bars},get_history:{data:history},get_logs:{data:[],success:true},get_bill_details:{data:{items:[],total:0}}};
 replies.get_insights={options:{dry_run:"0",spot_notice:"0",spot_failover:"0",cost_history:"0",cost_alerts:"0",auto_rate:"0",usd_rate:"6.7088",hour_price:"0",burst_mbps:"0",route_traffic:"mail,tg,web"},rate:{usd:6.7088,source:"参考",date:"2026-12-11"},costs:[{day:'2026-12-10',amount:0.37,currency:'USD',parts:{ECS:0.37}}],traffic:[{day:'2026-12-10',node:1,runtime:600,stopped:100,total:15,observed:700}]};

 const secret='SENSITIVE-1543987654321';
 Object.assign(replies.get_config,{AppBrand:{name:secret,logo_url:''},Ddns:{enabled:true,domain:'sample.test',provider:'cloudflare',cloudflare:{zone_id:secret,token:secret}},Notification:{telegram:{proxy_type:'http',proxy_ip:"192.0.2.21",token:secret,chat_id:secret},email:'admin@sample.test',username:secret,webhook:{url:'https://sample.test/',body:secret,headers:secret}},RemoteBackup:{provider:'s3',user:secret,url:"https://sample.test/"},backup_status:secret});
 replies.get_insights.options.tg_extra=secret;
 replies.get_insights.options.event_format=secret;
 replies.get_api_keys={data:[{id:1,name:secret,keyPrefix:secret,scopes:'widget'}]};
 replies.get_sessions={data:[{ip:'192.0.2.10',idPrefix:secret,userAgent:secret,current:true}]};
 replies.get_rotation_groups={data:[{name:secret,domainRecord:'sample.test',id:1,lastSwitchNote:secret,mode:'shift',members:[data[0]],shiftHours:2}]};
 replies.get_spot_templates={data:[{id:23,instanceName:'i-secret-abc',instanceId:secret,lastError:secret,regionId:'cn-hongkong',spotStrategy:'SpotAsPriceGo',instanceType:'ecs.t6.small'}]};
 replies.get_logs={data:[{id:11,time_str:'12-12 15:10',type:'warning',message:secret+' 账号流量已超限 10.0.2.9'}],latest_id:11};
 replies.get_bill_details={data:{from:"2026-12-01",to:"2026-12-12",total:3.56,currency:"USD",items:[{instance_id:'i-secret-abc',date:"2026-12-12",product_name:'云服务器 ECS',billing_item:'云服务器配置',instance_config:secret,amount:3.56,currency:'USD'}]}};
 Accounts.forEach((acc,i)=>{acc.siteType=i%2?'international':'china';acc.billing.currency=i%2?'USD':'CNY';acc.usagePercent=100*acc.usageUsed/acc.maxTraffic});
 await page.route('**/*'  ,async route=>{
  const u=new URL(route.request().url());
  if(u.hostname!=='localhost')return route.abort();
  if(u.pathname==='/')return route.fulfill({path:root+'/template.html',contentType:'text/html'});
  if(u.pathname.startsWith('/static/'))return route.fulfill({path:root+u.pathname});
  const act=u.searchParams.get('action');
  if(route.request().method()!=='GET')writes.push(act);
  return route.fulfill({json:replies[act]||{data:[]}})
 });
 const snap=async label=>{
   if(!process.env.CDT_SCREENSHOTS)return;
   await page.waitForTimeout(480);
   await page.screenshot({path:require("node:path").join(process.env.CDT_SCREENSHOTS,label+".png")});
 };
 const button=async s=>page.getByRole('button',{name:s,exact:true}).first().click();
 const nav=async n=>page.locator((page.viewportSize().width<=790?'.mobile-dock':'.primary')+' button').nth(n).click();
 const check=async label=>{
  await page.waitForTimeout(250);
  const x=await page.evaluate(()=>{
   const row=document.querySelectorAll('.fleet-row:not(.fleet-head)');
   const overflow=Array.from(document.querySelectorAll('button,input,select,.fleet-row,.monthly,.snapshot,.trend,.app-root,.deck-stage')).filter(el=>el.getBoundingClientRect().right>innerWidth+2&&!el.closest('.table-scroll')).map(el=>el.className);
   const fit=row.length?Math.round(row[row.length-1].getBoundingClientRect().bottom):0;
   return [innerWidth,innerHeight,document.documentElement.scrollWidth,fit,overflow.slice(0,6)];
  });
  if(x[4].length||x[2]>x[0])errors.push([label,x]);
  if(label==='masked'){console.log(label,x);assert.ok(x[3]<=x[1],'last instance outside screenshot')}
 };
 const masked=async()=>{
  const text=await page.locator('#app').evaluate(el=>el.outerHTML);
  assert(!/private-key|private-alias|PRIVATE123|LTAIsecret|192\.0\.2\.|10\.0\.2\.|i-secret|2001:db8/.test(text),'private fields in DOM');
  assert.equal(await page.title(),'ECS 控制台');
  assert.equal(await page.locator('.addr-cell .mosaic').count(),6);
  assert.equal(await page.locator('.actions-cell').count(),6);
  assert.equal(await page.locator('.primary button,.mobile-dock button').count(),12);
  assert.equal(await page.locator('.palette-box,.ip[title]').count(),0);
  assert(text.includes('香港一号')&&text.includes('1000 Mbps')&&text.includes('24.73 GB'));
  const spend=3*23.98+3*3.56*6.7088;
  assert.equal(await page.locator('.bill-total strong').innerText(),'¥'+spend.toFixed(2));
  assert.equal(await page.locator('.bill-average strong').innerText(),'¥'+(spend/6).toFixed(2));
  assert.equal(await page.locator('.snapshot').getByText('账户余额').count(),0);
 };
 await page.addInitScript(()=>{if(!localStorage.getItem('ecs_theme'))localStorage.setItem('ecs_theme','dark')});
 page.on('request',r=>{if(/ham-|\.gif/.test(r.url()))errors.push(r.url())});
 await page.goto('http://localhost/');
 await page.waitForTimeout(350);
 if(errors.length)console.log(errors);
 await page.locator('.fleet-row:not(.fleet-head)').first().waitFor();
 assert.equal(await page.locator('.under-meter button').innerText(),'每池 190 GB · 95% 停机');
 assert.equal(await page.locator('.meter-line .glow-meter-pin').count(),0);
 assert.equal(await page.locator('.pool-cell .glow-meter-pin').count(),6);
 assert.equal(await page.locator('.snapshot>div').nth(2).locator('strong').innerText(),'125.27 GB');
 await page.locator('.pool-picker').selectOption({index:1});
 assert.equal(await page.locator('.meter-line .glow-meter-pin').count(),1);
 assert.equal(await page.locator('.under-meter button').innerText(),'190 GB · 95% 停机');
 await page.locator('.pool-picker').selectOption({index:0});
 assert.equal(await page.locator('.identity img').getAttribute('src'),'static/img/umaru-avatar.webp');
 assert.equal(await page.locator('.tool[aria-label="快捷搜索"] img').getAttribute('src'),'static/img/umaru/search.webp');

 const leaks=/private-key|private-alias|PRIVATE123|LTAIsecret|192\.0\.2\.|10\.0\.2\.|i-secret|2001:db8|1543987654321|sample\.test|SENSITIVE/;
 const checkMask=async label=>{
   await page.waitForTimeout(140);
   const html=await page.locator('#app').evaluate(el=>[el.outerHTML,...Array.from(el.querySelectorAll('input,textarea,select')).map(v=>v.value)].join(' '));
   const leak=html.match(leaks);assert(!leak,label+' leaked: '+leak?.[0]);
   assert.equal(await page.locator('.topbar .mask-switch').getAttribute('aria-pressed'),'true');
   await check(label);
 };
 const boxes=()=>page.locator('.book-row,.book-row>div,.account-ribbon,.book-header').evaluateAll(nodes=>nodes.map(el=>{const b=el.getBoundingClientRect();return [b.x,b.y,b.width,b.height]}));
 page.on('dialog',d=>d.dismiss());
 for(const [w,h] of [[1366,768],[1052,745],[825,760],[390,844],[360,800]]){
  await page.setViewportSize({width:w,height:h});
  await nav(2);await page.locator('.book-actions').first().waitFor();await page.waitForTimeout(200);
  const before=await boxes();await button('一键打码');await checkMask('account');
  assert.deepEqual(await boxes(),before);
  assert.equal(await page.locator('.book-identity .mosaic').count(),12);
  assert.equal(await page.locator('.book-money strong').count(),12);
  await snap('book-'+w);
  await button('更多账号操作');
  await checkMask('account menu');
  await button('移除账号');
  await checkMask('declined disclosure');
  await page.keyboard.press('Escape');
  await button('查看账单明细');await page.locator('.bill-sheet .data-table').waitFor();
  await checkMask('bills');await snap('billing-'+w);
  await page.locator('.bill-sheet .mask-switch').click();
  assert((await page.locator('.bill-sheet').innerText()).includes('i-secret'));
  await page.locator('.bill-sheet .mask-switch').click();await button('近 14 天');await checkMask('14d');
  await page.keyboard.press('Escape');
  await nav(1);await checkMask('instances');await button('详情');await page.locator('.drawer-panel').waitFor();await checkMask('drawer');
  if(w===390||w===1366)await snap('detail-'+w);
  await page.keyboard.press('Escape');
  await nav(3);await checkMask('rotation');
  if(w===1366)await snap('rotation');
  await nav(4);await checkMask('logs');
  if(w===1366)await snap('logs');
  assert(await page.locator('.log-msg .mosaic').count()>0);
  await nav(5);await checkMask('settings');
  for(const name of ['采集与费用','域名解析','消息通知','API 密钥','安全与会话','外观与备份','流量保护']){
    await button(name);await checkMask(name);
    if(w===1366&&name==='消息通知')await snap('messages');
  }
  await nav(0);await checkMask('dashboard');await masked();
  const clipped=await page.evaluate(()=>{
    const box=document.querySelector('.snapshot').getBoundingClientRect();
    return [...document.querySelectorAll('.snapshot strong')].some(el=>{
      const r=el.getBoundingClientRect();
      return !r.height||r.top<box.top||r.bottom>box.bottom+1||r.right>box.right+1;
    });
  });
  assert(!clipped,'summary values clipped');await snap('revisit-'+w);
  if(w===1366){
   await page.reload();await page.locator('.mosaic').first().waitFor();await masked();
   await button('切换主题');await nav(2);await checkMask('light');await snap('lightbook');await nav(0);await snap('lightdash')}
  await button('取消打码');
 }
 assert.deepEqual(errors,[]);assert(writes.every(x=>x==='get_bill_details'));
 console.log('PASS privacy navigation, sensitive fields, dialogs, cancellation, refresh and layout');
 }finally{await browser.close()}
})().catch(err=>{console.error(err);process.exitCode=1});
