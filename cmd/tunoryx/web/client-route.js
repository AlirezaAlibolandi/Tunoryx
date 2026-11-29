(() => {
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
  const labels = {region: 'کشور مسیر', proto: 'پروتکل اتصال', node: 'کانفیگ پروکسی'};
  const modeOf = value => value.split(':')[0] || 'auto';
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
    choice.hidden = mode === 'auto';
    picker.required = mode !== 'auto';
    label.textContent = labels[mode] || 'مسیر دلخواه';
  }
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
  picker.addEventListener('change', () => { editing = true; });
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
  function routeLabel(value) {
    if (!value) return 'خودکار';
    const index = value.indexOf(':');
    const mode = index < 0 ? value : value.slice(0, index);
    const id = index < 0 ? '' : value.slice(index + 1);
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
  const volume = bytes => {
    let n = Math.max(0, Number(bytes) || 0);
    for (const unit of ['B', 'KiB', 'MiB', 'GiB', 'TiB']) {
      if (n < 1024 || unit === 'TiB') return `${n.toFixed(1)} ${unit}`;
      n /= 1024;
    }
  };
  function displayStats(stats) {
    for (const element of document.querySelectorAll('[data-stats]')) element.hidden = !stats;
    for (const element of document.querySelectorAll('[data-stat]')) {
      if (!stats) { element.textContent = ''; continue; }
      const key = element.dataset.stat;
      const value = stats[key];
      element.textContent = key === 'Active' ? String(value ?? 0) : key.endsWith('Mbps') ? Number(value || 0).toFixed(1) : volume(value);
    }
    $('no-stats').hidden = !!stats;
    $('usage-empty').hidden = !!stats;
    $('quota-limited').hidden = !stats || !(stats.MonthlyLimit > 0);
    $('quota-unlimited').hidden = !stats || stats.MonthlyLimit > 0;
    $('quota-progress').value = stats ? stats.MonthlyPercent : 0;
  }
  function display(data) {
    const known = data.Known === true;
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
