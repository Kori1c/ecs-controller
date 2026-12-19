(function () {
  'use strict';

  const { createApp, ref, reactive, computed, watch, onMounted, onBeforeUnmount, nextTick } = window.Vue;
  const API = window.ECSApi;
  const Charts = window.ECSCharts;
  const BillingDisplay = window.ECSBillingDisplay;
  const LogView = window.ECSLogView;
  const LogMotion = window.ECSLogMotion;

  const REGIONS = [
    { id: 'cn-hongkong', name: '中国香港 (cn-hongkong)' },
    { id: 'ap-southeast-1', name: '新加坡 (ap-southeast-1)' },
    { id: 'ap-northeast-1', name: '日本东京 (ap-northeast-1)' },
    { id: 'ap-northeast-2', name: '韩国首尔 (ap-northeast-2)' },
    { id: 'ap-southeast-3', name: '马来西亚吉隆坡 (ap-southeast-3)' },
    { id: 'ap-southeast-5', name: '印度尼西亚雅加达 (ap-southeast-5)' },
    { id: 'ap-southeast-6', name: '菲律宾马尼拉 (ap-southeast-6)' },
    { id: 'ap-southeast-7', name: '泰国曼谷 (ap-southeast-7)' },
    { id: 'us-west-1', name: '美国硅谷 (us-west-1)' },
    { id: 'us-east-1', name: '美国弗吉尼亚 (us-east-1)' },
    { id: 'eu-central-1', name: '德国法兰克福 (eu-central-1)' },
    { id: 'eu-west-1', name: '英国伦敦 (eu-west-1)' },
    { id: 'cn-shenzhen', name: '华南1 深圳 (cn-shenzhen)' },
    { id: 'cn-guangzhou', name: '华南3 广州 (cn-guangzhou)' },
    { id: 'cn-shanghai', name: '华东2 上海 (cn-shanghai)' },
    { id: 'cn-hangzhou', name: '华东1 杭州 (cn-hangzhou)' },
    { id: 'cn-beijing', name: '华北2 北京 (cn-beijing)' },
    { id: 'cn-qingdao', name: '华北1 青岛 (cn-qingdao)' },
    { id: 'cn-chengdu', name: '西南1 成都 (cn-chengdu)' }
  ];

  const OS_OPTIONS = [
    { key: 'debian_12', label: 'Debian 12 (推荐)' },
    { key: 'ubuntu_24', label: 'Ubuntu 24.04 LTS' },
    { key: 'ubuntu_22', label: 'Ubuntu 22.04 LTS' },
    { key: 'alibaba_cloud_linux_3', label: 'Alibaba Cloud Linux 3' },
    { key: 'centos_stream_9', label: 'CentOS Stream 9' },
    { key: 'windows_2022', label: 'Windows Server 2022' }
  ];

  const INSTANCE_TYPES = [
    { value: 'ecs.e-c1m1.large', label: 'ecs.e-c1m1.large (2C 2G 经济型)' },
    { value: 'ecs.e-c1m2.large', label: 'ecs.e-c1m2.large (2C 4G 经济型)' },
    { value: 'ecs.e-c2m1.large', label: 'ecs.e-c2m1.large (2C 1G 经济型)' },
    { value: 'ecs.e-c4m1.large', label: 'ecs.e-c4m1.large (2C 0.5G 经济型)' },
    { value: 'ecs.t6-c1m1.large', label: 'ecs.t6-c1m1.large (2C 2G 突发)' },
    { value: 'ecs.u1-c1m1.large', label: 'ecs.u1-c1m1.large (2C 2G 通用算力)' },
    { value: 'ecs.u1-c1m2.large', label: 'ecs.u1-c1m2.large (2C 4G 通用算力)' },
    { value: 'ecs.c7.large', label: 'ecs.c7.large (2C 4G 计算型)' }
  ];

  const WEEKDAYS = [
    { value: '1', label: '周一' },
    { value: '2', label: '周二' },
    { value: '3', label: '周三' },
    { value: '4', label: '周四' },
    { value: '5', label: '周五' },
    { value: '6', label: '周六' },
    { value: '0', label: '周日' }
  ];

  const WEBHOOK_PRESETS = [
    { value: 'custom', label: '自定义 Webhook', placeholder: 'https://example.com/hook' },
    { value: 'bark', label: 'Bark (iOS 推送)', placeholder: 'https://api.day.app/你的Key' },
    { value: 'wecom', label: '企业微信机器人', placeholder: 'https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=...' },
    { value: 'dingtalk', label: '钉钉机器人', placeholder: 'https://oapi.dingtalk.com/robot/send?access_token=...' },
    { value: 'feishu', label: '飞书机器人', placeholder: 'https://open.feishu.cn/open-apis/bot/v2/hook/...' },
    { value: 'serverchan', label: 'Server酱 (SCT)', placeholder: 'https://sctapi.ftqq.com/SCTxxx.send' }
  ];

  const b64uToBuf = (val) => {
    const pad = '='.repeat((4 - (val.length % 4)) % 4);
    const base64 = (val + pad).replace(/-/g, '+').replace(/_/g, '/');
    const raw = atob(base64);
    const out = new Uint8Array(raw.length);
    for (let i = 0; i < raw.length; i++) out[i] = raw.charCodeAt(i);
    return out.buffer;
  };

  const bufToB64u = (buf) => {
    const bytes = new Uint8Array(buf);
    let bin = '';
    for (let i = 0; i < bytes.byteLength; i++) bin += String.fromCharCode(bytes[i]);
    return btoa(bin).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
  };

  const defaultConfig = () => ({
    admin_password: '********',
    admin_password_set: true,
    password_login_enabled: true,
    passkey_count: 0,
    traffic_threshold: 95, traffic_warnings: '',
    RemoteBackup:{enabled:false,provider:'webdav',url:'',user:'',password:'',secret:'',region:'',time:'03:00'},
    shutdown_mode: 'KeepCharging',
    force_stop: false,
    threshold_action: 'stop_and_notify',
    keep_alive: false,
    monthly_auto_start: false,
    api_interval: 600,
    reconcile_offset: 0,
    public_url: '',
    enable_billing: false,
    AppBrand: { name: 'ECS 控制台', logo_url: '' },
    Ddns: { alidns:{id:'',secret:''},dnspod:{id:'',secret:''},huawei:{id:'',secret:''},enabled: false, provider: 'cloudflare', domain: '', cloudflare: { zone_id: '', token: '', proxied: false } },
    Notification: {
      email_enabled: true, email: '', host: '', port: 465, username: '', password: '', secure: 'ssl',
      daily_enabled: false, daily_time: '00:00',
      telegram: {
        enabled: false, token: '', chat_id: '', proxy_type: 'none', proxy_url: '',
        proxy_ip: '', proxy_port: '', proxy_user: '', proxy_pass: '',
        allowed_user_ids: '', confirm_ttl: 60
      },
      webhook: { enabled: false, preset: 'custom', url: '', method: 'POST', request_type: 'JSON', headers: '', body: '' },
      bark: { enabled: false, url: 'https://api.day.app', device_key: '', group: 'ECS控制台', sound: '', basic_user: '', basic_pass: '' }
    },
    Accounts: []
  });

  const app = createApp({
    setup() {
      const themeMode = ref(localStorage.getItem('ecs_theme') || 'system');
      const stylePreset = ref(localStorage.getItem('ecs_style') === 'classic' ? 'classic' : 'default');
      const systemDark = ref(window.matchMedia?.('(prefers-color-scheme: dark)')?.matches || false);
      const isDark = computed(() => themeMode.value === 'dark' || (themeMode.value === 'system' && systemDark.value));

      const applyTheme = () => {
        document.documentElement.setAttribute('data-theme', isDark.value ? 'dark' : 'light');
        document.documentElement.setAttribute('data-style', stylePreset.value);
      };
      const setTheme = (mode) => {
        themeMode.value = mode;
        localStorage.setItem('ecs_theme', mode);
        applyTheme();
        nextTick(() => renderDashboardCharts());
      };
      const setStyle = (mode) => {
        stylePreset.value = mode === 'classic' ? 'classic' : 'default';
        localStorage.setItem('ecs_style', stylePreset.value);
        applyTheme();
        nextTick(() => {
          renderDashboardCharts();
          renderDrawerChart();
          renderHistoryModalChart();
        });
      };
      const cycleTheme = () => {
        const order = ['system', 'light', 'dark'];
        setTheme(order[(order.indexOf(themeMode.value) + 1) % order.length]);
      };

      // Auth & Init state
      const booting = ref(true);
      const initialized = ref(true);
      const loggedIn = ref(false);
      const passwordLoginEnabled = ref(true);
      const passkeyEnabled = ref(false);
      const passkeySupported = ref(typeof window.PublicKeyCredential !== 'undefined');
      const brand = reactive({ name: 'ECS 控制台', logo_url: '' });
      const loginPassword = ref('');
      const loginBusy = ref(false);
      const loginError = ref('');
      const setupForm = reactive({ setup_token: '', admin_password: '', confirm_password: '', traffic_threshold: 95 });

      // Navigation & UI chrome
      const activeTab = ref('dashboard');
      const privacy = ref(sessionStorage.getItem('ecs_share_mask') === 'on');
      const showBrand = computed(()=>privacy.value?'ECS 控制台':brand.name);
      const togglePrivacy = () => {
        privacy.value=!privacy.value;
        getSelection()?.removeAllRanges();
        sessionStorage.setItem('ecs_share_mask',privacy.value?'on':'off');
        toasts.value=[];
        if(privacy.value){
          instanceSearch.value='';
          logController.state.search='';
          menuAccount.value=-1;
          closePalette();
          sim.result=null;
        }
      };
      const privateText=text=>window.ECSDashboard.privateLabel(text,config.value.Accounts);
      const protectedName=i=>privacy.value && (!i.instanceName ||
        i.instanceName===i.instanceId || i.instanceName===i.publicIp || i.instanceName===i.privateIp || privateText(i.instanceName));
      // Only explicit disclosure releases the mask. Navigation never changes it.
      const protectClick=e=>{
        if(!privacy.value)return;
        const el=e.target.closest('button,input,select,textarea');
        if(!el||el.closest('.mask-switch,.identity,.primary,.mobile-dock,.settings-pill,.theme-control,.safe-export,[data-share-safe]'))return;
        if(el.matches('.ip')||el.closest('.ip')){
          e.preventDefault();e.stopPropagation();return;
        }
        if(!window.confirm('此操作需要退出打码，会显示账号和 IP。继续吗？')){
          e.preventDefault(); e.stopPropagation();return;
        }
        togglePrivacy();
      };
      const safeLog=window.ECSDashboard.safeLog;
      const settingsSubTab = ref('protection');
      const mobileMenuOpen = ref(false);
      const menuAccount=ref(-1);
      const toasts = ref([]);
      let toastSeq = 1;

      const notifyToast = (message, type = 'info', duration = 4200) => {
        if(privacy.value && loggedIn.value)return;
        const id = toastSeq++;
        if(toasts.value.length>=2)toasts.value.shift();
        toasts.value.push({ id, message, type });
        if (duration > 0) {
          setTimeout(() => dismissToast(id), duration);
        }
      };
      const dismissToast = (id) => {
        toasts.value = toasts.value.filter((t) => t.id !== id);
      };

      // Confirm dialog
      const confirmDialog = reactive({
        open: false, title: '', message: '', confirmText: '确认', danger: false,
        inputLabel: '', inputExpected: '', inputValue: '', extraCheckboxLabel: '', extraCheckbox: false,
        resolver: null
      });
      const askConfirm = (opts) => new Promise((resolve) => {
        Object.assign(confirmDialog, {
          open: true,
          title: opts.title || '请确认操作',
          message: opts.message || '',
          confirmText: opts.confirmText || '确认',
          danger: !!opts.danger,
          inputLabel: opts.inputLabel || '',
          inputExpected: opts.inputExpected || '',
          inputValue: '',
          extraCheckboxLabel: opts.extraCheckboxLabel || '',
          extraCheckbox: false,
          resolver: resolve
        });
      });
      const resolveConfirm = (ok) => {
        if (ok && confirmDialog.inputExpected && confirmDialog.inputValue.trim() !== confirmDialog.inputExpected) {
          notifyToast(`请输入 ${confirmDialog.inputExpected} 以确认`, 'warning');
          return;
        }
        const cb = confirmDialog.resolver;
        const extra = confirmDialog.extraCheckbox;
        confirmDialog.open = false;
        confirmDialog.resolver = null;
        cb?.(ok ? { ok: true, extra } : { ok: false, extra: false });
      };

      // Core Data
      const config = ref(defaultConfig());
      watch(showBrand,title=>{document.title=title},{immediate:true,flush:'sync'});
      const configBaseline = ref(API.buildSettingsSnapshot(config.value));
      const settingsDirty = computed(() => API.buildSettingsSnapshot(config.value) !== configBaseline.value);
      const instances = ref([]);
      const systemLastRun = ref('');
      const syncInterval = ref(600);
      const syncingAll = ref(false);
      const versionInfo = reactive({ version: 'dev', commit: 'dev', build_date: '' });
      const updateInfo = reactive({ configured: false, update_available: false, source_update_available: false, image_available: false, current_version: '', latest: null, message: '' });
      const updateState = reactive({ status: 'idle', phase: '', progress: 0, message: '', target_commit: '' });
      const checkingUpdate = ref(false);
      const startingUpdate = ref(false);
      const updateCheckedAt = ref('');
      let updatePollTimer = null;
      let updateAutoCheckTimer = null;
      let silentUpdateChecking = false;

      // Charts state
      const overviewCharts = reactive({ history_24h: [], history_30d: [], account_bars: [] });
      const dashboardChartRange = ref('24h');
      const trendChartEl = ref(null);
      const motion=ref(localStorage.getItem('ecs_motion')!=='off' && localStorage.getItem('ecs_fx_level')!=='off');
      watch(motion,v=>{localStorage.setItem('ecs_motion',v?'on':'off');if(v)localStorage.removeItem('ecs_fx_level')});
      const {nav, issue, logos, logo, bandwidth} = window.ECSDashboard;
      const previousLogo = localStorage.getItem('ecs_logo_style');
      const logoChoice = ref(logos.some(l=>l.id===previousLogo) ? previousLogo : 'umaru');
      const reducedMedia=window.matchMedia('(prefers-reduced-motion: reduce)');
      const reduce=ref(reducedMedia.matches);
      const reducedChanged=e=>{reduce.value=e.matches};
      const allowMotion=computed(()=>motion.value&&!reduce.value);
      // This browser's optional, user-provided GIF never goes to the server.
      const localGif=ref(localStorage.getItem('ecs_local_logo_gif')||'');
      const gifSelected=ref(localStorage.getItem('ecs_logo_source')==='gif' && !!localGif.value);
      const displayedLogo=computed(()=>{
        if(gifSelected.value)return allowMotion.value?localGif.value:logo(logoChoice.value);
        if(!privacy.value && brand.logo_url)return brand.logo_url;
        if(stylePreset.value==='classic')return 'static/mark.svg';
        return logo(logoChoice.value);
      });
      const useGif=value=>{
        gifSelected.value=value;
        localStorage.setItem('ecs_logo_source',value?'gif':'static');
      };
      const selectPortrait=id=>{logoChoice.value=id;useGif(false)};
      const importLogoGif=async event=>{
        const file=event.target.files?.[0];
        event.target.value='';
        if(!file)return;
        try{
          if(file.size>2*1024*1024)throw new Error('GIF 文件不能超过 2 MB');
          const header=new Uint8Array(await file.slice(0,10).arrayBuffer());
          const width=header[6]+256*header[7],height=header[8]+256*header[9];
          if(!/^GIF8[79]a$/.test(String.fromCharCode(...header.slice(0,6))) || !width || !height || width>2048 || height>2048){
            throw new Error('请选择有效的 GIF，尺寸不超过 2048 × 2048');
          }
          const src=await new Promise((resolve,reject)=>{
            const reader=new FileReader();
            reader.onload=()=>resolve(reader.result);
            reader.onerror=()=>reject(new Error('读取 GIF 失败'));
            reader.readAsDataURL(new Blob([file],{type:'image/gif'}));
          });
          const image=new Image();image.src=src;
          await image.decode();
          localStorage.setItem('ecs_local_logo_gif',src);
          localGif.value=src;useGif(true);
          notifyToast(allowMotion.value?'本机 GIF 已启用':'GIF 已保存，减少动效时显示静态头像','success');
        }catch(error){notifyToast(error.name==='QuotaExceededError'?'浏览器空间不足，请使用较小的 GIF':error.message,'error')}
      };
      const removeLogoGif=()=>{
        useGif(false);localGif.value='';
        localStorage.removeItem('ecs_local_logo_gif');
      };
      watch(logoChoice,id=>localStorage.setItem('ecs_logo_style',id));
      watch([logoChoice, stylePreset],([id, preset])=>{
        const link = document.querySelector('link[rel="icon"]');
        if (link) link.href = preset === 'classic' ? 'static/mark.svg' : logo(id);
      },{immediate:true});
      const shortcutKey = /Mac/.test(navigator.platform) ? '⌘ K' : 'Ctrl K';
      const themeText = computed(()=>({dark:'深色',light:'浅色',system:'跟随系统'})[themeMode.value]);
      const pageTitle=computed(()=>({dashboard:'流量总览',accounts:'账号与费用',rotation:'自动化',logs:'运行日志',settings:'设置',instances:'实例管理',about:'在线更新'})[activeTab.value]);
      const readError=ref(''), backupStatus=ref(''), activity=ref([]);
      const poolKey=ref(''), savedThreshold=ref(95), savedAction=ref('stop_and_notify');
      const pools=computed(()=>overviewCharts.account_bars);
      const poolIndex=computed({
        get:()=>pools.value.findIndex(p=>p.groupKey===poolKey.value),
        set:index=>{poolKey.value=pools.value[index]?.groupKey||''}
      });
      const byMember=computed(()=>window.ECSDashboard.poolIndexByMember(pools.value,instances.value));
      const rowPool=i=>byMember.value.get(i.groupKey);
      const selectedPool=computed(()=>pools.value.find(p=>p.groupKey===poolKey.value));
      const visiblePools=computed(()=>selectedPool.value?[selectedPool.value]:pools.value);
      const multiPool=computed(()=>visiblePools.value.length>1);
      const summary=computed(()=>window.ECSDashboard.summary(visiblePools.value));
      const protectionText=(list)=>window.ECSDashboard.protectionLabel(list,savedThreshold.value,savedAction.value,config.value.dry_run);
      const protectionLabel=computed(()=>protectionText(visiblePools.value));
      const poolProtection=p=>p?protectionText([p]):'';
      const gb=v=>v==null||!Number.isFinite(Number(v))?'—':formatGB(v);
      const meterState=p=>p>=savedThreshold.value?'danger':p>=Math.min(85,savedThreshold.value*0.9)?'warn':'';
      const poolWarning=p=>{
        const label='流量池 '+(pools.value.indexOf(p)+1);
        const msg=!p.available?'暂无可用数据':p.mixed?'分组额度不同，按最低额度估算':
          p.percent>=savedThreshold.value?'已达保护阈值':window.ECSDashboard.forecast(p,new Date());
        return msg?label+' · '+msg:'';
      };
      const poolWarnings=computed(()=>(selectedPool.value?[selectedPool.value]:pools.value).map(poolWarning).filter(Boolean));
      const alertList=computed(()=>scopeInstances.value.filter(issue));
      const regionName=r=>REGIONS.find(a=>a.id===r)?.name.split(' (')[0]||
        (privacy.value&&!/^[a-z]{2}-[a-z]+(?:-[a-z]+)?(?:-\d)?$/.test(r)?'其他地域':r);
      const trendPoints=computed(()=>{
        const k=dashboardChartRange.value;
        const data=k==='24h'?overviewCharts.history_24h:overviewCharts.history_30d;
        return k==='7d'?data.slice(-7):data;
      });
      const sparkline=computed(()=>window.ECSDashboard.sparkline(trendPoints.value));
      const lastSample=computed(()=>{
        const stamps=scopeInstances.value.map(i=>Number(i.sample?.lastGood??i.updatedAt)||0);
        const ts=stamps.length?Math.min(...stamps):0;
        return ts?new Date(ts*1000).toLocaleString('zh-CN',{timeZone:'Asia/Shanghai',month:'2-digit',day:'2-digit',hour:'2-digit',minute:'2-digit',hour12:false}):'';
      });
      const tasks=reactive({open:false,items:[]});
      const showTasks=async()=>{
        try{tasks.items=(await API.getJSON('recent_tasks')).data;tasks.open=true}
        catch(e){notifyToast(e.message,'error')}
      };
      const resumeTask=t=>{
        tasks.open=false;
        Object.assign(createModal,{taskId:t.taskId,task:t,consumed:false,showPassword:false,open:true,step:3});
        pollCreateTask();
      };
      const revealTask=async()=>{
        const id=createModal.taskId;
        createModal.busy=true;
        try {
          const r=await API.getJSON('get_ecs_create_task',{taskId:id});
          if(createModal.taskId===id){createModal.task=r.data;createModal.consumed=true;createModal.showPassword=true}
        } catch(e){notifyToast(e.message,'error')}
        finally{createModal.busy=false}
      };
      const sim=reactive({groupKey:'',used:'',result:null,busy:false});
      const simulate=async()=>{
        sim.busy=true;
        try {sim.result=(await API.postJSON('simulate_traffic',{groupKey:sim.groupKey,used:sim.used})).data}
        catch(e){notifyToast(e.message,'error')}finally{sim.busy=false}
      };
      const uploadBackup=async()=>{
        const res=await askConfirm({title:'上传加密备份',message:'向已保存的远端目录上传包含账号和配置的加密备份。请确认地址与备份密码。',confirmText:'立即上传'});
        if(!res.ok)return;
        backupState.busy=true;
        try{await API.postJSON('upload_backup');notifyToast('加密备份已上传','success');await fetchConfig(true)}
        catch(e){notifyToast(e.message,'error')}finally{backupState.busy=false}
      };
      const toggleDay=(slot,d)=>{
        const days=slot.days.split(',').filter(Boolean);
        slot.days=(days.includes(d)?days.filter(v=>v!==d):days.concat(d)).join(',');
      };
      const recommended=computed(()=>window.ECSDashboard.regions(accountModal.form.regionId));
      const recommendQuota=()=>{if(accountModal.editIndex<0&&!accountModal.customQuota)accountModal.form.maxTraffic=recommended.value};
      const discover=async()=>{
        accountModal.discovering=true;
        try{
          const {data}=await API.postJSON('discover_regions',{...accountModal.form});
          accountModal.regions=data;notifyToast('已获取 '+data.length+' 个地域，点击地域输入框选择','success')
        }catch(e){notifyToast(e.message,'error')}finally{accountModal.discovering=false}
      };
      const openInstanceLogs=i=>{
        closeInstanceDrawer();logController.state.level='all';logController.selectTab('action');
        logController.state.search=i.instanceId;activeTab.value='logs';
      };

      // Slide-Over Instance Detail Drawer
      const drawerOpen = ref(false);
      const drawerInstId = ref(null);
      const drawerInst = computed(() => instances.value.find((i) => i.id === drawerInstId.value) || null);
      const drawerChartRange = ref('24h');
      const drawerChartEl = ref(null);
      const drawerHistoryLoading = ref(false);
      const drawerHistory = reactive({ history_24h: [], history_30d: [] });

      const renderDrawerChart = () => {
        if (!drawerOpen.value || !drawerChartEl.value) return;
        const pts = drawerChartRange.value === '30d' ? drawerHistory.history_30d : drawerHistory.history_24h;
        Charts.renderTrafficTrend(drawerChartEl.value, pts, drawerChartRange.value, isDark.value);
      };

      let drawerSeq=0;
      const openInstanceDrawer = async (inst) => {
        const seq=++drawerSeq;
        activity.value=[];
        API.getJSON('get_logs',{q:inst.instanceId,tab:'action',limit:8}).then(r=>{
          if(seq===drawerSeq)activity.value=r.data||[];
        }).catch(e=>{if(seq===drawerSeq)notifyToast(e.message,'warning')});
        drawerInstId.value = inst.id;
        drawerChartRange.value = '24h';
        drawerOpen.value = true;
        drawerHistoryLoading.value = true;
        drawerHistory.history_24h = [];
        drawerHistory.history_30d = [];
        try {
          const res = await API.getJSON('get_history', { id: inst.id });
          if(seq!==drawerSeq)return;
          drawerHistory.history_24h = res.data?.history_24h || [];
          drawerHistory.history_30d = res.data?.history_30d || [];
        } catch (e) {if(seq===drawerSeq)notifyToast(e.message,'error')} finally {
          if(seq!==drawerSeq)return;
          drawerHistoryLoading.value = false;
          nextTick(() => renderDrawerChart());
        }
      };
      const closeInstanceDrawer = () => {
        drawerSeq++; drawerOpen.value = false;
        Charts.dispose(drawerChartEl.value);
      };

      // Command Palette (Cmd/Ctrl + K)
      const paletteOpen = ref(false);
      const paletteQuery = ref('');
      const paletteInputEl = ref(null);
      const openPalette = () => {
        if(privacy.value)return;
        paletteQuery.value = '';
        paletteOpen.value = true;
        nextTick(() => paletteInputEl.value?.focus());
      };
      const closePalette = () => { paletteOpen.value = false; };
      const paletteMatchedInstances = computed(() => {
        const q = paletteQuery.value.trim().toLowerCase();
        const list = instances.value || [];
        if (!q) return list.slice(0, 6);
        return list.filter((i) =>
          [i.instanceName, i.instanceId, i.publicIp, i.regionId, i.remark].join(' ').toLowerCase().includes(q)
        ).slice(0, 8);
      });
      const paletteActions = computed(() => {
        const q = paletteQuery.value.trim().toLowerCase();
        const all = [
          { id: 'tab-dashboard', label: '前往 流量总览', hint: '页面', run: () => { activeTab.value = 'dashboard'; } },
          { id: 'tab-instances', label: '前往 实例管理', hint: '页面', run: () => { activeTab.value = 'instances'; } },
          { id: 'tab-rotation', label: '前往 编排与抢占重建', hint: '页面', run: () => { activeTab.value = 'rotation'; } },
          { id: 'tab-accounts', label: '前往 账号与费用中心', hint: '页面', run: () => { activeTab.value = 'accounts'; } },
          { id: 'tab-settings', label: '前往 系统设置', hint: '页面', run: () => { activeTab.value = 'settings'; } },
          { id: 'tab-logs', label: '前往 运行日志', hint: '页面', run: () => { activeTab.value = 'logs'; } },
          { id: 'tab-about', label: '前往 在线更新', hint: '页面', run: () => { activeTab.value = 'about'; } },
          { id: 'act-sync', label: '立即同步全部云端实例', hint: '操作', run: () => syncAllInstances() },
          { id: 'act-create', label: '创建新的阿里云 ECS 实例', hint: '向导', run: () => openCreateModal() },
          { id: 'act-theme', label: '切换主题', hint: '外观', run: () => cycleTheme() },
          { id: 'act-style', label: '切换界面风格（经典青蓝 / 暖杏小埋）', hint: '外观', run: () => setStyle(stylePreset.value === 'classic' ? 'default' : 'classic') },
        ];
        if (!q) return all;
        return all.filter((a) => a.label.toLowerCase().includes(q) || a.hint.toLowerCase().includes(q));
      });
      const runPaletteAction = (item) => {
        closePalette();
        item.run();
      };

      // Instance filtering, busy map & overflow action popover
      const instanceSearch = ref('');
      const instanceFilter = ref('all');
      const instanceOwnerFilter = ref('all');
      const instanceViewMode = ref(localStorage.getItem('ecs_inst_view') || 'table');
      const setInstanceViewMode = (mode) => {
        instanceViewMode.value = mode === 'cards' ? 'cards' : 'table';
        localStorage.setItem('ecs_inst_view', instanceViewMode.value);
      };
      const draggingInstId = ref(null);
      const busyIds = reactive({});
      const openMenuId = ref(null);
      const toggleActionMenu = (id) => {
        openMenuId.value = openMenuId.value === id ? null : id;
      };
      const closeActionMenu = () => { openMenuId.value = null; };

      // Extra data sets
      const rotationGroups = ref([]);
      const rotationSubView = ref('all');
      const keepaliveRules = ref([]);
      const dnsRecords = ref([]);
      const spotTemplates = ref([]);
      const apiKeys = ref([]);
      const sessions = ref([]);
      const nowTick = ref(Math.floor(Date.now() / 1000));

      // Logs integration (reuses ECSLogView + ECSLogMotion)
      const logTab = ref('action');
      const logItems = ref([]);
      const logAuto = ref(true);
      const logController = LogView.create({
        Vue: window.Vue,
        tab: logTab,
        items: logItems,
        auto: logAuto,
        fetch: (...args) => API.request(...args),
        confirm: async (msg, opts) => {
          const res = await askConfirm({ title: opts?.title || '请确认', message: msg, confirmText: opts?.confirmLabel || '确认', danger: true });
          return res.ok;
        },
        notify: (msg, type) => notifyToast(msg, type || 'info'),
        copy: (text) => copyText(text, '日志已复制（已脱敏）'),
        onUnauthorized: () => handleLogoutLocal()
      });

      // --- Computed KPIs & Filtered Lists ---
      const scopeInstances=computed(()=>instances.value.filter(i=>activeTab.value!=='dashboard'||!selectedPool.value||selectedPool.value.members.includes(i.groupKey)));
      const runningCount = computed(() => scopeInstances.value.filter((i) => i.status === 'Running').length);
      const stoppedCount = computed(() => instances.value.filter((i) => i.status === 'Stopped').length);
      const spotCount = computed(() => instances.value.filter((i) => i.spotStrategy && i.spotStrategy !== 'NoSpot').length);
      const onlineProbeCount = computed(() => instances.value.filter((i) => i.probe?.online).length);
      const configuredProbeCount = computed(() => instances.value.filter((i) => i.probe).length);
      const softBreakerCount = computed(() => instances.value.filter((i) => i.softBreakerState).length);

      const accountTotal=computed(()=>window.ECSDashboard.monthlySpend(config.value.Accounts,instances.value));
      const billingSummary = computed(() => ({
        enabled:!!JSON.parse(configBaseline.value).enable_billing,
        ...(activeTab.value==='dashboard'&&selectedPool.value ? window.ECSDashboard.monthlySpend(config.value.Accounts,instances.value,selectedPool.value.members) : accountTotal.value)
      }));
      const costLabel=window.ECSDashboard.costLabel;
      const filteredInstances = computed(() => {
        const q = instanceSearch.value.trim().toLowerCase();
        return instances.value.filter((inst) => {
          if (instanceFilter.value === 'running' && inst.status !== 'Running') return false;
          if (instanceFilter.value === 'stopped' && inst.status !== 'Stopped') return false;
          if (instanceFilter.value === 'spot' && (!inst.spotStrategy || inst.spotStrategy === 'NoSpot')) return false;
          if (instanceFilter.value === 'alert' && !issue(inst)) return false;
          if (instanceOwnerFilter.value !== 'all') {
            const kind = inst.owner?.kind || 'free';
            if (instanceOwnerFilter.value === 'failover' && !['failover', 'runtime'].includes(kind)) return false;
            if (instanceOwnerFilter.value !== 'failover' && kind !== instanceOwnerFilter.value) return false;
          }
          if (!q) return true;
          const hay = [inst.instanceName, inst.instanceId, inst.publicIp, inst.privateIp, inst.regionId, inst.remark, inst.instanceType, ...(inst.boundDomains || [])].join(' ').toLowerCase();
          return hay.includes(q);
        });
      });

      const visibleInstances=computed(()=>activeTab.value==='dashboard'?scopeInstances.value:filteredInstances.value);
      // --- Formatting Helpers ---
      const formatGB = (v) => `${(Number(v) || 0).toFixed(2)} GB`;
      const formatPct = (v) => `${Math.min(999, Number(v) || 0).toFixed(1)}%`;
      const formatRate = (bps) => {
        const n = Number(bps) || 0;
        if (n <= 0) return '0 bps';
        if (n >= 1e9) return `${(n / 1e9).toFixed(2)} Gbps`;
        if (n >= 1e6) return `${(n / 1e6).toFixed(2)} Mbps`;
        if (n >= 1e3) return `${(n / 1e3).toFixed(1)} Kbps`;
        return `${Math.round(n)} bps`;
      };
      const formatTime = (ts) => {
        if (!ts) return '--';
        const d = typeof ts === 'number' ? new Date(ts > 1e12 ? ts : ts * 1000) : new Date(ts);
        if (Number.isNaN(d.getTime())) return String(ts);
        return d.toLocaleString('zh-CN', { hour12: false });
      };
      const formatCurrencyValue = (value, currency = 'CNY') => API.formatCurrencyValue(value, currency);
      const formatBillingAmount = (value, currency = 'CNY') => BillingDisplay?.amount ? BillingDisplay.amount(value, currency) : formatCurrencyValue(value, currency);
      const statusText = (s) => ({ Running: '运行中', Stopped: '已停止', Starting: '启动中', Stopping: '停止中', Releasing: '释放中', Pending: '创建中' }[s] || (privacy.value ? '未知' : s) || '未知');
      const statusBadgeClass = (s) => ({ Running: 'tag-live', Stopped: 'tag-muted', Starting: 'tag-signal', Stopping: 'tag-warn', Releasing: 'tag-cutoff' }[s] || 'tag-muted');
      const softBreakerLabel = (state) => ({ eip_unbound: 'EIP 已解绑', sg_blocked: '安全组已断网' }[state] || state);
      const thresholdActionLabel = (a) => ({
        stop_and_notify: '自动停机',
        unbind_eip_and_notify: '解绑 EIP 软熔断',
        block_sg_and_notify: '安全组断网软熔断',
        notify_only: '仅告警'
      }[a] || (privacy.value ? '保护策略' : a));
      const rotationModeLabel = (m) => ({ runtime:'时长均衡',shift: '联合换班', balance: '流量均衡', failover: '主备切换' }[m] || m);
      const ownerBadgeText = (inst) => {
        const own = inst?.owner;
        if (!own || !own.kind || own.kind === 'free') return '闲散手动';
        const base = own.label || ({ keepalive: '单机保活', shift: '联合换班', balance: '流量均衡', failover: '主备切换', runtime: '时长均衡' }[own.kind] || '闲散手动');
        return own.duty && own.kind !== 'keepalive' ? `${base} · 当班` : base;
      };
      const ownerBadgeClass = (inst) => {
        const kind = inst?.owner?.kind || 'free';
        return ['owner-chip', 'owner-' + kind, inst?.owner?.duty ? 'duty' : ''].filter(Boolean).join(' ');
      };
      const formatCountdown = (targetUnix) => {
        const target = Number(targetUnix) || 0;
        if (!target) return '';
        const diff = target - nowTick.value;
        if (diff <= 0) return '即将执行';
        const d = Math.floor(diff / 86400);
        const h = Math.floor((diff % 86400) / 3600);
        const m = Math.max(1, Math.ceil((diff % 3600) / 60));
        if (d > 0) return `${d}天${h}小时`;
        if (h > 0) return `${h}小时${m % 60}分`;
        return `${m}分钟`;
      };

      const copyText = async (text, label = '已复制到剪贴板') => {
        if (!text) return;
        try {
          await navigator.clipboard.writeText(String(text));
          notifyToast(label, 'success', 2200);
        } catch (_) {
          const ta = document.createElement('textarea');
          ta.value = String(text);
          document.body.appendChild(ta);
          ta.select();
          document.execCommand('copy');
          ta.remove();
          notifyToast(label, 'success', 2200);
        }
      };

      // --- Data Fetching ---
      const fetchConfig = async (preserveDirtySettings = false) => {
        const data = await API.getJSON('get_config');
        if(!loggedIn.value)return;
        backupStatus.value=data.backup_status||'';
        delete data.backup_status;
        savedThreshold.value=Number(data.traffic_threshold)||95;
        savedAction.value=data.threshold_action||'stop_and_notify';
        const merged = { ...defaultConfig(), ...data };
        merged.AppBrand = { ...defaultConfig().AppBrand, ...(data.AppBrand || {}) };
        merged.Ddns = { ...defaultConfig().Ddns, ...(data.Ddns || {}), cloudflare: { ...defaultConfig().Ddns.cloudflare, ...(data.Ddns?.cloudflare || {}) } };
        merged.Notification = {
          ...defaultConfig().Notification,
          ...(data.Notification || {}),
          telegram: { ...defaultConfig().Notification.telegram, ...(data.Notification?.telegram || {}) },
          webhook: { ...defaultConfig().Notification.webhook, ...(data.Notification?.webhook || {}) },
          bark: { ...defaultConfig().Notification.bark, ...(data.Notification?.bark || {}) }
        };
        merged.Accounts = Array.isArray(data.Accounts) ? data.Accounts : [];

        if (preserveDirtySettings && settingsDirty.value) {
          config.value.dry_run=merged.dry_run;
          configBaseline.value=JSON.stringify({...JSON.parse(configBaseline.value),dry_run:merged.dry_run});
          config.value.Accounts = merged.Accounts;
        } else {
          config.value = merged;
          configBaseline.value = API.buildSettingsSnapshot(config.value);
        }
        brand.name = merged.AppBrand.name || 'ECS 控制台';
        brand.logo_url = merged.AppBrand.logo_url || '';

      };

      const fetchStatusData = async () => {
        const res = await API.getJSON('get_status');
        if(!loggedIn.value)return;
        if(!Array.isArray(res.data))throw new Error('实例数据格式异常');
        instances.value = res.data.map(i=>({...i,stale:!!i.sample&&i.status==='Running'&&(!i.sample.lastGood||Date.now()/1000-i.sample.lastGood>Math.max(180,2*(res.sync_interval||600)))}));
        systemLastRun.value = res.system_last_run || '';
        syncInterval.value = Number(res.sync_interval) || 600;
      };

      const fetchOverviewCharts = async () => {
        try {
          const requested=poolKey.value;
          const res = await API.getJSON('get_overview_charts', {groupKey:requested});
          if(requested!==poolKey.value)return;
          if(!loggedIn.value)return;
          overviewCharts.history_24h = res.history_24h || [];
          overviewCharts.history_30d = res.history_30d || [];
          overviewCharts.account_bars = res.account_bars || [];
          if (requested && !selectedPool.value) poolKey.value='';
          nextTick(() => renderDashboardCharts());
        } catch (e) {throw e}
      };

      const renderDashboardCharts = () => {
        if (activeTab.value !== 'dashboard') return;
        if (trendChartEl.value) {
          Charts.renderTrafficTrend(trendChartEl.value,trendPoints.value,dashboardChartRange.value,isDark.value);
        }
      };

      const fetchRotationGroups = async () => {
        try {
          const res = await API.getJSON('get_rotation_groups');
          rotationGroups.value = (res.data || []).map(g=>({...g,preview:res.plans?.[g.id]}));
        } catch (e) {readError.value='读取失败，请重试。'+e.message;throw e}
      };

      const fetchKeepalives = async () => {
        try {
          const res = await API.getJSON('get_keepalives');
          keepaliveRules.value = res.data || [];
        } catch (e) { readError.value = '读取失败，请重试。' + e.message; throw e; }
      };

      const fetchDNSRecords = async () => {
        try {
          const res = await API.getJSON('get_dns_records');
          dnsRecords.value = res.data || [];
        } catch (e) { readError.value = '读取失败，请重试。' + e.message; throw e; }
      };

      const fetchSpotTemplates = async () => {
        try {
          const res = await API.getJSON('get_spot_templates');
          spotTemplates.value = res.data || [];
        } catch (e) {readError.value='读取失败，请重试。'+e.message;throw e}
      };

      const fetchAPIKeys = async () => {
        try {
          const res = await API.getJSON('get_api_keys');
          apiKeys.value = res.data || [];
        } catch (e) {readError.value='读取失败，请重试。'+e.message;throw e}
      };

      const fetchSessions = async () => {
        try {
          const res = await API.getJSON('get_sessions');
          sessions.value = res.data || [];
        } catch (e) {readError.value='读取失败，请重试。'+e.message;throw e}
      };

      const fetchVersionInfo = async () => {
        try {
          const res = await API.getJSON('version_info');
          versionInfo.version = res.version || 'dev';
          versionInfo.commit = res.commit || 'dev';
          versionInfo.build_date = res.build_date || '';
        } catch (e) {readError.value='读取失败，请重试。'+e.message;throw e}
      };

      const stopUpdatePoll = () => {
        if (updatePollTimer) {
          clearInterval(updatePollTimer);
          updatePollTimer = null;
        }
      };

      const stopUpdateAutoCheck = () => {
        if (updateAutoCheckTimer) {
          clearTimeout(updateAutoCheckTimer);
          updateAutoCheckTimer = null;
        }
      };

      const updateStatusText = computed(() => {
        if (['queued', 'running'].includes(updateState.status)) {
          return updateState.message || '正在执行在线更新…';
        }
        if (updateInfo.update_available) {
          return updateInfo.message || '检测到可用新版本镜像，可一键平滑更新。';
        }
        if (updateInfo.source_update_available && !updateInfo.image_available) {
          return updateInfo.message || '检测到源码更新，Docker 镜像正在构建中，稍后将自动刷新…';
        }
        if (updateInfo.message) return updateInfo.message;
        if (updateState.status === 'error' && updateState.message) return updateState.message;
        if (updateState.status === 'success' && updateState.message) return updateState.message;
        return '当前已是最新版本。';
      });

      const scheduleUpdateAutoCheck = () => {
        stopUpdateAutoCheck();
        if (!loggedIn.value || document.hidden) return;
        let delay = 600000;
        if (activeTab.value === 'about') {
          delay = (updateInfo.source_update_available && !updateInfo.image_available) ? 15000 : 60000;
        }
        updateAutoCheckTimer = setTimeout(() => {
          updateAutoCheckTimer = null;
          if (!loggedIn.value || document.hidden) return;
          if (['queued', 'running'].includes(updateState.status)) {
            scheduleUpdateAutoCheck();
            return;
          }
          void checkForUpdates({ silent: true });
        }, delay);
      };

      const fetchUpdateStatus = async () => {
        try {
          const data = await API.getJSON('get_update_status');
          Object.assign(updateState, { status: 'idle', phase: '', progress: 0, message: '', ...data });
          if (['queued', 'running'].includes(updateState.status)) {
            if (!updatePollTimer) updatePollTimer = setInterval(fetchUpdateStatus, 2500);
          } else {
            const wasActive = !!updatePollTimer;
            stopUpdatePoll();
            if (wasActive && updateState.status === 'success') {
              notifyToast('在线更新完成，正在刷新页面…', 'success');
              setTimeout(() => window.location.reload(), 1200);
            } else if (wasActive && updateState.status === 'error') {
              notifyToast(updateState.message || '在线更新失败，请查看日志', 'error');
            }
          }
        } catch (_) {
          // Updater may restart controller briefly during upgrade; keep polling if active.
        }
      };

      const checkForUpdates = async (options) => {
        const silent = options?.silent === true;
        if (checkingUpdate.value || silentUpdateChecking) return;
        if (silent) silentUpdateChecking = true;
        else checkingUpdate.value = true;
        try {
          const data = await API.getJSON('check_update');
          Object.assign(updateInfo, { latest: null, message: '', source_update_available: false, image_available: false, ...data });
          updateCheckedAt.value = new Date().toLocaleTimeString('zh-CN', { hour12: false });
          await fetchUpdateStatus();
          if (!silent) {
            if (data.configured === false) {
              notifyToast(data.message || '当前部署未启用在线更新服务，请使用 install.sh 或 docker compose 升级', 'info');
            } else if (data.source_update_available && !data.image_available) {
              notifyToast(data.message || '新版本预构建镜像仍在发布中，请稍后重试', 'info');
            } else if (!data.update_available) {
              notifyToast('当前已是最新版本', 'success');
            } else {
              notifyToast(`发现新版本 ${data.latest?.version || ''}`, 'info');
            }
          }
        } catch (e) {
          if (!silent) {
            notifyToast(e.message || '检查更新失败', 'error');
          }
        } finally {
          if (silent) silentUpdateChecking = false;
          else checkingUpdate.value = false;
          scheduleUpdateAutoCheck();
        }
      };

      const startOnlineUpdate = async () => {
        const targetCommit = updateInfo.latest?.commit;
        if (!targetCommit) {
          notifyToast('请先检查更新', 'warning');
          return;
        }
        const { ok } = await askConfirm({
          title: '确认立即在线更新？',
          message: `当前版本：${updateInfo.current_version || versionInfo.version} → 最新版本：${updateInfo.latest?.version || targetCommit.slice(0, 8)}。将拉取官方预构建镜像并平滑重启容器（保留数据卷）。`,
          confirmText: '立即更新'
        });
        if (!ok) return;
        startingUpdate.value = true;
        try {
          await API.postJSON('start_update', { target_commit: targetCommit });
          Object.assign(updateState, { status: 'queued', phase: 'queued', progress: 5, message: '已提交更新任务，正在拉取新镜像…', target_commit: targetCommit });
          if (!updatePollTimer) updatePollTimer = setInterval(fetchUpdateStatus, 2500);
          notifyToast('在线更新已启动，请稍候', 'info');
        } catch (e) {
          notifyToast(e.message || '提交在线更新失败', 'error');
        } finally {
          startingUpdate.value = false;
        }
      };

      let pollTimer=null, refreshing=false, lastConfigRead=0;
      const reloadView=async(force=true)=>{
        if(!loggedIn.value||refreshing)return;
        refreshing=true;
        try{
          const actions=[fetchStatusData()];
          if(force || activeTab.value==='accounts'||Date.now()-lastConfigRead>120000){
            actions.push(fetchConfig(true).then(()=>{lastConfigRead=Date.now()}));
          }
          if(['dashboard','instances','accounts'].includes(activeTab.value))actions.push(fetchOverviewCharts());
          if(activeTab.value==='rotation')actions.push(fetchRotationGroups(),fetchSpotTemplates(),fetchKeepalives(),fetchDNSRecords());
          if(activeTab.value==='settings'&&settingsSubTab.value==='ddns')actions.push(fetchDNSRecords(),fetchRotationGroups());
          if(activeTab.value==='settings'&&settingsSubTab.value==='security')actions.push(fetchSessions());
          if(activeTab.value==='settings'&&settingsSubTab.value==='apikeys')actions.push(fetchAPIKeys());
          const results=await Promise.allSettled(actions);
          const fail=results.find(r=>r.status==='rejected');
          readError.value=fail?'更新失败，当前数据可能过期。'+fail.reason.message:'';
        }finally{refreshing=false}
      };
      const loadAllAuthenticatedData=async()=>{
        await reloadView();
        if(!loggedIn.value)return;
        await Promise.allSettled([fetchVersionInfo(),fetchSpotTemplates()]);
        void checkForUpdates({ silent: true });
        stopPolling();
        pollTimer=setInterval(()=>{if(!document.hidden)reloadView(false)},30000);
      };
      const stopPolling=()=>{clearInterval(pollTimer);pollTimer=null};

      // --- Auth Actions ---
      const handleLogoutLocal = () => {
        loggedIn.value = false;
        newKeyForm.createdRawKey='';tasks.open=false;tasks.items=[];
        backupState.exportPassword='';backupState.restorePassword='';backupState.restoreFile=null;
        sim.result=null;poolKey.value='';activity.value=[];readError.value='';
        Object.assign(overviewCharts,{history_24h:[],history_30d:[],account_bars:[]});
        activeTab.value='dashboard';settingsSubTab.value='protection';
        stopPolling();
        stopUpdatePoll();
        stopUpdateAutoCheck();
        logController.stop();
        API.clearCsrfToken();
        instances.value = [];
        config.value = defaultConfig();
        configBaseline.value = API.buildSettingsSnapshot(config.value);
        rotationGroups.value = [];
        keepaliveRules.value = [];
        dnsRecords.value = [];
        spotTemplates.value = [];
        apiKeys.value = [];
        sessions.value = [];
        closeAllModals();
      };

      const submitSetup = async () => {
        loginError.value = '';
        if (!setupForm.setup_token.trim()) { loginError.value = '请输入初始化 Token'; return; }
        if (setupForm.admin_password.length < 6 || setupForm.admin_password.length > 72) {
          loginError.value = '管理员密码长度需要 6 到 72 字符'; return;
        }
        if (setupForm.admin_password !== setupForm.confirm_password) {
          loginError.value = '两次输入的密码不一致'; return;
        }
        loginBusy.value = true;
        try {
          const res = await API.request('index.php?action=setup', {
            method: 'POST',
            skipAuthHook: true,
            headers: { 'X-Setup-Token': setupForm.setup_token.trim() },
            body: JSON.stringify({
              admin_password: setupForm.admin_password,
              traffic_threshold: Number(setupForm.traffic_threshold) || 95
            })
          });
          const data = await res.json().catch(() => ({}));
          if (!res.ok || !data.success) throw new Error(data.error || data.message || '初始化失败');
          initialized.value = true;
          loggedIn.value = true;
          setupForm.setup_token = '';
          setupForm.admin_password = '';
          setupForm.confirm_password = '';
          notifyToast('初始化完成，欢迎使用 ECS 控制台', 'success');
          await loadAllAuthenticatedData();
        } catch (err) {
          loginError.value = err.message;
        } finally {
          loginBusy.value = false;
        }
      };

      const submitPasswordLogin = async () => {
        loginError.value = '';
        if (!loginPassword.value) { loginError.value = '请输入管理员密码'; return; }
        loginBusy.value = true;
        try {
          const data = await API.postJSON('login', { password: loginPassword.value }, { skipAuthHook: true });
          if (!data.success) throw new Error(data.message || '密码错误');
          loginPassword.value = '';
          loggedIn.value = true;
          notifyToast('登录成功', 'success', 2000);
          await loadAllAuthenticatedData();
        } catch (err) {
          loginError.value = err.message;
        } finally {
          loginBusy.value = false;
        }
      };

      const loginWithPasskey = async () => {
        loginError.value = '';
        loginBusy.value = true;
        try {
          const options = await API.postJSON('passkey_login_start', {}, { skipAuthHook: true });
          const pk = options.publicKey || options;
          pk.challenge = b64uToBuf(pk.challenge);
          if (Array.isArray(pk.allowCredentials)) {
            pk.allowCredentials = pk.allowCredentials.map((c) => ({ ...c, id: b64uToBuf(c.id) }));
          }
          const cred = await navigator.credentials.get({ publicKey: pk });
          const payload = {
            id: cred.id,
            rawId: bufToB64u(cred.rawId),
            type: cred.type,
            response: {
              authenticatorData: bufToB64u(cred.response.authenticatorData),
              clientDataJSON: bufToB64u(cred.response.clientDataJSON),
              signature: bufToB64u(cred.response.signature),
              userHandle: cred.response.userHandle ? bufToB64u(cred.response.userHandle) : null
            }
          };
          const res = await API.postJSON('passkey_login_finish', payload, { skipAuthHook: true });
          if (!res.success) throw new Error(res.message || 'Passkey 验证失败');
          loggedIn.value = true;
          notifyToast('Passkey 登录成功', 'success', 2000);
          await loadAllAuthenticatedData();
        } catch (err) {
          loginError.value = err?.name === 'NotAllowedError' ? '已取消 Passkey 验证' : (err.message || 'Passkey 登录失败');
        } finally {
          loginBusy.value = false;
        }
      };

      const registerPasskey = async () => {
        try {
          const options = await API.postJSON('passkey_register_start', {});
          const pk = options.publicKey || options;
          pk.challenge = b64uToBuf(pk.challenge);
          pk.user.id = b64uToBuf(pk.user.id);
          if (Array.isArray(pk.excludeCredentials)) {
            pk.excludeCredentials = pk.excludeCredentials.map((c) => ({ ...c, id: b64uToBuf(c.id) }));
          }
          const cred = await navigator.credentials.create({ publicKey: pk });
          const payload = {
            id: cred.id,
            rawId: bufToB64u(cred.rawId),
            type: cred.type,
            response: {
              attestationObject: bufToB64u(cred.response.attestationObject),
              clientDataJSON: bufToB64u(cred.response.clientDataJSON)
            }
          };
          const res = await API.postJSON('passkey_register_finish', payload);
          config.value.passkey_count = res.count || (config.value.passkey_count + 1);
          passkeyEnabled.value = config.value.passkey_count > 0;
          notifyToast('Passkey 注册成功', 'success');
        } catch (err) {
          notifyToast(err?.name === 'NotAllowedError' ? '已取消注册' : err.message, 'error');
        }
      };

      const doLogout = async () => {
        try { await API.postJSON('logout', {}); } catch (_) {}
        handleLogoutLocal();
        notifyToast('已安全退出登录', 'info', 2500);
      };

      // --- Instance Actions ---
      const syncAllInstances = async () => {
        syncingAll.value = true;
        try {
          const res = await API.postJSON('sync_instances', {});
          if (Array.isArray(res.data)) instances.value = res.data.map(i=>({...i,stale:!!i.sample&&i.status==='Running'&&(!i.sample.lastGood||Date.now()/1000-i.sample.lastGood>Math.max(180,2*(res.sync_interval||600)))}));
          await Promise.all([fetchConfig(true),fetchOverviewCharts()]);
          notifyToast('实例已同步', 'success');
        } catch (err) {
          notifyToast(err.message, 'error');
        } finally {
          syncingAll.value = false;
        }
      };

      const refreshInstance = async (inst) => {
        busyIds[inst.id] = true;
        try {
          const res = await API.postJSON('refresh_account', { id: inst.id });
          await fetchStatusData();
          if(res.traffic_status==='error')notifyToast(res.traffic_message||'流量更新失败','warning');
          else if (res.billing_error) notifyToast(res.billing_error, 'warning');
          else notifyToast(`已刷新 ${inst.instanceName || inst.instanceId}`, 'success', 2200);
        } catch (err) {
          notifyToast(err.message, 'error');
        } finally {
          busyIds[inst.id] = false;
        }
      };

      const controlInstance = async (inst, action) => {
        let forceStop = false;
        if (action === 'stop') {
          const res = await askConfirm({
            title: '确认停止实例',
            message: `确定停止实例 ${inst.instanceName || inst.instanceId} (${inst.regionId})？当前全局停机模式为「${config.value.shutdown_mode === 'StopCharging' ? '省钱停机' : '普通停机'}」。`,
            confirmText: '确认停机',
            danger: true,
            extraCheckboxLabel: '强制停机（ForceStop，相当于直接断电，防止系统挂起卡住）'
          });
          if (!res.ok) return;
          forceStop = res.extra;
        }
        busyIds[inst.id] = true;
        try {
          await API.postJSON('control_instance', { accountId: inst.id, action, forceStop });
          notifyToast(action === 'start' ? '已提交开机指令' : '已提交停机指令', 'success');
          await fetchStatusData();
        } catch (err) {
          notifyToast(err.message, 'error');
        } finally {
          busyIds[inst.id] = false;
        }
      };

      const rebootInstance = async (inst) => {
        const res = await askConfirm({
          title: '重启实例',
          message: `确定重启实例 ${inst.instanceName || inst.instanceId}？`,
          confirmText: '确认重启',
          extraCheckboxLabel: '强制重启（ForceStop）'
        });
        if (!res.ok) return;
        busyIds[inst.id] = true;
        try {
          await API.postJSON('reboot_instance', { accountId: inst.id, forceStop: res.extra });
          notifyToast('重启指令已提交', 'success');
          await fetchStatusData();
        } catch (err) {
          notifyToast(err.message, 'error');
        } finally {
          busyIds[inst.id] = false;
        }
      };

      const runMonitorNow = async () => {
        syncingAll.value = true;
        try {
          const res = await API.postJSON('run_monitor_now', {});
          notifyToast(res.message || '已触发立即巡检', 'success');
          setTimeout(() => { if (loggedIn.value) reloadView(false); }, 1500);
        } catch (err) {
          notifyToast(err.message, 'error');
        } finally {
          syncingAll.value = false;
        }
      };

      const updatePreferredStopMode = async (inst, mode) => {
        try {
          await API.postJSON('set_preferred_stop_mode', { accountId: inst.id, preferredStopMode: mode });
          inst.preferredStopMode = mode;
          notifyToast('实例停机偏好已更新', 'success', 2000);
        } catch (err) {
          notifyToast(err.message, 'error');
        }
      };

      const canDragInstances = computed(() =>
        !privacy.value && !instanceSearch.value && instanceFilter.value === 'all' && instanceOwnerFilter.value === 'all' && instances.value.length > 1
      );
      const onInstanceDragStart = (inst) => { draggingInstId.value = inst.id; };
      const onInstanceDrop = async (targetInst) => {
        const fromId = draggingInstId.value;
        draggingInstId.value = null;
        if (!fromId || !targetInst || fromId === targetInst.id) return;
        const list = instances.value.slice();
        const fromIdx = list.findIndex((x) => x.id === fromId);
        const toIdx = list.findIndex((x) => x.id === targetInst.id);
        if (fromIdx < 0 || toIdx < 0) return;
        const [moved] = list.splice(fromIdx, 1);
        list.splice(toIdx, 0, moved);
        instances.value = list;
        try {
          await API.postJSON('reorder_instances', { ids: list.map((x) => x.id) });
          notifyToast('实例排序已保存', 'success', 1800);
        } catch (err) {
          notifyToast(err.message, 'error');
          await fetchStatusData();
        }
      };

      // --- 4-Step One-Click EIP Replacement Wizard ---
      const eipModal = reactive({
        open: false, step: 1, loading: false, busy: false,
        inst: null, preview: null, keepOld: true, confirmedConfig: false, task: null
      });
      let eipPollTimer = null;
      const stopEipPoll = () => { clearTimeout(eipPollTimer); eipPollTimer = null; };
      const isTerminalEipState = (st) => ['old_kept', 'completed', 'rolled_back', 'failed'].includes(st);
      const eipStateLabel = (st) => ({
        preparing: '环境校验中', allocating: '申请新 EIP 中', switching: '解绑切换与带宽包入组中',
        sync_dns: '同步域名解析中', cleanup_old: '释放旧 EIP 中', releasing_old: '释放保留旧 EIP 中',
        rolling_back: '回退至旧 EIP 中', old_kept: '新 IP 已生效 · 旧 IP 已保留',
        completed: '更换完成', rolled_back: '已回退至原 IP', failed: '执行中止（请核对日志）'
      }[st] || st);

      const pollEipTask = (accountId) => {
        stopEipPoll();
        const tick = async () => {
          if (!loggedIn.value) return;
          try {
            const res = await API.getJSON('get_eip_replace', { accountId });
            if (res.data) {
              if (eipModal.open && eipModal.inst?.id === accountId) eipModal.task = res.data;
              if (isTerminalEipState(res.data.state)) {
                await fetchStatusData();
                if (activeTab.value === 'rotation' || settingsSubTab.value === 'ddns') await fetchDNSRecords().catch(() => {});
                return;
              }
            }
          } catch (_) {}
          if (eipModal.open && eipModal.inst?.id === accountId) {
            eipPollTimer = setTimeout(tick, 1800);
          }
        };
        eipPollTimer = setTimeout(tick, 1200);
      };

      const closeEipModal = () => {
        stopEipPoll();
        eipModal.open = false;
      };

      const replaceInstanceIP = async (inst) => {
        stopEipPoll();
        eipModal.inst = inst;
        eipModal.preview = null;
        eipModal.keepOld = true;
        eipModal.confirmedConfig = false;
        eipModal.task = inst.eipTask || null;
        eipModal.open = true;
        if (inst.eipTask && !['completed', 'rolled_back', 'failed'].includes(inst.eipTask.state)) {
          eipModal.step = 4;
          if (!isTerminalEipState(inst.eipTask.state)) pollEipTask(inst.id);
          return;
        }
        eipModal.step = 1;
        eipModal.loading = true;
        try {
          const res = await API.getJSON('preview_eip_replace', { accountId: inst.id });
          eipModal.preview = res.data || null;
          if (res.data?.profile?.deletionProtection) eipModal.keepOld = true;
        } catch (err) {
          notifyToast(err.message, 'error');
        } finally {
          eipModal.loading = false;
        }
      };

      const refreshEipPreview = async () => {
        if (!eipModal.inst) return;
        eipModal.loading = true;
        try {
          const res = await API.getJSON('preview_eip_replace', { accountId: eipModal.inst.id });
          eipModal.preview = res.data || null;
          eipModal.confirmedConfig = false;
          notifyToast('已刷新云端 EIP 配置核对单', 'success', 1800);
        } catch (err) {
          notifyToast(err.message, 'error');
        } finally {
          eipModal.loading = false;
        }
      };

      const submitEipReplace = async () => {
        if (!eipModal.preview?.confirmToken) { notifyToast('请先完成配置核对', 'warning'); return; }
        eipModal.busy = true;
        try {
          const res = await API.postJSON('start_eip_replace', {
            accountId: eipModal.inst.id,
            keepOld: !!eipModal.keepOld,
            confirmToken: eipModal.preview.confirmToken
          });
          eipModal.task = res.data;
          eipModal.step = 4;
          pollEipTask(eipModal.inst.id);
        } catch (err) {
          notifyToast(err.message, 'error');
        } finally {
          eipModal.busy = false;
        }
      };

      const rollbackRetainedEip = async (inst) => {
        const oldIp = inst.eipTask?.oldIp || '原 IP';
        const newIp = inst.eipTask?.newIp || inst.publicIp || '新 IP';
        const ok = await askConfirm({
          title: '确认回退至旧公网 IP',
          message: `将把实例 ${inst.instanceName || inst.instanceId} 重新绑定回保留的旧 EIP (${oldIp})，恢复域名解析，并自动移出共享带宽包、释放新申请的 EIP (${newIp})。`,
          confirmText: '确认回退 IP',
          danger: true
        });
        if (!ok.ok) return;
        busyIds[inst.id] = true;
        try {
          const res = await API.postJSON('rollback_eip_replace', { accountId: inst.id });
          eipModal.inst = inst;
          eipModal.task = res.data;
          eipModal.step = 4;
          eipModal.open = true;
          pollEipTask(inst.id);
          notifyToast('已开始回退至旧公网 IP', 'info');
        } catch (err) {
          notifyToast(err.message, 'error');
        } finally {
          busyIds[inst.id] = false;
        }
      };

      const releaseRetainedEip = async (inst) => {
        const oldIp = inst.eipTask?.oldIp || '旧 IP';
        const ok = await askConfirm({
          title: '确认释放保留的旧 EIP',
          message: `确认新 IP 业务正常后，将从云端彻底释放保留的旧 EIP (${oldIp}) 以停止空置占压费。释放后不可再找回该旧 IP。`,
          confirmText: '确认释放旧 IP',
          danger: true
        });
        if (!ok.ok) return;
        busyIds[inst.id] = true;
        try {
          const res = await API.postJSON('release_old_eip', { accountId: inst.id });
          if (eipModal.open && eipModal.inst?.id === inst.id) {
            eipModal.task = res.data;
            pollEipTask(inst.id);
          } else {
            setTimeout(() => fetchStatusData(), 1500);
          }
          notifyToast('已提交释放保留的旧 EIP', 'success');
          await fetchStatusData();
        } catch (err) {
          notifyToast(err.message, 'error');
        } finally {
          busyIds[inst.id] = false;
        }
      };

      // --- Per-Instance Single Keepalive Modal ---
      const keepaliveModal = reactive({
        open: false, busy: false,
        form: {
          accountId: 0, enabled: true,
          allDay: true, startTime: '08:00', endTime: '23:00',
          allMonth: true, startDay: 1, endDay: 31,
          preferredStopMode: ''
        }
      });

      const openKeepaliveModal = (instOrRule = null) => {
        let inst = null;
        let rule = null;
        if (instOrRule && instOrRule.instanceId) {
          inst = instOrRule;
          rule = inst.keepalive || keepaliveRules.value.find((r) => r.accountId === inst.id) || null;
        } else if (instOrRule && instOrRule.accountId) {
          rule = instOrRule;
          inst = instances.value.find((i) => i.id === rule.accountId) || null;
        } else {
          inst = instances.value.find((i) => !i.owner || i.owner.kind === 'free' || i.owner.kind === 'keepalive') || instances.value[0] || null;
          if (inst) rule = inst.keepalive || keepaliveRules.value.find((r) => r.accountId === inst.id) || null;
        }
        const hasClock = !!(rule && (rule.startTime || rule.endTime) && !(rule.startTime === '00:00' && rule.endTime === '24:00'));
        const hasDays = !!(rule && (rule.startDay > 0 || rule.endDay > 0) && !(rule.startDay === 1 && rule.endDay === 31));
        Object.assign(keepaliveModal.form, {
          accountId: inst?.id || rule?.accountId || 0,
          enabled: rule ? !!rule.enabled : true,
          allDay: !hasClock,
          startTime: hasClock ? (rule.startTime || '08:00') : '08:00',
          endTime: hasClock ? (rule.endTime || '23:00') : '23:00',
          allMonth: !hasDays,
          startDay: hasDays ? (rule.startDay || 1) : 1,
          endDay: hasDays ? (rule.endDay || 31) : 31,
          preferredStopMode: inst?.preferredStopMode || ''
        });
        keepaliveModal.open = true;
      };

      const saveKeepaliveModal = async () => {
        if (!keepaliveModal.form.accountId) { notifyToast('请选择目标实例', 'warning'); return; }
        keepaliveModal.busy = true;
        try {
          await API.postJSON('save_keepalive', {
            accountId: Number(keepaliveModal.form.accountId),
            enabled: !!keepaliveModal.form.enabled,
            startTime: keepaliveModal.form.allDay ? '' : keepaliveModal.form.startTime,
            endTime: keepaliveModal.form.allDay ? '' : keepaliveModal.form.endTime,
            startDay: keepaliveModal.form.allMonth ? 0 : Number(keepaliveModal.form.startDay) || 1,
            endDay: keepaliveModal.form.allMonth ? 0 : Number(keepaliveModal.form.endDay) || 31,
            preferredStopMode: keepaliveModal.form.preferredStopMode || ''
          });
          notifyToast('单机保活策略已保存', 'success');
          keepaliveModal.open = false;
          await Promise.all([fetchKeepalives(), fetchStatusData()]);
        } catch (err) {
          notifyToast(err.message, 'error');
        } finally {
          keepaliveModal.busy = false;
        }
      };

      const toggleKeepaliveEnabled = async (rule) => {
        try {
          await API.postJSON('save_keepalive', { ...rule, enabled: !rule.enabled });
          await Promise.all([fetchKeepalives(), fetchStatusData()]);
          notifyToast(!rule.enabled ? '单机保活已启用' : '单机保活已暂停', 'success', 2000);
        } catch (err) {
          notifyToast(err.message, 'error');
        }
      };

      const removeKeepaliveRule = async (accountId) => {
        const res = await askConfirm({ title: '移除单机保活规则', message: '确定移除该实例的独立单机保活与运行窗口规则？', confirmText: '确认移除', danger: true });
        if (!res.ok) return;
        try {
          await API.postJSON('delete_keepalive', { accountId });
          await Promise.all([fetchKeepalives(), fetchStatusData()]);
          notifyToast('单机保活规则已移除', 'success');
        } catch (err) {
          notifyToast(err.message, 'error');
        }
      };

      // --- Explicit Multi-Record DNS Management ---
      const dnsForm = reactive({ id: 0, record: '', targetValue: '', proxied: false, ttl: 120, busy: false, syncingAll: false });
      const draggingDnsId = ref(null);
      const parseDnsTargetValue = (val) => {
        if (!val || !val.includes(':')) return { targetKind: '', targetId: 0 };
        const [kind, idStr] = val.split(':');
        return { targetKind: kind, targetId: Number(idStr) || 0 };
      };
      const formatDnsTargetValue = (rec) => (rec?.targetKind && rec?.targetId ? `${rec.targetKind}:${rec.targetId}` : '');

      const saveDNSRecordForm = async () => {
        if (!dnsForm.record.trim()) { notifyToast('请输入子域名前缀或完整域名', 'warning'); return; }
        dnsForm.busy = true;
        try {
          const { targetKind, targetId } = parseDnsTargetValue(dnsForm.targetValue);
          const res = await API.postJSON('save_dns_record', {
            id: dnsForm.id || 0,
            record: dnsForm.record.trim(),
            targetKind,
            targetId,
            proxied: !!dnsForm.proxied,
            ttl: Number(dnsForm.ttl) || 120
          });
          dnsForm.id = 0;
          dnsForm.record = '';
          dnsForm.targetValue = '';
          if (res.warning) notifyToast(`记录已保存，但立即解析同步提示：${res.warning}`, 'warning');
          else notifyToast('DNS 域名绑定已保存', 'success');
          await Promise.all([fetchDNSRecords(), fetchStatusData(), fetchRotationGroups()]);
        } catch (err) {
          notifyToast(err.message, 'error');
        } finally {
          dnsForm.busy = false;
        }
      };

      const quickBindDNSRecord = async (rec, newTargetVal) => {
        const { targetKind, targetId } = parseDnsTargetValue(newTargetVal);
        busyIds['dns-' + rec.id] = true;
        try {
          const res = await API.postJSON('bind_dns_record', { id: rec.id, targetKind, targetId });
          if (res.warning) notifyToast(`绑定已更新，解析同步提示：${res.warning}`, 'warning');
          else notifyToast(targetKind ? '绑定已更新并触发解析同步' : '已解除绑定', 'success', 2200);
          await Promise.all([fetchDNSRecords(), fetchStatusData(), fetchRotationGroups()]);
        } catch (err) {
          notifyToast(err.message, 'error');
        } finally {
          busyIds['dns-' + rec.id] = false;
        }
      };

      const syncOneDNSRecord = async (rec) => {
        busyIds['dns-' + rec.id] = true;
        try {
          const res = await API.postJSON('sync_dns_record', { id: rec.id });
          notifyToast(res.message || '域名解析已校验同步', 'success', 2200);
          await fetchDNSRecords();
        } catch (err) {
          notifyToast(err.message, 'error');
          await fetchDNSRecords().catch(() => {});
        } finally {
          busyIds['dns-' + rec.id] = false;
        }
      };

      const syncAllDNSRecordsNow = async () => {
        dnsForm.syncingAll = true;
        try {
          const res = await API.postJSON('sync_all_dns_records', {});
          notifyToast(`${res.message || '同步完成'}（${res.synced || 0} 条）`, 'success');
          await fetchDNSRecords();
        } catch (err) {
          notifyToast(err.message, 'error');
          await fetchDNSRecords().catch(() => {});
        } finally {
          dnsForm.syncingAll = false;
        }
      };

      const removeDNSRecord = async (rec) => {
        const ok = await askConfirm({ title: '删除域名记录绑定', message: `确定从面板移除域名记录「${rec.record}」的管理？`, confirmText: '移除', danger: true });
        if (!ok.ok) return;
        try {
          await API.postJSON('delete_dns_record', { id: rec.id });
          await Promise.all([fetchDNSRecords(), fetchStatusData(), fetchRotationGroups()]);
          notifyToast('域名记录已移除', 'success');
        } catch (err) {
          notifyToast(err.message, 'error');
        }
      };

      const onDnsDragStart = (rec) => { draggingDnsId.value = rec.id; };
      const onDnsDrop = async (targetRec) => {
        const fromId = draggingDnsId.value;
        draggingDnsId.value = null;
        if (!fromId || !targetRec || fromId === targetRec.id) return;
        const list = dnsRecords.value.slice();
        const fromIdx = list.findIndex((x) => x.id === fromId);
        const toIdx = list.findIndex((x) => x.id === targetRec.id);
        if (fromIdx < 0 || toIdx < 0) return;
        const [moved] = list.splice(fromIdx, 1);
        list.splice(toIdx, 0, moved);
        dnsRecords.value = list;
        try {
          await API.postJSON('reorder_dns_records', { ids: list.map((x) => x.id) });
        } catch (err) {
          notifyToast(err.message, 'error');
          await fetchDNSRecords();
        }
      };

      const openVnc = async (inst) => {
        busyIds[inst.id] = true;
        try {
          const res = await API.postJSON('get_vnc_url', { accountId: inst.id });
          if (res.url) {
            window.open(res.url, '_blank', 'noopener,noreferrer');
            notifyToast('已在新窗口打开阿里云 Web VNC', 'success', 2500);
          }
        } catch (err) {
          notifyToast(err.message, 'error');
        } finally {
          busyIds[inst.id] = false;
        }
      };

      const recoverSoftBreaker = async (inst) => {
        const res = await askConfirm({
          title: '解除软熔断并恢复网络',
          message: `将恢复实例 ${inst.instanceName || inst.instanceId} 的网络状态（${softBreakerLabel(inst.softBreakerState)}），并解除流量封锁标记。`,
          confirmText: '立即恢复'
        });
        if (!res.ok) return;
        busyIds[inst.id] = true;
        try {
          const out = await API.postJSON('recover_soft_breaker', { accountId: inst.id });
          notifyToast(out.message || '软熔断已解除', 'success');
          await fetchStatusData();
        } catch (err) {
          notifyToast(err.message, 'error');
        } finally {
          busyIds[inst.id] = false;
        }
      };

      const releaseInstance = async (inst) => {
        const res = await askConfirm({
          title: '永久释放实例（不可撤销）',
          message: `此操作将销毁云端 ECS 实例 ${inst.instanceName || inst.instanceId} 及本控制台托管的 EIP 并清理 DDNS。`,
          confirmText: '确认永久释放',
          danger: true,
          inputLabel: `请输入实例 ID (${inst.instanceId}) 确认释放`,
          inputExpected: inst.instanceId
        });
        if (!res.ok) return;
        busyIds[inst.id] = true;
        try {
          await API.postJSON('delete_instance', { accountId: inst.id, forceStop: true });
          notifyToast('实例已进入后台释放队列', 'warning');
          await fetchStatusData();
        } catch (err) {
          notifyToast(err.message, 'error');
        } finally {
          busyIds[inst.id] = false;
        }
      };

      // --- Bandwidth Modal ---
      const bwModal = reactive({ open: false, inst: null, bandwidth: 100, busy: false });
      const openBandwidthModal = (inst) => {
        bwModal.inst = inst;
        bwModal.bandwidth = Number(inst.internetMaxBandwidthOut) || 100;
        bwModal.open = true;
      };
      const saveBandwidth = async () => {
        bwModal.busy = true;
        try {
          await API.postJSON('modify_bandwidth', { accountId: bwModal.inst.id, bandwidth: Number(bwModal.bandwidth) });
          notifyToast(`公网带宽峰值已调整为 ${bwModal.bandwidth} Mbps`, 'success');
          bwModal.open = false;
          await fetchStatusData();
        } catch (err) {
          notifyToast(err.message, 'error');
        } finally {
          bwModal.busy = false;
        }
      };

      // --- Instance History Chart Modal ---
      const historyModal = reactive({ open: false, inst: null, range: '24h', loading: false, data: { history_24h: [], history_30d: [] } });
      const historyChartEl = ref(null);
      const openHistoryModal = async (inst) => {
        historyModal.inst = inst;
        historyModal.range = '24h';
        historyModal.open = true;
        historyModal.loading = true;
        try {
          const res = await API.getJSON('get_history', { id: inst.id });
          historyModal.data = res.data || { history_24h: [], history_30d: [] };
          nextTick(() => renderHistoryModalChart());
        } catch (err) {
          notifyToast(err.message, 'error');
        } finally {
          historyModal.loading = false;
        }
      };
      const renderHistoryModalChart = () => {
        if (!historyModal.open || !historyChartEl.value) return;
        const pts = historyModal.range === '30d' ? historyModal.data.history_30d : historyModal.data.history_24h;
        Charts.renderTrafficTrend(historyChartEl.value, pts, historyModal.range, isDark.value);
      };

      // --- Local Traffic Probe Modal ---
      const probeModal = reactive({
        open: false, inst: null, loading: false, saving: false, probe: null,
        netMode: 'eip', offsetGb: 0, apiGb: 0,
        installCmd: '', headerInstallCmd: '', uninstallCmd: ''
      });
      const openProbeModal = async (inst) => {
        probeModal.inst = inst;
        probeModal.open = true;
        probeModal.loading = true;
        probeModal.probe = null;
        probeModal.netMode = 'eip';
        probeModal.offsetGb = 0;
        probeModal.apiGb = Number(inst.trafficUsed || 0);
        probeModal.installCmd = '';
        probeModal.headerInstallCmd = '';
        probeModal.uninstallCmd = '';
        try {
          const res = await API.getJSON('get_probe', { accountId: inst.id });
          probeModal.probe = res.data || null;
          probeModal.apiGb = Number(res.apiGb ?? inst.trafficUsed ?? 0);
          probeModal.netMode = res.data?.netMode || 'eip';
          probeModal.offsetGb = res.data?.calibrationOffsetBytes ? Number((res.data.calibrationOffsetBytes / (1024 * 1024 * 1024)).toFixed(3)) : Number(probeModal.apiGb.toFixed(3));
          probeModal.installCmd = res.installCmd || '';
          probeModal.headerInstallCmd = res.headerInstallCmd || '';
          probeModal.uninstallCmd = res.uninstallCmd || '';
        } catch (err) {
          notifyToast(err.message, 'error');
        } finally {
          probeModal.loading = false;
        }
      };
      const generateProbeToken = async (rotate = false) => {
        probeModal.loading = true;
        try {
          const res = await API.postJSON('create_probe_token', { accountId: probeModal.inst.id, rotate, netMode: probeModal.netMode });
          probeModal.probe = res.data;
          probeModal.netMode = res.data?.netMode || probeModal.netMode;
          probeModal.installCmd = res.installCmd || '';
          probeModal.headerInstallCmd = res.headerInstallCmd || '';
          probeModal.uninstallCmd = res.uninstallCmd || '';
          notifyToast(rotate ? '探针密钥已重置，请重新运行安装命令' : '探针安装命令已生成', 'success');
          await fetchStatusData();
        } catch (err) {
          notifyToast(err.message, 'error');
        } finally {
          probeModal.loading = false;
        }
      };
      const saveProbeSettings = async () => {
        if (!probeModal.inst) return;
        probeModal.saving = true;
        try {
          const res = await API.postJSON('set_probe_mode', {
            accountId: probeModal.inst.id,
            netMode: probeModal.netMode,
            calibrationOffsetGb: Number(probeModal.offsetGb) || 0
          });
          probeModal.probe = res.data || probeModal.probe;
          notifyToast('探针统计口径与初始校准值已保存', 'success');
          await fetchStatusData();
        } catch (err) {
          notifyToast(err.message, 'error');
        } finally {
          probeModal.saving = false;
        }
      };
      const removeProbe = async () => {
        const res = await askConfirm({ title: '停用并删除探针记录', message: '删除后该实例的旧探针 Token 将立即失效。', confirmText: '删除探针', danger: true });
        if (!res.ok) return;
        probeModal.loading = true;
        try {
          await API.postJSON('delete_probe', { accountId: probeModal.inst.id });
          probeModal.probe = null;
          probeModal.installCmd = '';
          notifyToast('探针记录已删除', 'success');
          await fetchStatusData();
        } catch (err) {
          notifyToast(err.message, 'error');
        } finally {
          probeModal.loading = false;
        }
      };

      // --- Create ECS Wizard Modal (with Spot support + one-time password reveal) ---
      const createModal = reactive({
        open: false, step: 1, busy: false, loadingDisks: false,
        diskOptions: [{ value: 'cloud_essd_entry', label: 'ESSD Entry', min: 20, max: 32768 }],
        previewId: '', previewSummary: null, previewWarnings: [], confirmed: false,
        taskId: '', task: null, showPassword: false,
        form: {
          accountGroupKey: '', regionId: '', zoneId: '', instanceName: '',
          instanceType: 'ecs.e-c1m1.large', osKey: 'debian_12', imageId: '',
          publicIpMode: 'eip', internetMaxBandwidthOut: 100,
          systemDiskCategory: 'cloud_essd_entry', systemDiskSize: 20,
          clientCidrIp: '', loginPassword: '',
          spotStrategy: 'NoSpot', spotPriceLimit: 0, spotDuration: 1, saveSpotTemplate: false
        }
      });
      let createPollTimer = null;

      const openCreateModal = () => {
        const firstAcc = config.value.Accounts?.[0];
        if (!firstAcc) {
          notifyToast('请先在「账号与费用」中添加阿里云账号组', 'warning');
          activeTab.value = 'accounts';
          return;
        }
        createModal.consumed=false;
        createModal.step = 1;
        createModal.previewId = '';
        createModal.previewSummary = null;
        createModal.previewWarnings = [];
        createModal.confirmed = false;
        createModal.taskId = '';
        createModal.task = null;
        createModal.showPassword = false;
        Object.assign(createModal.form, {
          accountGroupKey: firstAcc.groupKey,
          regionId: firstAcc.regionId,
          zoneId: '',
          instanceName: '',
          instanceType: 'ecs.e-c1m1.large',
          osKey: 'debian_12',
          imageId: '',
          publicIpMode: 'eip',
          internetMaxBandwidthOut: 100,
          systemDiskCategory: 'cloud_essd_entry',
          systemDiskSize: 20,
          clientCidrIp: '',
          loginPassword: '',
          spotStrategy: 'NoSpot',
          spotPriceLimit: 0,
          spotDuration: 1,
          saveSpotTemplate: false
        });
        createModal.open = true;
      };

      const onCreateAccountChange = () => {
        const acc = (config.value.Accounts || []).find((a) => a.groupKey === createModal.form.accountGroupKey);
        if (acc) createModal.form.regionId = acc.regionId;
      };

      const fetchCreateDiskOptions = async () => {
        createModal.loadingDisks = true;
        try {
          const res = await API.postJSON('get_ecs_disk_options', {
            accountGroupKey: createModal.form.accountGroupKey,
            regionId: createModal.form.regionId,
            zoneId: createModal.form.zoneId,
            instanceType: createModal.form.instanceType,
            systemDiskCategory: createModal.form.systemDiskCategory,
            spotStrategy: createModal.form.spotStrategy
          });
          const opts = res.data?.options || [];
          if (opts.length) {
            createModal.diskOptions = opts;
            createModal.form.systemDiskCategory = opts[0].value;
            if (createModal.form.systemDiskSize < (opts[0].min || 20)) {
              createModal.form.systemDiskSize = opts[0].min || 20;
            }
          }
          if (res.data?.zoneId && !createModal.form.zoneId) {
            createModal.form.zoneId = res.data.zoneId;
          }
          notifyToast(`已检测到 ${opts.length} 种可用系统盘（可用区 ${res.data?.zoneId || '自动'}）`, 'success', 2600);
        } catch (err) {
          notifyToast(err.message, 'error');
        } finally {
          createModal.loadingDisks = false;
        }
      };

      const previewCreateECS = async () => {
        createModal.busy = true;
        try {
          const res = await API.postJSON('preview_ecs_create', { ...createModal.form });
          createModal.previewId = res.previewId;
          createModal.previewSummary = res.summary;
          createModal.previewWarnings = res.warnings || [];
          createModal.confirmed = false;
          createModal.step = 2;
        } catch (err) {
          notifyToast(err.message, 'error');
        } finally {
          createModal.busy = false;
        }
      };

      const submitCreateECS = async () => {
        if (!createModal.confirmed) { notifyToast('请勾选确认创建清单', 'warning'); return; }
        createModal.busy = true;
        try {
          const res = await API.postJSON('create_ecs', { previewId: createModal.previewId, confirmed: true });
          createModal.taskId = res.taskId;
          createModal.task = { status: 'queued', step: '已加入后台创建队列...' };
          createModal.step = 3;
          pollCreateTask();
        } catch (err) {
          notifyToast(err.message, 'error');
        } finally {
          createModal.busy = false;
        }
      };

      let pollSequence=0;
      const pollCreateTask = () => {
        clearTimeout(createPollTimer);
        const seq=++pollSequence;
        const id=createModal.taskId;
        const tick=async()=>{
          if(!createModal.open||seq!==pollSequence)return;
          try{
            const {data}=await API.getJSON('get_ecs_create_task',{taskId:id,peek:1});
            if(seq!==pollSequence)return;
            createModal.task=data;
            if(data.status==='success'||data.status==='failed'){
              if(data.status==='success')await Promise.allSettled([fetchStatusData(),fetchSpotTemplates()]);
              return;
            }
          }catch(e){if(seq===pollSequence)notifyToast('任务查询失败，可从创建记录重试。'+e.message,'error');return}
          createPollTimer=setTimeout(tick,2500);
        };
        tick();
      };
      const closeCreateModal=()=>{
        pollSequence++;clearTimeout(createPollTimer);
        createModal.task=null;createModal.taskId='';createModal.form.loginPassword='';
        createModal.open=false;
      };

      // --- Spot Auto-Rebuild Template Modal ---
      const spotModal = reactive({
        open: false, busy: false,
        form: {
          id: 0, accountId: 0, groupKey: '', instanceId: '', enabled: true,
          regionId: '', zoneId: '', instanceType: '', imageId: '', osKey: 'debian_12',
          instanceName: '', vpcId: '', vswitchId: '', securityGroupId: '',
          systemDiskCategory: 'cloud_essd_entry', systemDiskSize: 20, internetMaxBandwidthOut: 100,
          publicIpMode: 'eip', eipAllocationId: '', spotStrategy: 'SpotAsPriceGo',
          spotPriceLimit: 0, spotDuration: 1, loginPort: 22, clientCidrIp: '0.0.0.0/0',
          loginPassword: '', cooldownSeconds: 300, maxRebuildsPerDay: 3
        }
      });
      const openSpotModalForInstance = (inst) => {
        const existing = spotTemplates.value.find((t) => t.accountId === inst.id || (t.instanceId && t.instanceId === inst.instanceId));
        if (existing) {
          Object.assign(spotModal.form, { ...existing, loginPassword: '' });
        } else {
          Object.assign(spotModal.form, {
            id: 0, accountId: inst.id, groupKey: inst.groupKey, instanceId: inst.instanceId, enabled: true,
            regionId: inst.regionId, zoneId: inst.zoneId || '', instanceType: inst.instanceType || 'ecs.e-c1m1.large',
            imageId: '', osKey: 'debian_12', instanceName: inst.instanceName || '',
            vpcId: inst.vpcId || '', vswitchId: inst.vswitchId || '', securityGroupId: inst.securityGroupId || '',
            systemDiskCategory: 'cloud_essd_entry', systemDiskSize: 20, internetMaxBandwidthOut: inst.internetMaxBandwidthOut || 100,
            publicIpMode: inst.publicIpMode || 'eip', eipAllocationId: inst.eipAllocationId || '',
            spotStrategy: inst.spotStrategy && inst.spotStrategy !== 'NoSpot' ? inst.spotStrategy : 'SpotAsPriceGo',
            spotPriceLimit: Number(inst.spotPriceLimit) || 0, spotDuration: 1, loginPort: 22, clientCidrIp: '0.0.0.0/0',
            loginPassword: '', cooldownSeconds: 300, maxRebuildsPerDay: 3
          });
        }
        spotModal.open = true;
      };
      const editSpotTemplate = (tpl) => {
        Object.assign(spotModal.form, { ...tpl, loginPassword: '' });
        spotModal.open = true;
      };
      const saveSpotTemplate = async () => {
        spotModal.busy = true;
        try {
          await API.postJSON('save_spot_template', { ...spotModal.form });
          notifyToast('抢占式自动重建模板已保存', 'success');
          spotModal.open = false;
          await fetchSpotTemplates();
        } catch (err) {
          notifyToast(err.message, 'error');
        } finally {
          spotModal.busy = false;
        }
      };
      const deleteSpotTemplate = async (tpl) => {
        const res = await askConfirm({ title: '删除重建模板', message: `确认删除模板 ${tpl.instanceName || tpl.instanceType}？`, confirmText: '删除', danger: true });
        if (!res.ok) return;
        try {
          await API.postJSON('delete_spot_template', { id: tpl.id });
          notifyToast('模板已删除', 'success');
          await fetchSpotTemplates();
        } catch (err) {
          notifyToast(err.message, 'error');
        }
      };
      const triggerSpotRebuild = async (tpl) => {
        const res = await askConfirm({ title: '手动触发抢占式重建', message: `将立即在后台按模板「${tpl.instanceName || tpl.instanceType}」创建新抢占式实例并尝试复用原 EIP 与 DDNS。`, confirmText: '立即重建' });
        if (!res.ok) return;
        try {
          const out = await API.postJSON('trigger_spot_rebuild', { id: tpl.id });
          notifyToast(out.message || '已加入后台重建队列', 'success');
        } catch (err) {
          notifyToast(err.message, 'error');
        }
      };

      // --- Rotation Group Modal ---
      const rotationModal = reactive({
        open: false, busy: false,
        form: {
          id: 0, name: '', mode: 'shift', enabled: false, shiftHours: 6, balanceDiffGb: 10,
          shiftScheduleType: 'timetable', // 'timetable' | 'month' | 'hours'
          windowAllDay: true, windowStart: '08:00', windowEnd: '24:00',
          evalIntervalHours: 1, failoverEnabled: true,
          plan:{port:0,warm:0,grace:0,cooldown:0,simulate:false,hours:[]},
          fallbackIp:'', domainRecord: '', dnsMode: 'single_active', dnsProxied: false,
          memberIds: [], memberConfigs: []
        }
      });
      const draggingRotMemberIdx = ref(-1);

      const syncRotationMemberConfigs = () => {
        const byId = new Map(rotationModal.form.memberConfigs.map((c) => [c.accountId, c]));
        rotationModal.form.memberConfigs = rotationModal.form.memberIds.map((accId, idx) => {
          const existing = byId.get(accId);
          if (existing) return existing;
          return {
            accountId: accId,
            slotName: `班次 ${idx + 1}`,
            startTime: '',
            endTime: '',
            startDay: 0,
            endDay: 0,
            offAction: 'keep',
            disabled: false
          };
        });
      };

      const equalSplitShiftHours = () => {
        syncRotationMemberConfigs();
        const active = rotationModal.form.memberConfigs.filter((c) => !c.disabled);
        if (!active.length) return;
        const totalMin = 1440;
        const step = Math.floor(totalMin / active.length);
        const fmt = (m) => `${String(Math.floor(m / 60)).padStart(2, '0')}:${String(m % 60).padStart(2, '0')}`;
        active.forEach((c, i) => {
          const s = i * step;
          const e = i === active.length - 1 ? 1440 : (i + 1) * step;
          c.startTime = fmt(s);
          c.endTime = e === 1440 ? '24:00' : fmt(e);
        });
      };

      const equalSplitShiftDays = () => {
        syncRotationMemberConfigs();
        const active = rotationModal.form.memberConfigs.filter((c) => !c.disabled);
        if (!active.length) return;
        const total = 31;
        const base = Math.floor(total / active.length);
        let cur = 1;
        active.forEach((c, i) => {
          c.startDay = cur;
          c.endDay = i === active.length - 1 ? 31 : Math.min(31, cur + base - 1);
          cur = c.endDay + 1;
        });
      };

      const parseMin = (t, allow24 = false) => {
        if (!t) return -1;
        if (allow24 && t === '24:00') return 1440;
        const [h, m] = String(t).split(':').map(Number);
        if (!Number.isInteger(h) || !Number.isInteger(m) || h < 0 || h > 23 || m < 0 || m > 59) return -1;
        return h * 60 + m;
      };

      const shiftSchedulePreview = computed(() => {
        if (rotationModal.form.mode !== 'shift') return null;
        const active = rotationModal.form.memberConfigs.filter((c) => !c.disabled);
        if (!active.length) return { error: '请至少保留一名启用成员', gaps: [] };
        if (rotationModal.form.shiftScheduleType === 'month') {
          const owner = Array(32).fill(0);
          for (const c of active) {
            const sd = Number(c.startDay) || 0, ed = Number(c.endDay) || 0;
            if (sd < 1 || sd > 31 || ed < 1 || ed > 31 || sd > ed) {
              return { error: '每月值班日期需在 1–31 日之间且起始日不大于结束日', gaps: [] };
            }
            for (let d = sd; d <= ed; d++) {
              if (owner[d]) return { error: `第 ${d} 日存在值班重叠，请调整日期区间`, gaps: [] };
              owner[d] = c.accountId;
            }
          }
          const gaps = [];
          let gs = 0;
          for (let d = 1; d <= 31; d++) {
            if (!owner[d] && !gs) gs = d;
            if ((owner[d] || d === 31) && gs) {
              const ge = owner[d] ? d - 1 : 31;
              gaps.push(gs === ge ? `${gs}日` : `${gs}–${ge}日`);
              gs = 0;
            }
          }
          return { error: '', gaps, unit: '日' };
        }
        if (rotationModal.form.shiftScheduleType === 'timetable') {
          const owner = Array(1440).fill(0);
          for (const c of active) {
            const sm = parseMin(c.startTime, false);
            const em = parseMin(c.endTime, true);
            if (sm < 0 || em < 0 || (sm === em && !(sm === 0 && em === 1440))) {
              return { error: '请为每位成员填写有效排班时间（如 00:00 至 12:00，结束支持 24:00）', gaps: [] };
            }
            const fill = (a, b) => {
              for (let k = a; k < b; k++) {
                if (owner[k]) return `时段 ${String(Math.floor(k / 60)).padStart(2, '0')}:${String(k % 60).padStart(2, '0')} 存在成员重叠`;
                owner[k] = c.accountId;
              }
              return '';
            };
            const err = sm < em ? fill(sm, em) : (fill(sm, 1440) || fill(0, em));
            if (err) return { error: err, gaps: [] };
          }
          const fmt = (m) => `${String(Math.floor(m / 60)).padStart(2, '0')}:${String(m % 60).padStart(2, '0')}`;
          const gaps = [];
          let gs = -1;
          for (let m = 0; m < 1440; m++) {
            if (!owner[m] && gs < 0) gs = m;
            if ((owner[m] || m === 1439) && gs >= 0) {
              const ge = owner[m] ? m : 1440;
              gaps.push(`${fmt(gs)}–${ge === 1440 ? '24:00' : fmt(ge)}`);
              gs = -1;
            }
          }
          return { error: '', gaps, unit: '时段' };
        }
        return null;
      });

      const rotationTimelineSegments = (rg) => {
        if (rg.mode !== 'shift' || !Array.isArray(rg.members) || !rg.members.length) return [];
        const cycle = rg.cycle || rg.plan?.cycle || 'day';
        if (cycle === 'month') {
          const owner = Array(32).fill(0);
          for (const m of rg.members) {
            if (m.disabled || !m.startDay || !m.endDay) continue;
            for (let d = m.startDay; d <= Math.min(31, m.endDay); d++) owner[d] = m.accountId;
          }
          const segs = [];
          let cur = owner[1], len = 1;
          for (let d = 2; d <= 31; d++) {
            if (owner[d] === cur) len++;
            else { segs.push({ owner: cur, pct: (len / 31) * 100 }); cur = owner[d]; len = 1; }
          }
          segs.push({ owner: cur, pct: (len / 31) * 100 });
          return segs;
        }
        const hasClock = rg.members.some((m) => !m.disabled && (m.startTime || m.endTime));
        if (!hasClock) return [];
        const owner = Array(1440).fill(0);
        for (const m of rg.members) {
          if (m.disabled) continue;
          const sm = parseMin(m.startTime, false), em = parseMin(m.endTime, true);
          if (sm < 0 || em < 0) continue;
          if (sm < em) { for (let k = sm; k < em; k++) owner[k] = m.accountId; }
          else { for (let k = sm; k < 1440; k++) owner[k] = m.accountId; for (let k = 0; k < em; k++) owner[k] = m.accountId; }
        }
        const segs = [];
        let cur = owner[0], len = 1;
        for (let k = 1; k < 1440; k++) {
          if (owner[k] === cur) len++;
          else { segs.push({ owner: cur, pct: (len / 1440) * 100 }); cur = owner[k]; len = 1; }
        }
        segs.push({ owner: cur, pct: (len / 1440) * 100 });
        return segs;
      };

      const openRotationModal = (rg = null, presetMode = '') => {
        if (rg) {
          const cycle = rg.cycle || rg.plan?.cycle || 'day';
          const hasClock = (rg.members || []).some((m) => m.startTime || m.endTime);
          const schedType = cycle === 'month' ? 'month' : (hasClock ? 'timetable' : 'hours');
          const ws = rg.windowStart || rg.plan?.windowStart || '';
          const we = rg.windowEnd || rg.plan?.windowEnd || '';
          Object.assign(rotationModal.form, {
            id: rg.id, name: rg.name, mode: rg.mode || 'shift', enabled: !!rg.enabled,
            shiftHours: rg.shiftHours || 6, balanceDiffGb: rg.balanceDiffGb || 10,
            shiftScheduleType: schedType,
            windowAllDay: !ws && !we,
            windowStart: ws || '08:00',
            windowEnd: we || '24:00',
            evalIntervalHours: rg.evalIntervalHours ?? rg.plan?.evalIntervalHours ?? 1,
            failoverEnabled: rg.plan?.failoverEnabled !== false,
            fallbackIp: rg.fallbackIp || '', domainRecord: rg.domainRecord || '', dnsMode: rg.dnsMode || 'single_active',
            dnsProxied: !!rg.dnsProxied,
            memberIds: (rg.members || []).map((m) => m.accountId),
            memberConfigs: (rg.members || []).map((m, idx) => ({
              accountId: m.accountId,
              slotName: m.slotName || `班次 ${idx + 1}`,
              startTime: m.startTime || '',
              endTime: m.endTime || '',
              startDay: m.startDay || 1,
              endDay: m.endDay || 31,
              offAction: m.offAction || 'keep',
              disabled: !!m.disabled
            }))
          });
        } else {
          Object.assign(rotationModal.form, {
            id: 0, name: '', mode: presetMode || 'shift', enabled: true, shiftHours: 12, balanceDiffGb: 5,
            shiftScheduleType: 'timetable',
            windowAllDay: true, windowStart: '08:00', windowEnd: '24:00',
            evalIntervalHours: 1, failoverEnabled: true,
            plan:{port:0,warm:0,grace:0,cooldown:0,simulate:false,hours:[]},
            fallbackIp:'', domainRecord: '', dnsMode: 'single_active', dnsProxied: false,
            memberIds: [], memberConfigs: []
          });
        }
        rotationModal.form.plan={port:0,warm:0,grace:0,cooldown:0,simulate:false,...rg?.plan,hours:rg?.plan?.hours?.slice()||[]};
        rotationModal.open = true;
      };
      const toggleRotationMember = (accId) => {
        const idx = rotationModal.form.memberIds.indexOf(accId);
        if(idx>=0)rotationModal.form.plan.hours=rotationModal.form.plan.hours.map(v=>v===accId?0:v);
        if (idx >= 0) rotationModal.form.memberIds.splice(idx, 1);
        else rotationModal.form.memberIds.push(accId);
        syncRotationMemberConfigs();
        if (rotationModal.form.mode === 'shift' && !rotationModal.form.id) {
          if (rotationModal.form.shiftScheduleType === 'timetable') equalSplitShiftHours();
          if (rotationModal.form.shiftScheduleType === 'month') equalSplitShiftDays();
        }
      };
      const moveRotationMember = (idx, delta) => {
        const next = idx + delta;
        if (next < 0 || next >= rotationModal.form.memberIds.length) return;
        const arr = rotationModal.form.memberIds;
        [arr[idx], arr[next]] = [arr[next], arr[idx]];
        const cfgs = rotationModal.form.memberConfigs;
        if (cfgs[idx] && cfgs[next]) [cfgs[idx], cfgs[next]] = [cfgs[next], cfgs[idx]];
      };
      const onRotMemberDrop = (toIdx) => {
        const fromIdx = draggingRotMemberIdx.value;
        draggingRotMemberIdx.value = -1;
        if (fromIdx < 0 || fromIdx === toIdx) return;
        const ids = rotationModal.form.memberIds;
        const [movedId] = ids.splice(fromIdx, 1);
        ids.splice(toIdx, 0, movedId);
        syncRotationMemberConfigs();
        const cfgs = rotationModal.form.memberConfigs;
        const [movedCfg] = cfgs.splice(fromIdx, 1);
        cfgs.splice(toIdx, 0, movedCfg);
      };
      const saveRotationGroup = async () => {
        if (!rotationModal.form.name.trim()) { notifyToast('请填写编排组名称', 'warning'); return; }
        if (!rotationModal.form.memberIds.length) { notifyToast('请至少选择一个成员实例', 'warning'); return; }
        syncRotationMemberConfigs();
        if (rotationModal.form.mode === 'shift' && shiftSchedulePreview.value?.error) {
          notifyToast(shiftSchedulePreview.value.error, 'warning');
          return;
        }
        rotationModal.busy = true;
        try {
          const isMonth = rotationModal.form.mode === 'shift' && rotationModal.form.shiftScheduleType === 'month';
          const isTimetable = rotationModal.form.mode === 'shift' && rotationModal.form.shiftScheduleType === 'timetable';
          const planPayload = {
            ...rotationModal.form.plan,
            cycle: isMonth ? 'month' : 'day',
            windowStart: isMonth && !rotationModal.form.windowAllDay ? rotationModal.form.windowStart : '',
            windowEnd: isMonth && !rotationModal.form.windowAllDay ? rotationModal.form.windowEnd : '',
            evalIntervalHours: rotationModal.form.mode === 'balance' ? Number(rotationModal.form.evalIntervalHours) || 0 : 0,
            failoverEnabled: rotationModal.form.failoverEnabled !== false
          };
          const membersPayload = rotationModal.form.memberConfigs.map((cfg, idx) => ({
            accountId: cfg.accountId,
            priority: idx + 1,
            slotName: cfg.slotName || '',
            startTime: isTimetable ? (cfg.startTime || '') : '',
            endTime: isTimetable ? (cfg.endTime || '') : '',
            startDay: isMonth ? (Number(cfg.startDay) || 0) : 0,
            endDay: isMonth ? (Number(cfg.endDay) || 0) : 0,
            offAction: rotationModal.form.mode === 'balance' ? (cfg.offAction || 'keep') : 'stop',
            disabled: !!cfg.disabled
          }));
          const payload = {
            plan: planPayload,
            id: rotationModal.form.id,
            name: rotationModal.form.name.trim(),
            mode: rotationModal.form.mode,
            cycle: planPayload.cycle,
            windowStart: planPayload.windowStart,
            windowEnd: planPayload.windowEnd,
            evalIntervalHours: planPayload.evalIntervalHours,
            enabled: rotationModal.form.enabled,
            shiftHours: Number(rotationModal.form.shiftHours) || 6,
            balanceDiffGb: Number(rotationModal.form.balanceDiffGb) || 5,
            fallbackIp: rotationModal.form.fallbackIp.trim(),
            domainRecord: rotationModal.form.domainRecord.trim(),
            dnsMode: rotationModal.form.dnsMode,
            dnsProxied: rotationModal.form.dnsProxied,
            members: membersPayload
          };
          await API.postJSON('save_rotation_group', payload);
          notifyToast('编排组已保存', 'success');
          rotationModal.open = false;
          await Promise.all([fetchRotationGroups(), fetchStatusData(), fetchKeepalives().catch(() => {})]);
        } catch (err) {
          notifyToast(err.message, 'error');
        } finally {
          rotationModal.busy = false;
        }
      };
      const switchRotationNow = async (rg) => {
        busyIds['rot-' + rg.id] = true;
        try {
          const action = rg.mode === 'balance' ? 'balance_rotation_group' : 'switch_rotation_group';
          const res = await API.postJSON(action, { id: rg.id });
          notifyToast(res.message || '执行完成', 'success');
          await Promise.all([fetchRotationGroups(), fetchStatusData()]);
        } catch (err) {
          notifyToast(err.message, 'error');
        } finally {
          busyIds['rot-' + rg.id] = false;
        }
      };
      const deleteRotationGroup = async (rg) => {
        const res = await askConfirm({ title: '删除编排组', message: `确定删除编排组「${rg.name}」？不会影响实例本身。`, confirmText: '删除', danger: true });
        if (!res.ok) return;
        try {
          await API.postJSON('delete_rotation_group', { id: rg.id });
          notifyToast('编排组已删除', 'success');
          await fetchRotationGroups();
        } catch (err) {
          notifyToast(err.message, 'error');
        }
      };

      // --- Account Group Modal & RAM Test & Billing Details ---
      const accountModal = reactive({
        open: false, editIndex: -1, busy: false, testing: false, testResult: null,
        form: {
          AccessKeyId: '', AccessKeySecret: '', regionId: 'cn-hongkong', maxTraffic: 200,
          remark: '', siteType: 'china', groupKey: '',
          scheduleEnabled: false, scheduleMode: 'daily', scheduleStartEnabled: true, scheduleStopEnabled: true,
          startTime: '08:00', stopTime: '23:00', scheduleWeekdays: '', startCron: '0 8 * * 1-5', stopCron: '0 23 * * 1-5',
          balanceAlertThreshold: 0, monthlyBudgetLimit: 0, budgetAction: 'notify_only', budgetExtrapolate: false
        }
      });

      const openAccountModal = (acc = null, idx = -1) => {
        accountModal.regions=REGIONS;
        accountModal.customQuota=false;
        accountModal.form.windows=JSON.parse(JSON.stringify(acc?.windows||[]));
        accountModal.form.poolAlias=acc?.poolAlias||'';
        accountModal.editIndex = idx;
        accountModal.testResult = null;
        if (acc) {
          Object.assign(accountModal.form, {
            AccessKeyId: acc.AccessKeyId || '',
            AccessKeySecret: acc.AccessKeySecretSet ? '********' : '',
            regionId: acc.regionId || 'cn-hongkong',
            maxTraffic: Number(acc.maxTraffic) || 200,
            remark: acc.remark || '',
            siteType: acc.siteType || 'china',
            groupKey: acc.groupKey || '',
            scheduleEnabled: !!acc.scheduleEnabled,
            scheduleMode: acc.scheduleMode || 'daily',
            scheduleStartEnabled: acc.scheduleStartEnabled !== false,
            scheduleStopEnabled: acc.scheduleStopEnabled !== false,
            startTime: acc.startTime || '08:00',
            stopTime: acc.stopTime || '23:00',
            scheduleWeekdays: acc.scheduleWeekdays || '',
            startCron: acc.startCron || '0 8 * * 1-5',
            stopCron: acc.stopCron || '0 23 * * 1-5',
            balanceAlertThreshold: Number(acc.balanceAlertThreshold) || 0,
            monthlyBudgetLimit: Number(acc.monthlyBudgetLimit) || 0,
            budgetAction: acc.budgetAction || 'notify_only',
            budgetExtrapolate: !!acc.budgetExtrapolate
          });
        } else {
          Object.assign(accountModal.form, {
            AccessKeyId: '', AccessKeySecret: '', regionId: 'cn-hongkong', maxTraffic: 200,
            remark: '', siteType: 'china', groupKey: '',
            scheduleEnabled: false, scheduleMode: 'daily', scheduleStartEnabled: true, scheduleStopEnabled: true,
            startTime: '08:00', stopTime: '23:00', scheduleWeekdays: '', startCron: '0 8 * * 1-5', stopCron: '0 23 * * 1-5',
            balanceAlertThreshold: 0, monthlyBudgetLimit: 0, budgetAction: 'notify_only', budgetExtrapolate: false
          });
        }
        accountModal.open = true;
      };

      const isWeekdaySelected = (dayVal) => {
        const list = (accountModal.form.scheduleWeekdays || '').split(',').map((s) => s.trim()).filter(Boolean);
        return list.includes(String(dayVal));
      };
      const toggleWeekday = (dayVal) => {
        const list = (accountModal.form.scheduleWeekdays || '').split(',').map((s) => s.trim()).filter(Boolean);
        const key = String(dayVal);
        const idx = list.indexOf(key);
        if (idx >= 0) list.splice(idx, 1);
        else list.push(key);
        accountModal.form.scheduleWeekdays = list.join(',');
      };

      const runAccountPermissionTest = async () => {
        accountModal.testing = true;
        accountModal.testResult = null;
        try {
          const res = await API.postJSON('test_account', { account: { ...accountModal.form } });
          accountModal.testResult = res;
          notifyToast(res.message || '检查完成', res.status==='ok'?'success':res.status==='error'?'error':'warning');
        } catch (err) {
          notifyToast(err.message, 'error');
        } finally {
          accountModal.testing = false;
        }
      };

      const validateAccounts = () => {
        const seen = new Set();
        for (const acc of config.value.Accounts || []) {
          if (!acc.AccessKeyId?.trim() || !acc.regionId?.trim()) {
            notifyToast('AccessKey ID 和区域不能为空', 'warning');
            return false;
          }
          const key = `${acc.AccessKeyId.trim()}|${acc.regionId.trim().toLowerCase()}`;
          if (seen.has(key)) {
            notifyToast('同一账号不能重复添加相同区域', 'warning');
            return false;
          }
          seen.add(key);
        }
        return true;
      };

      const persistConfig = (message = '系统设置已保存', scope = 'settings') => API.persistConfig({
        config,
        configBaseline,
        validateAccounts,
        fetchImpl: API.request,
        fetchConfig: () => fetchConfig(false),
        fetchStatusData,
        fetchAllInstances: () => Promise.all([fetchOverviewCharts(), fetchRotationGroups()]),
        openAlert: (msg, type) => notifyToast(msg, type === 'info' ? 'warning' : (type || 'success')),
        message,
        scope
      });

      const saveAccountModal = async () => {
        if (!accountModal.form.AccessKeyId.trim() || !accountModal.form.regionId.trim()) {
          notifyToast('请填写 AccessKey ID 和区域', 'warning'); return;
        }
        if (accountModal.editIndex < 0 && !accountModal.form.AccessKeySecret.trim()) {
          notifyToast('新账号必须填写 AccessKey Secret', 'warning'); return;
        }
        if(!(Number(accountModal.form.maxTraffic)>0)){notifyToast('请填写大于 0 的流量额度','warning');return}
        if(+accountModal.form.monthlyBudgetLimit>0&&['budget_unbind_eip','budget_block_sg'].includes(accountModal.form.budgetAction)){
          const action=accountModal.form.budgetAction==='budget_unbind_eip'?'解绑 EIP':'拦截独占安全组的出站流量';
          const accepted=await askConfirm({title:'确认启用预算网络保护',message:'本组达到预算'+(accountModal.form.budgetExtrapolate?'或预计月底超支':'')+'时会'+action+'，可能中断连接。无法核实时只提醒。',confirmText:'确认启用',danger:true});
          if(!accepted.ok)return;
        }
        accountModal.busy = true;
        const backup = JSON.parse(JSON.stringify(config.value.Accounts || []));
        try {
          const entry = {
            ...accountModal.form,
            AccessKeyId: accountModal.form.AccessKeyId.trim(),
            regionId: accountModal.form.regionId.trim(),
            maxTraffic: Number(accountModal.form.maxTraffic) || recommended.value,
            balanceAlertThreshold: Number(accountModal.form.balanceAlertThreshold) || 0,
            monthlyBudgetLimit: Number(accountModal.form.monthlyBudgetLimit) || 0
          };
          if (accountModal.editIndex >= 0) {
            config.value.Accounts.splice(accountModal.editIndex, 1, entry);
          } else {
            config.value.Accounts.push(entry);
          }
          const ok = await persistConfig('账号配置已保存并同步实例', 'accounts');
          if (ok) accountModal.open = false;
          else config.value.Accounts=backup;
        } catch (err) {
          config.value.Accounts = backup;
          notifyToast(err.message, 'error');
        } finally {
          accountModal.busy = false;
        }
      };

      const deleteAccountGroup = async (idx) => {
        const acc = config.value.Accounts[idx];
        const res = await askConfirm({
          title: '删除账号组',
          message: `确定移除账号组「${acc.remark || acc.AccessKeyId} (${acc.regionId})」？该操作仅从本面板移除管理，不会销毁云端实例。`,
          confirmText: '确认移除',
          danger: true
        });
        if (!res.ok) return;
        const backup = JSON.parse(JSON.stringify(config.value.Accounts));
        try {
          config.value.Accounts.splice(idx, 1);
          if(!await persistConfig('账号组已移除','accounts'))config.value.Accounts=backup;
        } catch (err) {
          config.value.Accounts = backup;
          notifyToast(err.message, 'error');
        }
      };

      const syncAccountGroup = async (acc) => {
        busyIds['grp-' + acc.groupKey] = true;
        try {
          const res = await API.postJSON('sync_account_group', { groupKey: acc.groupKey });
          notifyToast(`同步完成，共发现 ${res.count} 台实例`, 'success');
          await Promise.all([fetchConfig(true), fetchStatusData(), fetchOverviewCharts()]);
        } catch (err) {
          notifyToast(err.message, 'error');
        } finally {
          busyIds['grp-' + acc.groupKey] = false;
        }
      };

      const restoreScheduleBlock = async (acc) => {
        try {
          await API.postJSON('restore_schedule_block', { groupKey: acc.groupKey });
          notifyToast('已解除定时任务流量封锁', 'success');
          await fetchConfig(true);
        } catch (err) {
          notifyToast(err.message, 'error');
        }
      };

      // --- Billing Details Modal ---
      let billSequence=0;
      const billingModal = reactive({ open: false, acc: null, loading: false, error: '', data: null, days: 7 });
      const openBillingDetails = async (acc, days = 7) => {
        const request=++billSequence;
        billingModal.acc = acc;
        billingModal.days = days;
        billingModal.open = true;
        billingModal.loading = true;
        billingModal.error = '';
        billingModal.data = null;
        try {
          const res = await API.postJSON('get_bill_details', { group_key: acc.groupKey, days });
          if(request===billSequence)billingModal.data = res.data;
        } catch (err) {
          if(request===billSequence)billingModal.error = err.message;
        } finally {
          if(request===billSequence)billingModal.loading = false;
        }
      };
      const billingGroupedDays = computed(() => {
        const items = billingModal.data?.items || [];
        const groups = {};
        for (const item of items) {
          const day = item.date || '未知日期';
          if (!groups[day]) groups[day] = { date: day, total: 0, items: [] };
          groups[day].total += Number(item.amount || 0);
          groups[day].items.push(item);
        }
        return Object.values(groups).sort((a, b) => b.date.localeCompare(a.date));
      });
      const describeBillingItem = (item) => {
        if (!BillingDisplay) return { product: item.product_name, item: item.billing_item, summary: '' };
        const labels = BillingDisplay.itemLabels(item);
        const pres = BillingDisplay.usagePresentation ? BillingDisplay.usagePresentation(item) : null;
        const summary = pres ? [pres.primary, pres.current, pres.billing, pres.config].filter(Boolean).join(' · ') : '';
        return { ...labels, summary };
      };

      // --- Settings Actions ---
      const savingSettings = ref(false);
      const saveSystemSettings = async () => {
        savingSettings.value = true;
        try {
          await persistConfig('系统设置已保存', 'settings');
          savedThreshold.value=config.value.traffic_threshold;
          savedAction.value=config.value.threshold_action;
          sim.result=null;
          brand.name = config.value.AppBrand?.name || 'ECS 控制台';
          brand.logo_url = config.value.AppBrand?.logo_url || '';

        } catch (err) {
          notifyToast(err.message, 'error');
        } finally {
          savingSettings.value = false;
        }
      };

      const testingChannel = ref('');
      const testNotification = async (channel) => {
        testingChannel.value = channel;
        try {
          let action = 'send_test_email', payload = {};
          if (channel === 'email') {
            action = 'send_test_email';
            const n = config.value.Notification;
            payload = { host: n.host, port: n.port, username: n.username, password: n.password, secure: n.secure, email: n.email };
          } else if (channel === 'telegram') {
            action = 'send_test_telegram';
            payload = { telegram: config.value.Notification.telegram };
          } else if (channel === 'bark') {
            action = 'send_test_bark';
            payload = { bark: config.value.Notification.bark };
          } else {
            action = 'send_test_webhook';
            payload = { webhook: config.value.Notification.webhook };
          }
          const res = await API.postJSON(action, payload);
          if (!res.success) throw new Error(res.message || '发送失败');
          notifyToast(res.message || '测试消息已发送', 'success');
        } catch (err) {
          notifyToast(err.message, 'error');
        } finally {
          testingChannel.value = '';
        }
      };

      const insertWebhookVar = (token) => {
        const cur = config.value.Notification.webhook.body || '';
        config.value.Notification.webhook.body = cur + token;
      };

      // --- API Keys ---
      const newKeyForm = reactive({ name: '', scopes: 'read', busy: false, createdRawKey: '' });
      const createAPIKey = async () => {
        if (!newKeyForm.name.trim()) { notifyToast('请输入密钥名称', 'warning'); return; }
        newKeyForm.busy = true;
        try {
          const res = await API.postJSON('create_api_key', { name: newKeyForm.name.trim(), scopes: newKeyForm.scopes });
          newKeyForm.createdRawKey = res.key;
          newKeyForm.name = '';
          notifyToast('API 密钥已创建，请立即妥善保存', 'success');
          await fetchAPIKeys();
        } catch (err) {
          notifyToast(err.message, 'error');
        } finally {
          newKeyForm.busy = false;
        }
      };
      const revokeAPIKey = async (k) => {
        const res = await askConfirm({ title: '吊销 API 密钥', message: `吊销后使用「${k.name} (${k.keyPrefix}...)」的外部小组件或脚本将立即失去访问权限。`, confirmText: '确认吊销', danger: true });
        if (!res.ok) return;
        try {
          await API.postJSON('revoke_api_key', { id: k.id });
          notifyToast('密钥已吊销', 'success');
          await fetchAPIKeys();
        } catch (err) {
          notifyToast(err.message, 'error');
        }
      };

      // --- Multi-device Sessions ---
      const revokeSession = async (sess) => {
        try {
          await API.postJSON('revoke_session', { idPrefix: sess.idPrefix });
          notifyToast('已注销该设备会话', 'success');
          await fetchSessions();
        } catch (err) {
          notifyToast(err.message, 'error');
        }
      };
      const revokeOtherSessions = async () => {
        const res = await askConfirm({ title: '注销所有其他设备', message: '除当前浏览器外，其余所有登录会话将立即失效。', confirmText: '全部注销', danger: true });
        if (!res.ok) return;
        try {
          await API.postJSON('revoke_other_sessions', {});
          notifyToast('已注销所有其他设备', 'success');
          await fetchSessions();
        } catch (err) {
          notifyToast(err.message, 'error');
        }
      };

      // --- Logo Upload & Backup / Restore ---
      const uploadLogoFile = async (e) => {
        const file = e.target.files?.[0];
        if (!file) return;
        const fd = new FormData();
        fd.append('logo', file);
        try {
          const res = await API.postForm('upload_logo', fd);
          const url = `${res.url}&v=${Date.now()}`;
          config.value.AppBrand.logo_url = url;
          brand.logo_url = url;
          notifyToast('品牌 Logo 已上传', 'success');
        } catch (err) {
          notifyToast(err.message, 'error');
        } finally {
          e.target.value = '';
        }
      };

      const backupState = reactive({ exportPassword: '', restorePassword: '', restoreFile: null, busy: false });
      const createBackup = async () => {
        if ((backupState.exportPassword || '').length < 8) {
          notifyToast('备份加密密码至少需要 8 个字符', 'warning'); return;
        }
        backupState.busy = true;
        try {
          const res = await API.request('index.php?action=create_backup', {
            method: 'POST',
            body: JSON.stringify({ password: backupState.exportPassword })
          });
          if (!res.ok) {
            const err = await res.json().catch(() => ({}));
            throw new Error(err.error || '备份导出失败');
          }
          const blob = await res.blob();
          const cd = res.headers.get('Content-Disposition') || '';
          const m = cd.match(/filename="?([^"]+)"?/);
          const filename = m ? m[1] : `ecs-controller-backup-${Date.now()}.ecsbkp`;
          const a = document.createElement('a');
          a.href = URL.createObjectURL(blob);
          a.download = filename;
          a.click();
          URL.revokeObjectURL(a.href);
          backupState.exportPassword = '';
          notifyToast('加密备份文件已导出', 'success');
        } catch (err) {
          notifyToast(err.message, 'error');
        } finally {
          backupState.busy = false;
        }
      };

      const restoreBackup = async () => {
        if (!backupState.restoreFile) { notifyToast('请先选择 .ecsbkp 备份文件', 'warning'); return; }
        if ((backupState.restorePassword || '').length < 8) { notifyToast('请输入备份密码（至少 8 位）', 'warning'); return; }
        const ok = await askConfirm({
          title: '确认覆盖恢复备份',
          message: '恢复将覆盖当前全部账号、编排组、探针、设置与历史流量数据（跨机器恢复会自动重新加密凭据），完成后需使用备份中的管理员凭据重新登录。',
          confirmText: '确认恢复',
          danger: true
        });
        if (!ok.ok) return;
        backupState.busy = true;
        try {
          const fd = new FormData();
          fd.append('backup', backupState.restoreFile);
          fd.append('password', backupState.restorePassword);
          const res = await API.postForm('restore_backup', fd);
          backupState.restorePassword = '';
          backupState.restoreFile = null;
          notifyToast(res.message || '恢复成功，请重新登录', 'success', 6000);
          handleLogoutLocal();
        } catch (err) {
          notifyToast(err.message, 'error');
        } finally {
          backupState.busy = false;
        }
      };

      const closeAllModals = () => {
        bwModal.open = false;
        historyModal.open = false;
        probeModal.open = false;
        closeEipModal();
        keepaliveModal.open = false;
        closeCreateModal();
        spotModal.open = false;
        rotationModal.open = false;
        accountModal.open = false;
        billSequence++;billingModal.open = false;billingModal.data=null;billingModal.acc=null;
        confirmDialog.open = false;
        closeInstanceDrawer();
        closePalette();
      };

      // --- Watchers & Lifecycle ---
      watch(activeTab, async (tab) => {
        menuAccount.value=-1;
        window.scrollTo(0,0);
        document.querySelector('.deck-stage')?.scrollTo(0,0);
        toasts.value=toasts.value.filter(t=>t.type==='error');
        mobileMenuOpen.value = false;
        if (tab === 'logs') {
          if(privacy.value)logController.state.search='';
          logController.start();
        } else {
          logController.stop();
        }
        if(!loggedIn.value)return;
        if(tab==='accounts')await Promise.all([fetchConfig(true),fetchOverviewCharts()]).catch(e=>{readError.value=e.message});
        if (tab === 'dashboard' || tab==='instances') {
          await fetchOverviewCharts().catch(e=>{readError.value=e.message});
          nextTick(() => renderDashboardCharts());
        } else if (tab === 'rotation') {
          await Promise.all([fetchRotationGroups(), fetchSpotTemplates(), fetchKeepalives(), fetchDNSRecords()]);
        } else if (tab === 'settings') {
          if (settingsSubTab.value === 'ddns') await Promise.all([fetchDNSRecords(), fetchRotationGroups()]);
          if (settingsSubTab.value === 'apikeys') await fetchAPIKeys();
          if (settingsSubTab.value === 'security') await fetchSessions();
        } else if (tab === 'about') {
          await Promise.allSettled([fetchVersionInfo(), checkForUpdates({ silent: true })]);
        }
        scheduleUpdateAutoCheck();
      });

      watch(settingsSubTab, async (sub) => {
        if (sub === 'ddns') await Promise.all([fetchDNSRecords(), fetchRotationGroups()]);
        if (sub === 'apikeys') await fetchAPIKeys();
        if (sub === 'security') await fetchSessions();
      });

      watch(poolKey,()=>{ if(loggedIn.value)fetchOverviewCharts().catch(e=>{readError.value=e.message}) });
      watch(dashboardChartRange, () => nextTick(() => renderDashboardCharts()));
      for(const el of [trendChartEl,drawerChartEl,historyChartEl])watch(el,(next,prev)=>{if(prev&&prev!==next)Charts.dispose(prev)});
      watch([booting, loggedIn, trendChartEl], () => {
        if (!booting.value && loggedIn.value && activeTab.value === 'dashboard') {
          nextTick(() => renderDashboardCharts());
        }
      });
      watch(() => overviewCharts.account_bars.length, () => {
        if (!booting.value && loggedIn.value && activeTab.value === 'dashboard') {
          nextTick(() => renderDashboardCharts());
        }
      });
      watch(() => historyModal.range, () => nextTick(() => renderHistoryModalChart()));
      watch(drawerChartRange, () => nextTick(() => renderDrawerChart()));
      watch(isDark, () => nextTick(() => {
        renderDashboardCharts();
        renderHistoryModalChart();
        renderDrawerChart();
      }));

      const handleMediaTheme = (e) => {
        systemDark.value = e.matches;
        applyTheme();
        nextTick(() => {
          renderDashboardCharts();
          renderHistoryModalChart();
        });
      };

      const handleVisibility = () => {
        if (!document.hidden && loggedIn.value) {
          reloadView(false);
          if (activeTab.value === 'about') {
            void checkForUpdates({ silent: true });
          } else {
            scheduleUpdateAutoCheck();
          }
        } else {
          stopUpdateAutoCheck();
        }
      };

      const handleGlobalKeydown = (e) => {
        if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
          if (loggedIn.value) {
            e.preventDefault();
            if(privacy.value){
              if(!window.confirm('快捷搜索会显示账号和 IP，退出打码模式？'))return;
              togglePrivacy();
            }
            paletteOpen.value ? closePalette() : openPalette();
          }
          return;
        }
        if (e.key === 'Escape') {
          menuAccount.value=-1;
          openMenuId.value = null;
          if (paletteOpen.value) { closePalette(); return; }
          if (confirmDialog.open) { resolveConfirm(false); return; }
          if(tasks.open){tasks.open=false;return}
          for(const modal of [bwModal,probeModal,keepaliveModal,spotModal,rotationModal,accountModal,billingModal,historyModal]){
            if(modal.open){modal.open=false;return}
          }
          if(eipModal.open){closeEipModal();return}
          if(createModal.open){if(!createModal.busy)closeCreateModal();return}
          if (drawerOpen.value) { closeInstanceDrawer(); }
        }
      };

      const handleDocumentClick = (e) => {
        if(!e.target.closest?.('.book-actions'))menuAccount.value=-1;
        if (openMenuId.value != null && !e.target.closest?.('.menu-anchor')) {
          openMenuId.value = null;
        }
      };

      let clockTickTimer = null;
      onMounted(async () => {
        clockTickTimer = setInterval(() => { nowTick.value = Math.floor(Date.now() / 1000); }, 15000);
        reducedMedia.addEventListener?.("change",reducedChanged);
        applyTheme();
        window.matchMedia?.('(prefers-color-scheme: dark)')?.addEventListener?.('change', handleMediaTheme);
        document.addEventListener('visibilitychange', handleVisibility);
        document.addEventListener('keydown', handleGlobalKeydown);
        document.addEventListener('click', handleDocumentClick);
        API.setUnauthorizedHandler(() => {
          if (loggedIn.value) {
            handleLogoutLocal();
            notifyToast('登录会话已过期，请重新登录', 'warning');
          }
        });

        try {
          const init = await API.getJSON('check_init', {}, { skipAuthHook: true });
          initialized.value = !!init.initialized;
          passwordLoginEnabled.value = init.password_login_enabled !== false;
          passkeyEnabled.value = !!init.passkey_enabled;
          if (init.brand) {
            brand.name = init.brand.name || 'ECS 控制台';
            brand.logo_url = init.brand.logo_url || '';

          }
          if (initialized.value) {
            const auth = await API.getJSON('check_login', {}, { skipAuthHook: true });
            if (auth.csrf_token) API.setCsrfToken(auth.csrf_token);
            if (auth.logged_in) {
              loggedIn.value = true;
              await loadAllAuthenticatedData();
            }
          }
        } catch (err) {
          notifyToast('初始化检查失败: ' + err.message, 'error');
        } finally {
          booting.value = false;
          nextTick(() => renderDashboardCharts());
        }
      });

      onBeforeUnmount(() => {
        clearInterval(clockTickTimer);
        stopEipPoll();
        stopUpdatePoll();
        stopUpdateAutoCheck();
        reducedMedia.removeEventListener?.("change",reducedChanged);
        stopPolling();
        logController.dispose();
        Charts.dispose(trendChartEl.value);
        Charts.dispose(historyChartEl.value);
        Charts.dispose(drawerChartEl.value);
        window.matchMedia?.('(prefers-color-scheme: dark)')?.removeEventListener?.('change', handleMediaTheme);
        document.removeEventListener('visibilitychange', handleVisibility);
        document.removeEventListener('keydown', handleGlobalKeydown);
        document.removeEventListener('click', handleDocumentClick);
      });

      const currentOrigin = window.location.origin;
      const extra=window.ECSInsights.setup({API,activeTab,loggedIn,notifyToast,askConfirm,fetchConfig,fetchStatusData,summary,billingSummary,scopeInstances,isDark,config,pools});


      return {
        ...extra,
        setHour:(hour,id)=>{const p=rotationModal.form.plan;if(p.hours.length!==24)p.hours=Array(24).fill(0);p.hours[hour]=Number(id)},
        // constants
        REGIONS, OS_OPTIONS, INSTANCE_TYPES, WEEKDAYS, WEBHOOK_PRESETS, currentOrigin,
        themeMode, isDark, setTheme, cycleTheme, themeText, stylePreset, setStyle, motion, allowMotion, nav, privacy, togglePrivacy, showBrand, displayedLogo, logoChoice, logos, logo, bandwidth, poolIndex, rowPool, shortcutKey, pageTitle,
        readError,backupStatus,activity,pools,poolKey,summary,multiPool,protectionLabel,poolProtection,gb,issue,regionName,meterState,poolWarning,poolWarnings,
        alertList,visibleInstances,sparkline,lastSample,costLabel,trendPoints,
        privateText,safeLog,accountTotal,protectedName,protectClick,localGif,gifSelected,useGif,selectPortrait,importLogoGif,removeLogoGif,savedThreshold,savedAction,openInstanceLogs,
        reloadView,tasks,showTasks,resumeTask,revealTask,sim,simulate,uploadBackup,toggleDay,recommended,recommendQuota,discover,
        // auth
        booting, initialized, loggedIn, passwordLoginEnabled, passkeyEnabled, passkeySupported,
        brand, loginPassword, loginBusy, loginError, setupForm,
        submitSetup, submitPasswordLogin, loginWithPasskey, registerPasskey, doLogout,
        // chrome
        activeTab, settingsSubTab, mobileMenuOpen, menuAccount, toasts, notifyToast, dismissToast,
        confirmDialog, resolveConfirm,
        // core data
        config, settingsDirty, instances, filteredInstances, systemLastRun, syncInterval, syncingAll, versionInfo,
        updateInfo, updateState, updateStatusText, updateCheckedAt, checkingUpdate, startingUpdate, checkForUpdates, startOnlineUpdate,
        scopeInstances,runningCount, stoppedCount, spotCount, onlineProbeCount, configuredProbeCount, softBreakerCount,
        billingSummary, instanceSearch, instanceFilter, instanceOwnerFilter, instanceViewMode, setInstanceViewMode, canDragInstances, draggingInstId, onInstanceDragStart, onInstanceDrop, busyIds, openMenuId, toggleActionMenu, closeActionMenu,
        drawerOpen, drawerInst, drawerChartRange, drawerChartEl, drawerHistoryLoading, openInstanceDrawer, closeInstanceDrawer,
        paletteOpen, paletteQuery, paletteInputEl, openPalette, closePalette, paletteMatchedInstances, paletteActions, runPaletteAction,
        // charts
        overviewCharts, dashboardChartRange, trendChartEl, historyChartEl,
        // extra data
        rotationGroups, rotationSubView, keepaliveRules, dnsRecords, spotTemplates, apiKeys, sessions, nowTick,
        // logs
        logController, LogView,
        // formatting & helpers
        formatGB, formatPct, formatRate, formatTime, formatCountdown, formatCurrencyValue, formatBillingAmount,
        statusText, statusBadgeClass, softBreakerLabel, thresholdActionLabel, rotationModeLabel, ownerBadgeText, ownerBadgeClass, copyText,
        // instance actions
        syncAllInstances, runMonitorNow, updatePreferredStopMode, refreshInstance, controlInstance, rebootInstance, replaceInstanceIP,
        openVnc, recoverSoftBreaker, releaseInstance,
        // modals
        bwModal, openBandwidthModal, saveBandwidth,
        historyModal, openHistoryModal,
        probeModal, openProbeModal, generateProbeToken, saveProbeSettings, removeProbe,
        eipModal, closeEipModal, refreshEipPreview, submitEipReplace, rollbackRetainedEip, releaseRetainedEip, isTerminalEipState, eipStateLabel,
        keepaliveModal, openKeepaliveModal, saveKeepaliveModal, toggleKeepaliveEnabled, removeKeepaliveRule,
        dnsForm, draggingDnsId, formatDnsTargetValue, saveDNSRecordForm, quickBindDNSRecord, syncOneDNSRecord, syncAllDNSRecordsNow, removeDNSRecord, onDnsDragStart, onDnsDrop,
        createModal, openCreateModal, onCreateAccountChange, fetchCreateDiskOptions, previewCreateECS, submitCreateECS, closeCreateModal,
        spotModal, openSpotModalForInstance, editSpotTemplate, saveSpotTemplate, deleteSpotTemplate, triggerSpotRebuild,
        rotationModal, draggingRotMemberIdx, openRotationModal, toggleRotationMember, moveRotationMember, onRotMemberDrop, equalSplitShiftHours, equalSplitShiftDays, shiftSchedulePreview, rotationTimelineSegments, saveRotationGroup, switchRotationNow, deleteRotationGroup,
        accountModal, openAccountModal, isWeekdaySelected, toggleWeekday, runAccountPermissionTest, saveAccountModal, deleteAccountGroup, syncAccountGroup, restoreScheduleBlock,
        billingModal, openBillingDetails, billingGroupedDays, describeBillingItem,
        // settings & keys & sessions & backup
        savingSettings, saveSystemSettings, testingChannel, testNotification, insertWebhookVar,
        newKeyForm, createAPIKey, revokeAPIKey, revokeSession, revokeOtherSessions,
        uploadLogoFile, backupState, createBackup, restoreBackup
      };
    }
  });

  app.component('sticker',window.ECSSticker);
  app.component('mosaic',{
    props:{seed:{type:Number,default:0},label:{type:String,default:'内容已打码'}},
    render(){
      const h=window.Vue.h;
      return h('span',{class:'mosaic',role:'img','aria-label':this.label,
        style:window.ECSDashboard.sandStyle(this.seed)});
    }
  });
  app.config.errorHandler=(error,vm)=>{
    console.error(error);
    vm?.notifyToast?.(error.message||'操作失败，请重试','error');
  };
  if (LogMotion?.directive) {
    app.directive('log-motion', LogMotion.directive);
  }
  app.mount('#app');
})();
