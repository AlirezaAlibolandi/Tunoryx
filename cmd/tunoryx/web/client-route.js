(() => {
  let displayZone = document.documentElement.dataset.timeZone || "UTC";
  const validZone = value => { try { new Intl.DateTimeFormat("en",{timeZone:value}); return true; } catch { return false; } };
  if(!validZone(displayZone))displayZone="UTC";
  const portalDate=(date,options)=>new Intl.DateTimeFormat("fa-IR-u-ca-persian",{...options,timeZone:displayZone}).format(date);
  for(const time of document.querySelectorAll("#exit-history time[datetime]")){const d=new Date(time.dateTime);if(Number.isFinite(+d))time.textContent=portalDate(d,{dateStyle:"short",timeStyle:"short"});}
  const main = document.getElementById('portal-main');
  const panels = Array.from(main.querySelectorAll('.tab-panel'));
  const nav = Array.from(document.querySelectorAll('#portal-nav [data-tab]'));
  const validTabs = new Set(panels.map(panel => panel.id));
  function showTab(id, scroll = false) {
    if (!validTabs.has(id)) id = main.dataset.initialTab || 'home';
    for (const panel of panels) panel.hidden = panel.id !== id;
    for (const link of nav) {
      if (link.dataset.tab === id) link.setAttribute('aria-current', 'page');
      else link.removeAttribute('aria-current');
    }
    if (scroll) window.scrollTo({top: 0, behavior: 'instant'});
  }
  document.body.classList.add('enhanced');
  showTab(validTabs.has(location.hash.slice(1)) ? location.hash.slice(1) : main.dataset.initialTab);
  window.addEventListener('hashchange', () => showTab(location.hash.slice(1), true));
  document.addEventListener('click', event => {
    const link = event.target.closest('a[href^="#"]');
    if (!link || !validTabs.has(link.hash.slice(1))) return;
    event.preventDefault();
    if (location.hash !== link.hash) history.pushState(null, '', link.hash);
    showTab(link.hash.slice(1), true);
  });

  const picker = document.getElementById('route');
  const methods = document.getElementById('methods');
  const choice = document.getElementById('route-choice');
  const label = choice.querySelector('label');
  const labels = {mode: 'حالت اتصال', region: 'کشور مسیر', proto: 'پروتکل اتصال', node: 'کانفیگ پروکسی'};
  const smartLabels = {intelligent:'هوشمند خودکار · Intelligent Auto',balanced:'متعادل · Smart Balanced',fastest:'سرعت بالا · Fastest',latency:'کمترین تأخیر · Lowest Latency',reliable:'پایداری · Most Reliable',sticky:'حفظ IP · Sticky Client'};
  const serviceLabels={"openai":"OpenAI / Codex","anthropic":"Claude","copilot":"GitHub Copilot","gemini":"Gemini / Google AI","cursor":"Cursor","windsurf":"Windsurf","xai":"Grok / xAI","deepseek":"DeepSeek","perplexity":"Perplexity","mistral":"Mistral / Le Chat","openrouter":"OpenRouter","poe":"Poe","cohere":"Cohere","qwen":"Qwen","huggingface-inference":"Hugging Face Inference","together":"Together AI","groq":"Groq","fireworks":"Fireworks AI","cerebras":"Cerebras","replicate":"Replicate","microsoft-copilot":"Microsoft Copilot","replit":"Replit","lovable":"Lovable","bolt":"Bolt","v0":"v0","notion":"Notion","figma":"Figma","linear":"Linear","authentication":"ورود به حساب","paypal":"PayPal","stripe":"Stripe","wise":"Wise","aws-console":"AWS Console","google-cloud-console":"Google Cloud Console","azure-console":"Azure Portal","cloudflare-console":"Cloudflare Dashboard","teamviewer":"TeamViewer","anydesk":"AnyDesk","rustdesk":"RustDesk","tailscale":"Tailscale","youtube":"YouTube","twitch":"Twitch","netflix":"Netflix","disney-plus":"Disney+","prime-video":"Prime Video","max-video":"Max / HBO","vimeo":"Vimeo","tiktok":"TikTok","spotify":"Spotify","soundcloud":"SoundCloud","apple-media":"Apple Music / TV","kick":"Kick","google-drive":"Google Drive","dropbox":"Dropbox","onedrive":"OneDrive","mega":"MEGA","box-storage":"Box","wetransfer":"WeTransfer","icloud":"iCloud","telegram":"Telegram","discord":"Discord","whatsapp":"WhatsApp","signal":"Signal","slack":"Slack","zoom":"Zoom","google-meet":"Google Meet","teams":"Microsoft Teams","messenger":"Messenger","line":"LINE","viber":"Viber","wechat":"WeChat","mattermost":"Mattermost","development":"توسعه نرم‌افزار","npm":"npm / Yarn","pypi":"PyPI","container-registry":"Container registries","maven":"Maven / Gradle","nuget":"NuGet","rust":"Rust / Cargo","go-modules":"Go modules","flutter":"Dart / Flutter","rubygems":"RubyGems","packagist":"Packagist","composer":"Composer","conda":"Conda","huggingface":"Hugging Face","ollama":"Ollama","linux-updates":"Linux package repositories","windows-updates":"Windows Update","vscode":"VS Code","jetbrains":"JetBrains","android-tools":"Android / Gradle artifacts","steam":"Steam","epic":"Epic Games","battle-net":"Battle.net","xbox":"Xbox","playstation":"PlayStation","instagram":"Instagram","facebook":"Facebook","x-social":"X / Twitter","reddit":"Reddit","linkedin":"LinkedIn","pinterest":"Pinterest","snapchat":"Snapchat","threads":"Threads","bluesky":"Bluesky","mastodon":"Mastodon","search":"Search engines","wikipedia":"Wikipedia / Wikimedia","email":"Email services","office":"Microsoft 365","collaboration":"Google Workspace","cloud-tools":"Cloud development","atlassian":"Atlassian","sentry":"Sentry","kimi":"Kimi / Moonshot","z-ai":"Z.ai / GLM","manus":"Manus","poetry":"Poetry","nvidia":"NVIDIA downloads","apple-updates":"Apple updates","jenkins":"Jenkins","grafana":"Grafana","proton-vpn":"Proton VPN","proton-mail":"Proton Mail","remote-access":"دسترسی راه دور","general":"عمومی"};
  const behaviorLabels={protected:'حفظ IP',throughput:'سرعت',latency:'کمترین تأخیر',reliable:'پایداری',balanced:'متعادل'};
  const smart = document.getElementById('smart-modes');
  const countries = document.getElementById('country-picker');
  const countryList = document.getElementById('country-list');
  const modeOf = value => value.startsWith('regions:')?'region':value.split(':')[0] || 'auto';
  const multi=document.getElementById('country-multi');
  let preferred=[];
  const selected = picker.value;
  const previous = new Map([[modeOf(selected), selected]]);
  const lists = new Map([['auto', [picker.options[0].cloneNode(true)]]]);
  for (const group of picker.querySelectorAll('optgroup')) {
    const groupsByMode = new Map();
    for (const option of group.children) {
      const mode = modeOf(option.value);
      if (!lists.has(mode)) lists.set(mode, []);
      if (!groupsByMode.has(mode)) {
        const copy = group.cloneNode(false);
        groupsByMode.set(mode, copy);
        lists.get(mode).push(copy);
      }
      groupsByMode.get(mode).append(option.cloneNode(true));
    }
  }
  const radios = Array.from(methods.querySelectorAll('input'));
  function showMode(mode) {
    picker.replaceChildren(...(lists.get(mode) || []));
    if (previous.has(mode)) picker.value = previous.get(mode);
    else if (mode !== 'auto') picker.selectedIndex = -1;
    choice.hidden = mode === 'auto' || mode === 'mode' || (mode === 'region' && Array.from(countryList.querySelectorAll('[data-code]')).some(row => 'region:'+row.dataset.code === picker.value || picker.value.startsWith('regions:') || !picker.value));
    smart.hidden = mode !== 'mode';
    countries.hidden = mode !== 'region';
    if(mode==='region'){multi.checked=picker.value.startsWith('regions:');preferred=picker.value.startsWith('regions:')?picker.value.slice(8).split(','):picker.value.startsWith('region:')?[picker.value.slice(7)]:[];updateOrder();}
    highlightOptions();
    picker.required = mode !== 'auto' && !choice.hidden;
    label.textContent = labels[mode] || 'مسیر دلخواه';
  }
  function highlightOptions() {
    for (const button of smart.querySelectorAll('[data-mode]')) button.setAttribute('aria-pressed', String(picker.value === 'mode:'+button.dataset.mode));
    for (const button of countryList.querySelectorAll('[data-code]')) button.setAttribute('aria-pressed', String(multi.checked?preferred.includes(button.dataset.code):picker.value === 'region:'+button.dataset.code));
  }
  function choose(value) {
    picker.value = value;
    if (picker.value !== value) return;
    editing = true;
    document.getElementById('route-validation').textContent='';
    previous.set(modeOf(value),value);
    highlightOptions();
  }
  smart.addEventListener('click', event => {const b=event.target.closest('[data-mode]');if(b)choose('mode:'+b.dataset.mode);});
  function updateOrder(){document.getElementById('preferred-order').textContent=multi.checked?(preferred.length?'اولویت: '+preferred.join(' ← '):'کشورها را به ترتیب اولویت انتخاب کنید.') : '';document.getElementById('clear-preferred').hidden=!multi.checked||!preferred.length;}
  document.getElementById('clear-preferred').addEventListener('click',()=>{editing=true;preferred=[];savePreferred();});
  function savePreferred(){
    if(!preferred.length){picker.selectedIndex=-1;previous.delete('region');highlightOptions();updateOrder();return;}
    const value=preferred.length===1?'region:'+preferred[0]:'regions:'+preferred.join(',');
    if(!Array.from(picker.options).some(o=>o.value===value)){const option=new Option('کشورهای ترجیحی · '+preferred.join(', '),value);picker.add(option);lists.get('region').push(option);}
    choose(value);updateOrder();
  }
  multi.addEventListener('change',()=>{editing=true;if(multi.checked){preferred=preferred.filter(c=>/^[A-Z]{2}$/.test(c));}else preferred=preferred.slice(0,1);savePreferred();});
  countryList.addEventListener('click', event => {const b=event.target.closest('[data-code]');if(!b)return;const code=b.dataset.code;if(!multi.checked){preferred=[code];choose('region:'+code);updateOrder();return;}if(!/^[A-Z]{2}$/.test(code)){document.getElementById('route-validation').textContent='کشور نامشخص در فهرست اولویت قابل انتخاب نیست.';return;}if(preferred.includes(code))preferred=preferred.filter(c=>c!==code);else if(preferred.length<5)preferred.push(code);else{document.getElementById('route-validation').textContent='حداکثر پنج کشور قابل انتخاب است.';return;}savePreferred();});
  document.getElementById('route-form').addEventListener('submit', event => {
    if (event.submitter?.value === 'view') return;
    if (picker.selectedIndex < 0) {event.preventDefault();picker.required=false;document.getElementById('route-validation').textContent='ابتدا یک مسیر را انتخاب کنید.';}
  });
  let editing = false;
  let lastRoute = selected;
  for (const radio of radios) {
    radio.disabled = !lists.has(radio.value);
    radio.checked = modeOf(selected) === radio.value;
    radio.addEventListener('change', () => {
      editing = true;
      if (picker.selectedIndex >= 0) previous.set(modeOf(picker.value), picker.value);
      showMode(radio.value);
    });
  }
  picker.addEventListener('change', () => { editing = true; highlightOptions(); });
  showMode(modeOf(selected));
  methods.hidden = false;
  let regions;
  try { regions = new Intl.DisplayNames(['fa'], {type: 'region'}); } catch {}
  function displayRegion(value) {
    if (!value || value === 'unknown') return 'کشور نامشخص';
    if (regions && /^[a-z]{2}$/i.test(value)) {
      try { return regions.of(value.toUpperCase()) || value; } catch {}
    }
    return value;
  }
  const countrySearch=document.getElementById('country-search');
  const countrySort=document.getElementById('country-sort');
  const countryRows=Array.from(countryList.querySelectorAll('[data-code]'));
  for(const row of countryRows){const code=row.dataset.code;row.querySelector('strong').textContent=displayRegion(code);row.querySelector('.flag').textContent=/^[A-Z]{2}$/i.test(code)?String.fromCodePoint(...Array.from(code.toUpperCase(),c=>127397+c.charCodeAt(0))):'—';}
  function sortCountries(){const query=countrySearch.value.trim().toLowerCase();const key=countrySort.value;let shown=0;countryRows.sort((a,b)=>key==='latency'?(Number(a.dataset.latency)||Infinity)-(Number(b.dataset.latency)||Infinity):Number(b.dataset[key])-Number(a.dataset[key]));for(const row of countryRows){row.hidden=!(displayRegion(row.dataset.code)+' '+row.dataset.code).toLowerCase().includes(query);if(!row.hidden)shown++;countryList.append(row);}document.getElementById('country-empty').hidden=shown>0||!countryRows.length;}
  countrySearch.addEventListener('input',sortCountries);countrySort.addEventListener('change',sortCountries);sortCountries();
  function routeLabel(value) {
    if (!value) return 'خودکار';
    const index = value.indexOf(':');
    const mode = index < 0 ? value : value.slice(0, index);
    const id = index < 0 ? '' : value.slice(index + 1);
    if (mode === 'mode') return smartLabels[id] || id;
    if(mode==='regions')return 'کشورهای ترجیحی · '+id.split(',').map(displayRegion).join(' ← ');
    return (labels[mode] || 'مسیر') + ' · ' + (mode === 'node' ? id.slice(0,10) : mode === 'region' ? displayRegion(id) : id);
  }
  function syncSelection(value) {
    const mode = modeOf(value);
    if (!lists.has(mode)) lists.set(mode, []);
    const nodes = lists.get(mode);
    if (value && !nodes.some(node => node.value === value || Array.from(node.children).some(item => item.value === value))) {
      nodes.push(new Option(routeLabel(value), value));
    }
    previous.set(mode, value);
    showMode(mode);
    for (const radio of radios) {
      radio.checked = radio.value === mode;
      radio.disabled = !lists.has(radio.value);
    }
  }

  const $ = id => document.getElementById(id);
  const live = $('live-info');
  const exits = $('current-exits');
  const status = $('live-status');
  const hero = $('connection-hero');
  let wasKnown = live.dataset.known === 'true';
  function volume(value){if(value==null||!Number.isFinite(Number(value)))return '—';let v=Math.max(0,Number(value)),i=0;const units=['B','KiB','MiB','GiB','TiB','PiB','EiB'];while(v>=1024&&i<units.length-1){v/=1024;i++}return `${Number(v.toFixed(i===0?0:2))} ${units[i]}`}

  function displayStats(stats) {
    for (const element of document.querySelectorAll('[data-stats]')) element.hidden = !stats;
    for (const element of document.querySelectorAll('[data-stat]')) {
      if (!stats) { element.textContent = ''; continue; }
      const key = element.dataset.stat;
      const value = stats[key];
      element.textContent = key === 'Active' ? String(value ?? 0) : key.endsWith('Mbps') ? volume(Number(value || 0)*125000)+'/s' : volume(value);
    }
    $('no-stats').hidden = !!stats;
    $('usage-empty').hidden = !!stats;
    $('usage-estimated').hidden = !stats || !stats.UsageEstimated;
    $('quota-limited').hidden = !stats || !(stats.MonthlyLimit > 0);
    $('quota-unlimited').hidden = !stats || stats.MonthlyLimit > 0;
    $('quota-progress').value = stats ? stats.MonthlyPercent : 0;
  }
  const diagnostics=$('diagnostics-controls');
  const run=$('run-diagnostics');
  const checkNames=['دسترسی به پنل','احراز هویت','DNS میزبان','HTTPS و IP خروجی','TCP تلگرام','نمونه سرعت دانلود'];
  let diagnosticRunning=false, diagnosticLast=null;
  let generation=0;
  let diagAbort=null;
  const diagnosticNumber=n=>Number(n).toLocaleString('fa-IR');
  function diagState(state,title,description){
    $('diagnostics-card').dataset.state=state;
    $('diagnostic-title').textContent=title;
    $('diagnostic-status').textContent=description;
  }
  function diagReset(){
    $('diagnostic-results').replaceChildren();
    $('diagnostic-summary').hidden=true;
    $('diagnostic-progress-wrap').hidden=true;
    diagnosticLast=null;$('diagnostic-last').textContent='';
    $('diagnostic-button-text').textContent='شروع آزمون';
  }
  function diagRow(name){
    const row=document.createElement('div');row.className='diagnostic-row';row.dataset.state='pending';
    const icon=document.createElement('span');icon.className='diagnostic-mark';icon.setAttribute('aria-hidden','true');icon.textContent='·';
    const body=document.createElement('div');body.className='diagnostic-body';
    const label=document.createElement('strong');label.textContent=name;
    const detail=document.createElement('small');detail.textContent='در انتظار';body.append(label,detail);
    const metric=document.createElement('bdi');metric.className='diagnostic-metric';metric.textContent='—';
    row.append(icon,body,metric);return {row,icon,detail,metric};
  }
  if(diagnostics){diagnostics.hidden=false;run.addEventListener('click',async()=>{
    if(diagnosticRunning||!wasKnown)return;
    diagnosticRunning=true;run.disabled=true;const token=++generation;
    const controller=new AbortController();diagAbort=controller;
    const started=performance.now();let completed=0,passed=0,finished=false;
    const results=new Map();
    diagReset();
    $('diagnostic-progress-wrap').hidden=false;$('diagnostic-summary').hidden=false;
    $('diagnostic-progress').value=0;$('diagnostic-count').textContent='۰ از ۶';
    $('diagnostic-passed').textContent='۰';$('diagnostic-failed').textContent='۰';$('diagnostic-duration').textContent='—';
    $('diagnostic-button-text').textContent='در حال آزمون…';
    for(const name of checkNames){const row=diagRow(name);results.set(name,row);$('diagnostic-results').append(row.row);}
    function markNext(){const next=Array.from(results.values()).find(x=>x.row.dataset.state==='pending');if(next){next.row.dataset.state='running';next.icon.textContent='';next.detail.textContent='در حال بررسی…';}}
    markNext();diagState('running','در حال بررسی اتصال','نتایج به ترتیب تکمیل آزمون نمایش داده می‌شوند.');
    function accept(item){
      if(token!==generation)return;
      if(item.Done===true){finished=true;return;}
      const el=results.get(item.Name);if(!el||typeof item.OK!=='boolean'||['pass','fail'].includes(el.row.dataset.state))return;
      completed++;if(item.OK)passed++;
      el.row.dataset.state=item.OK?'pass':'fail';el.icon.textContent=item.OK?'✓':'×';
      el.detail.textContent=item.Detail||'—';el.metric.textContent=item.Millis>0?`${item.Millis} ms`:'—';
      $('diagnostic-progress').value=completed;$('diagnostic-count').textContent=`${diagnosticNumber(completed)} از ۶`;
      $('diagnostic-passed').textContent=diagnosticNumber(passed);$('diagnostic-failed').textContent=diagnosticNumber(completed-passed);markNext();
    }
    try{
      const url=new URL('/',location.origin);url.searchParams.set('listener',live.dataset.listener);url.searchParams.set('diagnostic','1');url.searchParams.set('stream','1');
      const response=await fetch(url,{method:'POST',credentials:'same-origin',cache:'no-store',signal:controller.signal});
      if(token!==generation)return;
      if(!response.ok)throw Error(response.status===429?'آزمون‌ها محدود هستند؛ یک دقیقه بعد دوباره تلاش کنید.':'دسترسی یا اجرای آزمون ناموفق بود.');
      if((response.headers.get('content-type')||'').includes('application/x-ndjson')&&response.body){
        const reader=response.body.getReader(),decoder=new TextDecoder();let pending='';
        try{while(true){const {value,done}=await reader.read();if(done)break;pending+=decoder.decode(value,{stream:true});const lines=pending.split('\n');pending=lines.pop();for(const line of lines)if(line.trim())accept(JSON.parse(line));}pending+=decoder.decode();if(pending.trim())accept(JSON.parse(pending));}finally{reader.releaseLock();}
      }else{const rows=await response.json();for(const row of rows)accept(row);finished=true;}
      if(token!==generation)return;
      if(!finished||completed!==checkNames.length)throw Error('آزمون ناقص ماند؛ دوباره تلاش کنید.');
      const httpsOK=results.get('HTTPS و IP خروجی').row.dataset.state==='pass';
      diagState(passed===completed?'pass':httpsOK?'partial':'fail',passed===completed?'همه آزمون‌ها موفق بودند':httpsOK?'اتصال با محدودیت':'آزمون اتصال ناموفق',passed===completed?'مسیر آزمایش‌شده قابل استفاده است.':httpsOK?'HTTPS برقرار است؛ نتایج ناموفق را بررسی کنید.':'آزمون HTTPS از مسیر انتخابی موفق نشد.');
      diagnosticLast=new Date();$('diagnostic-last').textContent='آخرین آزمون: '+portalDate(diagnosticLast,{hour:'2-digit',minute:'2-digit'});
    }catch(e){if(token===generation){for(const x of results.values())if(['running','pending'].includes(x.row.dataset.state)){x.row.dataset.state='skipped';x.icon.textContent='—';x.detail.textContent='انجام نشد';}diagState('fail','آزمون کامل نشد',e.message||'دریافت نتیجه ناموفق بود.');}}
    finally{diagnosticRunning=false;diagAbort=null;run.disabled=!wasKnown;if(token===generation){$('diagnostic-duration').textContent=diagnosticNumber(Math.round((performance.now()-started)/1000))+' ثانیه';$('diagnostic-button-text').textContent='آزمون مجدد';}}
  });}
  function showHistory(known,history){const box=$('exit-history');box.replaceChildren();if(!known||!history?.length){const p=document.createElement('p');p.className='empty-notice';p.textContent=known?'هنوز تغییر IP ثبت نشده است.':'برای مشاهده تاریخچه حساب را تأیید کنید.';box.append(p);return;}
    const reasons={first:'اولین خروجی ثبت‌شده',route:'انتخاب جدید پس از تغییر مسیر',fallback:'تلاش جایگزین موفق',changed:'خروجی متفاوت در اتصال جدید'};
    for(const e of history){const row=document.createElement('div');row.className='history-row';const left=document.createElement('div');const ip=document.createElement('bdi');ip.textContent=e.IP;const detail=document.createElement('small');detail.textContent=[reasons[e.Reason]||reasons.changed,serviceLabels[e.Service],e.Protocol,displayRegion(e.Region)].filter(Boolean).join(' · ');left.append(ip,detail);const right=document.createElement('div');const latency=document.createElement('bdi');latency.textContent=e.LatencyMS>0?e.LatencyMS+' ms':'—';const time=document.createElement('time');time.dateTime=e.At;const date=new Date(e.At);time.textContent=Number.isNaN(date.getTime())?'—':portalDate(date,{dateStyle:'short',timeStyle:'short'});right.append(latency,time);row.append(left,right);box.append(row);}}
  function display(data) {
    if(data.TimeZone && validZone(data.TimeZone))displayZone=data.TimeZone;
    $('usage-timezone').textContent=displayZone;
    if(diagnosticLast && $('diagnostic-last'))$('diagnostic-last').textContent='آخرین آزمون: '+portalDate(diagnosticLast,{hour:'2-digit',minute:'2-digit'});
    const known = data.Known === true;
    showHistory(known,data.History);
    if(run){run.disabled=!known||diagnosticRunning;if(!known){generation++;diagAbort?.abort();diagReset();diagState('idle','حساب را تأیید کنید','برای اجرای آزمون، اطلاعات پروکسی خود را وارد کنید.');}else if(!wasKnown&&!diagnosticRunning){diagState('idle','کیفیت مسیر را بررسی کنید','آزمون دسترسی و سرعت مسیر انتخابی شما.');}}
    const rows = known && Array.isArray(data.Exits) ? data.Exits : [];
    const count = rows.reduce((n, row) => n + (Number(row.Count) || 0), 0);
    hero.dataset.state = !known ? 'auth' : count ? 'active' : 'idle';
    $('status-pill').textContent = !known ? 'تأیید حساب' : count ? 'فعال' : 'بدون تونل فعال';
    $('connection-title').textContent = !known ? 'حساب را تأیید کنید' : count ? 'اتصال برقرار است' : 'هنوز تونل فعالی ندارید';
    $('connection-description').textContent = !known ? 'برای مشاهده وضعیت، اطلاعات پروکسی خود را وارد کنید.' : count ? `${count} تونل فعال در این ورودی` : 'با ایجاد اتصال در برنامه‌تان، وضعیت در اینجا نمایش داده می‌شود.';
    $('saved-route').textContent = known ? routeLabel(data.Route || '') : 'تأیید نشده';
    $('account-status').textContent = known ? 'در دسترس' : 'نیاز به تأیید';
    $('route-action').textContent = known ? 'تغییر مسیر' : 'تأیید حساب';
    $('exit-count').textContent = `${rows.length} مسیر`;
    $('no-stats').textContent = known ? 'هنوز آمار ترافیکی برای این IP ثبت نشده است.' : 'آمار پس از تأیید حساب نمایش داده می‌شود.';
    displayStats(known ? data.Stats : null);
    $('main-exit').hidden = !rows.length;
    const best = rows.reduce((result, row) => !result || row.Count > result.Count ? row : result, null);
    $('main-region').textContent = best ? displayRegion(best.Region) : '';
    $('main-ip').textContent = best?.IP || '';
    $('main-protocol').textContent = best?.Protocol || '';
    $('main-latency').textContent = best?.LatencyMS > 0 ? `${best.LatencyMS} ms` : '—';
    $('extra-exits').textContent = `${rows.length} مسیر فعال`;
    const rendered = rows.map(exit => {
      const row = $('exit-card').content.firstElementChild.cloneNode(true);
      for (const field of row.querySelectorAll('[data-v]')) {
        const key = field.dataset.v;
        let value = exit[key];
        if (key === 'LatencyMS') value = value > 0 ? value + ' ms' : '—';
        if (key === 'Region') value = value && value !== 'unknown' ? displayRegion(value) : '—';
        if (key === 'Service') value = serviceLabels[value] || '—';
        if (key === 'Behavior') value = behaviorLabels[value] || '—';
        field.textContent = value ?? '—';
      }
      return row;
    });
    if (!rendered.length) {
      const empty = document.createElement('p');
      empty.className = 'empty-notice';
      empty.textContent = known ? 'در این ورودی تونل فعالی ندارید.' : 'برای مشاهده خروجی‌ها حساب پروکسی را تأیید کنید.';
      rendered.push(empty);
    }
    exits.replaceChildren(...rendered);
    if (known && !editing && lastRoute !== data.Route) syncSelection(data.Route || '');
    if (known) lastRoute = data.Route || '';
    if (!known && wasKnown) {
      editing = false;
      syncSelection('');
      lastRoute = '';
      showTab('route-settings', true);
    }
    wasKnown = known;
  }
  async function refresh() {
    try {
      if (document.hidden) return;
      const url = new URL('/', location.origin);
      url.searchParams.set('listener', live.dataset.listener);
      url.searchParams.set('live', '1');
      const response = await fetch(url, {cache:'no-store', credentials:'same-origin'});
      if (!response.ok) throw Error();
      display(await response.json());
      status.hidden = true;
      status.textContent = '';
    } catch {
      status.hidden = false;
      status.textContent = 'دریافت وضعیت تازه ممکن نشد؛ اطلاعات نمایش‌داده‌شده ممکن است قدیمی باشد.';
    } finally {
      setTimeout(refresh, 5000);
    }
  }
  refresh();
})();
