(() => {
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
  function show(mode) {
    picker.replaceChildren(...lists.get(mode));
    if (previous.has(mode)) picker.value = previous.get(mode);
    choice.hidden = mode === 'auto';
    label.textContent = labels[mode] || 'مسیر دلخواه';
  }
  for (const radio of methods.querySelectorAll('input')) {
    radio.disabled = !lists.has(radio.value);
    radio.checked = modeOf(selected) === radio.value;
    radio.addEventListener('change', () => {
      previous.set(modeOf(picker.value), picker.value);
      show(radio.value);
      if (radio.value !== 'auto' && !previous.has(radio.value)) picker.selectedIndex = -1;
      picker.required = radio.value !== 'auto';
    });
  }
  show(modeOf(selected));
  methods.hidden = false;
  const live = document.getElementById('live-info');
  const saved = document.getElementById('saved-route');
  const exits = document.getElementById('current-exits');
  const status = document.createElement('small');
  live.append(status);
  const radios = Array.from(methods.querySelectorAll('input'));
  let editing = false;
  let lastRoute = selected;
  methods.addEventListener('change', () => { editing = true; });
  picker.addEventListener('change', () => { editing = true; });

  function routeLabel(value) {
    if (!value) return 'خودکار';
    const [mode, id] = value.split(':');
    return (labels[mode] || 'مسیر') + ' · ' + (mode === 'node' ? id.slice(0,10) : id);
  }

  function syncSelection(value) {
    const mode = modeOf(value);
    if (!lists.has(mode)) lists.set(mode, []);
    const nodes = lists.get(mode);
    if (value && !nodes.some(node => node.value === value || Array.from(node.children).some(item => item.value === value))) {
      nodes.push(new Option(routeLabel(value), value));
    }
    previous.set(mode, value);
    show(mode);
    picker.required = mode !== 'auto';
    for (const radio of radios) {
      radio.checked = radio.value === mode;
      radio.disabled = !lists.has(radio.value);
    }
  }

  async function refresh() {
    try {
      if (document.hidden) return;
      const url = new URL('/', location.origin);
      url.searchParams.set('listener', live.dataset.listener);
      url.searchParams.set('live','1');
      const response = await fetch(url, {cache:'no-store'});
      if (!response.ok) throw Error();
      const data = await response.json();
      status.textContent = '';
      saved.textContent = data.Known ? routeLabel(data.Route) : 'نیاز به تأیید حساب';
      if (!data.Known) {
        exits.textContent = 'برای مشاهدهٔ اتصال‌های حساب، بخش «تأیید حساب و تنظیم مسیر» را باز کنید.';
        return;
      }
      if (lastRoute !== data.Route && !editing) syncSelection(data.Route);
      lastRoute = data.Route;
      const rows = (data.Exits || []).map(exit => {
        const row = document.querySelector('#exit-card').content.firstElementChild.cloneNode(true);
        for (const field of row.querySelectorAll('[data-v]')) {
          const key = field.dataset.v;
          let value = exit[key];
          if (key === 'LatencyMS') value = value > 0 ? value + ' ms' : '—';
          if (key === 'Region' && value === 'unknown') value = '—';
          field.textContent = value || '—';
        }
        return row;
      });
      exits.replaceChildren(...(rows.length ? rows : ['تونل فعالی از این دستگاه روی این ورودی ثبت نشده است.']));
    } catch {
      status.textContent = 'دریافت وضعیت تازه ممکن نشد؛ اطلاعات نمایش‌داده‌شده ممکن است قدیمی باشد.';
    } finally {
      setTimeout(refresh, 5000);
    }
  }
  refresh();

})();
