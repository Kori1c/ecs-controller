const test=require('node:test');
const assert=require('node:assert/strict');
const ui=require('../static/js/dashboard.js');
const API=require('../static/js/api.js');
test('quota and budget distinguish incomplete coverage',()=>{
 const pool={available:true,max:200,used:120,remaining:80,headroom:70,dailyBudget:3.5,today:0,yesterday:null};
 const s=ui.summary([pool]);
 assert.equal(s.yesterday,null);assert.equal(s.today,0);assert.equal(s.daily,3.5);assert.equal(s.pct,60);
 assert.equal(ui.summary([pool,{available:false}]).valid,false);
 assert.equal(ui.summary([]).used,null);
});
test('region suggestions and protection indicators',()=>{
 assert.equal(ui.regions('cn-beijing'),20);assert.equal(ui.regions('cn-hongkong'),200);
 assert.equal(ui.regions('ap-southeast-1'),200);assert.equal(ui.issue({protectionSuspended:true}),'保护已暂停');
});
test('DNS and storage secrets stay masked after save',()=>{
 const state={RemoteBackup:{password:'sample',secret:'demo'},Ddns:{huawei:{secret:'demo'}}};
 API.maskSavedSecrets(state);
 assert.equal(state.RemoteBackup.password,'********');assert.equal(state.RemoteBackup.secret,'********');assert.equal(state.Ddns.huawei.secret,'********');
});
test('grid members share a quota without mutating API records',()=>{
 const pool={groupKey:'a',name:'test',members:['a','b'],used:32,max:200,available:true};
 const rows=ui.poolIndexByMember([pool],[{groupKey:'a'},{groupKey:'b'}]);
 assert.equal(rows.get('a'),rows.get('b'));
 assert.equal(rows.get('a').shared,true);
 assert.equal(rows.get('b').used,32);
 assert.equal(pool.shared,undefined);
 assert.equal(rows.get('absent'),undefined);
});
test('bandwidth uses numeric limits and distinguishes unknown from zero',()=>{
 assert.equal(ui.bandwidth({internetMaxBandwidthOut:1000}),'1000 Mbps');
 assert.equal(ui.bandwidth({internetMaxBandwidthOut:0}),'0 Mbps');
 assert.equal(ui.bandwidth({internetMaxBandwidthOut:null}),'—');
 assert.equal(ui.bandwidth({internetMaxBandwidthOut:'192.0.2.1'}),'—');
});
test('crystal sand and log summaries never interpolate sensitive content',()=>{
 assert.deepEqual(ui.sandStyle(7),ui.sandStyle(7));
 assert.notDeepEqual(ui.sandStyle(7),ui.sandStyle(8));
 assert.deepEqual(ui.sandStyle('192.0.2.1'),ui.sandStyle(0));
 for(const msg of ['192.0.2.1 账单','新建 i-sensitive 失败','LTAIsecret 监控完成','someone@example.test']){
   assert.doesNotMatch(ui.safeLog(msg),/192|sensitive|LTAI|example/);
   assert(ui.privateLabel(msg));
 }
});
test('navigation icons are independent local illustrations, portraits stay on commands',()=>{
 const fs=require('node:fs'),path=require('node:path');
 const icons=ui.nav.map(a=>fs.readFileSync(path.join(__dirname,'../static/img/nav',a.id+'.svg'),'utf8'));
 assert.equal(new Set(icons).size,6);
 for(const svg of icons){assert.match(svg,/viewBox="0 0 40 40"/);assert.doesNotMatch(svg,/script|<image|foreignObject/i)}
 const page=fs.readFileSync(path.join(__dirname,'../template.html'),'utf8');
 assert.equal(page.match(/static\/img\/nav\//g).length,2);
 assert(page.includes('class="mask-switch" :aria-pressed="privacy"'));
 assert(!page.includes('v-if="activeTab===\'dashboard\'" class="mask-switch"'));
});
test('all built-in logos are distinct, static Umaru portraits, including legacy preferences',()=>{
 const fs=require('node:fs'),path=require('node:path');
 const choices=ui.logos.map(({id})=>id);
 assert.equal(new Set(choices.map(id=>ui.logo(id))).size,16);
 for(const id of choices){
   assert.match(ui.logo(id),/^static\/img\/umaru(?:-avatar|\/[a-z]+)\.webp$/);
   const img=fs.readFileSync(path.resolve(__dirname,'..',ui.logo(id)));
   assert.equal(img.toString('ascii',8,12),'WEBP');
   assert(!img.includes(Buffer.from('ANIM')));
 }
 for(const id of ['play','nap','wave'])assert.equal(ui.logo(id),'static/img/umaru/'+id+'.webp');
 assert.equal(ui.logo('../example'),ui.logo('umaru'));
});
test('in-page actions and screenshot controls keep individual Umaru artwork',()=>{
 const fs=require('node:fs'),path=require('node:path'),vm=require('node:vm');
 const window={ECSDashboard:ui,Vue:{h:(tag,attrs,children)=>({tag,attrs,children})}};
 vm.runInNewContext(fs.readFileSync(path.join(__dirname,'../static/js/stickers.js'),'utf8'),{window});
 const src=name=>window.ECSSticker.render.call({name}).children[0].attrs.src;
 assert.equal(new Set(ui.nav.map(n=>src(n.id))).size,6);
 assert.equal(src('search'),'static/img/umaru/search.webp');
 assert.equal(src('privacy'),ui.logo('shades'));
 assert.equal(src('reveal'),ui.logo('wink'));
 const html=fs.readFileSync(path.join(__dirname,'../template.html'),'utf8');
 for(const [,name] of html.matchAll(/<sticker name="([^"]+)"/g)){
   assert.match(src(name),/umaru\//);
   assert(fs.existsSync(path.resolve(__dirname,'..',src(name))));
 }
});
test('compact trend excludes missing samples and non-numeric strings',()=>{
 assert.equal(ui.sparkline([{value:null},{value:1}]),'');
 assert.equal(ui.sparkline([{value:1},{value:'192.0.2.1'},{value:1}]),'M2.0 13.0 L96.0 13.0');
 assert(!ui.sparkline([{value:0},{value:3}]).includes('NaN'));
});

const bill=(key,currency,monthly_cost,groupKey=key)=>({AccessKeyId:key,groupKey,billing:{currency,monthly_cost}});
test('CNY overview combines mixed currency, deduplicates accounts and includes stopped instances',()=>{
 const rows=[bill('a','CNY',10),bill('b','USD',2),bill('b','USD',2,'b2')];
 const machines=[{groupKey:'a'},{groupKey:'b'},{groupKey:'b2',status:'Stopped'}];
 const all=ui.monthlySpend(rows,machines);
 assert.equal(all.count,3);assert.equal(all.total,10+2*6.7088);assert.equal(all.average,all.total/3);
 assert.equal(ui.costLabel(all.total),'¥23.42');assert.equal(ui.costLabel(all.average),'¥7.81');
 assert.equal(all.converted,true);
 const selected=ui.monthlySpend(rows,machines,['b','b2']);
 assert.equal(selected.count,2);assert.equal(selected.average,6.7088);
});
test('do not count a missing overview as zero or convert an unsupported currency',()=>{
 for(const raw of [null,undefined,'',' ',false,Infinity,'bad']){
   const s=ui.monthlySpend([bill('a','CNY',2),bill('b','USD',raw)],[{},{}]);
   assert.equal(s.total,null);assert.equal(s.average,null);assert.equal(s.missing,1);
 }
 assert.equal(ui.monthlySpend([bill('a','JPY',11)],[{}]).total,null);
 assert.equal(ui.monthlySpend([bill('b','USD',0)],[]).average,null);
 assert.equal(ui.monthlySpend([bill('b','USD',0)],[{}]).average,0);
 assert.equal(ui.monthlySpend([bill('a','USD',null),bill('a','USD','1')],[{}]).total,6.7088);
 assert.equal(ui.costLabel(0.00009),'<¥0.01');
 assert.equal(ui.costLabel(null),'—');
});
test('monthly cost follows bill currency, not wallet, and retains precision through division',()=>{
 const row=bill('a','CNY',1.004);
 row.billing.cost_currency='USD';
 const s=ui.monthlySpend([row],[{},{}]);
 assert.equal(s.total,1.004*6.7088);
 assert.equal(s.average,s.total/2);
 assert.equal(ui.costLabel(s.average),'¥3.37');
});
test('normal names survive the privacy toggle while identifiers and IPs do not',()=>{
 for(const name of ['香港一号','新加坡节点','东京-02','web-1'])assert.equal(ui.privateLabel(name),false);
 for(const name of ['i-123456abcdef','user@domain.example','192.0.2.4','abc-2001:db8::4','LTAIabc456','uid-123456789','account-note']){
   assert.equal(ui.privateLabel(name,[{remark:'account-note'}]),true,name);
 }
});

test('IP literals, cloud identifiers and account labels get masked, ordinary labels stay',()=>{
 for(const value of ['::1','地址 ::ffff:192.0.2.23','节点 cbwp-a1b2c3','账号 12345','account-12345','东京 2001:db8::9','ops.example.net']){
  assert.equal(ui.privateLabel(value),true,value);
 }
 for(const value of ['东京主机','新加坡 A','中国香港 02'])assert.equal(ui.privateLabel(value),false);
});

test('pool thresholds never use the dashboard total as a stop line',()=>{
 const pools=Array.from({length:6},(_,i)=>({max:200,used:i===3?190:1,headroom:i===3?0:189,available:true}));
 assert.equal(ui.summary(pools).closest,0);
 assert.equal(ui.summary(pools).max,1200);
 assert.equal(ui.summary(pools).headroom,945);
 assert.equal(ui.protectionLabel(pools,95,'stop_and_notify'),'每池 190 GB · 95% 停机');
 assert.equal(ui.protectionLabel([pools[0]],95,'stop_and_notify'),'190 GB · 95% 停机');
 assert.equal(ui.protectionLabel([{max:20},{max:200}],95,'notify_only'),'每池 95% 告警');
 assert.equal(ui.protectionLabel([{max:200}],95,'stop_and_notify',true),'190 GB · 95% 模拟');
 assert.equal(ui.issue({trafficStop:'failed',scheduleBlockedByTraffic:true}),'停机未确认');
 assert.equal(ui.issue({trafficStop:'overdue'}),'停机超时');
});
