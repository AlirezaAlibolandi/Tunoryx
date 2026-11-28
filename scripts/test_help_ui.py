from pathlib import Path
from playwright.sync_api import sync_playwright
import json, re, base64, os, tempfile
root=Path(__file__).resolve().parents[1]/'cmd/tunoryx/web'
output=Path(os.environ.get('TUNORYX_HELP_TEST_OUTPUT', tempfile.gettempdir()))
output.mkdir(parents=True,exist_ok=True)
policy=dict(mode='balanced',maxPerIP=32,idleSeconds=900,stickySeconds=600,stickyKey='',reuseSeconds=0,maxLatencyMS=0,minMbps=0,protocols=[],allowIPs=[],denyIPs=[],sources=[],weights=[25,20,30,15,5,5])
source=dict(ID='s1',Name='Example source',Host='example.com',State='ready',Progress=dict(Total=3,Healthy=2,Failed=1,Unique=2,Pending=0,Checking=0),LastRefresh='2026-11-28T12:00:00Z')
proxy=dict(ID='abcdef0123456789',Protocol='vless',IP='192.0.2.10',Status='healthy',Latency=100,Speed=200000,SpeedAt='2026-11-28T12:00:00Z',DownloadRate=0,UploadRate=0,Active=1,Server='example.com',Port=443,Downloaded=0,Uploaded=0)
cfg=dict(version=1,profiles=[dict(id='telegram',name='Telegram',policy=policy)],listeners=[dict(id='l1',name='Browser',host='127.0.0.1',port=7891,protocol='mixed',profile='telegram',enabled=True,auth=False,users=[],maxConnections=32,bandwidthMbps=0)],users=[dict(username='tester',hasPassword=True,enabled=True,profile='',maxConnections=32,expires='',quotaMiB=0,bandwidthMbps=0)],rules=[dict(name='Example rule',type='suffix',value='example.com',profile='telegram',listener='',enabled=True)],health=dict(probeURL='',maximumLatencyMS=0,passiveThreshold=1,intervalSeconds=300,timeoutSeconds=15,dialSeconds=9,attempts=4,maxBackoffSeconds=3600,passive=True,autoSpeed=True),resources=dict(mode='auto',cacheCapacity=128,cpuPercent=100,workers=64,budgetPercent=15,capacityMbps=0,paused=False),sources={})
network=dict(proxyHost='127.0.0.1',proxyPort=7890,dashboardHost='127.0.0.1',dashboardPort=9090)
fixtures={'/api/auth/status':{'setupRequired':False},'/api/settings/network':dict(active=network,configured=network,restartRequired=False,startupOverride=False),'/api/customization':cfg,'/api/sources':[source],'/api/status':{},'/api/settings/proxy':dict(enabled=True,username='tunoryx',host='127.0.0.1',port=7890),'/api/settings/routing':dict(mode='balanced'),'/api/customization/usage':[],'/api/customization/history':[],'/api/leases':{},'/api/customization/listeners':[],'/api/proxies':dict(items=[proxy],total=1),'/api/proxies/'+proxy['ID']:proxy,'/api/proxies/'+proxy['ID']+'/sources':[source],'/api/ips':dict(items=[],total=0),'/api/connections':[],'/api/sources/s1':source}
with sync_playwright() as pw:
 b=pw.chromium.launch(executable_path=os.environ.get('CHROMIUM_PATH') or None,headless=True,args=['--no-sandbox']); page=b.new_page(viewport={'width':1440,'height':1000});page.set_default_timeout(4500);errors=[];writes=[];page.on('pageerror',lambda e:errors.append(str(e)))
 def load(file):
  html=re.sub(r'<script[^>]*></script>|<link[^>]*>','',(root/file).read_text()).replace('/assets/logo.png','data:image/png;base64,'+base64.b64encode((root/'logo.png').read_bytes()).decode()).replace('/assets/brand-banner.png','data:image/png;base64,'+base64.b64encode((root/'brand-banner.png').read_bytes()).decode());page.set_content(html);page.add_style_tag(content=(root/'style.css').read_text());page.evaluate("""data=>{Object.defineProperty(window,'localStorage',{configurable:true,value:{getItem:()=>null,setItem:()=>{}}});window.testWrites=[];window.EventSource=class{addEventListener(){}close(){}};window.fetch=async(path,opt={})=>{if(opt.method&&opt.method!=='GET')testWrites.push(path);return new Response(JSON.stringify(data[path.split('?')[0]]||{}),{status:path==='/api/login'?401:200,headers:{'Content-Type':'application/json'}})}}""",fixtures)
  page.add_script_tag(content=(root/'i18n-fa.js').read_text());page.add_script_tag(content=(root/'i18n.js').read_text());page.add_script_tag(content=(root/'help.js').read_text());page.evaluate("document.dispatchEvent(new Event('DOMContentLoaded'))")
  if file=='index.html':
   page.add_script_tag(content=(root/'custom.js').read_text());page.add_script_tag(content=(root/'clients.js').read_text());page.add_script_tag(content=(root/'app.js').read_text())
  else:page.add_script_tag(content=(root/'login.js').read_text())
 load('index.html');page.get_by_role('button',name='Help: Unique healthy IPs',exact=True).wait_for()
 def openhelp(name,scope=None):
  trigger=(scope or page).get_by_role('button',name='Help: '+name,exact=True).first;trigger.click();page.locator('#contextual-help[open]').wait_for();assert page.locator('#help-description').inner_text();assert page.locator('.help-footer').count()==0;return trigger
 def closehelp():
  page.keyboard.press('Escape');page.locator('#contextual-help[open]').wait_for(state='hidden')
 def nav(name):
  page.locator('#nav [data-page='+name+']').click()
 def section(name):
  page.locator('.custom-menu > button').filter(has=page.locator('strong',has_text=re.compile('^'+re.escape(name)+'$'))).click()
 openhelp('Unique healthy IPs');closehelp();assert page.get_by_role('button',name='Help: Sign out',exact=True).count()==0;nav('settings');page.locator('.custom-menu').wait_for();section('Routing policy');page.get_by_role('heading',name='Routing policy',exact=True).wait_for();openhelp('Selection policy');assert page.locator('.help-options dt').count()==11;closehelp()
 section('General');page.locator('#proxy-auth-enabled').wait_for();before=page.locator('#proxy-auth-enabled').is_checked();openhelp('Require proxy authentication');closehelp();assert page.locator('#proxy-auth-enabled').is_checked()==before
 page.get_by_role('button',name='Advanced',exact=True).click();page.locator('.custom-menu').get_by_text('Routing profiles',exact=True).wait_for();section('Routing profiles');assert page.get_by_role('button',name='Help: Validate',exact=True).count()==0;assert page.get_by_role('button',name='Help: Discard',exact=True).count()==0;page.locator('summary').filter(has_text='Telegram').click();openhelp('Selection policy');assert page.locator('.help-options dt').count()==11;assert not page.evaluate('customDirty');page.screenshot(path=str(output/'Tunoryx-help-desktop.png'));closehelp();assert not page.evaluate('customDirty')
 for name,heading in [('Listeners','Proxy listeners'),('Routing rules','Ordered routing rules'),('Proxy users','Proxy users'),('IP leases','Exclusive IP leases'),('Health checks','Health and recovery'),('Resource governor','Resource governor'),('Subscriptions','Subscription policies'),('Configuration','Configuration management')]:
  section(name);page.get_by_role('heading',name=heading,exact=True).wait_for();openhelp(heading);closehelp()
  for summary in page.locator('#content summary').all():summary.click()
  missing=page.locator('.custom-field:not(:has(.help-trigger))').count();assert missing==0,(name,missing)
  if name=='Health checks':
   inp=page.get_by_role('checkbox',name='Passive failure quarantine',exact=True);checked=inp.is_checked();openhelp('Passive failure quarantine');closehelp();assert inp.is_checked()==checked;assert not page.evaluate('customDirty')
 nav('toolbox');page.get_by_role('heading',name='Network toolbox',exact=True).wait_for();openhelp('Test');assert page.locator('.help-options dt').count()==7;closehelp();assert page.locator('.custom-field:not(:has(.help-trigger))').count()==0
 nav('proxies');page.get_by_role('button',name='abcdef0123',exact=True).click();page.locator('#details[open]').wait_for();openhelp('Test download speed',page.locator('#details'));closehelp();assert page.locator('#details[open]').count()==1;page.locator('#close').click();
 for name in ['sources','ips','connections','engine','import']:
  nav(name);page.locator('#content .panel').first.wait_for();assert page.locator('#content h2 .help-trigger').count()>0,name
 nav('settings');page.locator('.custom-menu').wait_for();section('Health checks');page.get_by_role('heading',name='Health and recovery').wait_for();page.set_viewport_size({'width':390,'height':844});openhelp('Failover attempts');page.screenshot(path=str(output/'Tunoryx-help-mobile.png'));assert page.evaluate('document.documentElement.scrollWidth<=innerWidth');closehelp()
 assert not page.evaluate('testWrites')
 page=b.new_page(viewport={'width':390,'height':844});page.on('pageerror',lambda e:errors.append(str(e)));load('login.html');openhelp('Dashboard password');closehelp();assert page.get_by_role('button',name='Help: Sign in',exact=True).count()==0;assert not page.evaluate('testWrites');page.locator('#username').fill('admin');page.locator('#password').fill('dummy');page.get_by_role('button',name='Sign in',exact=True).click();page.get_by_text('Sign in failed.',exact=False).wait_for();assert page.evaluate('testWrites')==['/api/login']
 assert not errors,errors;print('Browser fixture PASS: every settings section, dropdowns, nested modal, keyboard, mobile, login; no unintended mutations.');b.close()
