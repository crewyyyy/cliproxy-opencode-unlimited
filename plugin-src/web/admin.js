(() => {
  'use strict';

  const API_BASE = '/v0/management/plugins/opencode-egress';
  const state = {
    mgmtKey: '',
    status: null,
    pool: null,
    catalog: null,
    editingFamily: '',
    busy: false,
    poll: null,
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
    try { sessionStorage.removeItem('oe-mgmt-key'); } catch (_) {}
    $('app-view').hidden = true;
    $('unlock-view').hidden = false;
    $('unlock-error').textContent = message;
    $('unlock-error').hidden = !message;
  }

  function showApp() {
    $('unlock-view').hidden = true;
    $('app-view').hidden = false;
    if (!state.poll) state.poll = window.setInterval(() => {
      if (document.visibilityState === 'visible' && state.mgmtKey && !state.busy) loadAll(true);
    }, 7000);
  }

  function activePool() {
    return state.pool?.pools?.[state.editingFamily] || { family: state.editingFamily, count: 0, entries: [], active_index: 0 };
  }

  function activeRouteEntry() {
    const family = state.status?.active_family || 'ipv6';
    return state.pool?.pools?.[family]?.entries?.find((entry) => entry.active) || null;
  }

  function formatTime(value) {
    if (!value) return '—';
    const time = new Date(value);
    return Number.isNaN(time.getTime()) ? '—' : time.toLocaleTimeString('ru-RU', { hour: '2-digit', minute: '2-digit' });
  }

  function countdown(value) {
    const until = new Date(value || 0).getTime();
    if (!until || Number.isNaN(until) || until <= Date.now()) return 'Готова к смене';
    const seconds = Math.ceil((until - Date.now()) / 1000);
    const minutes = Math.floor(seconds / 60);
    const rest = seconds % 60;
    return minutes ? `Пауза ${minutes}м ${rest}с` : `Пауза ${rest}с`;
  }

  function renderRoute() {
    const status = state.status || {};
    const entry = activeRouteEntry();
    const configured = Boolean(status.api_key_configured);
    const ready = Boolean(configured && entry);
    $('route-family').textContent = String(status.active_family || 'ipv6').toUpperCase();
    $('route-node').textContent = entry?.endpoint || 'Добавьте proxy-узел';
    $('route-status').className = `badge ${ready ? 'is-active' : 'is-warn'}`;
    $('route-status').innerHTML = `<span class="badge-dot"></span>${ready ? 'Маршрут готов' : 'Нужна настройка'}`;
    if (!configured) {
      $('provider-status').textContent = 'Сохраните OpenCode API key в панели; значение останется только на сервере.';
    } else if (!entry) {
      $('provider-status').textContent = 'Ключ сохранён. В активном пуле нет proxy-узлов.';
    } else {
      $('provider-status').textContent = 'Ключ OpenCode сохранён; запросы идут только через выбранный proxy-пул.';
    }
    $('btn-rotate').disabled = !entry;
    $('btn-test-route').disabled = !entry;
    $('btn-refresh-models').disabled = !configured || !entry;
  }

  function renderFamilySwitch() {
    const counts = state.pool?.pools || {};
    for (const button of $('family-switch').querySelectorAll('button[data-family]')) {
      const family = button.dataset.family;
      const count = counts[family]?.count || 0;
      const active = family === state.editingFamily;
      button.setAttribute('aria-pressed', String(active));
      $(`count-${family}`).textContent = String(count);
    }
  }

  function renderPool() {
    const pool = activePool();
    $('pool-empty').hidden = pool.entries.length > 0;
    $('pool-list').innerHTML = pool.entries.map((entry) => `
      <div class="pool-row${entry.active ? ' is-current' : ''}">
        <div class="pool-node">
          <span class="mono">${escapeHTML(entry.endpoint)}</span>
          <div class="pool-meta">
            <span>${escapeHTML(String(entry.scheme || 'auto').toUpperCase())}</span>
          </div>
        </div>
        <span class="badge ${entry.active ? 'is-active' : 'is-neutral'}"><span class="badge-dot"></span>${entry.active ? 'Выбран' : 'В пуле'}</span>
        <div class="row-actions">
          <button class="btn btn-danger-soft btn-sm remove-proxy" type="button" data-id="${escapeHTML(entry.id)}" aria-label="Удалить proxy ${escapeHTML(entry.endpoint)}">Удалить</button>
        </div>
      </div>`).join('');
    renderFamilySwitch();
  }

  function renderOpenCodeKey() {
    const configured = Boolean(state.status?.api_key_configured);
    $('key-hint').textContent = configured
      ? 'Ключ сохранён на сервере и не отображается повторно.'
      : 'Введите OpenCode API key и сохраните его на сервере.';
    $('btn-clear-key').disabled = !configured;
  }

  function renderModels() {
    const models = state.catalog?.Models || state.catalog?.models || [];
    $('model-count').textContent = `${models.length} ${models.length === 1 ? 'модель' : 'моделей'}`;
    $('model-updated').textContent = state.catalog?.UpdatedAt || state.catalog?.updated_at
      ? `Обновлено ${formatTime(state.catalog.UpdatedAt || state.catalog.updated_at)}`
      : (state.catalog?.Err || state.catalog?.error || 'Каталог ещё не загружен');
    $('model-empty').hidden = models.length > 0;
    $('model-list').innerHTML = models.map((model) => {
      const display = model.DisplayName || model.display_name || model.Name || model.name || model.ID || model.id;
      const id = model.ID || model.id || '';
      const context = model.ContextLength || model.context_length || 0;
      return `<div class="model-row"><div class="model-name">${escapeHTML(display)}<span class="model-id mono">${escapeHTML(id)}</span></div><div class="model-limit">${context ? `${Number(context).toLocaleString('ru-RU')} конт.` : 'chat'}</div></div>`;
    }).join('');
  }

  function renderRotation() {
    const status = state.status || {};
    const rotation = status.rotation || {};
    $('autoswap-badge').className = `badge ${status.auto_swap ? 'is-active' : 'is-warn'}`;
    $('autoswap-badge').innerHTML = `<span class="badge-dot"></span>${status.auto_swap ? 'Включена' : 'Отключена'}`;
    $('failed-hops').textContent = `${rotation.failed_hops ?? rotation.FailedHops ?? 0} / 3`;
    $('backoff-state').textContent = countdown(rotation.backoff_until || rotation.BackoffUntil);
    $('last-hop').textContent = formatTime(rotation.last_hop || rotation.LastHop);
  }

  function renderAll() {
    renderRoute();
    renderPool();
    renderOpenCodeKey();
    renderModels();
    renderRotation();
    const status = state.status || {};
    $('header-meta').textContent = `${status.provider || 'opencode'} · ${status.models || 0} моделей в каталоге`;
  }

  async function loadAll(silent = false) {
    if (!state.mgmtKey || state.busy) return;
    state.busy = true;
    try {
      const [status, pool, catalog] = await Promise.all([
        apiFetch('/status'), apiFetch('/pool'), apiFetch('/models'),
      ]);
      state.status = status;
      state.pool = pool;
      state.catalog = catalog;
      if (!state.editingFamily) state.editingFamily = pool.active_family || 'ipv6';
      renderAll();
      if (!silent) $('header-meta').textContent = `${status.provider || 'opencode'} · ${status.models || 0} моделей · обновлено`;
    } catch (err) {
      if (err.status === 401 || err.status === 403) {
        showUnlock('Ключ управления неверный или сессия истекла.');
      } else if (!silent) {
        toast(`Не удалось обновить данные: ${err.message}`, true);
      }
    } finally {
      state.busy = false;
    }
  }

  async function performMutation(path, method, payload, success) {
    if (state.busy) {
      toast('Операция уже выполняется.', true);
      return false;
    }
    state.busy = true;
    try {
      await apiFetch(path, { method, body: JSON.stringify(payload) });
      await loadAfterMutation(success);
      return true;
    } catch (err) {
      toast(`Операция не выполнена: ${err.message}`, true);
      return false;
    } finally {
      state.busy = false;
    }
  }

  async function loadAfterMutation(message) {
    state.busy = false;
    await loadAll(true);
    if (message) toast(message);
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
        showApp();
        await loadAll(true);
      } catch (err) {
        state.mgmtKey = '';
        showUnlock(`Ключ управления не принят: ${err.message}`);
      } finally {
        $('unlock-submit').disabled = false;
      }
    });

    $('btn-refresh-all').addEventListener('click', () => loadAll());
    $('btn-refresh-models').addEventListener('click', async () => {
      await performMutation('/models/refresh', 'POST', {}, 'Каталог моделей обновлён');
    });
    $('btn-rotate').addEventListener('click', async () => {
      await performMutation('/pool/rotate', 'POST', { family: state.status?.active_family || 'ipv6' }, 'Proxy сменён');
    });
    $('btn-test-route').addEventListener('click', async () => {
      const family = state.status?.active_family || 'ipv6';
      try {
        const result = await apiFetch('/pool/test', { method: 'POST', body: JSON.stringify({ family }) });
        const match = result.family_match ? 'семейство совпадает' : 'семейство выхода не совпало';
        $('probe-result').textContent = `Выход ${result.exit_ip || 'неизвестен'} · ${match} · ${result.latency_ms} мс`;
        $('probe-result').className = `probe-result ${result.family_match ? 'is-ok' : 'is-warn'}`;
      } catch (err) {
        $('probe-result').textContent = `Проверка proxy не прошла: ${err.message}`;
        $('probe-result').className = 'probe-result is-error';
      }
    });

    $('family-switch').addEventListener('click', async (event) => {
      const button = event.target.closest('button[data-family]');
      if (!button || button.disabled) return;
      const previous = state.editingFamily;
      const family = button.dataset.family;
      state.editingFamily = family;
      renderPool();
      const count = state.pool?.pools?.[family]?.count || 0;
      if (count > 0 && state.status?.active_family !== family) {
        const applied = await performMutation('/settings', 'PUT', { active_family: family });
        if (!applied) {
          state.editingFamily = previous;
          renderPool();
        }
      }
    });

    $('pool-form').addEventListener('submit', async (event) => {
      event.preventDefault();
      const entries = $('pool-input').value.trim();
      if (!entries) {
        $('pool-feedback').textContent = 'Добавьте хотя бы одну proxy-строку.';
        return;
      }
      const applied = await performMutation('/pool', 'POST', {
        family: state.editingFamily,
        scheme: $('proxy-scheme').value,
        entries,
      }, 'Proxy добавлен в пул');
      if (!applied) {
        $('pool-feedback').textContent = 'Не удалось сохранить список. Проверьте формат proxy-строк.';
        return;
      }
      $('pool-input').value = '';
      $('pool-feedback').textContent = 'Список добавлен. Пул применён без перезапуска.';
    });

    $('pool-list').addEventListener('click', async (event) => {
      const button = event.target.closest('button.remove-proxy[data-id]');
      if (!button) return;
      await performMutation('/pool', 'DELETE', { family: state.editingFamily, id: button.dataset.id }, 'Proxy удалён');
    });

    $('btn-save-key').addEventListener('click', async () => {
      const key = $('opencode-api-key').value.trim();
      if (!key) {
        $('key-hint').textContent = 'Введите OpenCode API key перед сохранением.';
        return;
      }
      const saved = await performMutation('/settings', 'PUT', { api_key: key }, 'OpenCode API key сохранён');
      if (saved) {
        $('opencode-api-key').value = '';
        $('key-hint').textContent = 'Ключ сохранён на сервере и не отображается повторно.';
      }
    });

    $('btn-clear-key').addEventListener('click', async () => {
      const cleared = await performMutation('/settings', 'PUT', { api_key: '' }, 'OpenCode API key удалён');
      if (cleared) $('opencode-api-key').value = '';
    });
  }

  function boot() {
    syncTheme();
    state.mgmtKey = tryReadManagementKey();
    bindEvents();
    if (state.mgmtKey) {
      showApp();
      loadAll(true);
    } else {
      showUnlock();
    }
  }

  boot();
})();
