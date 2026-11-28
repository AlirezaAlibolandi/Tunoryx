from pathlib import Path
from playwright.sync_api import sync_playwright
import base64
import os
import re
import tempfile

root = Path(__file__).resolve().parents[1] / 'cmd/tunoryx/web'
output = Path(os.environ.get('TUNORYX_AUTH_TEST_OUTPUT', tempfile.gettempdir()))
output.mkdir(parents=True, exist_ok=True)

with sync_playwright() as pw:
    browser = pw.chromium.launch(executable_path=os.environ.get('CHROMIUM_PATH') or None, headless=True, args=['--no-sandbox'])
    errors = []

    def load(setup_required, language='en'):
        page = browser.new_page(viewport={'width':1280, 'height':1000})
        page.on('pageerror', lambda error: errors.append(str(error)))
        html = re.sub(r'<script[^>]*></script>|<link[^>]*>', '', (root / 'login.html').read_text())
        for image in ['logo.png', 'brand-banner.png']:
            html = html.replace('/assets/' + image, 'data:image/png;base64,' + base64.b64encode((root / image).read_bytes()).decode())
        page.set_content(html)
        page.add_style_tag(content=(root / 'style.css').read_text())
        page.evaluate('''([required,language])=>{
            window.testStorage={'tunoryx.language':language};
            Object.defineProperty(window,'localStorage',{configurable:true,value:{getItem:k=>testStorage[k]??null,setItem:(k,v)=>testStorage[k]=v}});
            window.testWrites=[];
            window.fetch=async(path,opt={})=>{
                if(path==='/api/auth/status')return new Response(JSON.stringify({setupRequired:required}),{headers:{'Content-Type':'application/json'}});
                testWrites.push({path,body:JSON.parse(opt.body),headers:opt.headers});
                return new Response('denied',{status:401});
            };
        }''', [setup_required,language])
        for asset in ['i18n-fa.js','i18n.js','help.js','login.js']:
            page.add_script_tag(content=(root / asset).read_text())
        page.evaluate("document.dispatchEvent(new Event('DOMContentLoaded'))")
        return page

    page = load(True)
    page.get_by_role('heading', name='Create administrator account').wait_for()
    assert page.locator('.auth-brand img').evaluate('(img)=>img.complete && img.naturalWidth>0')
    assert page.locator('#password').get_attribute('minlength') == '6'
    page.locator('#username').fill('operator')
    page.locator('#password').fill('12345')
    page.locator('#confirmation').fill('12345')
    page.locator('#setup-code').fill('b' * 48)
    page.locator('#login').evaluate('(form)=>form.dispatchEvent(new Event("submit", {cancelable:true}))')
    page.get_by_text('Use at least 6 characters and at most 256 UTF-8 bytes.', exact=True).wait_for()
    assert not page.evaluate('testWrites')
    page.locator('#password').fill('six123')
    page.locator('#confirmation').fill('mismatch')
    page.locator('#setup-code').fill('b' * 48)
    page.locator('#auth-submit').click()
    page.get_by_text('Passwords do not match.', exact=True).wait_for()
    assert not page.evaluate('testWrites')
    page.locator('#confirmation').fill('six123')
    page.locator('#auth-submit').click()
    page.get_by_text('Invalid setup code. Read the current code on the server.', exact=True).wait_for()
    assert page.evaluate('testWrites[0].path') == '/api/setup'
    assert page.evaluate("testWrites[0].headers['X-Tunoryx-Request']") == '1'
    page.locator('[data-language-picker]').select_option('fa')
    page.get_by_role('heading', name='ایجاد حساب مدیر').wait_for()
    assert page.locator('html').get_attribute('dir') == 'rtl'
    assert page.locator('#username').input_value() == 'operator'
    assert page.locator('#password').input_value() == 'six123'
    page.locator('#setup-code').fill('')
    page.locator('#password').fill('')
    page.locator('#confirmation').fill('')
    page.locator('#error').evaluate("el=>el.textContent=''")
    page.set_viewport_size({'width':390,'height':844})
    assert page.evaluate('document.documentElement.scrollWidth <= innerWidth')
    page.screenshot(path=str(output / 'Tunoryx-first-run-fa.png'), full_page=True)
    page.close()
    page = load(False, 'fa')
    page.get_by_role('heading', name='به Tunoryx خوش آمدید').wait_for()
    assert page.locator('#setup-fields').is_hidden()
    assert page.locator('.auth-brand img').evaluate('(img)=>img.complete && img.naturalWidth>0')
    page.screenshot(path=str(output / 'Tunoryx-branded-login-fa.png'), full_page=True)
    page.locator('[data-language-picker]').select_option('en')
    page.locator('#username').fill('operator')
    page.locator('#password').fill('incorrect')
    page.get_by_role('button', name='Sign in', exact=True).click()
    page.get_by_text('Sign in failed. Check your credentials.', exact=True).wait_for()
    assert page.evaluate('testWrites[0].path') == '/api/login'
    assert page.evaluate("!('Code' in testWrites[0].body)")
    assert not errors, errors
    print('First-run browser fixture PASS: setup, validation, RTL, language switch, configured login.')
    browser.close()
