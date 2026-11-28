from pathlib import Path
from playwright.sync_api import sync_playwright
import base64, json, os, re, tempfile
from datetime import datetime, timezone

root=Path(__file__).resolve().parents[1]/'cmd/tunoryx/web'
output=Path(os.environ.get('TUNORYX_HELP_TEST_OUTPUT',tempfile.gettempdir()))
output.mkdir(parents=True,exist_ok=True)
now=datetime.now(timezone.utc).isoformat().replace('+00:00','Z')
policy=dict(name='Crawler server',blocked=False,profile='crawler',maxConnections=24,downloadMbps=20,uploadMbps=5,dailyMiB=2048,monthlyMiB=51200,expires='')
usage=dict(downloaded=510000000,uploaded=42000000)
client=dict(ip='192.168.1.12',policy=policy,effective=policy,group='Development',approved=True,firstSeen=now,lastSeen=now,downloaded=12800000000,uploaded=1400000000,today=usage,month=dict(downloaded=12800000000,uploaded=1400000000),active=8,attempts=48,established=45,failed=3,downloadRate=1200000,uploadRate=120000,exitCount=2)
other={**client,'ip':'192.168.1.15','policy':{**policy,'name':'Laptop'},'active':0,'downloadRate':0,'uploadRate':0,'group':'','downloaded':210000000,'uploaded':4000000,'today':dict(downloaded=20000000,uploaded=1000000)}
fixtures={'/api/status':{},'/api/settings/proxy':dict(enabled=True,username='tunoryx',host='0.0.0.0',client_addresses=['192.168.1.20:7890']),'/api/settings/network':{},'/api/customization':dict(profiles=[dict(id='crawler',name='Crawler')]),'/api/clients':dict(items=[client,other],total=2,clients=2,online=1,active=8,today=552000000),'/api/client-groups':dict(admission='auto',groups=[]),'/api/clients/'+client['ip']:dict(client=client,hours={now[:13]:usage},days={now[:10]:usage},exits={'192.0.2.10':{**usage,'connections':4,'lastSeen':now,'lastProtocol':'vless','lastProxyID':'abcdef0123456789'}},connections=[])}
with sync_playwright() as pw:
 b=pw.chromium.launch(executable_path=os.environ.get('CHROMIUM_PATH') or None,headless=True,args=['--no-sandbox'])
 page=b.new_page(viewport={'width':1440,'height':1000});page.set_default_timeout(5000);errors=[];page.on('pageerror',lambda e:errors.append(str(e)));page.on('dialog',lambda d:d.accept())
 html=re.sub(r'<script[^>]*></script>|<link[^>]*>','',(root/'index.html').read_text()).replace('/assets/logo.png','data:image/png;base64,'+base64.b64encode((root/'logo.png').read_bytes()).decode())
 page.set_content(html);page.add_style_tag(content=(root/'style.css').read_text());page.evaluate('''data=>{Object.defineProperty(window,'localStorage',{configurable:true,value:{getItem:k=>window.testStorage?.[k]??null,setItem:(k,v)=>{(window.testStorage??={})[k]=v}}});window.testWrites=[];window.EventSource=class{addEventListener(){}close(){}};window.fetch=async(path,opt={})=>{let key=decodeURIComponent(path.split('?')[0]);if(opt.method==='PUT'){const body=JSON.parse(opt.body);testWrites.push({key,body});if(key==='/api/client-groups')data[key]=body;else data[key].client.policy=body.policy;return new Response(null,{status:204})}return new Response(JSON.stringify(data[key]||{}),{status:200,headers:{'Content-Type':'application/json'}})}}''',fixtures)
 for name in ['i18n-fa.js','i18n.js','help.js']:page.add_script_tag(content=(root/name).read_text())
 page.evaluate("document.dispatchEvent(new Event('DOMContentLoaded'))")
 for name in ['custom.js','clients.js','app.js']:page.add_script_tag(content=(root/name).read_text())
 page.locator('#nav [data-page=clients]').click();page.locator('.client-table tbody tr').first.wait_for();assert page.locator('.client-table tbody tr').count()==2;page.locator('.client-table th[aria-sort]').first.locator('button').click();page.wait_for_function("document.querySelector('.client-table th[aria-sort=descending] button')?.textContent.includes('Client')");assert page.locator('#client-sort').input_value()=='name'
 page.screenshot(path=str(output/'Tunoryx-clients-en.png'))
 page.locator('[data-language-picker]').select_option('fa');page.wait_for_function("document.querySelector('#heading').textContent.includes('کلاینت‌ها')")
 assert page.locator('.client-table time').first.inner_text().find('۱۴')>=0
 page.screenshot(path=str(output/'Tunoryx-clients-fa.png'))
 page.locator('[data-language-picker]').select_option('en');page.get_by_role('button',name='Open client',exact=True).first.click();page.locator('.client-detail-tabs').wait_for();assert page.locator('#details').is_visible();assert page.locator('.client-history .client-bar').count()==24;page.screenshot(path=str(output/'Tunoryx-client-profile-en.png'))
 page.get_by_role('combobox',name='History period').select_option('week');assert page.locator('.client-history .client-bar').count()==7
 page.locator('[data-language-picker]').select_option('fa');assert '۱۴' in page.locator('.client-profile-summary time').first.inner_text();assert '۱۴' in page.locator('.client-bar-track').first.get_attribute('title');page.locator('[data-language-picker]').select_option('en')
 page.get_by_role('button',name='Connections and exits',exact=True).click();assert page.get_by_text('192.0.2.10',exact=True).is_visible()
 page.get_by_role('button',name='Client policy',exact=True).click();page.get_by_role('textbox',name='Display name',exact=True).fill('Updated client')
 page.evaluate("tick({});tick({});tick({})");page.wait_for_timeout(100);assert page.get_by_role('textbox',name='Display name',exact=True).input_value()=='Updated client'
 page.locator('[data-language-picker]').select_option('fa');page.locator('[data-calendar-editor]').fill('۱۴۰۵/۰۹/۰۷ ۱۵:۳۰');expected=page.evaluate("new Date(2026,10,28,15,30).toISOString()");page.locator('[data-language-picker]').select_option('en');page.get_by_role('button',name='Save client settings',exact=True).click();page.wait_for_function("testWrites.length===1");assert page.evaluate('testWrites[0].body.policy.name')=='Updated client';assert page.evaluate('testWrites[0].body.policy.expires')==expected
 page.locator('#details #close').click();page.get_by_role('button',name='Client groups',exact=True).click();page.get_by_role('button',name='Add group',exact=True).click();page.get_by_role('textbox',name='Display name',exact=True).fill('Lab');page.get_by_role('textbox',name='Client networks (CIDR)',exact=True).fill('192.168.1.0/24');page.get_by_role('button',name='Save groups',exact=True).click();page.wait_for_function('testWrites.length===2');assert page.evaluate('testWrites[1].body.groups[0].networks[0]')=='192.168.1.0/24'
 page.get_by_role('button',name='Clients',exact=True).last.click();page.locator('.client-table tbody tr').first.wait_for();page.locator('[data-language-picker]').select_option('fa');page.set_viewport_size({'width':390,'height':844});page.wait_for_timeout(100);assert page.evaluate('document.documentElement.scrollWidth<=innerWidth');page.screenshot(path=str(output/'Tunoryx-clients-mobile.png'),full_page=True)
 assert not errors,errors
 print('Clients UI fixture PASS: list, Persian, traffic history, exits, policy save, group save, live refresh preserves form, mobile.');b.close()
