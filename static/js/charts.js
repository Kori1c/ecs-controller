(function (root, factory) {
  const api = factory(root);
  if (typeof module === 'object' && module.exports) module.exports = api;
  else root.ECSCharts = api;
})(typeof globalThis !== 'undefined' ? globalThis : this, function (root) {
  'use strict';

  const instances = new WeakMap();

  const palette = (dark) => {
    const classic = root.document?.documentElement?.getAttribute('data-style') === 'classic';
    if (classic) {
      return dark ? {
        text:'#91abba', ink:'#e8f2f7',
        grid:'#2b4a60', tooltipBg:'#12283b',
        line:'#5cc4d8', fill:'rgba(92, 196, 216, 0.22)'
      } : {
        text:'#5d7487', ink:'#102a43',
        grid:'#d3e0e8', tooltipBg:'#f9fcfe',
        line:'#0f7894', fill:'rgba(15, 120, 148, 0.16)'
      };
    }
    return {
      text: dark?'#c4c7e4':'#766261',ink: dark?'#fff5ee':'#362a30',
      grid:dark?'#3b3e5b':'#eee5dd', tooltipBg:dark?'#282a46':'#fffdf9',
      line:dark?'#ffb278':'#e26f32',fill:dark?'#ffac6f54':'#ffb07764'
    };
  };
  const ensureChart = (el) => {
    if (!el || !root.echarts) return null;
    let entry = instances.get(el);
    if (entry && !entry.chart.isDisposed()) return entry.chart;
    const chart = root.echarts.init(el);
    let ro = null;
    if (typeof ResizeObserver !== 'undefined') {
      ro = new ResizeObserver(() => {
        if (!chart.isDisposed()) chart.resize();
      });
      ro.observe(el);
    }
    instances.set(el, { chart, ro });
    return chart;
  };

  const dispose = (el) => {
    if (!el) return;
    const entry = instances.get(el);
    if (!entry) return;
    entry.ro?.disconnect();
    if (!entry.chart.isDisposed()) entry.chart.dispose();
    instances.delete(el);
  };

  const renderTrafficTrend = (el, points, mode = '24h', isDark = true) => {
    const chart = ensureChart(el);
    if (!chart) return;
    const c = palette(isDark);
    const list = Array.isArray(points) ? points : [];
    const labels = list.map(p=>mode==='24h'?p.time:(p.date||'').slice(5));
    const values = list.map(p=>p.value==null?null:Number(Number(p.value).toFixed(3)));
    chart.setOption({
      animation: !root.matchMedia?.('(prefers-reduced-motion: reduce)').matches && !root.document?.querySelector('.no-motion'),
      animationDuration:460,animationDurationUpdate:320,animationEasing:'cubicOut',
      grid:{left:8,right:14,top:16,bottom:5,containLabel:true},
      xAxis:{type:'category',data:labels,boundaryGap:false,axisLine:{show:false},axisTick:{show:false},axisLabel:{color:c.text,fontSize:11,hideOverlap:true,margin:12}},
      yAxis:{type:'value',scale:true,splitNumber:4,axisLabel:{color:c.text,fontSize:11,formatter:'{value} GB'},splitLine:{lineStyle:{color:c.grid,type:'dashed'}}},
      tooltip:{trigger:'axis',confine:true,renderMode:'richText',backgroundColor:c.tooltipBg,borderColor:c.grid,textStyle:{color:c.ink,fontSize:12},valueFormatter:v=>v==null?'—':v+' GB'},
      series:[{name:'本月累计出站',type:'line',data:values,showSymbol:values.length<9,smooth:0.16,symbol:'circle',symbolSize:6,
        lineStyle:{width:2.8,color:c.line},itemStyle:{color:c.line},
        areaStyle:{color:{type:'linear',x:0,y:0,x2:0,y2:1,colorStops:[{offset:0,color:c.fill},{offset:1,color:'transparent'}]}}
      }]
    },{notMerge:false});
  };
  return { renderTrafficTrend, dispose };
});
