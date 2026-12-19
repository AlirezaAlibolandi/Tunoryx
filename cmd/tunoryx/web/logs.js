'use strict';
let logTab='traffic',logCursor=0,logPrevious=[],logSearch='',logClient='',logStatus='',logLive=false,logStream=null,logRevision=null,logUpdating=false;
function stopLogStream(){if(logStream){logStream.close();logStream=null}logRevision=null}
function startLogStream(){if(logStream||page!=='logs')return;logStream=new EventSource('/api/logs/stream');logStream.addEventListener('revision',e=>{if(logRevision!==null&&logRevision!==e.data&&page==='logs'&&logLive&&!logCursor&&!document.hidden&&!detail.open&&!root.contains(document.activeElement)&&!logUpdating){logUpdating=true;render(true).finally(()=>logUpdating=false)}logRevision=e.data});logStream.onerror=()=>{if(page==='logs'&&logLive)tell(logText('Live log stream disconnected; reconnecting.','ارتباط زنده لاگ قطع شد؛ اتصال مجدد.'))}}
function logText(en,fa){return document.documentElement.lang==='fa'?fa:en}
function logDetails(e){$('detail-title').textContent=logText('Log details','جزئیات لاگ');const values={};for(const [k,v] of Object.entries(e)){if(k!=='trace')values[k]=k==='time'?date(v):String(v)}const nodes=[kv(values)];if(e.trace?.length)nodes.push(panel(logText('Routing trace','ردیابی مسیریابی'),table(['Route','Config','Exit IP','Status'],e.trace.map(x=>[x.route,x.proxy_id,x.exit_ip,x.status]))));$('detail-body').replaceChildren(...nodes);if(!detail.open)detail.showModal()}
async function logsPage(){
 const tabs=el('div',undefined,'toolbar');
 for(const [id,en,fa] of [['traffic','Traffic logs','لاگ ترافیک'],['live','Live Connections','اتصالات زنده'],['system','System logs','لاگ سیستم'],['audit','Audit logs','لاگ مدیریتی'],['analytics','Destination analytics','آمار مقصدها'],['settings','Log settings','تنظیمات لاگ']])tabs.append(button(logText(en,fa),()=>{if(customDirty&&!localizedConfirm('Discard unsaved settings?'))return;customDirty=false;logTab=id;logCursor=0;logPrevious=[];logSearch='';logClient='';logStatus='';return render()},id===logTab?'primary':''));
 try {
 if(logTab==='live'){stopLogStream();return [tabs,...await connections()]}
 if(logTab==='settings'){stopLogStream();return [tabs,await logSettingsPanel()]}
 const settings=await api('/api/settings/logs');
 if(logTab==='analytics'){stopLogStream();const d=await api('/api/logs/statistics');return [tabs,metrics([[logText('Sample size','تعداد نمونه'),n(d.sample)],[logText('Unique destinations','مقصد یکتا'),n(d.unique)],[logText('Failed','ناموفق'),n(d.failed)],[logText('Total traffic','مصرف'),size(d.bytes)]]),panel(logText('Destination analytics','آمار مقصدها'),el('p',logText('Based on the latest 1,000 stored connections.','بر اساس حداکثر هزار اتصال اخیر.'),'muted'),table(['Destination','Connections','Traffic'],d.destinations.map(x=>[x.name,n(x.connections),size(x.bytes)])),iconAction('Refresh','refresh',()=>render()))]}
 const params=new URLSearchParams({q:logSearch,client:logClient,status:logStatus,before:String(logCursor)}),data=await api('/api/logs/'+logTab+'?'+params),input=el('input');input.placeholder=logText('Search logs','جستجوی لاگ‌ها');input.value=logSearch;
 const clientInput=el('input');clientInput.placeholder=logText('Client IP','IP کلاینت');clientInput.value=logClient;const state=el('select');for(const v of ['','CLOSED','COMPLETED','BLOCKED','AUTH_FAILED','TIMEOUT','DNS_FAILED','NO_HEALTHY_PROXY','CONNECTION_FAILED','INVALID_REQUEST','CANCELED']){const o=el('option',v||logText('All statuses','همه وضعیت‌ها'));o.value=v;state.append(o)}state.value=logStatus;
 const search=()=>{logSearch=input.value;logClient=clientInput.value.trim();logStatus=state.value;logCursor=0;logPrevious=[];return render()};input.onkeydown=clientInput.onkeydown=e=>{if(e.key==='Enter')search()};state.onchange=search;
 const live=el('input');live.type='checkbox';live.checked=logLive;live.onchange=()=>{logLive=live.checked;if(logLive)startLogStream();else stopLogStream()};const liveLabel=el('label');liveLabel.append(live,el('span',logText('Live refresh','به‌روزرسانی زنده')));
 const toolbar=el('div',undefined,'toolbar');toolbar.append(input);if(logTab==='traffic')toolbar.append(clientInput,state);toolbar.append(button(logText('Search','جستجو'),search),iconAction('Refresh','refresh',()=>render()),liveLabel);
 for(const format of ['json','csv']){const a=el('a',format.toUpperCase());a.href='/api/logs/export?'+new URLSearchParams({kind:logTab,format,q:logSearch,client:logClient,status:logStatus,before:String(logCursor)});a.download='logs.'+format;toolbar.append(a)}
 if(logTab!=='audit'&&!logClient&&!logSearch&&!logStatus)toolbar.append(iconAction(logText('Clear logs','پاک‌سازی لاگ‌ها'),'trash',async()=>{if(confirm(logText('Delete stored logs?','لاگ‌های ذخیره‌شده حذف شوند؟'))){await api('/api/logs/'+logTab,'DELETE');logCursor=0;logPrevious=[];await render()}},'danger-button'));
 const rows=data.items.map(e=>logTab==='traffic'?[date(e.time),e.username||e.client,e.destination,e.route,e.exit_ip,e.status,size(e.downloaded||0),size(e.uploaded||0),iconAction('Details','eye',()=>logDetails(e))]:[date(e.time),e.level||e.status,e.category,e.message,iconAction('Details','eye',()=>logDetails(e))]);
 const headers=logTab==='traffic'?['Time','Client','Destination','Route','Exit IP','Status','Download','Upload','Details']:['Time','Status','Category','Message','Details'];
 const prev=button('Previous',()=>{logCursor=logPrevious.pop()||0;return render()});prev.disabled=!logPrevious.length;const next=button('Next',()=>{logPrevious.push(logCursor);logCursor=data.next;return render()});next.disabled=!data.next;
 const notes=[];if(logClient)notes.push(actions(el('span',logClient),button(logText('Clear client filter','حذف فیلتر کلاینت'),()=>{logClient='';logCursor=0;logPrevious=[];return render()}))); if(logTab==='traffic'&&!settings.traffic_logging)notes.push(el('p',logText('Traffic history is disabled in Settings → Logs.','تاریخچه مقصدها در تنظیمات لاگ غیرفعال است.'),'muted'));if(data.dropped)notes.push(el('p',logText('Dropped log events: ','رویدادهای ثبت‌نشده: ')+data.dropped,'error'));if(logLive)startLogStream();else stopLogStream();
 return [tabs,panel(logText('Log history','تاریخچه لاگ‌ها'),toolbar,...notes,table(headers,rows),actions(prev,next))];
 }catch(error){stopLogStream();return [tabs,panel(logText('Logs','لاگ‌ها'),el('p',error.message,'error'),button(logText('Retry','تلاش مجدد'),()=>render(),'primary'))]}
}
async function logSettingsPanel(){
 const s=await api('/api/settings/logs'),form=el('div',undefined,'custom-stack'),controls=[];
 for(const [key,en,fa] of [['traffic_logging','Traffic history','تاریخچه ترافیک'],['system_logging','System logs','لاگ سیستم'],['audit_logging','Audit logs','لاگ مدیریتی'],['routing_trace','Routing trace','ردیابی مسیریابی']]){const i=el('input');i.type='checkbox';i.checked=s[key];controls.push([key,i]);const l=el('label');l.append(i,el('span',logText(en,fa)));form.append(l)}
 for(const [key,en,fa,min,max] of [['retention_days','Traffic retention (days)','نگهداری ترافیک (روز)',1,90],['max_storage_mb','Storage target (MB)','حجم هدف (مگابایت)',10,1024]]){const i=el('input');i.type='number';i.min=min;i.max=max;i.required=true;i.value=s[key];controls.push([key,i]);const l=el('label');l.append(el('span',logText(en,fa)),i);form.append(l)}
 const level=el('select');for(const v of ['DEBUG','INFO','WARN','ERROR']){const o=el('option',v);o.value=v;level.append(o)}level.value=s.log_level;controls.push(['log_level',level]);const l=el('label');l.append(el('span',logText('System log level','سطح لاگ سیستم')),level);form.append(l);
 form.addEventListener('input',()=>{customDirty=true});form.addEventListener('change',()=>{customDirty=true});
 form.append(el('p',logText('Traffic logging stores destination metadata. Enable only with user notice. No payloads or credentials are recorded.','لاگ ترافیک مقصد کاربران را ثبت می‌کند. فقط با اطلاع کاربران فعال شود. محتوا و رمز عبور ثبت نمی‌شود.'),'muted'));
 const save=button('Save changes',async()=>{for(const [key,i] of controls){if(!i.reportValidity())return;s[key]=i.type==='checkbox'?i.checked:i.type==='number'?Number(i.value):i.value}await api('/api/settings/logs','PATCH',s);customDirty=false;tell(logText('Log settings saved.','تنظیمات لاگ ذخیره شد.'))},'primary');return panel(logText('Logs','لاگ‌ها'),form,save);
}

async function settingsWithLogs(){
 const nativeTab=typeof sectionList!=='undefined'&&sectionList.some(x=>x[0]==='logs');
 if(nativeTab)return customSettingsPage();
 if(customSection==='logs')return [actions(button(logText('Back to settings','بازگشت به تنظیمات'),()=>openSettings('general'))),await logSettingsPanel()];
 const nodes=await customSettingsPage();
 const tabs=nodes[0]?.querySelector('.settings-tabs');
 const b=button(logText('Logs','لاگ‌ها'),()=>{if(customDirty&&!localizedConfirm('Discard unsaved settings?'))return;customDirty=false;openSettings('logs')},'settings-tab');
 b.type='button';b.id='settings-tab-logs';b.setAttribute('role','tab');b.setAttribute('aria-selected','false');
 if(tabs)tabs.append(b);else nodes.push(actions(b));
 return nodes;
}
