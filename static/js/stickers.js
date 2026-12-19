// Keep portraits for content and commands in classic theme; delegate bespoke icon sets to ECSThemes.
(function (root) {
  'use strict';
  const portraits = {
    dashboard:'play', instances:'laptop', accounts:'coin', rotation:'clock', logs:'book', settings:'tools',
    list:'laptop', pool:'cola', about:'star', trend:'search',
    today:'wave', yesterday:'nap', protect:'shield', cup:'cola', cost:'chips', balance:'coin',
    automation:'coin', ddns:'laptop', notify:'wave', apikeys:'shades', security:'search', brand:'wink',
    privacy:'shades', reveal:'wink', sun:'star', moon:'nap', system:'laptop', search:'search', logout:'wave',
    add:'wave', create:'wave', edit:'tools', save:'star', remove:'blush', copy:'book', close:'wink',
    up:'star', down:'nap', back:'wave', sync:'clock', swap:'tools', send:'wave', power:'play', stop:'nap',
    download:'laptop', upload:'cola', next:'search', help:'search', label:'book', speed:'clock',
    star:'star', theme:'wink', palette:'wink'
  };
  // Icon-only controls retain an unambiguous symbol as well as an accessible label.
  const marks = {
    close:'M4 4l8 8m0-8-8 8', add:'M8 3v10M3 8h10', remove:'M3 5h10M6 3h4m-6 2 1 8h6l1-8',
    sun:'M8 5a3 3 0 1 0 .01 0M8 1v1m0 12v1M1 8h1m12 0h1M3 3l1 1m8 8 1 1m-1-9 1-1m-9 9-1 1',
    moon:'M8 2a6 6 0 1 0 6 8A6 6 0 0 1 8 2Z', system:'M2 3h12v8H2zM8 11v2m-3 0h6',
    logout:'M7 2H2v12h5m-1-6h8m-3-3 3 3-3 3',
    power:'M8 2v5M5 4a5 5 0 1 0 6 0', stop:'M4 4h8v8H4Z', save:'M3 8l3 3 7-7',
    copy:'M6 3h7v8m-10-5h7v7H3z', back:'M13 8H3l5-5m-5 5 5 5',
    download:'M8 2v8m-4-4 4 4 4-4M3 12v2h10v-2', upload:'M8 10V2M4 6l4-4 4 4M3 12v2h10v-2',
    sync:'M3 8a5 5 0 0 1 9-3l1 1m0-3v3h-3M13 9a5 5 0 0 1-9 2l-1-1m0 3v-3h3',
    apikeys:'M7 8a3 3 0 1 1 0-3 3 3 0 0 1 0 3l6 5m-3-3 2-2',
    notify:'M3 11l1-5a4 4 0 0 1 8 0l1 5Zm4 2h2',
    ddns:'M8 2a6 6 0 1 0 .01 0M2 8h12M8 2Q3 8 8 14Q13 8 8 2',
    security:'M4 7h8v6H4ZM6 7V5a2 2 0 0 1 4 0v2',
    up:'M8 13V3m-4 4 4-4 4 4', down:'M8 3v10m-4-4 4 4 4-4',
    palette:'M8 2a6 6 0 1 0 0 12c1 0 1.7-.7 1.7-1.6 0-.8.6-1.4 1.4-1.4h1A2.6 2.6 0 0 0 14 8 6 6 0 0 0 8 2Z'
  };

  root.ECSSticker = {
    props: { name: String },
    render() {
      const h=root.Vue.h;
      const activeStyle=(this && this.$root && this.$root.uiStyle) || 'classic';
      if(activeStyle!=='classic' && root.ECSThemes && typeof root.ECSThemes.renderSticker==='function'){
        return root.ECSThemes.renderSticker(h,activeStyle,this.name);
      }
      const name=Object.hasOwn(portraits,this.name)?this.name:'star';
      const portrait=h('img',{src:'static/img/umaru/'+portraits[name]+'.webp',alt:'',draggable:false});
      const mark=Object.hasOwn(marks,name) && h('svg',{
        viewBox:'0 0 16 16',class:'sticker-mark',focusable:'false'
      },[h('path',{d:marks[name]})]);
      return h('span',{class:['sticker','umaru-sticker','sticker-'+name],'aria-hidden':'true'},[portrait,mark||null]);
    }
  };
})(window);
