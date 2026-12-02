'use strict';
(() => {
    const dictionary = window.TunoryxPersian || {};
    const originals = new WeakMap(), attributes = new WeakMap();
    const key = 'tunoryx.language';
    let language = 'en', timeZone = 'UTC';
    try { if (localStorage.getItem(key) === 'fa') language = 'fa'; } catch {}
    const patterns = [
        [/^Revision (\d+) · Changes are validated before applying$/, m => `نسخه ${m[1]} · تغییرات پیش از اعمال اعتبارسنجی می‌شوند`],
        [/^Rule (\d+)$/, m => `قانون ${m[1]}`],
        [/^(.+:\d+) · (Enabled|Disabled)$/, m => `${m[1]} · ${translate(m[2])}`],
        [/^Help: (.+)$/, m => 'راهنما: ' + translate(m[1])],
        [/^Available options \((\d+)\)$/, m => `گزینه‌های موجود (${m[1]})`],
        [/^Minimum (.+)$/, m => 'حداقل ' + m[1]],
        [/^Maximum (.+)$/, m => 'حداکثر ' + m[1]],
        [/^Last refresh: (.+)$/, m => 'آخرین دریافت: ' + m[1]],
        [/^Subscription (.+)$/, m => 'اشتراک ' + m[1]],
        [/^Exit IP (.+)$/, m => 'IP خروجی ' + m[1]],
        [/^Available: (.+)$/, m => 'در دسترس: ' + m[1]],
        [/^Added (.+); unsupported (.+)$/, m => `افزوده‌شده: ${m[1]}؛ پشتیبانی‌نشده: ${m[2]}`],
        [/^Reset cumulative usage and quota for (.+)\?$/, m => `مصرف و سهمیه ${m[1]} صفر شود؟`],
        [/^Restore revision (.+)\?$/, m => `نسخه ${m[1]} بازیابی شود؟`],
        [/^(\d+[–-]\d+) of (.+)$/, m => `${m[1]} از ${m[2]}`]
    ];
    const persianParts = new Intl.DateTimeFormat('en-US-u-ca-persian-nu-latn', {timeZone:'UTC',year:'numeric',month:'numeric',day:'numeric'});
    const formatters = new Map();
    function parseDate(value) {
        if (!value || (typeof value === 'string' && value.startsWith('0001'))) return null;
        const d = new Date(value);
        return Number.isFinite(+d) ? d : null;
    }
    function formatDate(value, kind='full') {
        const d = parseDate(value);
        if (!d) return '—';
        const key = language + ':' + kind + ':' + timeZone;
        if (!formatters.has(key)) {
            const locale = language === 'fa' ? 'fa-IR-u-ca-persian' : 'en-GB-u-ca-gregory';
            const options = kind === 'hour' ? {hour:'2-digit',minute:'2-digit',timeZone} : kind === 'day' ? {month:'2-digit',day:'2-digit',timeZone} : kind === 'day-full' || kind==='utc-day' ? {year:'numeric',month:'2-digit',day:'2-digit',timeZone:kind==='utc-day'?'UTC':timeZone} : kind === 'hour-detail' ? {year:'numeric',month:'2-digit',day:'2-digit',hour:'2-digit',minute:'2-digit',timeZone,timeZoneName:'shortOffset'} : {year:'numeric',month:'2-digit',day:'2-digit',hour:'2-digit',minute:'2-digit',second:'2-digit',timeZone:kind==='utc-full'?'UTC':timeZone};
            formatters.set(key,new Intl.DateTimeFormat(locale,{...options,hourCycle:'h23'}));
        }
        return formatters.get(key).format(d);
    }
    function setTimeZone(value) {
        const next = String(value || 'UTC');
        new Intl.DateTimeFormat('en',{timeZone:next});
        if(next===timeZone)return;
        timeZone=next;
        formatters.clear();
        localize(document.documentElement);
    }
    function zonedParts(d) {
        const key='parts:'+timeZone;
        if(!formatters.has(key))formatters.set(key,new Intl.DateTimeFormat('en-GB-u-ca-gregory-nu-latn',{timeZone,year:'numeric',month:'numeric',day:'numeric',hour:'2-digit',minute:'2-digit',second:'2-digit',hourCycle:'h23'}));
        const p=Object.fromEntries(formatters.get(key).formatToParts(d).map(x=>[x.type,x.value]));
        return [+p.year,+p.month,+p.day,+p.hour,+p.minute,+p.second];
    }
    function localDateKey(d=new Date()) {
        const [year,month,day]=zonedParts(d);
        return `${String(year).padStart(4,'0')}-${String(month).padStart(2,'0')}-${String(day).padStart(2,'0')}`;
    }
    function dateElement(value,kind='full') {
        const node=document.createElement('time');
        const d=parseDate(value);
        if(d){node.dateTime=d.toISOString();node.dataset.calendarKind=kind;}
        node.dir='ltr';node.textContent=formatDate(value,kind);
        return node;
    }
    function solarParts(d) {
        const p=Object.fromEntries(persianParts.formatToParts(d).map(x=>[x.type,x.value]));
        return [+p.year,+p.month,+p.day];
    }
    function civilDay(y,m,d) {
        const date=new Date(0);date.setUTCFullYear(y,m-1,d);date.setUTCHours(0,0,0,0);return date;
    }
    function solarToCivil(y,m,d) {
        if(y<1||y>9377||m<1||m>12||d<1||d>31)return null;
        const start=+civilDay(y+621,1,1), target=y*10000+m*100+d;
        let low=0,high=460;
        while(low<=high){const mid=Math.floor((low+high)/2),dt=new Date(start+mid*86400000),[a,b,c]=solarParts(dt),n=a*10000+b*100+c;if(n===target)return dt;if(n<target)low=mid+1;else high=mid-1;}
        return null;
    }
    const asciiDigits=value=>value.replace(/[۰-۹٠-٩]/g,c=>String(c.charCodeAt(0)-(c.charCodeAt(0)>=1776?1776:1632)));
    const pad=value=>String(value).padStart(2,'0');
    function editorText(value,lang,utc) {
        const d=parseDate(value);if(!d)return '';
        const [y,m,day,h,min,sec]=utc?[d.getUTCFullYear(),d.getUTCMonth()+1,d.getUTCDate(),d.getUTCHours(),d.getUTCMinutes(),d.getUTCSeconds()]:zonedParts(d);
        const parts=lang==='fa'?solarParts(civilDay(y,m,day)):[y,m,day];
        const text=String(parts[0]).padStart(4,'0')+'/'+pad(parts[1])+'/'+pad(parts[2])+' '+pad(h)+':'+pad(min)+':'+pad(sec);
        return lang==='fa'?text.replace(/\d/g,c=>'۰۱۲۳۴۵۶۷۸۹'[+c]):text;
    }
    function parseEditor(value,lang,utc) {
        if(!value.trim())return '';
        const match=asciiDigits(value.trim()).match(/^(\d{4})[/-](\d{1,2})[/-](\d{1,2})[ T](\d{1,2}):(\d{2})(?::(\d{2}))?$/);
        if(!match)return null;
        const [y,m,d,h,min,sec]=match.slice(1).map(x=>Number(x||0));
        if(y<1||m<1||m>12||d<1||d>31||h>23||min>59||sec>59)return null;
        const civil=lang==='fa'?solarToCivil(y,m,d):civilDay(y,m,d);
        if(!civil||civil.getUTCFullYear()>9999)return null;
        const [cy,cm,cd]=[civil.getUTCFullYear(),civil.getUTCMonth(),civil.getUTCDate()];
        if(lang!=='fa'&&(cy!==y||cm!==m-1||cd!==d))return null;
        const result=civilDay(cy,cm+1,cd);
        result.setUTCHours(h,min,sec,0);
        if(utc)return result.toISOString();
        const desired=[cy,cm+1,cd,h,min,sec], wall=+result, offsets=new Set();
        for(const hour of [-36,-24,-12,0,12,24,36]) {
            const sample=new Date(wall+hour*3600000), [sy,sm,sd,sh,smin,ss]=zonedParts(sample), local=civilDay(sy,sm,sd);
            local.setUTCHours(sh,smin,ss,0);
            offsets.add(+local-+sample);
        }
        const matches=[...offsets].map(offset=>new Date(wall-offset)).filter(candidate=>zonedParts(candidate).every((part,i)=>part===desired[i]));
        return matches.length===1?matches[0].toISOString():null;
    }
    function dateInput(value,utc=false,change=()=>{}) {
        const input=document.createElement('input');input.type='text';input.dir='ltr';input.autocomplete='off';input.dataset.calendarEditor='';
        let renderedLanguage=language, renderedZone=timeZone, iso=value||'', rendered=editorText(iso,language,utc), invalid=false;
        if(iso&&!parseDate(iso)){rendered=iso;invalid=true;}
        input.value=rendered;
        const validate=()=>{input.setCustomValidity(invalid?(language==='fa'?'تاریخ و ساعت معتبر و بدون ابهام وارد کنید.':'Enter a valid, unambiguous date and time.'):'');};
        const placeholder=()=>{input.placeholder=language==='fa'?'۱۴۰۵/۰۹/۰۷ ۱۵:۳۰':'2026/11/28 15:30';};
        input.addEventListener('input',()=>{const parsed=parseEditor(input.value,renderedLanguage,utc);invalid=parsed===null;if(!invalid)iso=parsed;rendered=input.value;validate();change(invalid?'invalid':iso);});
        input.syncCalendarLanguage=()=>{if(renderedLanguage===language&&(utc||renderedZone===timeZone))return;renderedZone=timeZone;if(!invalid){rendered=editorText(iso,language,utc);input.value=rendered;renderedLanguage=language;}else{renderedLanguage=language;}placeholder();validate();};
        input.isoValue=()=>{if(invalid)throw Error(language==='fa'?'تاریخ و ساعت معتبر و بدون ابهام وارد کنید.':'Enter a valid, unambiguous date and time.');return iso;};
        placeholder();validate();return input;
    }
    function translate(value) {
        if (language !== 'fa' || typeof value !== 'string') return value;
        const trimmed = value.trim();
        if (!trimmed) return value;
        let result = Object.hasOwn(dictionary, trimmed) ? dictionary[trimmed] : undefined;
        if (result === undefined) for (const [pattern, format] of patterns) { const match = trimmed.match(pattern); if (match) { result = format(match); break; } }
        return result === undefined ? value : value.replace(trimmed, () => result);
    }
    function rawText(node) {
        if (node.nodeType === Node.TEXT_NODE) {
            const entry = originals.get(node);
            return entry && entry.rendered === node.data ? entry.raw : node.data;
        }
        return Array.from(node.childNodes, rawText).join('');
    }
    function rawAttr(node, name) {
        const value = node.getAttribute(name);
        const entry = attributes.get(node)?.get(name);
        return entry && entry.rendered === value ? entry.raw : value;
    }
    function localizeText(node) {
        if (!node.parentElement || node.parentElement.closest('script,style,code,[data-no-i18n],time[data-calendar-kind]')) return;
        const raw = rawText(node);
        const rendered = translate(raw);
        originals.set(node, {raw, rendered});
        if (node.data !== rendered) node.data = rendered;
    }
    function localizeAttrs(node) {
        if (node.closest('[data-no-i18n]')) return;
        if(node.dataset.calendarKind && node.dateTime){const value=formatDate(node.dateTime,node.dataset.calendarKind);if(node.textContent!==value)node.textContent=value;}
        if(node.dataset.calendarTitle){const value=formatDate(node.dataset.calendarTitle,node.dataset.calendarTitleKind||'utc-full')+' · '+node.dataset.calendarTitleSuffix;if(node.title!==value)node.title=value;}
        if(node.syncCalendarLanguage)node.syncCalendarLanguage();
        let map = attributes.get(node);
        if (!map) { map = new Map(); attributes.set(node,map); }
        for (const name of ['placeholder','aria-label','title','alt']) {
            if (!node.hasAttribute(name) || (name==='title'&&node.dataset.calendarTitle) || (name==='placeholder'&&node.syncCalendarLanguage)) continue;
            const raw = rawAttr(node,name), rendered = translate(raw);
            map.set(name,{raw,rendered});
            if (node.getAttribute(name) !== rendered) node.setAttribute(name,rendered);
        }
    }
    function localize(root) {
        if (root.nodeType === Node.TEXT_NODE) { localizeText(root); return; }
        if (!(root instanceof Element)) return;
        if (root.closest('script,style,code,[data-no-i18n]')) return;
        localizeAttrs(root);
        const walker = document.createTreeWalker(root, NodeFilter.SHOW_ELEMENT | NodeFilter.SHOW_TEXT);
        let node;
        while ((node = walker.nextNode())) {
            if (node.nodeType === Node.TEXT_NODE) localizeText(node);
            else localizeAttrs(node);
        }
    }
    function setLanguage(next) {
        language = next === 'fa' ? 'fa' : 'en';
        try { localStorage.setItem(key, language); } catch {}
        document.documentElement.lang = language;
        document.documentElement.dir = language === 'fa' ? 'rtl' : 'ltr';
        localize(document.documentElement);
        for (const select of document.querySelectorAll('[data-language-picker]')) select.value = language;
    }
    function setup() {
        for (const select of document.querySelectorAll('[data-language-picker]')) select.addEventListener('change', () => setLanguage(select.value));
        setLanguage(language);
        new MutationObserver(records => {
            for (const record of records) {
                if (record.type === 'characterData') localizeText(record.target);
                else if (record.type === 'attributes') localizeAttrs(record.target);
                else for (const node of record.addedNodes) localize(node);
            }
        }).observe(document.documentElement,{subtree:true,childList:true,characterData:true,attributes:true,attributeFilter:['placeholder','aria-label','title','alt']});
    }
    window.TunoryxI18n = {t:translate,rawText,rawAttr,setLanguage,setTimeZone,formatDate,localDateKey,dateElement,dateInput,get timeZone(){return timeZone;},get language(){return language;}};
    document.documentElement.lang = language;
    document.documentElement.dir = language === 'fa' ? 'rtl' : 'ltr';
    document.addEventListener('DOMContentLoaded',setup);
})();
