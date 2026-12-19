(function (root, factory) {
  const api = factory(root);
  if (typeof module === 'object' && module.exports) module.exports = api;
  else root.ECSCharts = api;
})(typeof globalThis !== 'undefined' ? globalThis : this, function (root) {
  'use strict';

  const instances = new WeakMap();

  const palette = (dark, style) => {
    if (style === 'shadcn') {
      return {
        text: dark ? '#a1a1aa' : '#71717a',
        ink: dark ? '#fafafa' : '#09090b',
        grid: dark ? '#27272a' : '#e4e4e7',
        tooltipBg: dark ? '#09090b' : '#ffffff',
        line: dark ? '#fafafa' : '#18181b',
        point: dark ? '#fafafa' : '#18181b',
        pointer: dark ? '#71717a' : '#a1a1aa',
        fill: dark ? 'rgba(250,250,250,0.14)' : 'rgba(24,24,27,0.09)',
        colors: dark ? ['#fafafa', '#a1a1aa', '#10b981', '#f59e0b', '#3b82f6'] : ['#18181b', '#71717a', '#059669', '#d97706', '#2563eb'],
        smooth: 0.22,
        width: 2,
        symbolSize: 5
      };
    }
    return {
      text: dark ? '#c4c7e4' : '#766261',
      ink: dark ? '#fff5ee' : '#362a30',
      grid: dark ? '#3b3e5b' : '#eee5dd',
      tooltipBg: dark ? '#282a46' : '#fffdf9',
      line: dark ? '#ffb278' : '#e26f32',
      point: dark ? '#ffb278' : '#e26f32',
      pointer: dark ? '#ffb278' : '#e26f32',
      fill: dark ? '#ffac6f54' : '#ffb07764',
      smooth: 0.16,
      width: 2.8,
      symbolSize: 6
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

  const renderTrafficTrend = (el, points, mode = '24h', isDark = true, style) => {
    const chart = ensureChart(el);
    if (!chart) return;
    const resolved = style || root.document?.documentElement?.getAttribute?.('data-style') || 'classic';
    const c = palette(isDark, resolved);
    const list = Array.isArray(points) ? points : [];
    const labels = list.map(p=>mode==='24h'?p.time:(p.date||'').slice(5));
    const values = list.map(p=>p.value==null?null:Number(Number(p.value).toFixed(3)));
    chart.setOption({
      ...(c.colors ? { color: c.colors } : {}),
      animation: !root.matchMedia?.('(prefers-reduced-motion: reduce)').matches && !root.document?.querySelector('.no-motion'),
      animationDuration:460,animationDurationUpdate:320,animationEasing:'cubicOut',
      grid:{left:8,right:14,top:16,bottom:5,containLabel:true},
      xAxis:{type:'category',data:labels,boundaryGap:false,axisLine:{show:resolved==='shadcn',lineStyle:{color:c.grid}},axisTick:{show:false},axisLabel:{color:c.text,fontSize:11,hideOverlap:true,margin:12}},
      yAxis:{type:'value',scale:true,splitNumber:4,axisLabel:{color:c.text,fontSize:11,formatter:'{value} GB'},splitLine:{lineStyle:{color:c.grid,type:'dashed'}}},
      tooltip:{
        trigger:'axis',confine:true,renderMode:'richText',backgroundColor:c.tooltipBg,borderColor:c.grid,borderWidth:1,
        axisPointer:{type:'line',lineStyle:{color:c.pointer||c.point,width:1,opacity:0.55,type:'dashed'}},
        textStyle:{color:c.ink,fontSize:12,fontFamily:resolved==='shadcn'?'Inter, -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif':undefined},
        valueFormatter:v=>v==null?'—':v+' GB'
      },
      series:[{name:'本月累计出站',type:'line',data:values,showSymbol:values.length<9,smooth:c.smooth,symbol:'circle',symbolSize:c.symbolSize,
        lineStyle:{width:c.width,color:c.line},itemStyle:{color:c.point},
        areaStyle:{color:{type:'linear',x:0,y:0,x2:0,y2:1,colorStops:[{offset:0,color:c.fill},{offset:1,color:'transparent'}]}}
      }]
    },{notMerge:false});
  };
  return { renderTrafficTrend, dispose };
});
