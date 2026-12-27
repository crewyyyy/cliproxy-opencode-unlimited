(() => {
  'use strict';

  const API_BASE = '/v0/management/plugins/cliproxy-opencode-unlimited';
  const state = {
    mgmtKey: '',
    status: null,
    pool: null,
    stale: false,
    testing: false,
    testTimer: null,
    editingFamily: '',
    busy: false,
    pendingMode: '',
    readStatus: null,
    readLists: null,
  };

  const $ = (id) => document.getElementById(id);

  function escapeHTML(value) {
    return String(value ?? '')
      .replace(/&/g, '&amp;')
      .replace(/</g, '&lt;')
      .replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;')
      .replace(/'/g, '&#39;');
  }

  function tryReadManagementKey() {
    try {
      const cached = sessionStorage.getItem('oe-mgmt-key') || sessionStorage.getItem('km-mgmt-key');
      if (cached) return cached;
    } catch (_) {}
    try {
      const raw = localStorage.getItem('cli-proxy-auth');
      if (!raw) return '';
      let jsonText = raw;
      if (raw.startsWith('enc::v2::') || raw.startsWith('enc::v1::')) {
        const v1 = raw.startsWith('enc::v1::');
        const binary = atob(raw.slice(9));
        const bytes = new Uint8Array(binary.length);
        for (let i = 0; i < binary.length; i++) bytes[i] = binary.charCodeAt(i);
        const key = new TextEncoder().encode(v1
          ? `cli-proxy-api-webui::secure-storage|${window.location.host}|${navigator.userAgent}`
          : `cli-proxy-api-webui::secure-storage|${window.location.host}`);
        const decoded = new Uint8Array(bytes.length);
        for (let i = 0; i < bytes.length; i++) decoded[i] = bytes[i] ^ key[i % key.length];
        jsonText = new TextDecoder().decode(decoded);
      }
      const parsed = JSON.parse(jsonText);
      const key = parsed?.state?.managementKey || parsed?.managementKey || '';
      return typeof key === 'string' ? key.trim() : '';
    } catch (_) {
      return '';
    }
  }

  function syncTheme() {
    try {
      const parentTheme = window.parent?.document?.documentElement?.getAttribute('data-theme');
      if (parentTheme === 'dark' || parentTheme === 'white') {
        document.documentElement.setAttribute('data-theme', parentTheme);
        return;
      }
    } catch (_) {}
    try {
      const raw = localStorage.getItem('cli-proxy-theme');
      const parsed = raw ? JSON.parse(raw) : null;
      const theme = parsed?.state?.theme || parsed?.theme || '';
      if (theme === 'dark' || theme === 'white') document.documentElement.setAttribute('data-theme', theme);
      else document.documentElement.removeAttribute('data-theme');
    } catch (_) {}
  }

  async function apiFetch(path, options = {}) {
    const headers = Object.assign({ Authorization: `Bearer ${state.mgmtKey}` }, options.headers || {});
    if (options.body && !headers['Content-Type']) headers['Content-Type'] = 'application/json';
    const response = await fetch(`${API_BASE}${path}`, { ...options, headers });
    const text = await response.text();
    let data = null;
    try { data = text ? JSON.parse(text) : null; } catch (_) {}
    if (!response.ok) {
      const message = data?.error?.message || data?.error || `HTTP ${response.status}`;
      const err = new Error(String(message));
      err.status = response.status;
      throw err;
    }
    return data;
  }

  function toast(message, error = false) {
    const item = document.createElement('div');
    item.className = `toast${error ? ' is-error' : ''}`;
    item.textContent = message;
    $('toast-stack').appendChild(item);
    window.setTimeout(() => item.remove(), 3500);
  }

  function showUnlock(message = '') {
    state.mgmtKey = '';
    state.readStatus?.abort();
    state.readLists?.abort();
    state.lastSwitch = undefined;
    $('pool-input').value = '';
    try { sessionStorage.removeItem('oe-mgmt-key'); } catch (_) {}
    $('app-view').hidden = true;
    $('unlock-view').hidden = false;
    $('unlock-error').textContent = message;
    $('unlock-error').hidden = !message;
  }

  const statusLabels = {
    direct: ['Напрямую', 'neutral'], empty: ['Нет прокси', 'neutral'],
    checking: ['Проверка', 'warn'], healthy: ['Работает', 'active'],
    degraded: ['Есть ошибки', 'warn'], unreachable: ['Не отвечает', 'danger'],
    stale: ['Нет связи с панелью', 'warn'],
  };
  const reasons = {
    ping: 'Прокси не ответил на проверку.', errors: 'Ошибка соединения через прокси.',
    probe_response: 'Сервис проверки вернул некорректный ответ.',
    family_mismatch: 'Тип выходного адреса не совпадает с выбранным пулом.',
    save_failed: 'Не удалось сохранить новый маршрут. Проверьте доступ к файлам плагина.',
  };

  function text(id, value) {
    const el = $(id);
    if (el.textContent !== String(value)) el.textContent = value;
  }

  function formatTime(value) {
    const date = new Date(value);
    if (!value || !Number.isFinite(date.getTime()) || date.getFullYear() < 2000) return '—';
    return date.toLocaleTimeString('ru-RU', { hour: '2-digit', minute: '2-digit', second: '2-digit' });
  }

  function age(value) {
    if (!value || !Number.isFinite(Date.parse(value))) return '—';
    const seconds = Math.max(0, Math.floor((Date.now() - Date.parse(value)) / 1000));
    if (seconds < 60) return `${seconds} с назад`;
    if (seconds < 3600) return `${Math.floor(seconds / 60)} мин назад`;
    return formatTime(value);
  }

  function familyName(family) {
    return family === 'ipv6' ? 'IPv6' : family === 'ipv4' ? 'IPv4' : '';
  }

  function renderRoute() {
    const s = state.status || {};
    const h = s.health || {};
    const direct = s.route_mode === 'direct';
    const hasPool = !s.pool_error && s.pool_counts?.[s.active_family] > 0;
    $('route-mode').closest('.route-band').classList.toggle('is-direct', direct);
    for (const button of $('route-mode').querySelectorAll('[data-mode]')) {
      const active = s.route_mode === button.dataset.mode;
      button.classList.toggle('active', active);
      button.setAttribute('aria-pressed', String(active));
      button.disabled = !s.route_mode || state.stale || state.busy || (!active && button.dataset.mode === 'proxy_pool' && !hasPool);
    }
    $('btn-rotate').hidden = direct;
    const enabled = !direct && Boolean(s.active_proxy);
    const mode = state.stale ? 'stale' : direct ? 'direct' : !enabled ? 'empty' : h.state;
    const [label, tone] = statusLabels[mode] || statusLabels.checking;
    $('route-status').className = `badge is-${tone}`;
    text('status-label', state.pendingMode && !state.stale ? 'Переключение…' : label);
    text('header-meta', state.stale ? (state.synced ? `Данные на ${formatTime(state.synced)}` : 'Данные недоступны') : 'Обновление каждые 2 с');
    $('route-node').classList.toggle('mono', enabled);
    text('route-node', direct ? 'Прямой выход из CLIProxy' : s.active_proxy || (state.stale ? 'Нет данных' : 'Маршрут не выбран'));
    text('route-family', enabled ? familyName(s.active_family) : '');
    $('measurements').hidden = !enabled;
    text('route-latency', h.latency_ms == null ? '—' : `${h.latency_ms} мс`);
    text('route-checked', age(h.checked_at));
    $('route-checked').title = formatTime(h.checked_at);
    text('route-failures', h.consecutive_errors ?? '—');
    $('route-failures').classList.toggle('has-errors', h.consecutive_errors > 0);
    let note = reasons[h.reason] || '';
    if (state.stale) note = 'Не удалось обновить состояние. Повторяем подключение…';
    else if (s.pool_error) note = 'Сохранённый пул недоступен. Проверьте настройки плагина.';
    else if (mode === 'empty') note = 'Добавьте прокси или выберите непустой пул.';
    else if (mode === 'unreachable' && h.reason !== 'save_failed') note += ' Нет доступной замены. Проверки продолжаются.';
    text('route-note', note);
    $('route-note').className = `notice ${tone === 'danger' ? 'is-error' : 'warning'}`;
    $('btn-rotate').disabled = !enabled || !s.auto_swap || state.busy || state.stale;
    renderCheckButton();
    $('btn-refresh-models').disabled = (!enabled && !direct) || state.busy;

    const auto = enabled && s.auto_swap;
    text('rotation-mode', direct ? 'Отключено' : auto ? 'Включено' : 'Нет резерва');
    $('rotation-mode').className = `badge is-${auto ? 'active' : 'neutral'}`;
    text('rotation-note', direct ? (hasPool
      ? 'Фоновые проверки отключены. Пул сохранён, его можно проверить вручную.'
      : 'Чтобы включить прокси, добавьте адреса или выберите непустой пул.') : auto
      ? 'Смена после 11 ошибок подряд или одного пропущенного пинга. Проверка каждые 30 с, ожидание ответа — 5 с.'
      : 'Для автоматической смены нужны хотя бы два прокси в одном пуле.');
    const last = h.last_switch;
    $('last-switch').hidden = !last || direct;
    if (last && !direct) {
      text('switch-time', formatTime(last.at));
      $('switch-time').dateTime = last.at;
      text('switch-route', `${last.from} → ${last.to}`);
      text('switch-reason', last.reason === 'ping' ? 'Нет ответа на пинг' : '11 ошибок подряд');
      if (state.lastSwitch !== undefined && state.lastSwitch !== last.at) toast(`Автопереключение: ${last.to}`);
    }
    if (state.status) state.lastSwitch = last?.at || '';
  }

  function renderCheckButton() {
    const running = Boolean(state.testing || state.pool?.testing);
    const hasEntries = Object.values(state.pool?.pools || {}).some(pool => pool.entries?.length);
    $('btn-test-route').disabled = !hasEntries || running || state.stale || state.busy;
    $('btn-test-route').setAttribute('aria-busy', String(running));
    text('check-label', running ? 'Проверяем…' : 'Проверить все');
  }

  function probeDetails(probe) {
    const statuses = {
      healthy: ['Доступен', 'ok'],
      unreachable: ['Не отвечает', 'error'],
      invalid: ['Сбой проверки', 'warn'],
      mismatch: [probe?.exit_ip?.includes(':') ? 'Выход IPv6' : 'Выход IPv4', 'warn'],
    };
    const [label, tone] = statuses[probe?.state] || ['Не проверен', 'unknown'];
    const latency = Number.isFinite(probe?.latency_ms) ? `${probe.latency_ms} мс` : '—';
    return `<div class="node-check">
      <span class="node-state is-${tone}"><span class="badge-dot" aria-hidden="true"></span>${label}</span>
      <span class="node-latency">${latency}</span>
      <span class="node-time" title="Время последней проверки">${formatTime(probe?.checked_at)}</span>
    </div>`;
  }

  function renderPool() {
    if (!state.pool) return;
    renderCheckButton();
    const s = state.status || {};
    const family = state.editingFamily;
    const entries = state.pool.pools?.[family]?.entries || [];
    for (const button of $('family-switch').querySelectorAll('[data-family]')) {
      const key = button.dataset.family;
      button.setAttribute('aria-pressed', String(key === family));
      button.classList.toggle('active', key === family);
      text(`count-${key}`, state.pool.pools?.[key]?.count || 0);
    }
    const pooled = s.route_mode === 'proxy_pool';
    $('btn-activate').hidden = !s.route_mode || !entries.length || s.active_family === family;
    text('btn-activate', `${pooled ? 'Использовать' : 'Выбрать пул'} ${familyName(family)}`);
    text('import-label', `Прокси ${familyName(family)} — по одному на строку`);
    text('pool-feedback', pooled && family !== s.active_family ? `После добавления будет выбран пул ${familyName(family)}.` : 'Логин и пароль не отображаются в списке.');
    $('pool-empty').hidden = entries.length > 0;
    const available = entries.filter(entry => entry.probe?.state === 'healthy').length;
    const checked = entries.filter(entry => entry.probe).length;
    text('probe-result', !entries.length ? '' : state.pool.testing ? 'Проверяем оба пула…'
      : checked < entries.length ? `Проверено: ${checked} из ${entries.length}` : `Доступно: ${available} из ${entries.length}`);
    const key = JSON.stringify([entries, s.health?.proxy_id, s.active_family, s.route_mode, family]);
    if (key === state.poolKey) return;
    state.poolKey = key;
    const focusID = document.activeElement?.dataset.id;
    $('pool-list').innerHTML = entries.map((entry) => {
      const active = pooled && entry.id === s.health?.proxy_id;
      const scheme = { auto: 'Авто', http: 'HTTP CONNECT', socks5: 'SOCKS5' }[entry.scheme] || 'Авто';
      const endpoint = escapeHTML(entry.endpoint);
      const role = active ? '<span class="current">Активный</span>' : pooled && s.active_family === family ? 'Резерв' : 'В пуле';
      const exit = entry.probe?.exit_ip;
      return `<div class="pool-row" role="listitem">
        <div class="pool-node">
          <span class="mono">${endpoint}</span>
          <span class="pool-meta">${role} · ${scheme}</span>
          ${exit ? `<div class="node-exit">Выход: ${escapeHTML(exit)}</div>` : ''}
        </div>
        ${probeDetails(entry.probe)}
        <button class="btn btn-ghost btn-icon remove-proxy" type="button" data-id="${escapeHTML(entry.id)}" aria-label="Удалить прокси ${endpoint}" title="Удалить прокси"><svg aria-hidden="true"><use href="#remove"/></svg></button>
      </div>`;
    }).join('');
    if (focusID) {
      const target = Array.from($('pool-list').querySelectorAll('button')).find(b => b.dataset.id === focusID);
      (target || $('btn-add')).focus({ preventScroll: true });
    }
  }

  function renderModels(catalog) {
    const models = catalog.Models || catalog.models || [];
    const updated = formatTime(catalog.UpdatedAt || catalog.updated_at);
    text('model-count', models.length);
    text('model-updated', catalog.Err || catalog.error ? 'Не удалось обновить каталог' : updated === '—' ? 'Локальный каталог' : `Обновлено в ${updated}`);
    $('model-empty').hidden = models.length > 0;
    const key = JSON.stringify(models);
    if (key === state.catalogKey) return;
    state.catalogKey = key;
    $('model-list').innerHTML = models.map((model) => {
      const id = model.ID || model.id || '';
      const display = model.DisplayName || model.display_name || model.Name || model.name || id;
      const context = model.ContextLength || model.context_length;
      const detail = display !== id ? `<span class="model-id mono">${escapeHTML(id)}</span>` : '';
      return `<div class="model-row" role="listitem"><div class="model-name">${escapeHTML(display)}${detail}</div><span class="model-limit" title="Контекст в токенах">${context ? `${Number(context).toLocaleString('ru-RU')} ток.` : ''}</span></div>`;
    }).join('');
  }

  function expired(err) {
    if (err.status !== 401 && err.status !== 403) return false;
    showUnlock('Ключ управления неверный или сессия истекла.');
    return true;
  }

  async function refreshStatus(force = false) {
    if (!state.mgmtKey || (state.readStatus && !force)) return;
    state.readStatus?.abort();
    const ctrl = state.readStatus = new AbortController();
    const timer = setTimeout(() => ctrl.abort(), 5000);
    try {
      const status = await apiFetch('/status', { signal: ctrl.signal });
      if (ctrl !== state.readStatus || !state.mgmtKey) return;
      if (!status?.route_mode) throw new Error('Нет состояния');
      const changed = status.health?.proxy_id !== state.status?.health?.proxy_id ||
        status.active_family !== state.status?.active_family || status.route_mode !== state.status?.route_mode;
      state.status = status;
      state.synced = Date.now();
      state.stale = false;
      if (changed) {
        renderPool();
        if (state.pool && !force) refreshLists(true);
      }
      renderRoute();
    } catch (err) {
      if (ctrl !== state.readStatus || !state.mgmtKey || expired(err)) return;
      state.stale = true;
      renderRoute();
    } finally {
      clearTimeout(timer);
      if (ctrl === state.readStatus) state.readStatus = null;
    }
  }

  async function refreshLists(force = false, poolOnly = false) {
    if (!state.mgmtKey || (state.readLists && !force)) return;
    clearTimeout(state.testTimer);
    state.readLists?.abort();
    const ctrl = state.readLists = new AbortController();
    const timer = setTimeout(() => ctrl.abort(), 6000);
    try {
      const paths = poolOnly ? ['/pool'] : ['/pool', '/models'];
      await Promise.all(paths.map(async path => {
        try {
          const data = await apiFetch(path, { signal: ctrl.signal });
          if (ctrl !== state.readLists || !state.mgmtKey) return;
          if (path === '/pool') {
            state.pool = data;
            if (!state.editingFamily) state.editingFamily = data.active_family || 'ipv6';
            text('pool-warning', '');
            renderPool();
            if (data.testing && document.visibilityState === 'visible') {
              state.testTimer = setTimeout(() => refreshLists(false, true), 750);
            }
          } else renderModels(data);
        } catch (err) {
          if (ctrl !== state.readLists || !state.mgmtKey || expired(err)) return;
          if (path === '/pool') text('pool-warning', 'Не удалось обновить список прокси.');
          else text('model-updated', 'Не удалось загрузить каталог.');
        }
      }));
    } finally {
      clearTimeout(timer);
      if (ctrl === state.readLists) state.readLists = null;
    }
  }

  const refresh = () => Promise.all([refreshStatus(true), refreshLists(true)]);
  function showApp() {
    $('unlock-view').hidden = true;
    $('app-view').hidden = false;
    refresh();
  }

  async function mutate(path, method, payload, message) {
    if (state.busy) return false;
    state.busy = true;
    state.pendingMode = payload.route_mode || '';
    const controls = document.querySelectorAll('#pool-form button, #pool-form textarea, #pool-form select, .pool-tools button, .remove-proxy, #btn-add');
    controls.forEach(button => button.disabled = true);
    renderRoute();
    try {
      await apiFetch(path, { method, body: JSON.stringify(payload) });
      await refresh();
      // The host saves PATCH /config before it asynchronously reloads the plugin.
      if (state.pendingMode) {
        const deadline = Date.now() + 8000;
        while (state.mgmtKey && (state.stale || state.status?.route_mode !== state.pendingMode)) {
          if (Date.now() >= deadline) {
            toast('Настройка сохранена, но смена режима ещё не подтверждена.', true);
            return false;
          }
          await new Promise(resolve => setTimeout(resolve, 350));
          await refreshStatus(true);
        }
        if (!state.mgmtKey) return false;
      }
      toast(message);
      return true;
    } catch (err) {
      if (!expired(err)) toast(path === '/pool' && method === 'POST' ? 'Не удалось добавить прокси. Проверьте формат строк.' : 'Операция не выполнена. Обновите данные и повторите попытку.', true);
      return false;
    } finally {
      controls.forEach(button => button.disabled = false);
      state.pendingMode = '';
      state.busy = false;
      renderRoute();
    }
  }

  function toggleImport(open) {
    $('pool-form').hidden = !open;
    $('btn-add').setAttribute('aria-expanded', String(open));
    if (open) $('pool-input').focus();
    else {
      $('pool-input').value = '';
      $('btn-add').focus();
    }
  }

  async function testAll() {
    if (state.testing || state.pool?.testing) return;
    state.testing = true;
    renderCheckButton();
    try {
      await apiFetch('/pool/test', { method: 'POST', body: JSON.stringify({ all: true }) });
      await refreshLists(true, true);
    } catch (err) {
      if (!expired(err)) toast('Не удалось запустить проверку прокси. Попробуйте ещё раз.', true);
    } finally {
      state.testing = false;
      renderCheckButton();
    }
  }

  function bindEvents() {
    $('unlock-form').addEventListener('submit', async (event) => {
      event.preventDefault();
      const key = $('unlock-key').value.trim();
      if (!key) return;
      state.mgmtKey = key;
      $('unlock-submit').disabled = true;
      try {
        await apiFetch('/status');
        try { sessionStorage.setItem('oe-mgmt-key', key); } catch (_) {}
        $('unlock-key').value = '';
        showApp();
      } catch (err) {
        showUnlock('Не удалось открыть панель. Проверьте подключение и ключ управления.');
      } finally {
        $('unlock-submit').disabled = false;
      }
    });
    $('btn-refresh-all').onclick = async () => {
      $('btn-refresh-all').disabled = true;
      try { await refresh(); } finally { $('btn-refresh-all').disabled = false; }
    };
    $('btn-refresh-models').onclick = () => mutate('/models/refresh', 'POST', {}, 'Каталог обновлён');
    $('route-mode').onclick = async event => {
      const button = event.target.closest('button[data-mode]');
      if (!button || button.disabled || state.busy) return;
      const mode = button.dataset.mode;
      if (mode === state.status?.route_mode) return;
      await mutate('/config', 'PATCH', { route_mode: mode }, mode === 'direct' ? 'Прокси отключён' : 'Прокси включён');
      if (document.activeElement === document.body) button.focus({ preventScroll: true });
    };
    $('btn-rotate').onclick = () => mutate('/pool/rotate', 'POST', { family: state.status.active_family }, 'Прокси сменён');
    $('btn-test-route').onclick = testAll;
    $('family-switch').onclick = event => {
      const button = event.target.closest('button[data-family]');
      if (!button || state.busy) return;
      state.editingFamily = button.dataset.family;
      renderPool();
    };
    $('btn-activate').onclick = () => mutate('/settings', 'PUT', { active_family: state.editingFamily }, 'Активный пул изменён');
    $('btn-add').onclick = () => toggleImport($('pool-form').hidden);
    $('btn-cancel').onclick = () => toggleImport(false);
    $('pool-form').onkeydown = event => {
      if (event.key === 'Escape' && !state.busy) toggleImport(false);
    };
    $('pool-form').onsubmit = async event => {
      event.preventDefault();
      const entries = $('pool-input').value.trim();
      if (!entries || !state.editingFamily) return;
      const added = await mutate('/pool', 'POST', { family: state.editingFamily, scheme: $('proxy-scheme').value, entries }, 'Прокси добавлены');
      if (added) toggleImport(false);
    };
    $('pool-list').onclick = event => {
      const button = event.target.closest('button.remove-proxy[data-id]');
      if (!button || state.busy) return;
      const label = button.closest('.pool-row').querySelector('.mono').textContent;
      if (window.confirm(`Удалить прокси ${label} из пула?`)) mutate('/pool', 'DELETE', { family: state.editingFamily, id: button.dataset.id }, 'Прокси удалён');
    };
    const visible = () => document.visibilityState === 'visible' && !$('app-view').hidden;
    window.setInterval(() => { if (visible()) refreshStatus(); }, 2000);
    window.setInterval(() => { if (visible() && !state.busy) refreshLists(); }, 7000);
    document.addEventListener('visibilitychange', () => { if (visible()) refresh(); });
    try {
      if (window.parent !== window) new MutationObserver(syncTheme).observe(window.parent.document.documentElement, { attributes: true, attributeFilter: ['data-theme'] });
    } catch (_) {}
  }

  syncTheme();
  state.mgmtKey = tryReadManagementKey();
  bindEvents();
  if (state.mgmtKey) showApp();
  else showUnlock();
})();
