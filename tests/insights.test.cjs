const test=require('node:test'),assert=require('node:assert/strict');
const {months,csv,sampleChange}=require('../static/js/insights.js');
const {monthlySpend}=require('../static/js/dashboard.js');
test('one owner and two keys do not double bill a partial selection',()=>{
 const accounts=['a','b'].map(k=>({groupKey:k,AccessKeyId:k,ownerKey:'same',billing:{monthly_cost:2,cost_currency:'USD'},rate:{usd:7}}));
 const value=monthlySpend(accounts,[{groupKey:'a'},{groupKey:'b'}],['a']);
 assert.equal(value.total,14);assert.equal(value.average,7);
});
test('history separates unobserved time and missing bills',()=>{
 const m=months({traffic:[{day:'2026-11-30',runtime:1800,stopped:3600,node:2,total:22},{day:'2026-12-01',runtime:180,node:2,total:3}],costs:[{day:'2026-12-01',amount:3,currency:'USD',parts:{ECS:3}}]},7);
 assert.equal(m[0].spent,21);assert.equal(m[1].spent,null);assert.equal(m[1].idle,1);assert.equal(m[0].traffic,3);
 assert.ok(csv([['=1+2']]).includes("'=1+2"));
 const end=Date.now()/1000,window=[{At:end-60,GB:4,Source:'CMS'},{At:end,GB:4.1,Source:'CMS'}];
 assert.equal(sampleChange({window},1),'0.100 GB');assert.equal(sampleChange({window},15),'—');
});
