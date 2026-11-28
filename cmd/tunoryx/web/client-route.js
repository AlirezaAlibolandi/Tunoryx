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
})();
