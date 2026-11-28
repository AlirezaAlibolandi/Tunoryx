from pathlib import Path
import os
from playwright.sync_api import sync_playwright

root = Path(__file__).resolve().parents[1] / 'cmd/tunoryx/web'
with sync_playwright() as pw:
    browser = pw.chromium.launch(executable_path=os.environ.get('CHROMIUM_PATH') or None, headless=True, args=['--no-sandbox'])
    page = browser.new_page(timezone_id='Asia/Tehran')
    errors = []
    page.on('pageerror', lambda error: errors.append(str(error)))
    page.set_content('<html><body><div id="test"></div></body></html>')
    page.evaluate("Object.defineProperty(window,'localStorage',{value:{getItem:()=>null,setItem:()=>{}}})")
    for name in ('i18n-fa.js', 'i18n.js'):
        page.add_script_tag(content=(root / name).read_text())
    page.evaluate("document.dispatchEvent(new Event('DOMContentLoaded'))")
    page.evaluate('''() => {
        const i=TunoryxI18n, host=document.querySelector('#test'), stamp='2026-03-21T12:30:45Z';
        window.changes=[];
        window.timeNode=i.dateElement(stamp,'utc-full');
        window.emptyNode=i.dateElement('0001-01-01T00:00:00Z');
        window.editor=i.dateInput(stamp,true,v=>changes.push(v));
        window.localEditor=i.dateInput(stamp);
        host.append(timeNode,emptyNode,editor,localEditor);
    }''')
    assert '2026' in page.evaluate('timeNode.textContent')
    assert page.evaluate('editor.value') == '2026/03/21 12:30:45'
    assert page.evaluate('localEditor.value') == '2026/03/21 16:00:45'
    page.evaluate("TunoryxI18n.setLanguage('fa')")
    assert '۱۴۰۵' in page.evaluate('timeNode.textContent')
    assert page.evaluate('editor.value') == '۱۴۰۵/۰۱/۰۱ ۱۲:۳۰:۴۵'
    assert page.evaluate('localEditor.value') == '۱۴۰۵/۰۱/۰۱ ۱۶:۰۰:۴۵'
    assert page.evaluate('emptyNode.textContent') == '—'
    assert page.evaluate('editor.isoValue()') == '2026-03-21T12:30:45Z'
    assert page.evaluate('changes.length') == 0
    page.locator('input').first.fill('۱۴۰۵/۰۹/۰۷ ۱۵:۳۰')
    assert page.evaluate('editor.isoValue()') == '2026-11-28T15:30:00.000Z'
    page.locator('input').nth(1).fill('۱۴۰۵/۰۹/۰۷ ۱۵:۳۰')
    assert page.evaluate('localEditor.isoValue()') == '2026-11-28T12:00:00.000Z'
    page.locator('input').first.fill('۱۴۰۴/۱۲/۳۰ ۱۲:۰۰')
    assert not page.evaluate('editor.checkValidity()')
    page.locator('input').first.fill('۱۴۰۳/۱۲/۳۰ ۱۲:۰۰')
    assert page.evaluate('editor.isoValue()') == '2025-03-20T12:00:00.000Z'
    page.evaluate("TunoryxI18n.setLanguage('en')")
    assert '2026' in page.evaluate('timeNode.textContent')
    assert page.evaluate('editor.value') == '2025/03/20 12:00:00'
    page.locator('input').first.fill('2026/02/30 12:00')
    assert not page.evaluate('editor.checkValidity()')
    page.locator('input').first.fill('')
    assert page.evaluate('editor.isoValue()') == ''
    assert not errors, errors
    browser.close()
    print('Calendar UI PASS: Gregorian/Persian live switch, UTC/local expiry, leap year, invalid dates, empty expiry.')
