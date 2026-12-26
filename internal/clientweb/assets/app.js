(function () {
  'use strict';

  var MAX_INPUT_HEIGHT = 200;
  var MAX_TOOL_TEXT = 20000;
  var APPROVAL_POLL_MS = 300;
  var THEME_STORAGE_KEY = 'mote.theme';
  var THEMES = ['system', 'light', 'dark'];

  // i18n.js is loaded (deferred) before this script. It owns locale selection,
  // persistence, URL sync and static DOM translation; this file only uses t().
  var i18n = window.MoteI18n;

  var state = {
    sessions: [],
    currentId: null,
    entries: [],
    config: null,
    configError: null,
    hostChecked: false,
    hostConnected: false,
    hostError: null,
    loadingMessages: false,
    sending: false,
    steering: false,
    selectSeq: 0,
    configSaving: false,
    passwordSaving: false,
    locking: false,
    unlocking: false,
    exporting: false,
    locked: false,
    theme: 'system',
    pendingSteers: [],
    approval: null,
    approvalPollSeq: 0,
    approvalTimer: null,
    approvalSubmitting: false,
    live: null,
    streamAbort: null,
    configTab: 'model',
    modelsLoading: false,
    modelsSeq: 0,
    modelsItems: [],
    modelsStatus: null,
    providers: [],
    activeProviderId: '',
    providerAddOpen: false,
    providerBusy: false,
    providerDeleteArmed: '',
    providersSeq: 0,
    providerRefreshSeq: 0
  };

  function t(key, vars) { return i18n.t(key, vars); }

  function formatNumber(value) {
    try { return Number(value).toLocaleString(i18n.getLanguage()); }
    catch (err) { return String(value); }
  }

  var els = {};
  var quoteCandidate = '';

  function byId(id) { return document.getElementById(id); }

  function bindEls() {
    els = {
      hostState: byId('host-state'),
      hostVersion: byId('host-version'),
      hostProtocol: byId('host-protocol'),
      hostSchema: byId('host-schema'),
      hostPid: byId('host-pid'),
      hostStarted: byId('host-started'),
      hostWorkspace: byId('host-workspace'),
      hostSandbox: byId('host-sandbox'),
      sandboxBanner: byId('sandbox-banner'),
      sandboxBannerTitle: byId('sandbox-banner-title'),
      sandboxBannerDetail: byId('sandbox-banner-detail'),
      webVersion: byId('web-version'),
      configOpen: byId('config-open'),
      configPanel: byId('config-panel'),
      configClose: byId('config-close'),
      configCancel: byId('config-cancel'),
      configForm: byId('config-form'),
      configTabs: byId('config-tabs'),
      configTabModel: byId('config-tab-model'),
      configTabGeneration: byId('config-tab-generation'),
      configTabAppearance: byId('config-tab-appearance'),
      configTabSecurity: byId('config-tab-security'),
      configPanelModel: byId('config-panel-model'),
      configPanelGeneration: byId('config-panel-generation'),
      configPanelAppearance: byId('config-panel-appearance'),
      configPanelSecurity: byId('config-panel-security'),
      configBaseUrl: byId('config-base-url'),
      configModel: byId('config-model'),
      configApiKey: byId('config-api-key'),
      configKeyHint: byId('config-key-hint'),
      configModelsFetch: byId('config-models-fetch'),
      configModelsSpinner: byId('config-models-spinner'),
      configModelsFetchLabel: byId('config-models-fetch-label'),
      configModelsStatus: byId('config-models-status'),
      configModelsList: byId('config-models-list'),
      configModelOptions: byId('config-model-options'),
      configMessage: byId('config-message'),
      configSave: byId('config-save'),
      configProtocol: byId('config-protocol'),
      configReasoning: byId('config-reasoning'),
      configSystemPrompt: byId('config-system-prompt'),
      configContextLimit: byId('config-context-limit'),
      configCompactAfter: byId('config-compact-after'),
      configKeepRecent: byId('config-keep-recent'),
      configSendReasoning: byId('config-send-reasoning'),
      configStreaming: byId('config-streaming'),
      configTheme: byId('config-theme'),
      configCliLanguage: byId('config-cli-language'),
      configProviderName: byId('config-provider-name'),
      configProvidersList: byId('config-providers-list'),
      configProvidersEmpty: byId('config-providers-empty'),
      providerNew: byId('provider-new'),
      providerAddPanel: byId('provider-add-panel'),
      providerName: byId('provider-name'),
      providerProtocol: byId('provider-protocol'),
      providerBaseUrl: byId('provider-base-url'),
      providerModel: byId('provider-model'),
      providerApiKey: byId('provider-api-key'),
      providerReasoning: byId('provider-reasoning'),
      providerActivate: byId('provider-activate'),
      providerCreate: byId('provider-create'),
      providerCancel: byId('provider-cancel'),
      configSummary: byId('config-summary'),
      passwordStatus: byId('password-status'),
      configCurrentPassword: byId('config-current-password'),
      configNewPassword: byId('config-new-password'),
      passwordSave: byId('password-save'),
      passwordRemove: byId('password-remove'),
      securityMessage: byId('security-message'),
      lockHost: byId('lock-host'),
      lockHint: byId('lock-hint'),
      lockMessage: byId('lock-message'),
      appShell: byId('app-shell'),
      exportLog: byId('export-log'),
      lockScreen: byId('lock-screen'),
      unlockForm: byId('unlock-form'),
      unlockPassword: byId('unlock-password'),
      unlockBtn: byId('unlock-btn'),
      unlockError: byId('unlock-error'),
      sendingSteerHint: byId('steer-hint'),
      approvalCard: byId('approval-card'),
      approvalDescription: byId('approval-description'),
      approvalTool: byId('approval-tool'),
      approvalAction: byId('approval-action'),
      approvalTarget: byId('approval-target'),
      approvalReason: byId('approval-reason'),
      approvalReasonRow: byId('approval-reason-row'),
      approvalWorkspace: byId('approval-workspace'),
      approvalMessage: byId('approval-message'),
      approvalApprove: byId('approval-approve'),
      approvalReject: byId('approval-reject'),
      newSession: byId('new-session'),
      sessionsError: byId('sessions-error'),
      sessionList: byId('session-list'),
      sessionsEmpty: byId('sessions-empty'),
      messages: byId('messages'),
      chatError: byId('chat-error'),
      composer: byId('composer'),
      input: byId('message-input'),
      sendBtn: byId('send-btn'),
      langSelect: byId('lang-select'),
      sendingIndicator: byId('sending-indicator'),
      statsBar: byId('stats-bar'),
      statActivity: byId('stat-activity'),
      statTokens: byId('stat-tokens'),
      statTotal: byId('stat-total'),
      statContext: byId('stat-context'),
      statTokensItem: byId('stat-tokens-item'),
      statTotalItem: byId('stat-total-item'),
      statContextItem: byId('stat-context-item'),
      quoteAction: byId('quote-action'),
      quoteBtn: byId('quote-action-btn'),
      quoteLabel: byId('quote-action-label'),
      quoteAssist: byId('quote-assist'),
      quoteStatus: byId('quote-status')
    };
  }

  // All requests are same-origin. Writes additionally carry X-Mote-Web: 1,
  // which the server requires together with the SameSite=Strict cookie.
  function api(method, path, body) {
    var opts = {
      method: method,
      credentials: 'same-origin',
      headers: { 'Accept': 'application/json' }
    };
    if (method !== 'GET') {
      opts.headers['X-Mote-Web'] = '1';
    }
    if (body !== undefined) {
      opts.headers['Content-Type'] = 'application/json';
      opts.body = JSON.stringify(body);
    }
    return fetch(path, opts).then(function (res) {
      return res.text().then(function (text) {
        var data = null;
        if (text) {
          try { data = JSON.parse(text); } catch (err) { data = null; }
        }
        if (!res.ok) {
          var info = data && data.error ? data.error : null;
          var err = new Error(info && info.message ? info.message : t('error.http', { status: res.status }));
          err.code = info && info.code ? info.code : ('HTTP_' + res.status);
          err.status = res.status;
          if (err.code === 'HOST_LOCKED') { showLockScreen(); }
          throw err;
        }
        return data;
      });
    });
  }

  function formatError(err) {
    if (!err) { return t('error.unknown'); }
    var code = err.code ? String(err.code) : '';
    var msg = err.message ? String(err.message) : String(err);
    return code ? t('error.code_message', { code: code, message: msg }) : msg;
  }

  function setText(el, value) {
    if (el) { el.textContent = value === undefined || value === null ? '' : String(value); }
  }

  function showAlert(el, key, vars) {
    if (!el) { return; }
    el._moteAlert = { kind: 'error', key: key, vars: vars };
    el.textContent = t(key, vars);
    el.classList.remove('ok');
    el.hidden = false;
  }

  function showOk(el, key, vars) {
    if (!el) { return; }
    el._moteAlert = { kind: 'ok', key: key, vars: vars };
    el.textContent = t(key, vars);
    el.classList.add('ok');
    el.hidden = false;
  }

  function hideAlert(el) {
    if (!el) { return; }
    el._moteAlert = null;
    el.hidden = true;
    el.textContent = '';
  }

  function refreshAlert(el) {
    if (!el || el.hidden || !el._moteAlert) { return; }
    el.textContent = t(el._moteAlert.key, el._moteAlert.vars);
  }

  // ---- appearance theme ---------------------------------------------------
  // Theme is a browser-local preference (mote.theme). The CSS honours the OS
  // preference for "system" and overrides it through html[data-theme=...].
  function normalizeTheme(value) {
    return THEMES.indexOf(value) >= 0 ? value : 'system';
  }

  function readThemePreference() {
    try { return normalizeTheme(window.localStorage.getItem(THEME_STORAGE_KEY)); }
    catch (err) { return 'system'; }
  }

  function writeThemePreference(theme) {
    try { window.localStorage.setItem(THEME_STORAGE_KEY, normalizeTheme(theme)); }
    catch (err) {}
  }

  function applyTheme(theme) {
    var next = normalizeTheme(theme);
    state.theme = next;
    if (document.documentElement && typeof document.documentElement.setAttribute === 'function') {
      document.documentElement.setAttribute('data-theme', next);
    }
    if (els.configTheme) { els.configTheme.value = next; }
    return next;
  }

  function setupTheme() {
    applyTheme(readThemePreference());
    if (els.configTheme) {
      els.configTheme.addEventListener('change', function () {
        applyTheme(els.configTheme.value);
        writeThemePreference(state.theme);
      });
    }
  }

  function formatTime(raw) {
    if (!raw) { return ''; }
    var d = new Date(raw);
    if (isNaN(d.getTime())) { return String(raw); }
    try {
      return d.toLocaleString(i18n.getLanguage(), { hour12: false, month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit' });
    } catch (err) {
      return d.toISOString();
    }
  }

  function truncate(text, max) {
    var s = String(text);
    if (s.length <= max) { return s; }
    return s.slice(0, max) + t('truncate.notice');
  }

  function autoGrow() {
    var ta = els.input;
    if (!ta) { return; }
    ta.style.height = 'auto';
    var needed = ta.scrollHeight;
    var next = Math.min(needed, MAX_INPUT_HEIGHT);
    ta.style.height = next + 'px';
    ta.style.overflowY = needed > MAX_INPUT_HEIGHT ? 'auto' : 'hidden';
  }

  function renderHostState() {
    if (!els.hostState) { return; }
    els.hostState.textContent = '';
    if (state.hostConnected) {
      var dot = document.createElement('span');
      dot.className = 'dot';
      els.hostState.appendChild(dot);
      els.hostState.appendChild(document.createTextNode(t('host.connected')));
      els.hostState.className = 'host-state ok';
    } else {
      els.hostState.textContent = t('host.connect_failed', { message: formatError(state.hostError) });
      els.hostState.className = 'host-state error';
    }
  }

  function sandboxModeOf(st) {
    var mode = st && st.sandbox_mode ? String(st.sandbox_mode) : 'workspace';
    if (mode !== 'pending' && mode !== 'none') { mode = 'workspace'; }
    return mode;
  }

  function sandboxLabel(mode) {
    if (mode === 'none') { return t('sandbox.mode.none'); }
    if (mode === 'pending') { return t('sandbox.mode.pending'); }
    return t('sandbox.mode.workspace');
  }

  function sandboxDetail(mode) {
    if (mode === 'none') { return t('sandbox.none.detail'); }
    return t('sandbox.pending.detail');
  }

  function renderSandboxState(st) {
    var mode = sandboxModeOf(st);
    var label = sandboxLabel(mode);
    setText(els.hostSandbox, label);
    if (els.hostSandbox) { els.hostSandbox.className = 'sandbox-badge sandbox-' + mode; }
    if (els.sandboxBanner) {
      var show = mode === 'none' || mode === 'pending';
      els.sandboxBanner.hidden = !show;
      els.sandboxBanner.className = 'sandbox-banner sandbox-' + mode;
      if (show) {
        setText(els.sandboxBannerTitle, label);
        setText(els.sandboxBannerDetail, sandboxDetail(mode));
      }
    }
  }

  function refreshStatus() {
    return api('GET', '/api/ui/status').then(function (st) {
      state.hostChecked = true;
      state.hostConnected = true;
      state.hostError = null;
      state.locked = !!(st && st.locked);
      state.hostStatus = st;
      renderHostState();
      setText(els.hostVersion, st && st.version);
      setText(els.hostProtocol, st && st.protocol);
      setText(els.hostSchema, st && st.schema_version);
      setText(els.hostPid, st && st.pid);
      setText(els.hostStarted, st && st.started_at);
      setText(els.hostWorkspace, st && st.workspace);
      renderSandboxState(st);
      setText(els.webVersion, st && st.web_version);
      return state.locked;
    }).catch(function (err) {
      state.hostChecked = true;
      state.hostConnected = false;
      state.hostError = err;
      renderHostState();
      return state.locked;
    });
  }

  function renderConfigSummary() {
    if (!els.configSummary) { return; }
    var cfg = state.config;
    if (!cfg) {
      els.configSummary.textContent = state.configError
        ? t('config.load_failed', { message: formatError(state.configError) })
        : t('config.not_read');
      return;
    }
    var parts = [];
    parts.push(t('config.model_line', { model: cfg.model ? cfg.model : t('config.not_configured') }));
    parts.push(cfg.api_key_set ? t('config.key_set') : t('config.key_unset'));
    els.configSummary.textContent = parts.join(' · ');
  }

  function loadConfig() {
    return api('GET', '/api/ui/config').then(function (cfg) {
      state.config = cfg;
      state.configError = null;
      syncProvidersFromConfig(cfg);
      renderConfigSummary();
      updateConfigMeta();
    }).catch(function (err) {
      if (err && err.code === 'HOST_LOCKED') { return; }
      state.configError = err;
      renderConfigSummary();
    });
  }

  function updateConfigMeta() {
    var set = !!(state.config && state.config.api_key_set);
    if (els.configApiKey) {
      els.configApiKey.placeholder = set ? t('config.key_placeholder_set') : t('config.key_placeholder_unset');
    }
    setText(els.configKeyHint, set ? t('config.key_hint_set') : t('config.key_hint_unset'));
    updatePasswordMeta();
  }

  function updatePasswordMeta() {
    var set = !!(state.config && state.config.password_set);
    setText(els.passwordStatus, set ? t('security.status_set') : t('security.status_unset'));
    if (els.configCurrentPassword) {
      els.configCurrentPassword.disabled = !set;
      els.configCurrentPassword.required = set;
    }
    if (els.passwordRemove) { els.passwordRemove.disabled = !set || state.passwordSaving; }
    if (els.passwordSave) { els.passwordSave.disabled = !!state.passwordSaving; }
    if (els.lockHost) { els.lockHost.disabled = !set || state.locking; }
    setText(els.lockHint, set ? t('security.lock_hint_set') : t('security.lock_hint_unset'));
  }

  function clearPasswordFields() {
    if (els.configCurrentPassword) { els.configCurrentPassword.value = ''; }
    if (els.configNewPassword) { els.configNewPassword.value = ''; }
  }

  function fillConfigForm(cfg) {
    if (!cfg) { return; }
    if (els.configBaseUrl) { els.configBaseUrl.value = cfg.base_url || ''; }
    if (els.configModel) { els.configModel.value = cfg.model || ''; }
    if (els.configProtocol) { els.configProtocol.value = cfg.protocol || 'openai'; }
    if (els.configReasoning) { els.configReasoning.value = cfg.reasoning_effort || ''; }
    if (els.configSystemPrompt) { els.configSystemPrompt.value = cfg.system_prompt || ''; }
    if (els.configContextLimit) { els.configContextLimit.value = cfg.context_limit_tokens === undefined || cfg.context_limit_tokens === null ? '' : String(cfg.context_limit_tokens); }
    if (els.configCompactAfter) { els.configCompactAfter.value = cfg.compact_after_tokens === undefined || cfg.compact_after_tokens === null ? '' : String(cfg.compact_after_tokens); }
    if (els.configKeepRecent) { els.configKeepRecent.value = cfg.keep_recent_messages === undefined || cfg.keep_recent_messages === null ? '' : String(cfg.keep_recent_messages); }
    if (els.configSendReasoning) { els.configSendReasoning.checked = !!cfg.send_reasoning; }
    if (els.configStreaming) { els.configStreaming.checked = cfg.streaming !== false; }
    if (els.configCliLanguage) { els.configCliLanguage.value = cfg.cli_language || 'en'; }
    if (els.configProviderName) { els.configProviderName.value = activeProviderNameOf(cfg); }
    if (els.configApiKey) { els.configApiKey.value = ''; }
  }

  // ---- settings tabs ------------------------------------------------------
  // Four ARIA tabs share one form. Switching tabs only toggles hidden/ARIA
  // state, so unsaved values and validation messages survive every switch.
  function configTabRefs() {
    return [
      { name: 'model', tab: els.configTabModel, panel: els.configPanelModel },
      { name: 'generation', tab: els.configTabGeneration, panel: els.configPanelGeneration },
      { name: 'appearance', tab: els.configTabAppearance, panel: els.configPanelAppearance },
      { name: 'security', tab: els.configTabSecurity, panel: els.configPanelSecurity }
    ];
  }

  function selectConfigTab(name, opts) {
    var refs = configTabRefs();
    var target = null;
    for (var i = 0; i < refs.length; i++) {
      if (refs[i].name === name) { target = refs[i]; break; }
    }
    if (!target) { target = refs[0]; }
    state.configTab = target.name;
    for (var j = 0; j < refs.length; j++) {
      var ref = refs[j];
      var active = ref === target;
      if (ref.tab) {
        ref.tab.setAttribute('aria-selected', active ? 'true' : 'false');
        ref.tab.setAttribute('tabindex', active ? '0' : '-1');
        if (active) { ref.tab.classList.add('active'); } else { ref.tab.classList.remove('active'); }
      }
      if (ref.panel) { ref.panel.hidden = !active; }
    }
    if (opts && opts.focus && target.tab && typeof target.tab.focus === 'function') {
      try { target.tab.focus(); } catch (err) {}
    }
  }

  function handleConfigTabKey(ev, index) {
    if (!ev) { return; }
    var key = ev.key;
    var refs = configTabRefs();
    var next = index;
    if (key === 'ArrowRight') { next = (index + 1) % refs.length; }
    else if (key === 'ArrowLeft') { next = (index - 1 + refs.length) % refs.length; }
    else if (key === 'Home') { next = 0; }
    else if (key === 'End') { next = refs.length - 1; }
    else { return; }
    if (typeof ev.preventDefault === 'function') { ev.preventDefault(); }
    selectConfigTab(refs[next].name, { focus: true });
  }

  // ---- model list discovery ------------------------------------------------
  function trimmedBaseUrl(value) {
    return String(value === undefined || value === null ? '' : value).trim().replace(/\/+$/, '');
  }

  function validModelBaseURL(value) {
    return /^https?:\/\/[^\s\/?#]+(?:[\/?#][^\s]*)?$/i.test(String(value || '').trim());
  }

  // A blank API Key field only falls back to the saved key when the currently
  // entered base URL and protocol still equal the saved configuration. The
  // Host enforces the same rule; this check only gives an immediate message.
  function canReuseSavedModelKey(baseURL, protocol) {
    var cfg = state.config;
    if (!cfg || !cfg.api_key_set || !cfg.base_url) { return false; }
    if (trimmedBaseUrl(cfg.base_url) !== trimmedBaseUrl(baseURL)) { return false; }
    return String(cfg.protocol || 'openai').toLowerCase() === String(protocol || 'openai').toLowerCase();
  }

  function redactKeyFromText(text, key) {
    var s = asText(text);
    if (!key) { return s; }
    return s.split(key).join('[redacted]');
  }

  function modelStatusText(key, vars) {
    switch (key) {
      case 'config.models.fetching': return t('config.models.fetching');
      case 'config.models.loaded': return t('config.models.loaded', vars);
      case 'config.models.need_url': return t('config.models.need_url');
      case 'config.models.need_key': return t('config.models.need_key');
      case 'config.models.invalid_url': return t('config.models.invalid_url');
      case 'config.models.failed': return t('config.models.failed', vars);
      case 'config.models.empty': return t('config.models.empty');
      case 'config.models.timeout': return t('config.models.timeout');
      default: return '';
    }
  }

  function renderModelsStatus() {
    var el = els.configModelsStatus;
    if (!el) { return; }
    var st = state.modelsStatus;
    if (!st) {
      el.hidden = true;
      el.textContent = '';
      el.className = 'model-status';
      return;
    }
    el.hidden = false;
    el.className = 'model-status' + (st.kind === 'error' ? ' error' : '') + (st.kind === 'ok' ? ' ok' : '');
    el.textContent = modelStatusText(st.key, st.vars);
  }

  function showModelsStatus(kind, key, vars) {
    state.modelsStatus = { kind: kind, key: key, vars: vars || null };
    renderModelsStatus();
  }

  function updateModelsFetchUi() {
    var loading = !!state.modelsLoading;
    if (els.configModelsFetch) {
      els.configModelsFetch.disabled = loading;
      els.configModelsFetch.setAttribute('aria-busy', loading ? 'true' : 'false');
    }
    if (els.configModelsSpinner) { els.configModelsSpinner.hidden = !loading; }
    if (els.configModelsFetchLabel) {
      els.configModelsFetchLabel.textContent = loading ? t('config.models.fetching') : t('config.models.fetch');
    }
  }

  function clearModelOptions() {
    if (els.configModelsList) {
      els.configModelsList.textContent = '';
      els.configModelsList.hidden = true;
    }
    if (els.configModelOptions) { els.configModelOptions.textContent = ''; }
  }

  function resetModelsUi() {
    state.modelsSeq++;
    state.modelsLoading = false;
    state.modelsItems = [];
    state.modelsStatus = null;
    clearModelOptions();
    renderModelsStatus();
    updateModelsFetchUi();
  }

  function selectModelOption(model) {
    if (els.configModel) { els.configModel.value = model; }
    if (els.configModelsList) {
      for (var i = 0; i < els.configModelsList.children.length; i++) {
        var child = els.configModelsList.children[i];
        if (child.getAttribute && child.getAttribute('data-model') === model) {
          if (child.classList) { child.classList.add('selected'); }
        } else if (child.classList) {
          child.classList.remove('selected');
        }
      }
    }
    if (els.configModel && typeof els.configModel.focus === 'function') {
      try { els.configModel.focus(); } catch (err) {}
    }
  }

  function renderModelOptions(items) {
    clearModelOptions();
    if (!els.configModelsList) { return; }
    for (var i = 0; i < items.length; i++) {
      (function (model) {
        var btn = document.createElement('button');
        btn.type = 'button';
        btn.className = 'model-option';
        btn.setAttribute('data-model', model);
        btn.textContent = model;
        btn.addEventListener('click', function () { selectModelOption(model); });
        els.configModelsList.appendChild(btn);
        if (els.configModelOptions) {
          var opt = document.createElement('option');
          opt.value = model;
          opt.setAttribute('value', model);
          opt.textContent = model;
          els.configModelOptions.appendChild(opt);
        }
      })(items[i]);
    }
    els.configModelsList.hidden = items.length === 0;
  }

  function handleFetchModels() {
    if (state.modelsLoading) { return; }
    var baseURL = els.configBaseUrl ? String(els.configBaseUrl.value).trim() : '';
    var protocol = els.configProtocol ? els.configProtocol.value : 'openai';
    var typedKey = els.configApiKey ? String(els.configApiKey.value).trim() : '';
    if (!baseURL) { clearModelOptions(); showModelsStatus('error', 'config.models.need_url'); return; }
    if (!validModelBaseURL(baseURL)) { clearModelOptions(); showModelsStatus('error', 'config.models.invalid_url'); return; }
    if (!typedKey && !canReuseSavedModelKey(baseURL, protocol)) {
      clearModelOptions();
      showModelsStatus('error', 'config.models.need_key');
      return;
    }
    var seq = ++state.modelsSeq;
    state.modelsLoading = true;
    state.modelsItems = [];
    clearModelOptions();
    updateModelsFetchUi();
    showModelsStatus('loading', 'config.models.fetching');
    var body = { base_url: baseURL, protocol: protocol };
    if (typedKey) { body.api_key = typedKey; }
    return api('POST', '/api/ui/config/models', body).then(function (data) {
      if (seq !== state.modelsSeq) { return; }
      var raw = data && Array.isArray(data.models) ? data.models : [];
      var items = [];
      for (var i = 0; i < raw.length; i++) {
        var name = redactKeyFromText(asText(raw[i]).trim(), typedKey).trim();
        if (name !== '') { items.push(name); }
      }
      state.modelsLoading = false;
      if (items.length === 0) {
        updateModelsFetchUi();
        showModelsStatus('error', 'config.models.empty');
        return;
      }
      state.modelsItems = items;
      renderModelOptions(items);
      updateModelsFetchUi();
      showModelsStatus('ok', 'config.models.loaded', { count: formatNumber(items.length) });
    }).catch(function (err) {
      if (seq !== state.modelsSeq) { return; }
      state.modelsLoading = false;
      updateModelsFetchUi();
      if (err && err.code === 'HOST_LOCKED') { return; }
      if (err && err.code === 'MODEL_LIST_TIMEOUT') { showModelsStatus('error', 'config.models.timeout'); return; }
      if (err && err.code === 'MODEL_LIST_EMPTY') { showModelsStatus('error', 'config.models.empty'); return; }
      var message = redactKeyFromText(formatError(err), typedKey);
      showModelsStatus('error', 'config.models.failed', { message: message });
    });
  }

  function openConfig() {
    if (!els.configPanel || state.locked) { return; }
    hideQuoteAction();
    hideAlert(els.configMessage);
    hideAlert(els.securityMessage);
    hideAlert(els.lockMessage);
    els.configPanel.hidden = false;
    selectConfigTab('model');
    resetModelsUi();
    setProviderAddOpen(false);
    state.providerDeleteArmed = '';
    renderProviders();
    if (els.configApiKey) { els.configApiKey.value = ''; }
    clearPasswordFields();
    if (els.configTheme) { els.configTheme.value = state.theme; }
    if (els.configCliLanguage) { els.configCliLanguage.value = (state.config && state.config.cli_language) || 'en'; }
    updateConfigMeta();
    var cfgSeq = ++state.providerRefreshSeq;
    api('GET', '/api/ui/config').then(function (cfg) {
      if (state.locked || cfgSeq !== state.providerRefreshSeq) { return; }
      state.config = cfg;
      syncProvidersFromConfig(cfg);
      fillConfigForm(cfg);
      clearPasswordFields();
      updateConfigMeta();
      renderConfigSummary();
      loadProviders();
      if (els.configBaseUrl && state.configTab === 'model') {
        els.configBaseUrl.focus();
        els.configBaseUrl.select();
      }
    }).catch(function (err) {
      if (cfgSeq !== state.providerRefreshSeq) { return; }
      if (err && err.code === 'HOST_LOCKED') { return; }
      showAlert(els.configMessage, 'config.load_failed', { message: formatError(err) });
    });
  }

  function closeConfig() {
    if (!els.configPanel) { return; }
    els.configPanel.hidden = true;
    resetModelsUi();
    setProviderAddOpen(false);
    state.providerDeleteArmed = '';
    if (els.configApiKey) { els.configApiKey.value = ''; }
    clearPasswordFields();
    hideAlert(els.configMessage);
    hideAlert(els.securityMessage);
    hideAlert(els.lockMessage);
  }

  function parseWholeNumber(value) {
    var text = String(value === undefined || value === null ? '' : value).trim();
    if (text === '' || !/^[0-9]+$/.test(text)) { return null; }
    var n = Number(text);
    if (!isFinite(n) || Math.floor(n) !== n) { return null; }
    return n;
  }

  function saveConfig(ev) {
    ev.preventDefault();
    if (state.configSaving) { return; }
    hideAlert(els.configMessage);
    var contextLimit = parseWholeNumber(els.configContextLimit ? els.configContextLimit.value : '');
    if (contextLimit === null || contextLimit < 1 || contextLimit > 4000000) {
      showAlert(els.configMessage, 'config.context_limit_invalid');
      return;
    }
    var compactRaw = els.configCompactAfter ? String(els.configCompactAfter.value).trim() : '';
    var compactAfter = compactRaw === '' ? 0 : parseWholeNumber(compactRaw);
    if (compactAfter === null || compactAfter > contextLimit) {
      showAlert(els.configMessage, 'config.compact_after_invalid');
      return;
    }
    var keepRecent = parseWholeNumber(els.configKeepRecent ? els.configKeepRecent.value : '');
    if (keepRecent === null || keepRecent > 1000) {
      showAlert(els.configMessage, 'config.keep_recent_invalid');
      return;
    }
    var sendReasoning = !!(els.configSendReasoning && els.configSendReasoning.checked);
    var streaming = !!(els.configStreaming && els.configStreaming.checked);
    var payload = {
      base_url: els.configBaseUrl.value.trim(),
      model: els.configModel.value.trim(),
      protocol: els.configProtocol ? els.configProtocol.value : 'openai',
      cli_language: els.configCliLanguage ? els.configCliLanguage.value : 'en',
      reasoning_effort: els.configReasoning ? els.configReasoning.value : '',
      system_prompt: els.configSystemPrompt ? els.configSystemPrompt.value : ''
    };
    var providerName = els.configProviderName ? String(els.configProviderName.value).trim() : '';
    if (providerName !== '') { payload.provider_name = providerName; }
    var previous = state.config;
    var modelChanged = !!(previous && payload.model !== previous.model);
    var contextUntouched = !!(previous &&
      contextLimit === previous.context_limit_tokens &&
      compactAfter === previous.compact_after_tokens &&
      keepRecent === previous.keep_recent_messages &&
      sendReasoning === !!previous.send_reasoning &&
      streaming === (previous.streaming !== false));
    if (!(modelChanged && contextUntouched)) {
      payload.context_limit_tokens = contextLimit;
      payload.compact_after_tokens = compactAfter;
      payload.keep_recent_messages = keepRecent;
      payload.send_reasoning = sendReasoning;
      payload.streaming = streaming;
    }
    var keyValue = els.configApiKey.value;
    if (keyValue !== '') { payload.api_key = keyValue; }
    state.configSaving = true;
    els.configSave.disabled = true;
    api('PUT', '/api/ui/config', payload).then(function (cfg) {
      state.providerRefreshSeq++;
      state.config = cfg;
      syncProvidersFromConfig(cfg);
      fillConfigForm(cfg);
      updateConfigMeta();
      renderConfigSummary();
      showOk(els.configMessage, 'config.saved');
      loadProviders();
    }).catch(function (err) {
      if (err && err.code === 'HOST_LOCKED') { return; }
      showAlert(els.configMessage, 'config.save_failed', { message: formatError(err) });
    }).then(function () {
      state.configSaving = false;
      els.configSave.disabled = false;
    });
  }

  function submitPassword(currentPassword, newPassword, removing) {
    state.passwordSaving = true;
    updatePasswordMeta();
    hideAlert(els.securityMessage);
    api('PUT', '/api/ui/security/password', { current_password: currentPassword, new_password: newPassword }).then(function (res) {
      if (state.locked) { return undefined; }
      if (state.config) { state.config.password_set = !!(res && res.password_set); }
      clearPasswordFields();
      updateConfigMeta();
      if (removing) {
        showOk(els.securityMessage, 'security.removed');
      } else {
        showOk(els.securityMessage, 'security.saved');
      }
      return loadConfig().then(function () { updatePasswordMeta(); });
    }).catch(function (err) {
      if (err && err.code === 'HOST_LOCKED') { return; }
      if (err && (err.status === 401 || err.code === 'UNAUTHORIZED')) {
        showAlert(els.securityMessage, 'security.wrong_current');
      } else {
        showAlert(els.securityMessage, 'security.failed', { message: formatError(err) });
      }
    }).then(function () {
      state.passwordSaving = false;
      updatePasswordMeta();
    });
  }

  function handlePasswordSave() {
    if (state.passwordSaving) { return; }
    var set = !!(state.config && state.config.password_set);
    var current = els.configCurrentPassword ? els.configCurrentPassword.value : '';
    var next = els.configNewPassword ? els.configNewPassword.value : '';
    hideAlert(els.securityMessage);
    if (set && current === '') {
      showAlert(els.securityMessage, 'security.current_required');
      return;
    }
    if (next === '') {
      showAlert(els.securityMessage, 'security.new_required');
      return;
    }
    submitPassword(current, next, false);
  }

  function handlePasswordRemove() {
    if (state.passwordSaving) { return; }
    var set = !!(state.config && state.config.password_set);
    var current = els.configCurrentPassword ? els.configCurrentPassword.value : '';
    hideAlert(els.securityMessage);
    if (!set) { return; }
    if (current === '') {
      showAlert(els.securityMessage, 'security.current_required');
      return;
    }
    submitPassword(current, '', true);
  }

  // ---- provider profiles --------------------------------------------------
  // GET /api/ui/providers lists the saved profiles; the active one supplies the
  // provider fields edited below (PUT /api/ui/config updates it). API keys are
  // write-only: the Host only returns api_key_set and every key input starts
  // blank, so no saved key can be echoed back into the page.
  function providerLabel(provider) {
    if (!provider) { return ''; }
    return asText(provider.name) || asText(provider.id);
  }

  function findProvider(id) {
    for (var i = 0; i < state.providers.length; i++) {
      if (state.providers[i] && state.providers[i].id === id) { return state.providers[i]; }
    }
    return null;
  }

  function providerIsActive(provider) {
    if (!provider) { return false; }
    if (state.activeProviderId) { return provider.id === state.activeProviderId; }
    return provider.active === true;
  }

  function deriveActiveProviderId() {
    if (state.activeProviderId && findProvider(state.activeProviderId)) { return; }
    state.activeProviderId = '';
    for (var i = 0; i < state.providers.length; i++) {
      if (state.providers[i] && state.providers[i].active) { state.activeProviderId = state.providers[i].id || ''; break; }
    }
  }

  function renderProviders() {
    var list = els.configProvidersList;
    if (!list) { return; }
    list.textContent = '';
    var items = Array.isArray(state.providers) ? state.providers : [];
    if (els.configProvidersEmpty) { els.configProvidersEmpty.hidden = items.length > 0; }
    for (var i = 0; i < items.length; i++) {
      (function (provider) {
        if (!provider || !provider.id) { return; }
        var active = providerIsActive(provider);
        var label = providerLabel(provider);
        var item = document.createElement('li');
        item.className = 'provider-item' + (active ? ' active' : '');
        item.setAttribute('data-provider-id', provider.id);
        item.setAttribute('data-active', active ? 'true' : 'false');
        if (active) { item.setAttribute('aria-current', 'true'); }
        var head = document.createElement('div');
        head.className = 'provider-item-head';
        var name = document.createElement('span');
        name.className = 'provider-name';
        name.textContent = label;
        head.appendChild(name);
        if (active) {
          var badge = document.createElement('span');
          badge.className = 'provider-badge';
          badge.textContent = t('config.providers.active_badge');
          head.appendChild(badge);
        }
        item.appendChild(head);
        var meta = document.createElement('span');
        meta.className = 'provider-meta';
        meta.textContent = (asText(provider.protocol) || 'openai') + ' · ' + asText(provider.model) + ' · ' + asText(provider.base_url);
        item.appendChild(meta);
        var key = document.createElement('span');
        key.className = 'provider-key';
        key.textContent = provider.api_key_set ? t('config.key_set') : t('config.key_unset');
        item.appendChild(key);
        var actions = document.createElement('div');
        actions.className = 'provider-actions';
        if (!active) {
          var use = document.createElement('button');
          use.type = 'button';
          use.className = 'btn small provider-activate';
          use.textContent = t('config.providers.activate');
          use.setAttribute('data-action', 'activate');
          use.setAttribute('data-provider-id', provider.id);
          use.setAttribute('aria-label', t('config.providers.activate') + ' — ' + label);
          use.disabled = !!state.providerBusy;
          use.addEventListener('click', function () { activateProvider(provider.id); });
          actions.appendChild(use);
        }
        var del = document.createElement('button');
        del.type = 'button';
        del.className = 'btn ghost small provider-delete';
        del.textContent = state.providerDeleteArmed === provider.id ? t('config.providers.delete_confirm') : t('config.providers.delete');
        del.setAttribute('data-action', 'delete');
        del.setAttribute('data-provider-id', provider.id);
        del.setAttribute('aria-label', t('config.providers.delete') + ' — ' + label);
        del.disabled = !!state.providerBusy;
        del.addEventListener('click', function () { handleProviderDelete(provider.id); });
        actions.appendChild(del);
        item.appendChild(actions);
        list.appendChild(item);
      })(items[i]);
    }
  }

  function syncProvidersFromConfig(cfg) {
    if (!cfg) { return; }
    state.providersSeq++;
    if (Array.isArray(cfg.providers)) {
      state.providers = cfg.providers;
      state.activeProviderId = cfg.active_provider_id || '';
    } else if (cfg.active_provider_id !== undefined) {
      state.activeProviderId = cfg.active_provider_id || '';
    }
    deriveActiveProviderId();
    renderProviders();
  }

  function setProvidersFromResponse(providers, activeId) {
    state.providersSeq++;
    state.providers = Array.isArray(providers) ? providers : [];
    state.activeProviderId = activeId || '';
    deriveActiveProviderId();
    renderProviders();
  }

  function activeProviderNameOf(cfg) {
    var list = cfg && Array.isArray(cfg.providers) ? cfg.providers : state.providers;
    var activeId = cfg && cfg.active_provider_id !== undefined ? (cfg.active_provider_id || '') : state.activeProviderId;
    for (var i = 0; i < list.length; i++) {
      if (list[i] && list[i].id === activeId) { return asText(list[i].name || ''); }
    }
    return '';
  }

  function loadProviders() {
    if (state.locked) { return Promise.resolve(null); }
    var seq = ++state.providersSeq;
    return api('GET', '/api/ui/providers').then(function (data) {
      if (seq !== state.providersSeq || state.locked) { return null; }
      setProvidersFromResponse(data && data.providers, data && data.active_provider_id);
      return data;
    }).catch(function (err) {
      if (seq !== state.providersSeq) { return null; }
      if (err && err.code === 'HOST_LOCKED') { return null; }
      showAlert(els.configMessage, 'config.providers.load_failed', { message: formatError(err) });
      return null;
    });
  }

  function clearProviderAddForm() {
    if (els.providerName) { els.providerName.value = ''; }
    if (els.providerProtocol) { els.providerProtocol.value = 'openai'; }
    if (els.providerBaseUrl) { els.providerBaseUrl.value = ''; }
    if (els.providerModel) { els.providerModel.value = ''; }
    if (els.providerApiKey) { els.providerApiKey.value = ''; }
    if (els.providerReasoning) { els.providerReasoning.value = ''; }
    if (els.providerActivate) { els.providerActivate.checked = true; }
  }

  function setProviderAddOpen(open) {
    state.providerAddOpen = !!open;
    clearProviderAddForm();
    if (els.providerAddPanel) { els.providerAddPanel.hidden = !state.providerAddOpen; }
    if (els.providerNew) { els.providerNew.setAttribute('aria-expanded', state.providerAddOpen ? 'true' : 'false'); }
  }

  function openProviderAdd() {
    if (state.providerBusy || state.locked) { return; }
    hideAlert(els.configMessage);
    state.providerDeleteArmed = '';
    setProviderAddOpen(true);
    renderProviders();
    if (els.providerName && typeof els.providerName.focus === 'function') {
      try { els.providerName.focus(); } catch (err) {}
    }
  }

  // After a provider write the Host response already carries the new list, so
  // re-read GET config to refill the active provider fields and global settings.
  function refreshConfigAfterProviderChange(okKey) {
    var seq = ++state.providerRefreshSeq;
    return api('GET', '/api/ui/config').then(function (cfg) {
      if (seq !== state.providerRefreshSeq || state.locked) { return; }
      state.config = cfg;
      state.configError = null;
      syncProvidersFromConfig(cfg);
      fillConfigForm(cfg);
      updateConfigMeta();
      renderConfigSummary();
      resetModelsUi();
      if (okKey === 'config.providers.added') { showOk(els.configMessage, 'config.providers.added'); }
      else if (okKey === 'config.providers.activated') { showOk(els.configMessage, 'config.providers.activated'); }
      else if (okKey === 'config.providers.deleted') { showOk(els.configMessage, 'config.providers.deleted'); }
    }).catch(function (err) {
      if (seq !== state.providerRefreshSeq) { return; }
      if (err && err.code === 'HOST_LOCKED') { return; }
      showAlert(els.configMessage, 'config.providers.load_failed', { message: formatError(err) });
    });
  }

  function activateProvider(id) {
    if (state.providerBusy || state.locked || !id) { return; }
    state.providerBusy = true;
    state.providerDeleteArmed = '';
    hideAlert(els.configMessage);
    renderProviders();
    api('POST', '/api/ui/providers/' + encodeURIComponent(id) + '/activate').then(function (data) {
      state.providerBusy = false;
      setProvidersFromResponse(data && data.providers, data && data.active_provider_id);
      return refreshConfigAfterProviderChange('config.providers.activated');
    }).catch(function (err) {
      state.providerBusy = false;
      renderProviders();
      if (err && err.code === 'HOST_LOCKED') { return; }
      showAlert(els.configMessage, 'config.providers.failed', { message: formatError(err) });
    });
  }

  function handleProviderDelete(id) {
    if (state.providerBusy || state.locked || !id) { return; }
    if (state.providerDeleteArmed !== id) {
      state.providerDeleteArmed = id;
      renderProviders();
      return;
    }
    state.providerDeleteArmed = '';
    state.providerBusy = true;
    hideAlert(els.configMessage);
    renderProviders();
    api('DELETE', '/api/ui/providers/' + encodeURIComponent(id)).then(function (data) {
      state.providerBusy = false;
      setProvidersFromResponse(data && data.providers, data && data.active_provider_id);
      return refreshConfigAfterProviderChange('config.providers.deleted');
    }).catch(function (err) {
      state.providerBusy = false;
      renderProviders();
      if (err && err.code === 'HOST_LOCKED') { return; }
      showAlert(els.configMessage, 'config.providers.failed', { message: formatError(err) });
    });
  }

  function handleCreateProvider() {
    if (state.providerBusy || state.locked) { return; }
    hideAlert(els.configMessage);
    var name = els.providerName ? String(els.providerName.value).trim() : '';
    var protocol = els.providerProtocol ? els.providerProtocol.value : 'openai';
    var baseURL = els.providerBaseUrl ? String(els.providerBaseUrl.value).trim() : '';
    var model = els.providerModel ? String(els.providerModel.value).trim() : '';
    var typedKey = els.providerApiKey ? String(els.providerApiKey.value) : '';
    var reasoning = els.providerReasoning ? els.providerReasoning.value : '';
    if (name === '') { showAlert(els.configMessage, 'config.providers.need_name'); return; }
    if (!validModelBaseURL(baseURL)) { showAlert(els.configMessage, 'config.providers.need_url'); return; }
    if (model === '') { showAlert(els.configMessage, 'config.providers.need_model'); return; }
    var body = {
      name: name,
      protocol: protocol || 'openai',
      base_url: baseURL,
      model: model,
      reasoning_effort: reasoning
    };
    if (typedKey !== '') { body.api_key = typedKey; }
    if (els.providerActivate && els.providerActivate.checked) { body.activate = true; }
    state.providerBusy = true;
    renderProviders();
    api('POST', '/api/ui/providers', body).then(function (data) {
      state.providerBusy = false;
      if (els.providerApiKey) { els.providerApiKey.value = ''; }
      setProvidersFromResponse(data && data.providers, data && data.active_provider_id);
      setProviderAddOpen(false);
      return refreshConfigAfterProviderChange('config.providers.added');
    }).catch(function (err) {
      state.providerBusy = false;
      renderProviders();
      if (err && err.code === 'HOST_LOCKED') { return; }
      showAlert(els.configMessage, 'config.providers.failed', { message: redactKeyFromText(formatError(err), typedKey) });
    });
  }

  function updateExportButton() {
    if (!els.exportLog) { return; }
    els.exportLog.disabled = state.locked || !state.currentId || state.exporting;
  }

  function safeExportFileName(id) {
    return 'mote-session-' + String(id).replace(/[^A-Za-z0-9._-]/g, '_') + '.json';
  }

  function exportCurrentSession() {
    if (!state.currentId || state.exporting || state.locked) { return; }
    var id = state.currentId;
    state.exporting = true;
    updateExportButton();
    api('GET', '/api/ui/sessions/' + encodeURIComponent(id) + '/export').then(function (data) {
      if (state.locked) { return; }
      var filename = safeExportFileName(id);
      var blob = new Blob([JSON.stringify(data, null, 2) + '\n'], { type: 'application/json' });
      var url = URL.createObjectURL(blob);
      var a = document.createElement('a');
      a.href = url;
      a.download = filename;
      if (document.body && typeof document.body.appendChild === 'function') { document.body.appendChild(a); }
      a.click();
      if (a.parentNode && typeof a.parentNode.removeChild === 'function') { a.parentNode.removeChild(a); }
      else if (document.body && typeof document.body.removeChild === 'function') {
        try { document.body.removeChild(a); } catch (err) {}
      }
      try { URL.revokeObjectURL(url); } catch (err) {}
      showOk(els.chatError, 'export.ready', { filename: filename });
    }).catch(function (err) {
      if (state.locked || (err && err.code === 'HOST_LOCKED')) { return; }
      showAlert(els.chatError, 'export.failed', { message: formatError(err) });
    }).then(function () {
      state.exporting = false;
      updateExportButton();
    });
  }

  function renderSessions() {
    if (!els.sessionList) { return; }
    els.sessionList.textContent = '';
    els.sessionsEmpty.hidden = state.sessions.length > 0;
    state.sessions.forEach(function (s) {
      var li = document.createElement('li');
      var btn = document.createElement('button');
      btn.type = 'button';
      btn.className = 'session-item' + (s.id === state.currentId ? ' active' : '');
      if (s.id === state.currentId) { btn.setAttribute('aria-current', 'true'); }
      var title = document.createElement('span');
      title.className = 'session-title';
      title.textContent = s.title || t('session.untitled');
      var meta = document.createElement('span');
      meta.className = 'session-time';
      meta.textContent = formatTime(s.updated_at);
      btn.appendChild(title);
      btn.appendChild(meta);
      btn.addEventListener('click', function () { selectSession(s.id); });
      li.appendChild(btn);
      els.sessionList.appendChild(li);
    });
    updateExportButton();
  }

  function updateSession(session) {
    if (!session || !session.id) { return; }
    for (var i = 0; i < state.sessions.length; i++) {
      if (state.sessions[i].id === session.id) { state.sessions[i] = session; break; }
    }
    renderSessions();
  }

  function showPlaceholder(text) {
    if (!els.messages) { return; }
    els.messages.textContent = '';
    var p = document.createElement('p');
    p.className = 'placeholder';
    p.textContent = text;
    els.messages.appendChild(p);
  }

  function roleLabel(role) {
    switch (role) {
      case 'user': return t('role.user');
      case 'assistant': return t('role.assistant');
      case 'tool': return t('role.tool');
      case 'system': return t('role.system');
      default: return role || t('role.message');
    }
  }

  function summarizeArgs(raw) {
    var s = String(raw || '').replace(/\s+/g, ' ').trim();
    if (s === '') { return t('tool.no_args'); }
    if (s.length > 160) { s = s.slice(0, 160) + '…'; }
    return s;
  }

  function prettyArgs(raw) {
    try { return JSON.stringify(JSON.parse(raw), null, 2); } catch (err) { return raw; }
  }

  // ---- session_log entries ------------------------------------------------
  // entries is the complete append-only log: user/message, assistant/message
  // (including reasoning), tool/call and tool/result. The model-visible
  // messages projection is never used for rendering.

  function parseEntryData(entry) {
    var raw = entry && entry.data;
    if (raw && typeof raw === 'object') { return raw; }
    if (typeof raw === 'string' && raw !== '') {
      try {
        var parsed = JSON.parse(raw);
        if (parsed && typeof parsed === 'object') { return parsed; }
      } catch (err) { /* not JSON: treat as empty data */ }
    }
    return {};
  }

  function asText(value) {
    if (value === undefined || value === null) { return ''; }
    return typeof value === 'string' ? value : String(value);
  }

  function normalizeEntries(list) {
    if (!Array.isArray(list)) { return []; }
    var out = [];
    for (var i = 0; i < list.length; i++) {
      if (list[i] && typeof list[i] === 'object') { out.push(list[i]); }
    }
    var allSequenced = out.length > 0;
    for (var j = 0; j < out.length; j++) {
      if (typeof out[j].seq !== 'number') { allSequenced = false; break; }
    }
    if (allSequenced) {
      out.sort(function (a, b) { return a.seq - b.seq; });
    }
    return out;
  }

  function setLogAttrs(el, entry) {
    if (!entry) { return el; }
    if (entry.seq !== undefined && entry.seq !== null) {
      el.setAttribute('data-log-seq', String(entry.seq));
    }
    if (entry.type !== undefined && entry.type !== null) {
      el.setAttribute('data-log-type', String(entry.type));
    }
    return el;
  }

  function entryCallID(entry) {
    return asText(parseEntryData(entry).call_id);
  }

  function createMessageArticle(entry, role) {
    var wrap = document.createElement('article');
    wrap.className = 'msg role-' + role.replace(/[^a-z]/gi, '');
    setLogAttrs(wrap, entry);
    var label = document.createElement('div');
    label.className = 'msg-role';
    label.textContent = roleLabel(role);
    wrap.appendChild(label);
    return wrap;
  }

  function appendMessageContent(wrap, text, role) {
    var body = document.createElement('div');
    body.className = 'msg-content' + (text === '' ? ' empty' : '');
    if (text === '') {
      body.textContent = t('msg.empty');
    } else if (role === 'user') {
      appendUserQuoteContent(body, text);
    } else {
      body.textContent = text;
    }
    wrap.appendChild(body);
  }

  // ---- selected-text quotes ------------------------------------------------
  // A quote is ordinary Markdown: one "> " prefix per normalized line. It is
  // inserted into the textarea at the caret and sent as plain user text. The
  // same explicit blockquote lines are rendered literally in user bubbles.
  var QUOTE_BLOCK_TAGS = markdownNameSet('address article aside blockquote dd div dl dt figcaption figure footer h1 h2 h3 h4 h5 h6 header li main nav ol p pre section table tbody tfoot thead tr ul');
  var QUOTE_CELL_TAGS = markdownNameSet('td th');

  function normalizeQuoteNewlines(text) {
    return String(text === undefined || text === null ? '' : text).replace(/\r\n?/g, '\n');
  }

  function formatQuoteText(text) {
    var lines = normalizeQuoteNewlines(text).split('\n');
    for (var i = 0; i < lines.length; i++) { lines[i] = '> ' + lines[i]; }
    return lines.join('\n');
  }

  function quoteTextOf(text) {
    return normalizeQuoteNewlines(text).replace(/^ {0,3}>[ \t]?/gm, '');
  }

  function messageQuoteRanges(text) {
    var source = normalizeQuoteNewlines(text);
    var re = /^ {0,3}>[^\n]*(?:\n {0,3}>[^\n]*)*/gm;
    var ranges = [];
    var match;
    while ((match = re.exec(source)) !== null) {
      if (match[0] === '') { re.lastIndex++; continue; }
      if (quoteTextOf(match[0]).trim() !== '') {
        ranges.push({ start: match.index, end: match.index + match[0].length });
      }
    }
    return ranges;
  }

  // Mirror DSH's quote-rule separator: a blank-line run beside a quote shows
  // as one space, and newlines beyond that blank line stay line breaks. A
  // single newline stays literal; runs inside ordinary text are untouched.
  function userQuoteSeparatorText(count) {
    if (count < 2) { return ''; }
    var rest = count - 2;
    if (rest <= 0) { return ' '; }
    var out = '';
    for (var i = 0; i < rest; i++) { out += '\n'; }
    return out;
  }

  function userQuoteGapText(gap, afterQuote, beforeQuote) {
    if (gap === '') { return ''; }
    if (/^\n+$/.test(gap)) {
      if ((afterQuote || beforeQuote) && gap.length >= 2) { return userQuoteSeparatorText(gap.length); }
      return gap;
    }
    var lead = '';
    var trail = '';
    var rest = gap;
    if (afterQuote) {
      var leadCount = 0;
      while (leadCount < rest.length && rest.charAt(leadCount) === '\n') { leadCount++; }
      if (leadCount >= 2) { lead = userQuoteSeparatorText(leadCount); rest = rest.slice(leadCount); }
    }
    if (beforeQuote && rest !== '') {
      var trailCount = 0;
      while (trailCount < rest.length && rest.charAt(rest.length - 1 - trailCount) === '\n') { trailCount++; }
      if (trailCount >= 2) { trail = userQuoteSeparatorText(trailCount); rest = rest.slice(0, rest.length - trailCount); }
    }
    return lead + rest + trail;
  }

  function appendUserQuoteContent(body, text) {
    var source = normalizeQuoteNewlines(text);
    var ranges = messageQuoteRanges(source);
    if (ranges.length === 0) { body.appendChild(document.createTextNode(source)); return; }
    body.classList.add('has-user-quote');
    var cursor = 0;
    var previousQuote = false;
    for (var i = 0; i < ranges.length; i++) {
      var range = ranges[i];
      if (range.start > cursor) {
        var gap = userQuoteGapText(source.slice(cursor, range.start), previousQuote, true);
        if (gap !== '') { body.appendChild(document.createTextNode(gap)); }
      }
      var quote = document.createElement('blockquote');
      quote.className = 'md-user-quote';
      quote.setAttribute('data-user-quote', 'true');
      quote.appendChild(document.createTextNode(quoteTextOf(source.slice(range.start, range.end))));
      body.appendChild(quote);
      cursor = range.end;
      previousQuote = true;
    }
    if (cursor < source.length) {
      var tail = userQuoteGapText(source.slice(cursor), previousQuote, false);
      if (tail !== '') { body.appendChild(document.createTextNode(tail)); }
    }
  }

  // ---- quote action, selection validation and insertion -------------------
  function quoteContentOfNode(node) {
    var cur = node;
    while (cur) {
      if (cur.nodeType === 1 && cur.classList && cur.classList.contains('msg-content')) { return cur; }
      cur = cur.parentNode;
    }
    return null;
  }

  function nodeInside(node, ancestor) {
    var cur = node;
    while (cur) {
      if (cur === ancestor) { return true; }
      cur = cur.parentNode;
    }
    return false;
  }

  function quoteNodeHidden(node, stopAt) {
    var cur = node;
    while (cur && cur !== stopAt) {
      if (cur.nodeType === 1) {
        if (cur.hidden) { return true; }
        var tag = String(cur.tagName || '').toUpperCase();
        if (tag === 'BUTTON' || tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || tag === 'OPTION') { return true; }
        if (cur.getAttribute) {
          if (cur.getAttribute('hidden') !== null) { return true; }
          if (cur.getAttribute('inert') !== null) { return true; }
          if (cur.getAttribute('aria-hidden') === 'true') { return true; }
        }
        if (cur.classList && (cur.classList.contains('sr-only') || cur.classList.contains('quote-assist'))) { return true; }
      }
      cur = cur.parentNode;
    }
    return false;
  }

  function quoteProjectExcluded(el) {
    if (el.hidden) { return true; }
    if (el.classList && (el.classList.contains('sr-only') || el.classList.contains('quote-assist') || el.classList.contains('quote-status'))) { return true; }
    if (el.getAttribute) {
      if (el.getAttribute('hidden') !== null || el.getAttribute('inert') !== null) { return true; }
      if (el.getAttribute('aria-hidden') === 'true') { return true; }
    }
    var tag = String(el.tagName || '').toUpperCase();
    return tag === 'BUTTON' || tag === 'SCRIPT' || tag === 'STYLE' || tag === 'TEXTAREA' || tag === 'INPUT' || tag === 'SELECT';
  }

  function quoteProjectBoundary(node) {
    if (!node || node.nodeType !== 1) { return ''; }
    var tag = String(node.tagName || '').toUpperCase();
    if (QUOTE_CELL_TAGS[tag]) { return '\t'; }
    if (QUOTE_BLOCK_TAGS[tag]) { return '\n'; }
    return '';
  }

  function quoteProjectNode(node) {
    if (!node) { return ''; }
    if (node.nodeType === 3) { return node.textContent || ''; }
    if (node.nodeType === 11) { return quoteProjectChildren(node); }
    if (node.nodeType !== 1) { return ''; }
    var tag = String(node.tagName || '').toUpperCase();
    if (tag === 'BR') { return '\n'; }
    if (quoteProjectExcluded(node)) { return ''; }
    return quoteProjectChildren(node);
  }

  function quoteProjectChildren(parent) {
    var kids = parent.childNodes || parent.children || [];
    var text = '';
    var previous = null;
    for (var i = 0; i < kids.length; i++) {
      var child = kids[i];
      var fragment = quoteProjectNode(child);
      if (fragment === '') { continue; }
      if (previous !== null) {
        var left = quoteProjectBoundary(previous);
        var right = quoteProjectBoundary(child);
        var sep = (left === '\n' || right === '\n') ? '\n' : ((left === '\t' || right === '\t') ? '\t' : '');
        if (sep === '\n') {
          if (text.charAt(text.length - 1) !== '\n' && fragment.charAt(0) !== '\n') { text += '\n'; }
        } else if (sep === '\t') {
          var last = text.charAt(text.length - 1);
          if (last !== '\t' && last !== '\n' && fragment.charAt(0) !== '\t' && fragment.charAt(0) !== '\n') { text += '\t'; }
        }
      }
      text += fragment;
      previous = child;
    }
    return text;
  }

  function extractQuoteSelectionText(range) {
    try {
      if (range && typeof range.cloneContents === 'function') {
        var projected = quoteProjectNode(range.cloneContents());
        if (projected !== '') { return projected; }
      }
    } catch (err) {}
    try { return range && typeof range.toString === 'function' ? range.toString() : ''; } catch (err2) { return ''; }
  }

  function quoteSelectionBlocked() {
    if (state.locked || state.approval) { return true; }
    if (!state.currentId || state.loadingMessages) { return true; }
    if (!els.input || els.input.disabled) { return true; }
    if (els.composer && els.composer.hidden) { return true; }
    if (els.appShell && els.appShell.hidden) { return true; }
    if (els.lockScreen && !els.lockScreen.hidden) { return true; }
    if (els.configPanel && !els.configPanel.hidden) { return true; }
    return false;
  }

  function readQuoteSelection() {
    if (quoteSelectionBlocked()) { return null; }
    var sel = null;
    try {
      if (typeof window.getSelection === 'function') { sel = window.getSelection(); }
      else if (typeof document.getSelection === 'function') { sel = document.getSelection(); }
    } catch (err) { sel = null; }
    if (!sel || sel.rangeCount !== 1 || sel.isCollapsed) { return null; }
    var range = null;
    try { range = sel.getRangeAt(0); } catch (err2) { return null; }
    if (!range || range.collapsed) { return null; }
    var startNode = range.startContainer;
    var endNode = range.endContainer;
    if (!startNode || !endNode) { return null; }
    if (els.input && (nodeInside(startNode, els.input) || nodeInside(endNode, els.input))) { return null; }
    var startContent = quoteContentOfNode(startNode);
    var endContent = quoteContentOfNode(endNode);
    if (!startContent || startContent !== endContent) { return null; }
    if (!els.messages || !nodeInside(startContent, els.messages)) { return null; }
    if (startContent.hidden) { return null; }
    if (quoteNodeHidden(startNode, startContent) || quoteNodeHidden(endNode, startContent)) { return null; }
    var text = normalizeQuoteNewlines(extractQuoteSelectionText(range)).replace(/^\s+|\s+$/g, '');
    if (text === '') { return null; }
    return { text: text, range: range, source: startContent };
  }

  function syncQuoteLabels() {
    if (els.quoteLabel) { els.quoteLabel.textContent = t('quote.add'); }
    if (els.quoteAssist) { els.quoteAssist.textContent = t('quote.assistant'); }
    if (els.quoteBtn) {
      els.quoteBtn.setAttribute('aria-label', t('quote.label'));
      els.quoteBtn.setAttribute('title', t('quote.title'));
    }
  }

  function hideQuoteAction() {
    quoteCandidate = '';
    if (els.quoteAction) { els.quoteAction.hidden = true; }
  }

  function positionQuoteAction(rect) {
    var el = els.quoteAction;
    if (!el || !rect) { return; }
    var vw = Number(window.innerWidth || (document.documentElement && document.documentElement.clientWidth) || 0) || 1024;
    var vh = Number(window.innerHeight || (document.documentElement && document.documentElement.clientHeight) || 0) || 768;
    var bw = Number(el.offsetWidth || 0) || 78;
    var bh = Number(el.offsetHeight || 0) || 32;
    var pad = 8;
    var gap = 8;
    var rw = typeof rect.width === 'number' ? rect.width : ((rect.right || 0) - (rect.left || 0));
    var left = rect.left + (rw - bw) / 2;
    if (left < pad) { left = pad; }
    if (left + bw > vw - pad) { left = vw - bw - pad; }
    if (left < pad) { left = pad; }
    var top = rect.top - bh - gap;
    if (top < pad) { top = rect.bottom + gap; }
    if (top + bh > vh - pad) { top = vh - bh - pad; }
    if (top < pad) { top = pad; }
    el.style.left = Math.round(left) + 'px';
    el.style.top = Math.round(top) + 'px';
  }

  function updateQuoteAction() {
    var selected = readQuoteSelection();
    if (!selected || !els.quoteAction) { hideQuoteAction(); return; }
    var rect = null;
    try { rect = selected.range.getBoundingClientRect ? selected.range.getBoundingClientRect() : null; } catch (err) { rect = null; }
    if (!rect || !isFinite(rect.left) || !isFinite(rect.top) || !isFinite(rect.bottom) || !isFinite(rect.right)) { hideQuoteAction(); return; }
    var rw = typeof rect.width === 'number' ? rect.width : (rect.right - rect.left);
    var rh = typeof rect.height === 'number' ? rect.height : (rect.bottom - rect.top);
    if (!(rw > 0) && !(rh > 0)) { hideQuoteAction(); return; }
    var viewWidth = Number(window.innerWidth || (document.documentElement && document.documentElement.clientWidth) || 0) || 1024;
    var viewHeight = Number(window.innerHeight || (document.documentElement && document.documentElement.clientHeight) || 0) || 768;
    if (rect.bottom < 0 || rect.top > viewHeight || rect.right < 0 || rect.left > viewWidth) { hideQuoteAction(); return; }
    quoteCandidate = selected.text;
    els.quoteAction.hidden = false;
    syncQuoteLabels();
    positionQuoteAction(rect);
  }

  function countTrailingNewlines(text) {
    var n = 0;
    for (var i = text.length - 1; i >= 0 && text.charAt(i) === '\n'; i--) { n++; }
    return n;
  }

  function countLeadingNewlines(text) {
    var n = 0;
    while (n < text.length && text.charAt(n) === '\n') { n++; }
    return n;
  }

  function buildQuoteInsertion(value, selectionStart, selectionEnd, quoteText) {
    var text = String(value === undefined || value === null ? '' : value);
    var raw = normalizeQuoteNewlines(quoteText).replace(/^\s+|\s+$/g, '');
    if (raw === '') { return null; }
    var start = Number(selectionStart);
    var end = Number(selectionEnd);
    if (!isFinite(start)) { start = text.length; }
    if (!isFinite(end)) { end = start; }
    start = Math.max(0, Math.min(Math.floor(start), text.length));
    end = Math.max(start, Math.min(Math.floor(end), text.length));
    var prefix = text.slice(0, start);
    var suffix = text.slice(end);
    var formatted = formatQuoteText(raw);
    var leading = '';
    if (prefix.length > 0) {
      var tailCount = countTrailingNewlines(prefix);
      if (tailCount < 2) { leading = tailCount === 0 ? '\n\n' : '\n'; }
    }
    var suffixNewlines = countLeadingNewlines(suffix);
    var trailing = '';
    if (suffix.length > 0) {
      if (suffixNewlines < 2) { trailing = suffixNewlines === 0 ? '\n\n' : '\n'; }
    } else {
      trailing = '\n\n';
    }
    var insertion = leading + formatted + trailing;
    var caret = prefix.length + insertion.length + suffixNewlines;
    return {
      value: prefix + insertion + suffix,
      selectionStart: caret,
      selectionEnd: caret,
      caret: caret,
      inserted: insertion,
      formattedQuote: formatted
    };
  }

  function clearQuoteBrowserSelection() {
    try {
      var sel = typeof window.getSelection === 'function' ? window.getSelection() : (document.getSelection ? document.getSelection() : null);
      if (sel && typeof sel.removeAllRanges === 'function') { sel.removeAllRanges(); }
    } catch (err) {}
  }

  function dispatchQuoteInputEvent() {
    var ev = null;
    try { if (typeof window.Event === 'function') { ev = new window.Event('input', { bubbles: true }); } } catch (err) { ev = null; }
    if (ev && typeof els.input.dispatchEvent === 'function') { els.input.dispatchEvent(ev); }
    else { autoGrow(); }
  }

  function insertQuoteText(rawText) {
    if (quoteSelectionBlocked() || !els.input) { return false; }
    var start = typeof els.input.selectionStart === 'number' ? els.input.selectionStart : els.input.value.length;
    var end = typeof els.input.selectionEnd === 'number' ? els.input.selectionEnd : start;
    var plan = buildQuoteInsertion(els.input.value, start, end, rawText);
    if (!plan) { return false; }
    els.input.value = plan.value;
    try { if (typeof els.input.setSelectionRange === 'function') { els.input.setSelectionRange(plan.selectionStart, plan.selectionEnd); } } catch (err) {}
    clearQuoteBrowserSelection();
    hideQuoteAction();
    dispatchQuoteInputEvent();
    try { if (typeof els.input.focus === 'function') { els.input.focus(); } } catch (err2) {}
    try { if (typeof els.input.setSelectionRange === 'function') { els.input.setSelectionRange(plan.selectionStart, plan.selectionEnd); } } catch (err3) {}
    if (els.quoteStatus) {
      els.quoteStatus.textContent = '';
      els.quoteStatus.textContent = t('quote.inserted');
    }
    return true;
  }

  function insertQuoteFromAction() {
    if (!els.quoteAction || els.quoteAction.hidden) { return false; }
    if (quoteSelectionBlocked()) { hideQuoteAction(); return false; }
    var selected = readQuoteSelection();
    var text = selected ? selected.text : quoteCandidate;
    if (!text || !/\S/.test(text)) { hideQuoteAction(); return false; }
    return insertQuoteText(text);
  }

  function isQuoteInteractiveTarget(target) {
    if (!target || target === document || target === document.body || target === els.quoteBtn) { return false; }
    var tag = String(target.tagName || '').toUpperCase();
    return tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || tag === 'BUTTON' || tag === 'A' || tag === 'SUMMARY' || tag === 'OPTION';
  }

  function tryQuoteKeyboardShortcut(ev) {
    if (!ev || ev.isComposing) { return false; }
    if (quoteSelectionBlocked()) { return false; }
    if (isQuoteInteractiveTarget(ev.target || document.activeElement || null)) { return false; }
    var selected = readQuoteSelection();
    var text = selected ? selected.text : ((els.quoteAction && !els.quoteAction.hidden) ? quoteCandidate : '');
    if (!text || !/\S/.test(text)) { return false; }
    if (typeof ev.preventDefault === 'function') { ev.preventDefault(); }
    if (typeof ev.stopPropagation === 'function') { ev.stopPropagation(); }
    return insertQuoteText(text);
  }


  // ---- assistant Markdown rendering ---------------------------------------
  // A small dependency-free renderer that builds DOM nodes only. Raw HTML is
  // never interpreted: all model text becomes text nodes and only the
  // supported Markdown structures are created as elements. Link targets are
  // restricted to http(s) and mailto schemes.
  var MD_TICK = '\u0060';
  var MD_MAX_INLINE_DEPTH = 12;
  var MD_MAX_INLINE_SEARCH = 4096;
  var MD_MAX_EMPHASIS_SEARCHES = 1500;

  // ---- raw HTML allowlist sanitizer ---------------------------------------
  // Raw HTML is tokenized here and rebuilt exclusively with document.createElement:
  // an allowlist of formatting/structural elements plus a few safe attributes.
  // Event handlers, style, class/id and unknown attributes are never copied;
  // active-content containers are dropped together with their content. No HTML
  // sink is involved, so the strict CSP (script-src 'self'; style-src 'self')
  // stays unchanged.
  function markdownNameSet(names) {
    var map = {};
    var list = names.split(' ');
    for (var i = 0; i < list.length; i++) { if (list[i]) { map[list[i]] = true; } }
    return map;
  }
  var MD_HTML_ALLOWED = markdownNameSet('a abbr b bdi bdo blockquote br caption cite code dd del details dfn div dl dt em figcaption figure font ' +
    'h1 h2 h3 h4 h5 h6 hr i ins kbd li mark ol p pre q s samp section small span strong sub summary sup table tbody td tfoot th thead time tr u ul var wbr');
  var MD_HTML_VOID = markdownNameSet('br hr wbr');
  var MD_HTML_DROP = markdownNameSet('script style iframe object embed svg math template noscript noframes textarea title xmp plaintext ' +
    'listing applet frame frameset');
  var MD_HTML_BLOCK = markdownNameSet('address article aside blockquote details div dl fieldset figcaption figure footer form h1 h2 h3 h4 h5 h6 ' +
    'header hr main nav ol p pre section summary table tbody td tfoot th thead tr ul li');
  var MD_HTML_ENTITIES = {
    amp: '&', lt: '<', gt: '>', quot: '"', apos: "'", nbsp: '\u00a0', copy: '\u00a9', reg: '\u00ae',
    trade: '\u2122', hellip: '\u2026', mdash: '\u2014', ndash: '\u2013', laquo: '\u00ab', raquo: '\u00bb',
    times: '\u00d7', divide: '\u00f7', middot: '\u00b7', bull: '\u2022', colon: ':', sol: '/', num: '#',
    tab: '\t', newline: '\n'
  };

  function markdownHasOwn(obj, key) { return Object.prototype.hasOwnProperty.call(obj, key); }

  function markdownDecodeEntities(text) {
    if (!text || text.indexOf('&') < 0) { return text; }
    return String(text).replace(/&(?:#(\d+)|#[xX]([0-9a-fA-F]+)|([A-Za-z][A-Za-z0-9]+));/g, function (all, dec, hex, named) {
      if (named) {
        var lower = named.toLowerCase();
        return markdownHasOwn(MD_HTML_ENTITIES, lower) ? MD_HTML_ENTITIES[lower] : all;
      }
      var code = dec ? parseInt(dec, 10) : parseInt(hex, 16);
      if (!isFinite(code) || code <= 0 || code > 0x10ffff || (code >= 0xd800 && code <= 0xdfff)) { return '\ufffd'; }
      try { return String.fromCodePoint(code); } catch (err) { return all; }
    });
  }

  function markdownParseHtmlAttrs(src) {
    var attrs = {};
    var i = 0;
    var n = src.length;
    while (i < n) {
      while (i < n && /[\s/]/.test(src.charAt(i))) { i++; }
      if (i >= n) { break; }
      var nameStart = i;
      while (i < n && !/[\s=/>]/.test(src.charAt(i))) { i++; }
      var name = src.slice(nameStart, i).toLowerCase();
      if (name === '') { i++; continue; }
      while (i < n && /\s/.test(src.charAt(i))) { i++; }
      var value = '';
      if (src.charAt(i) === '=') {
        i++;
        while (i < n && /\s/.test(src.charAt(i))) { i++; }
        var q = src.charAt(i);
        if (q === '"' || q === "'") {
          i++;
          var vstart = i;
          while (i < n && src.charAt(i) !== q) { i++; }
          value = src.slice(vstart, i);
          if (i < n) { i++; }
        } else {
          var ustart = i;
          while (i < n && !/[\s>]/.test(src.charAt(i))) { i++; }
          value = src.slice(ustart, i);
        }
      }
      if (!markdownHasOwn(attrs, name)) { attrs[name] = markdownDecodeEntities(value); }
    }
    return attrs;
  }

  // Parse one tag / comment / declaration at start. Returns null when the text
  // is not a complete tag (streaming partials stay literal until '>' arrives).
  function markdownParseHtmlTagAt(text, start) {
    var n = text.length;
    if (text.charAt(start) !== '<') { return null; }
    if (text.slice(start, start + 4) === '<!--') {
      var cend = text.indexOf('-->', start + 4);
      return cend < 0 ? null : { kind: 'skip', end: cend + 3 };
    }
    if (text.charAt(start + 1) === '!' || text.charAt(start + 1) === '?') {
      var dend = text.indexOf('>', start + 2);
      return dend < 0 ? null : { kind: 'skip', end: dend + 1 };
    }
    var i = start + 1;
    var closing = false;
    if (text.charAt(i) === '/') { closing = true; i++; }
    var nameStart = i;
    if (!/[A-Za-z]/.test(text.charAt(i))) { return null; }
    i++;
    while (i < n && /[A-Za-z0-9-]/.test(text.charAt(i))) { i++; }
    var name = text.slice(nameStart, i).toLowerCase();
    if (!closing && !(i >= n || /[\s/>]/.test(text.charAt(i)))) { return null; }
    var j = i;
    var quote = '';
    while (j < n) {
      var ch = text.charAt(j);
      if (quote) {
        if (ch === quote) { quote = ''; }
      } else if (ch === '"' || ch === "'") {
        quote = ch;
      } else if (ch === '>') {
        break;
      }
      j++;
    }
    if (j >= n) { return null; }
    if (closing) { return { kind: 'close', name: name, end: j + 1 }; }
    var inner = text.slice(i, j);
    var selfClosing = /\/\s*$/.test(inner);
    if (selfClosing) { inner = inner.replace(/\/\s*$/, ''); }
    return { kind: selfClosing ? 'self' : 'open', name: name, attrs: markdownParseHtmlAttrs(inner), end: j + 1 };
  }

  function markdownSafeInt(value, min, max) {
    var s = String(value === undefined || value === null ? '' : value).trim();
    if (!/^\d{1,6}$/.test(s)) { return null; }
    var num = parseInt(s, 10);
    if (num < min || num > max) { return null; }
    return num;
  }

  // ---- strictly validated inline CSS (applied via CSSOM) -------------------
  // Only five presentational properties are accepted. Values are validated
  // against narrow grammars that reject url(), expression(), var(), escapes,
  // comments, !important and any additional declaration. Styles are assigned
  // through element.style (CSSOM) rather than a style attribute, so the strict
  // style-src 'self' CSP is not weakened and does not need unsafe-inline.
  var MD_SAFE_STYLE_PROPS = { color: true, 'background-color': true, 'font-weight': true, 'font-style': true, 'text-decoration': true };

  function markdownSafeColorValue(value) {
    var v = String(value).trim();
    if (/^(?:#[0-9a-fA-F]{3}|#[0-9a-fA-F]{4}|#[0-9a-fA-F]{6}|#[0-9a-fA-F]{8})$/.test(v)) { return v; }
    if (/^[a-zA-Z]{3,24}$/.test(v)) { return v; }
    if (/^(?:rgb|rgba|hsl|hsla)\(\s*[0-9a-zA-Z.%+\-,\s/]+\)$/i.test(v)) { return v; }
    return '';
  }

  function markdownSafeStyleValue(prop, value) {
    var v = String(value).trim().replace(/\s+/g, ' ');
    if (v === '' || v.length > 80) { return ''; }
    if (/[;{}<>\\@"'\x60]|\/\*|\*\/|url\s*\(|expression|var\s*\(|!important/i.test(v)) { return ''; }
    if (prop === 'color' || prop === 'background-color') {
      return markdownSafeColorValue(v);
    }
    if (prop === 'font-weight') {
      if (/^(?:normal|bold|bolder|lighter)$/i.test(v)) { return v.toLowerCase(); }
      if (/^[0-9]{1,4}(?:\.[0-9]+)?$/.test(v)) {
        var num = parseFloat(v);
        if (num >= 1 && num <= 1000) { return v; }
      }
      return '';
    }
    if (prop === 'font-style') {
      if (/^(?:normal|italic|oblique)(?:\s+-?[0-9]+(?:\.[0-9]+)?deg)?$/i.test(v)) { return v; }
      return '';
    }
    if (prop === 'text-decoration') {
      if (/^(?:none|underline|overline|line-through)(?:\s+(?:none|underline|overline|line-through))*$/i.test(v)) { return v; }
      if (/^(?:inherit|initial|unset)$/i.test(v)) { return v; }
      return '';
    }
    return '';
  }

  function markdownApplySafeStyle(el, raw) {
    var parts = String(raw === undefined || raw === null ? '' : raw).split(';');
    for (var i = 0; i < parts.length; i++) {
      var part = parts[i];
      var colon = part.indexOf(':');
      if (colon <= 0) { continue; }
      var prop = part.slice(0, colon).trim().toLowerCase();
      if (!markdownHasOwn(MD_SAFE_STYLE_PROPS, prop)) { continue; }
      var safeValue = markdownSafeStyleValue(prop, part.slice(colon + 1));
      if (!safeValue) { continue; }
      if (prop === 'color') { el.style.color = safeValue; }
      else if (prop === 'background-color') { el.style.backgroundColor = safeValue; }
      else if (prop === 'font-weight') { el.style.fontWeight = safeValue; }
      else if (prop === 'font-style') { el.style.fontStyle = safeValue; }
      else if (prop === 'text-decoration') { el.style.textDecoration = safeValue; }
    }
  }

  // Rebuild a clean element from parsed attributes. Only the attributes copied
  // here survive; on* handlers, class, id and all other attributes are dropped.
  // A strictly validated style subset is applied through CSSOM (el.style).
  function markdownCreateHtmlElement(name, attrs, options) {
    if (!MD_HTML_ALLOWED[name]) { return null; }
    var href = '';
    if (name === 'a') {
      if (options && options.allowLinks === false) { return null; }
      href = markdownSafeUrl(attrs.href);
      if (!href) { return null; }
    }
    var el = document.createElement(name);
    if (markdownHasOwn(attrs, 'style')) { markdownApplySafeStyle(el, attrs.style); }
    if (name === 'font' && markdownHasOwn(attrs, 'color')) {
      var fontColor = markdownSafeColorValue(attrs.color);
      if (fontColor) { el.style.color = fontColor; }
    }
    if (name === 'a') {
      el.className = 'md-link';
      el.setAttribute('href', href);
      el.setAttribute('target', '_blank');
      el.setAttribute('rel', 'noopener noreferrer');
    } else if (name === 'details') {
      if (markdownHasOwn(attrs, 'open')) { el.toggleAttribute('open', true); }
    } else if (name === 'ol') {
      if (markdownHasOwn(attrs, 'start')) {
        var start = markdownSafeInt(attrs.start, 0, 1000000);
        if (start !== null) { el.setAttribute('start', String(start)); }
      }
    } else if (name === 'td' || name === 'th') {
      if (markdownHasOwn(attrs, 'colspan')) { var cs = markdownSafeInt(attrs.colspan, 1, 1000); if (cs !== null) { el.setAttribute('colspan', String(cs)); } }
      if (markdownHasOwn(attrs, 'rowspan')) { var rs = markdownSafeInt(attrs.rowspan, 1, 1000); if (rs !== null) { el.setAttribute('rowspan', String(rs)); } }
      if (name === 'th' && (attrs.scope === 'row' || attrs.scope === 'col' || attrs.scope === 'rowgroup' || attrs.scope === 'colgroup')) {
        el.setAttribute('scope', attrs.scope);
      }
    } else if (name === 'time') {
      if (markdownHasOwn(attrs, 'datetime')) {
        var dt = String(attrs.datetime).slice(0, 100).trim();
        if (dt !== '') { el.setAttribute('datetime', dt); }
      }
    }
    if (markdownHasOwn(attrs, 'title')) {
      var title = String(attrs.title).replace(/[\u0000-\u0008\u000b\u000c\u000e-\u001f\u007f]/g, '').slice(0, 500);
      if (title !== '') { el.setAttribute('title', title); }
    }
    if (markdownHasOwn(attrs, 'dir') && (attrs.dir === 'ltr' || attrs.dir === 'rtl' || attrs.dir === 'auto')) {
      el.setAttribute('dir', attrs.dir);
    }
    if (markdownHasOwn(attrs, 'lang')) {
      var lang = String(attrs.lang).trim();
      if (/^[A-Za-z]{1,8}(?:-[A-Za-z0-9]{1,8}){0,4}$/.test(lang)) { el.setAttribute('lang', lang); }
    }
    return el;
  }

  // Skip a dangerous element with its content. Raw-text containers end at the
  // first closing tag; other containers honor nesting. Unclosed containers
  // swallow the remainder, matching browser parsing.
  function markdownSkipDangerousElement(text, from, name) {
    if (name === 'embed' || name === 'frame') { return from; }
    if (name === 'plaintext') { return text.length; }
    var rawText = name === 'script' || name === 'style' || name === 'textarea' || name === 'title' || name === 'xmp' ||
      name === 'iframe' || name === 'noembed' || name === 'noframes' || name === 'listing';
    if (rawText) {
      var re = new RegExp('<\\/' + name + '(?=[\\s>])[^>]*>', 'i');
      var rest = text.slice(from);
      var found = re.exec(rest);
      return found ? from + found.index + found[0].length : text.length;
    }
    var depth = 1;
    var tagRe = new RegExp('<(/?)' + name + '(?=[\\s/>])[^>]*>', 'gi');
    tagRe.lastIndex = from;
    var match;
    while ((match = tagRe.exec(text)) !== null) {
      if (match[1] === '/') {
        depth--;
        if (depth === 0) { return tagRe.lastIndex; }
      } else if (!/\/\s*>$/.test(match[0])) {
        depth++;
      }
    }
    return text.length;
  }

  function markdownFindDelimited(text, from, token) {
    var j = from;
    var limit = text.length - token.length;
    while (j <= limit) {
      if (text.charAt(j) === '\\') {
        if (text.slice(j, j + token.length) === token) { return j; }
        j += 2;
        continue;
      }
      if (text.slice(j, j + token.length) === token) { return j; }
      j++;
    }
    return -1;
  }

  // Inline $...$ (currency-safe closing rules) or $$...$$.
  function markdownParseDollarMath(text, i) {
    var n = text.length;
    if (text.charAt(i) !== '$') { return null; }
    if (text.charAt(i + 1) === '$') {
      var close = markdownFindDelimited(text, i + 2, '$$');
      if (close < 0) { return null; }
      var displayTex = text.slice(i + 2, close);
      if (displayTex.trim() === '') { return null; }
      return { tex: displayTex.trim(), end: close + 2, display: true };
    }
    var first = text.charAt(i + 1);
    if (first === '' || /\s/.test(first)) { return null; }
    var j = i + 1;
    while (j < n) {
      var c = text.charAt(j);
      if (c === '\\') { j += 2; continue; }
      if (c === '$') {
        var prev = text.charAt(j - 1);
        var after = text.charAt(j + 1);
        if (j > i + 1 && !/\s/.test(prev) && !/[0-9]/.test(after)) {
          return { tex: text.slice(i + 1, j), end: j + 1, display: false };
        }
        // This '$' cannot close the opener (whitespace/currency rule): treat
        // the opener as literal and let the scan resume from this dollar.
        return null;
      }
      j++;
    }
    return null;
  }

  // Block math: a line opening with $$ ... $$ or \[ ... \] (may span lines).
  function markdownMatchMathBlock(lines, i) {
    var first = lines[i].replace(/^ {0,3}/, '');
    var open = '';
    var closeToken = '';
    if (first.slice(0, 2) === '$$') { open = '$$'; closeToken = '$$'; }
    else if (first.slice(0, 2) === '\\[') { open = '\\['; closeToken = '\\]'; }
    else { return null; }
    var rest = first.slice(open.length);
    var same = markdownFindDelimited(rest, 0, closeToken);
    if (same >= 0) {
      var one = rest.slice(0, same).trim();
      if (one === '') { return null; }
      return { tex: one, next: i + 1 };
    }
    var body = [rest];
    var limit = Math.min(lines.length, i + 400);
    var j = i + 1;
    while (j < limit) {
      var at = markdownFindDelimited(lines[j], 0, closeToken);
      if (at >= 0) {
        body.push(lines[j].slice(0, at));
        var tex = body.join('\n').trim();
        if (tex === '') { return null; }
        return { tex: tex, next: j + 1 };
      }
      body.push(lines[j]);
      j++;
    }
    return null;
  }

  function appendMarkdownMath(parent, tex, display) {
    var wrap = document.createElement(display ? 'div' : 'span');
    wrap.className = 'md-math ' + (display ? 'md-math-display' : 'md-math-inline');
    var source = String(tex === undefined || tex === null ? '' : tex).trim();
    var engine = null;
    try {
      if (typeof katex !== 'undefined' && katex && typeof katex.render === 'function') { engine = katex; }
    } catch (err) { engine = null; }
    if (engine) {
      try {
        engine.render(source, wrap, { displayMode: !!display, output: 'mathml', throwOnError: true, trust: false, strict: 'ignore' });
        wrap.setAttribute('data-math', 'katex');
        parent.appendChild(wrap);
        return;
      } catch (err2) {
        wrap.textContent = '';
        wrap.className += ' md-math-error';
        wrap.setAttribute('title', String(err2 && err2.message ? err2.message : err2));
      }
    } else {
      wrap.className += ' md-math-fallback';
    }
    var code = document.createElement('code');
    code.className = 'md-math-source';
    code.textContent = source;
    wrap.appendChild(code);
    parent.appendChild(wrap);
  }

  // ---- GFM tables ----------------------------------------------------------
  function markdownCountBackslashes(text, index) {
    var count = 0;
    for (var i = index - 1; i >= 0 && text.charAt(i) === '\\'; i--) { count++; }
    return count;
  }

  function markdownHasUnescapedPipe(line) {
    for (var i = 0; i < line.length; i++) {
      if (line.charAt(i) === '|' && markdownCountBackslashes(line, i) % 2 === 0) { return true; }
    }
    return false;
  }

  // Split a table row on unescaped pipes, honoring leading/trailing optional
  // outer pipes, escaped \| cells, and pipes inside code spans. Code-span pipes
  // follow GFM: they must be backslash-escaped and become literal pipes.
  function markdownSplitTableRow(line) {
    var s = String(line).trim();
    if (s.charAt(0) === '|') { s = s.slice(1); }
    if (s.charAt(s.length - 1) === '|' && markdownCountBackslashes(s, s.length - 1) % 2 === 0) { s = s.slice(0, -1); }
    var cells = [];
    var cur = '';
    var i = 0;
    var n = s.length;
    while (i < n) {
      var ch = s.charAt(i);
      if (ch === '\\' && i + 1 < n) {
        var next = s.charAt(i + 1);
        if (next === '|') { cur += '|'; i += 2; continue; }
        cur += ch + next;
        i += 2;
        continue;
      }
      if (ch === MD_TICK) {
        var end = markdownSkipCodeSpan(s, i);
        if (end > i) {
          cur += s.slice(i, end).split('\\|').join('|');
          i = end;
          continue;
        }
      }
      if (ch === '|') { cells.push(cur.trim()); cur = ''; i++; continue; }
      cur += ch;
      i++;
    }
    cells.push(cur.trim());
    return cells;
  }

  function markdownTableAlignment(cell) {
    var c = String(cell).trim();
    if (!/^:?-+:?$/.test(c)) { return null; }
    var left = c.charAt(0) === ':';
    var right = c.charAt(c.length - 1) === ':';
    if (left && right) { return 'center'; }
    if (right) { return 'right'; }
    if (left) { return 'left'; }
    return '';
  }

  function markdownMatchTableAt(lines, i) {
    if (i + 1 >= lines.length) { return null; }
    if (markdownIndent(lines[i]) > 3) { return null; }
    if (!markdownHasUnescapedPipe(lines[i]) || !markdownHasUnescapedPipe(lines[i + 1])) { return null; }
    var header = markdownSplitTableRow(lines[i]);
    var delimiter = markdownSplitTableRow(lines[i + 1]);
    if (header.length < 1 || delimiter.length !== header.length) { return null; }
    var aligns = [];
    for (var c = 0; c < delimiter.length; c++) {
      var align = markdownTableAlignment(delimiter[c]);
      if (align === null) { return null; }
      aligns.push(align);
    }
    var rows = [];
    var j = i + 2;
    while (j < lines.length) {
      if (markdownIsBlank(lines[j])) { break; }
      if (markdownIsBlockStart(lines[j])) { break; }
      rows.push(markdownSplitTableRow(lines[j]));
      j++;
    }
    return { block: { type: 'table', header: header, aligns: aligns, rows: rows }, next: j };
  }

  function markdownAppendTableCell(rowEl, cellTag, align, text) {
    var cell = document.createElement(cellTag);
    if (align) {
      cell.className = 'md-align-' + align;
      cell.setAttribute('align', align);
    }
    appendMarkdownInline(cell, text, null, 0);
    rowEl.appendChild(cell);
  }

  function appendMarkdownTable(parent, block) {
    var wrap = document.createElement('div');
    wrap.className = 'md-table-wrap';
    var table = document.createElement('table');
    table.className = 'md-table';
    var thead = document.createElement('thead');
    var headRow = document.createElement('tr');
    for (var c = 0; c < block.header.length; c++) {
      markdownAppendTableCell(headRow, 'th', block.aligns[c] || '', block.header[c]);
    }
    thead.appendChild(headRow);
    table.appendChild(thead);
    var tbody = document.createElement('tbody');
    for (var r = 0; r < block.rows.length; r++) {
      var tr = document.createElement('tr');
      for (var k = 0; k < block.header.length; k++) {
        var cellText = block.rows[r][k] === undefined ? '' : block.rows[r][k];
        markdownAppendTableCell(tr, 'td', block.aligns[k] || '', cellText);
      }
      tbody.appendChild(tr);
    }
    table.appendChild(tbody);
    wrap.appendChild(table);
    parent.appendChild(wrap);
  }

  // ---- block-level raw HTML ------------------------------------------------
  function markdownHtmlBlockStart(line) {
    var m = /^ {0,3}<([A-Za-z][A-Za-z0-9-]*)(?=[\s/>])/.exec(line);
    if (!m) { return ''; }
    var name = m[1].toLowerCase();
    return (MD_HTML_BLOCK[name] || MD_HTML_DROP[name]) ? name : '';
  }

  function markdownMatchHtmlBlock(lines, i) {
    var line = lines[i];
    var trimmed = line.replace(/^ {0,3}/, '');
    if (trimmed.slice(0, 4) === '<!--') {
      var parts = [];
      var q = i;
      while (q < lines.length) {
        parts.push(lines[q]);
        if (lines[q].indexOf('-->') >= 0) { return { html: parts.join('\n'), next: q + 1 }; }
        q++;
      }
      return { html: parts.join('\n'), next: q };
    }
    var name = markdownHtmlBlockStart(line);
    if (!name) { return null; }
    if (MD_HTML_VOID[name]) { return { html: trimmed, next: i + 1 }; }
    var depth = 0;
    var closeRe = new RegExp('<(/?)' + name + '(?=[\\s/>])([^>]*)>', 'gi');
    var j = i;
    while (j < lines.length && j - i <= 400) {
      closeRe.lastIndex = 0;
      var m;
      while ((m = closeRe.exec(lines[j])) !== null) {
        if (m[1] === '/') { depth--; }
        else if (!/\/\s*>$/.test(m[0])) { depth++; }
      }
      if (depth <= 0) { return { html: lines.slice(i, j + 1).join('\n'), next: j + 1 }; }
      j++;
    }
    var end = i;
    while (end < lines.length && !markdownIsBlank(lines[end])) { end++; }
    if (end === i) { end = i + 1; }
    return { html: lines.slice(i, end).join('\n'), next: end };
  }

  function appendMarkdownHtmlBlock(parent, html) {
    var source = String(html === undefined || html === null ? '' : html);
    var current = parent;
    var stack = [];
    var buf = '';
    var i = 0;
    var n = source.length;
    function flushText() {
      if (buf !== '') { current.appendChild(document.createTextNode(markdownDecodeEntities(buf))); buf = ''; }
    }
    function closeTag(tagName) {
      for (var k = stack.length - 1; k >= 0; k--) {
        if (stack[k].name === tagName) {
          stack.length = k;
          current = k > 0 ? stack[k - 1].el : parent;
          return;
        }
      }
    }
    while (i < n) {
      var lt = source.indexOf('<', i);
      if (lt < 0) { buf += source.slice(i); break; }
      buf += source.slice(i, lt);
      var tok = markdownParseHtmlTagAt(source, lt);
      if (!tok) { buf += '<'; i = lt + 1; continue; }
      flushText();
      i = tok.end;
      if (tok.kind === 'skip') { continue; }
      if (tok.kind === 'close') { closeTag(tok.name); continue; }
      if (MD_HTML_DROP[tok.name]) { i = markdownSkipDangerousElement(source, tok.end, tok.name); continue; }
      if (!MD_HTML_ALLOWED[tok.name]) { continue; }
      var el = markdownCreateHtmlElement(tok.name, tok.attrs, null);
      if (!el) { continue; }
      current.appendChild(el);
      if (tok.kind === 'open' && !MD_HTML_VOID[tok.name]) {
        stack.push({ name: tok.name, el: el });
        current = el;
      }
    }
    flushText();
  }



  function markdownIsBlank(line) { return /^[ \t]*$/.test(line); }

  function markdownIndent(line) {
    var n = 0;
    for (var i = 0; i < line.length; i++) {
      var ch = line.charAt(i);
      if (ch === ' ') { n++; }
      else if (ch === '\t') { n += 4 - (n % 4); }
      else { break; }
    }
    return n;
  }

  function markdownStripIndent(line, count) {
    var removed = 0;
    var i = 0;
    while (i < line.length && removed < count) {
      var ch = line.charAt(i);
      if (ch === ' ') { removed++; i++; }
      else if (ch === '\t') { removed += 4 - (removed % 4); i++; }
      else { break; }
    }
    return line.slice(i);
  }

  function markdownListMatch(line) {
    var m = /^([ \t]*)([-+*])[ \t]+(.*)$/.exec(line);
    if (m) {
      return { indent: markdownIndent(m[1]), ordered: false, start: 1, marker: m[2], markerLen: 1, content: m[3] };
    }
    m = /^([ \t]*)(\d{1,9})([.)])[ \t]+(.*)$/.exec(line);
    if (m) {
      return { indent: markdownIndent(m[1]), ordered: true, start: parseInt(m[2], 10), marker: m[3], markerLen: m[2].length + 1, content: m[4] };
    }
    return null;
  }

  function markdownIsHR(line) {
    return /^ {0,3}(?:(?:\*[ \t]*){3,}|(?:-[ \t]*){3,}|(?:_[ \t]*){3,})$/.test(line);
  }

  function markdownIsBlockStart(line) {
    if (markdownIsBlank(line)) { return true; }
    if (/^ {0,3}(#{1,6})(?:[ \t]+.*)?[ \t]*$/.test(line)) { return true; }
    if (/^ {0,3}(\x60{3,}|~{3,})/.test(line)) { return true; }
    if (markdownIsHR(line)) { return true; }
    if (/^ {0,3}>/.test(line)) { return true; }
    if (/^ {0,3}(\$\$|\\\[)/.test(line)) { return true; }
    if (markdownHtmlBlockStart(line) !== '') { return true; }
    if (markdownListMatch(line)) { return true; }
    return false;
  }

  function parseMarkdownList(lines, startIndex, firstInfo) {
    var ordered = firstInfo.ordered;
    var start = firstInfo.start;
    var listIndent = firstInfo.indent;
    var markerKey = firstInfo.marker;
    var items = [];
    var i = startIndex;
    var n = lines.length;
    while (i < n) {
      if (markdownIsBlank(lines[i])) {
        var peek = i;
        while (peek < n && markdownIsBlank(lines[peek])) { peek++; }
        var peekInfo = peek < n ? markdownListMatch(lines[peek]) : null;
        if (peekInfo && peekInfo.indent === listIndent && peekInfo.ordered === ordered && peekInfo.marker === markerKey) {
          i = peek;
        } else {
          break;
        }
      }
      var info = markdownListMatch(lines[i]);
      if (!info || info.indent !== listIndent || info.ordered !== ordered || info.marker !== markerKey) { break; }
      var contentIndent = listIndent + info.markerLen + 1;
      i++;
      var itemLines = [info.content];
      while (i < n) {
        if (markdownIsBlank(lines[i])) {
          var j = i;
          while (j < n && markdownIsBlank(lines[j])) { j++; }
          if (j >= n) { i = j; break; }
          var jInfo = markdownListMatch(lines[j]);
          if (jInfo && jInfo.indent === listIndent && jInfo.ordered === ordered && jInfo.marker === markerKey) { break; }
          if (markdownIndent(lines[j]) <= listIndent) { break; }
          for (var b = i; b < j; b++) { itemLines.push(''); }
          i = j;
          continue;
        }
        var line = lines[i];
        var indent = markdownIndent(line);
        if (indent <= listIndent) {
          if (markdownListMatch(line)) { break; }
          if (markdownIsBlockStart(line)) { break; }
          itemLines.push(line.replace(/^[ \t]+/, ''));
          i++;
          continue;
        }
        itemLines.push(markdownStripIndent(line, Math.min(indent, contentIndent)));
        i++;
      }
      var task = null;
      var taskMatch = /^\[([ xX])\](?:[ \t]+(.*))?$/.exec(itemLines[0] || '');
      if (taskMatch) {
        task = taskMatch[1].toLowerCase() === 'x' ? 'checked' : 'unchecked';
        itemLines[0] = taskMatch[2] || '';
      }
      items.push({ blocks: parseMarkdownBlocks(itemLines), task: task });
    }
    return { block: { type: 'list', ordered: ordered, start: start, items: items }, next: i };
  }

  function parseMarkdownBlocks(lines) {
    var blocks = [];
    var i = 0;
    var n = lines.length;
    while (i < n) {
      var line = lines[i];
      if (markdownIsBlank(line)) { i++; continue; }
      var fence = /^ {0,3}(\x60{3,}|~{3,})[ \t]*(.*)$/.exec(line);
      if (fence) {
        var fenceChar = fence[1].charAt(0);
        var fenceLen = fence[1].length;
        var infoText = fence[2].trim();
        var lang = infoText === '' ? '' : infoText.split(/\s+/)[0];
        i++;
        var codeLines = [];
        while (i < n) {
          var closing = /^ {0,3}(\x60{3,}|~{3,})[ \t]*$/.exec(lines[i]);
          if (closing && closing[1].charAt(0) === fenceChar && closing[1].length >= fenceLen) { i++; break; }
          codeLines.push(lines[i]);
          i++;
        }
        blocks.push({ type: 'code', lang: lang, text: codeLines.join('\n') });
        continue;
      }
      var mathBlock = markdownMatchMathBlock(lines, i);
      if (mathBlock) {
        blocks.push({ type: 'math', tex: mathBlock.tex });
        i = mathBlock.next;
        continue;
      }
      var heading = /^ {0,3}(#{1,6})(?:[ \t]+(.*)|[ \t]*)$/.exec(line);
      if (heading) {
        var headingText = heading[2] || '';
        headingText = headingText.replace(/[ \t]+#+[ \t]*$/, '').trim();
        blocks.push({ type: 'heading', level: heading[1].length, text: headingText });
        i++;
        continue;
      }
      if (markdownIsHR(line)) { blocks.push({ type: 'hr' }); i++; continue; }
      if (/^ {0,3}>/.test(line)) {
        var quoteLines = [];
        while (i < n) {
          var qm = /^ {0,3}>[ ]?(.*)$/.exec(lines[i]);
          if (!qm) { break; }
          quoteLines.push(qm[1]);
          i++;
        }
        blocks.push({ type: 'blockquote', blocks: parseMarkdownBlocks(quoteLines) });
        continue;
      }
      var listInfo = markdownListMatch(line);
      if (listInfo && listInfo.indent <= 3) {
        var parsedList = parseMarkdownList(lines, i, listInfo);
        blocks.push(parsedList.block);
        i = parsedList.next;
        continue;
      }
      var tableMatch = markdownMatchTableAt(lines, i);
      if (tableMatch) {
        blocks.push(tableMatch.block);
        i = tableMatch.next;
        continue;
      }
      var htmlBlock = markdownMatchHtmlBlock(lines, i);
      if (htmlBlock) {
        blocks.push({ type: 'html', html: htmlBlock.html });
        i = htmlBlock.next;
        continue;
      }
      var paraLines = [line.replace(/^ {0,3}/, '')];
      i++;
      while (i < n) {
        if (markdownIsBlank(lines[i])) { break; }
        if (markdownIsBlockStart(lines[i])) { break; }
        if (markdownMatchTableAt(lines, i)) { break; }
        paraLines.push(lines[i].replace(/^ {0,3}/, ''));
        i++;
      }
      blocks.push({ type: 'paragraph', text: paraLines.join('\n') });
    }
    return blocks;
  }

  function markdownLanguageToken(lang) {
    return String(lang || '').replace(/[^A-Za-z0-9_+#.-]/g, '').slice(0, 32);
  }

  function appendMarkdownBlocks(parent, blocks) {
    for (var i = 0; i < blocks.length; i++) { appendMarkdownBlock(parent, blocks[i]); }
  }

  function appendMarkdownBlock(parent, block) {
    if (!block) { return; }
    var node;
    if (block.type === 'heading') {
      node = document.createElement('h' + block.level);
      appendMarkdownInline(node, block.text, null, 0);
      parent.appendChild(node);
      return;
    }
    if (block.type === 'paragraph') {
      node = document.createElement('p');
      appendMarkdownInline(node, block.text, null, 0);
      parent.appendChild(node);
      return;
    }
    if (block.type === 'code') {
      node = document.createElement('div');
      node.className = 'md-code-block';
      if (block.lang) {
        node.setAttribute('data-lang', block.lang);
        var head = document.createElement('div');
        head.className = 'md-code-head';
        var langEl = document.createElement('span');
        langEl.className = 'md-code-lang';
        langEl.textContent = block.lang;
        head.appendChild(langEl);
        node.appendChild(head);
      }
      var pre = document.createElement('pre');
      pre.className = 'md-pre';
      var code = document.createElement('code');
      var token = markdownLanguageToken(block.lang);
      if (token) { code.className = 'language-' + token; }
      code.textContent = block.text;
      pre.appendChild(code);
      node.appendChild(pre);
      parent.appendChild(node);
      return;
    }
    if (block.type === 'list') {
      node = document.createElement(block.ordered ? 'ol' : 'ul');
      if (block.ordered && block.start !== 1) { node.setAttribute('start', String(block.start)); }
      for (var li = 0; li < block.items.length; li++) {
        var item = block.items[li];
        var itemNode = document.createElement('li');
        if (item.task) {
          itemNode.className = 'md-task-item';
          var box = document.createElement('input');
          box.setAttribute('type', 'checkbox');
          box.className = 'md-task';
          box.disabled = true;
          box.checked = item.task === 'checked';
          if (box.checked) { box.setAttribute('checked', ''); }
          itemNode.appendChild(box);
        }
        appendMarkdownBlocks(itemNode, item.blocks);
        node.appendChild(itemNode);
      }
      parent.appendChild(node);
      return;
    }
    if (block.type === 'blockquote') {
      node = document.createElement('blockquote');
      appendMarkdownBlocks(node, block.blocks);
      parent.appendChild(node);
      return;
    }
    if (block.type === 'hr') {
      parent.appendChild(document.createElement('hr'));
      return;
    }
    if (block.type === 'math') {
      appendMarkdownMath(parent, block.tex, true);
      return;
    }
    if (block.type === 'table') {
      appendMarkdownTable(parent, block);
      return;
    }
    if (block.type === 'html') {
      appendMarkdownHtmlBlock(parent, block.html);
    }
  }

  function markdownIsWordChar(ch) { return !!ch && /[A-Za-z0-9]/.test(ch); }

  function markdownSafeUrl(raw) {
    var cleaned = String(raw === undefined || raw === null ? '' : raw).replace(/[\u0000-\u0020\u007f]+/g, '');
    if (cleaned === '') { return null; }
    if (!/^(https?|mailto):/i.test(cleaned)) { return null; }
    if (cleaned.indexOf('\\') >= 0) { return null; }
    var colon = cleaned.indexOf(':');
    var rest = cleaned.slice(colon + 1);
    if (/^mailto:/i.test(cleaned)) {
      return /^[^@\s]+@[^@\s]+$/i.test(rest) ? cleaned : null;
    }
    if (rest.slice(0, 2) !== '//' || rest.length <= 2) { return null; }
    return cleaned;
  }

  function markdownSkipCodeSpan(text, j) {
    var start = j;
    while (text.charAt(j) === MD_TICK) { j++; }
    var run = j - start;
    if (run === 0) { return j; }
    while (j < text.length) {
      if (text.charAt(j) === MD_TICK) {
        var k = j;
        while (text.charAt(k) === MD_TICK) { k++; }
        if (k - j === run) { return k; }
        j = k;
      } else {
        j++;
      }
    }
    return start + run;
  }

  function markdownFindClosing(text, from, ch, markerLen) {
    var fallback = -1;
    var limit = Math.min(text.length, from + MD_MAX_INLINE_SEARCH);
    var j = from;
    while (j < limit) {
      var c = text.charAt(j);
      if (c === '\\') { j += 2; continue; }
      if (c === MD_TICK) { j = markdownSkipCodeSpan(text, j); continue; }
      if (c !== ch) { j++; continue; }
      var start = j;
      while (text.charAt(j) === ch) { j++; }
      var len = j - start;
      if (len < markerLen) { continue; }
      if (start === 0 || /\s/.test(text.charAt(start - 1))) { continue; }
      if (ch === '_' && markdownIsWordChar(text.charAt(start + len))) { continue; }
      if (len === markerLen) { return { start: start, length: len }; }
      if (fallback < 0) { fallback = start; }
    }
    if (fallback < 0) { return null; }
    var end = fallback;
    while (text.charAt(end) === ch) { end++; }
    return { start: fallback, length: end - fallback };
  }

  function markdownCount(text, ch) {
    var n = 0;
    for (var i = 0; i < text.length; i++) { if (text.charAt(i) === ch) { n++; } }
    return n;
  }

  function markdownTrimAutolink(url) {
    var out = url;
    while (out.length > 0) {
      var last = out.charAt(out.length - 1);
      if ('.,;:!?。，；：！？'.indexOf(last) >= 0) { out = out.slice(0, -1); continue; }
      if (last === ')' && markdownCount(out, '(') < markdownCount(out, ')')) { out = out.slice(0, -1); continue; }
      if (last === ']' && markdownCount(out, '[') < markdownCount(out, ']')) { out = out.slice(0, -1); continue; }
      if (last === '}' && markdownCount(out, '{') < markdownCount(out, '}')) { out = out.slice(0, -1); continue; }
      break;
    }
    return out;
  }

  function appendMarkdownAnchor(parent, href, fill) {
    var a = document.createElement('a');
    a.className = 'md-link';
    a.setAttribute('href', href);
    a.setAttribute('target', '_blank');
    a.setAttribute('rel', 'noopener noreferrer');
    fill(a);
    parent.appendChild(a);
  }

  function markdownParseLink(text, start) {
    var depth = 0;
    var j = start;
    var limit = Math.min(text.length, start + MD_MAX_INLINE_SEARCH);
    for (; j < limit; j++) {
      var c = text.charAt(j);
      if (c === '\\') { j++; continue; }
      if (c === MD_TICK) { j = markdownSkipCodeSpan(text, j) - 1; continue; }
      if (c === '[') { depth++; }
      else if (c === ']') {
        depth--;
        if (depth === 0) { break; }
      }
    }
    if (j >= limit || text.charAt(j) !== ']') { return null; }
    if (text.charAt(j + 1) !== '(') { return null; }
    var paren = 0;
    var end = -1;
    var parenLimit = Math.min(text.length, j + 1 + MD_MAX_INLINE_SEARCH);
    for (var q = j + 1; q < parenLimit; q++) {
      var c2 = text.charAt(q);
      if (c2 === '\\') { q++; continue; }
      if (c2 === '(') { paren++; }
      else if (c2 === ')') {
        paren--;
        if (paren === 0) { end = q; break; }
      }
    }
    if (end < 0) { return null; }
    var inner = text.slice(j + 2, end).trim();
    if (inner === '') { return null; }
    var url = inner;
    var spaceAt = inner.search(/[ \t\n]/);
    if (spaceAt >= 0) { url = inner.slice(0, spaceAt); }
    if (url.length >= 2 && url.charAt(0) === '<' && url.charAt(url.length - 1) === '>') {
      url = url.slice(1, -1);
    }
    if (url === '') { return null; }
    return { label: text.slice(start + 1, j), url: url, end: end + 1 };
  }

  function markdownEscapable(ch) {
    return !!ch && /[\\\u0060*_{}\[\]()#+\-.!~<>|$]/.test(ch);
  }

  function appendMarkdownInline(parent, text, options, depth) {
    options = options || {};
    if (!text) { return; }
    if (depth > MD_MAX_INLINE_DEPTH) {
      parent.appendChild(document.createTextNode(markdownDecodeEntities(text)));
      return;
    }
    var allowLinks = options.allowLinks !== false;
    var budget = options.budget || { searches: 0 };
    var i = 0;
    var n = text.length;
    var buf = '';
    var current = parent;
    var htmlStack = [];
    function flush() {
      if (buf !== '') { current.appendChild(document.createTextNode(markdownDecodeEntities(buf))); buf = ''; }
    }
    function openElement(el, tagName) {
      flush();
      current.appendChild(el);
      htmlStack.push({ name: tagName, el: el });
      current = el;
    }
    function closeElement(tagName) {
      for (var k = htmlStack.length - 1; k >= 0; k--) {
        if (htmlStack[k].name === tagName) {
          htmlStack.length = k;
          current = k > 0 ? htmlStack[k - 1].el : parent;
          return true;
        }
      }
      return false;
    }
    function recurse(element, inner) {
      appendMarkdownInline(element, inner, { allowLinks: allowLinks, budget: budget }, depth + 1);
    }
    while (i < n) {
      var ch = text.charAt(i);
      if (ch === '\\') {
        var nextChar = text.charAt(i + 1);
        if (nextChar === '(' || nextChar === '[') {
          var mathEnd = markdownFindDelimited(text, i + 2, nextChar === '(' ? '\\)' : '\\]');
          if (mathEnd >= 0) {
            var mathTex = text.slice(i + 2, mathEnd);
            if (mathTex.trim() !== '') {
              flush();
              appendMarkdownMath(current, mathTex, nextChar === '[');
              i = mathEnd + 2;
              continue;
            }
          }
        }
        if (nextChar !== '' && markdownEscapable(nextChar)) {
          buf += nextChar;
          i += 2;
          continue;
        }
      }
      if (ch === '$') {
        var dollarMath = markdownParseDollarMath(text, i);
        if (dollarMath) {
          flush();
          appendMarkdownMath(current, dollarMath.tex, dollarMath.display);
          i = dollarMath.end;
          continue;
        }
        buf += ch;
        i++;
        continue;
      }
      if (ch === '\n') {
        flush();
        current.appendChild(document.createElement('br'));
        i++;
        continue;
      }
      if (ch === MD_TICK) {
        var ticks = 1;
        while (text.charAt(i + ticks) === MD_TICK) { ticks++; }
        var codeClose = -1;
        var scan = i + ticks;
        while (scan < n) {
          if (text.charAt(scan) === MD_TICK) {
            var runEnd = scan;
            while (text.charAt(runEnd) === MD_TICK) { runEnd++; }
            if (runEnd - scan === ticks) { codeClose = scan; break; }
            scan = runEnd;
          } else {
            scan++;
          }
        }
        if (codeClose >= 0) {
          var codeText = text.slice(i + ticks, codeClose).replace(/\n/g, ' ');
          flush();
          var codeEl = document.createElement('code');
          codeEl.className = 'md-inline-code';
          codeEl.textContent = codeText === '' ? ' ' : codeText;
          current.appendChild(codeEl);
          i = codeClose + ticks;
          continue;
        }
        buf += text.slice(i, i + ticks);
        i += ticks;
        continue;
      }
      if (ch === '[' && allowLinks) {
        var parsedLink = markdownParseLink(text, i);
        if (parsedLink) {
          var safeLink = markdownSafeUrl(parsedLink.url);
          if (safeLink) {
            flush();
            var linkEl = document.createElement('a');
            linkEl.className = 'md-link';
            linkEl.setAttribute('href', safeLink);
            linkEl.setAttribute('target', '_blank');
            linkEl.setAttribute('rel', 'noopener noreferrer');
            appendMarkdownInline(linkEl, parsedLink.label, { allowLinks: false, budget: budget }, depth + 1);
            parent.appendChild(linkEl);
          } else {
            buf += text.slice(i, parsedLink.end);
          }
          i = parsedLink.end;
          continue;
        }
      }
      if (ch === '<') {
        var auto = /^<([^\s<>]+)>/.exec(text.slice(i));
        if (auto) {
          var autoUrl = markdownSafeUrl(auto[1]);
          if (autoUrl) {
            flush();
            var autoText = markdownDecodeEntities(auto[1]);
            appendMarkdownAnchor(current, autoUrl, function (a) { a.textContent = autoText; });
            i += auto[0].length;
            continue;
          }
        }
        var htmlTag = markdownParseHtmlTagAt(text, i);
        if (htmlTag) {
          if (htmlTag.kind === 'skip') {
            i = htmlTag.end;
            continue;
          }
          if (htmlTag.kind === 'close') {
            flush();
            closeElement(htmlTag.name);
            i = htmlTag.end;
            continue;
          }
          if (MD_HTML_DROP[htmlTag.name]) {
            i = markdownSkipDangerousElement(text, htmlTag.end, htmlTag.name);
            continue;
          }
          var htmlEl = markdownCreateHtmlElement(htmlTag.name, htmlTag.attrs, { allowLinks: allowLinks });
          if (htmlEl) {
            if (htmlTag.kind === 'open' && !MD_HTML_VOID[htmlTag.name]) {
              openElement(htmlEl, htmlTag.name);
            } else {
              flush();
              current.appendChild(htmlEl);
            }
          }
          i = htmlTag.end;
          continue;
        }
      }
      if (allowLinks && (ch === 'h' || ch === 'H')) {
        var bare = /^https?:\/\/[^\s<>"']+/i.exec(text.slice(i));
        if (bare) {
          var before = i > 0 ? text.charAt(i - 1) : '';
          if (i === 0 || !markdownIsWordChar(before)) {
            var trimmedUrl = markdownTrimAutolink(bare[0]);
            var safeBare = trimmedUrl === '' ? null : markdownSafeUrl(trimmedUrl);
            if (safeBare) {
              flush();
              var bareText = trimmedUrl;
              appendMarkdownAnchor(current, safeBare, function (a) { a.textContent = bareText; });
              i += trimmedUrl.length;
              continue;
            }
          }
        }
      }
      if (ch === '*' || ch === '_' || ch === '~') {
        var markRun = 1;
        while (text.charAt(i + markRun) === ch) { markRun++; }
        var markerLen = 0;
        var kind = '';
        if (ch === '~') {
          if (markRun >= 2) { markerLen = 2; kind = 'del'; }
        } else if (markRun >= 3) {
          markerLen = 3; kind = 'triple';
        } else if (markRun === 2) {
          markerLen = 2; kind = 'strong';
        } else {
          markerLen = 1; kind = 'em';
        }
        var afterOpen = markerLen > 0 ? text.charAt(i + markerLen) : '';
        var beforeOpen = i > 0 ? text.charAt(i - 1) : '';
        var canOpen = markerLen > 0 && afterOpen !== '' && !/\s/.test(afterOpen);
        if (ch === '_' && markdownIsWordChar(beforeOpen)) { canOpen = false; }
        var closing = null;
        if (canOpen && budget.searches < MD_MAX_EMPHASIS_SEARCHES) {
          budget.searches++;
          closing = markdownFindClosing(text, i + markerLen, ch, markerLen);
        }
        if (closing) {
          var innerEnd = closing.start + closing.length - markerLen;
          var innerText = text.slice(i + markerLen, innerEnd);
          flush();
          var wrapEl;
          if (kind === 'del') {
            wrapEl = document.createElement('del');
            recurse(wrapEl, innerText);
          } else if (kind === 'strong') {
            wrapEl = document.createElement('strong');
            recurse(wrapEl, innerText);
          } else if (kind === 'triple') {
            wrapEl = document.createElement('strong');
            var emInside = document.createElement('em');
            recurse(emInside, innerText);
            wrapEl.appendChild(emInside);
          } else {
            wrapEl = document.createElement('em');
            recurse(wrapEl, innerText);
          }
          current.appendChild(wrapEl);
          i = closing.start + closing.length;
          continue;
        }
        buf += text.slice(i, i + Math.max(1, markRun));
        i += Math.max(1, markRun);
        continue;
      }
      buf += ch;
      i++;
    }
    flush();
  }

  function renderMarkdownInto(container, source) {
    if (!container) { return container; }
    container.textContent = '';
    var text = asText(source).replace(/\r\n?/g, '\n');
    if (text === '') { return container; }
    appendMarkdownBlocks(container, parseMarkdownBlocks(text.split('\n')));
    return container;
  }


// Collapse all whitespace (including newlines) into single spaces so the
  // collapsed reasoning summary is one line that continues with the start of
  // the next source line. The exact multi-line text stays in the expanded body.
  function singleLineReasoning(reasoning) {
    return String(reasoning).replace(/\s+/g, ' ').trim();
  }

  function renderReasoning(entry, reasoning) {
    var details = document.createElement('details');
    details.className = 'reasoning';
    setLogAttrs(details, entry);
    var summary = document.createElement('summary');
    summary.textContent = t('reasoning.summary', { preview: singleLineReasoning(reasoning) });
    details.appendChild(summary);
    var body = document.createElement('div');
    body.className = 'reasoning-body';
    var pre = document.createElement('pre');
    pre.className = 'reasoning-text';
    pre.textContent = reasoning;
    body.appendChild(pre);
    details.appendChild(body);
    return details;
  }

  function renderTextEntry(entry, role, text) {
    var wrap = createMessageArticle(entry, role);
    appendMessageContent(wrap, text, role);
    return wrap;
  }

  function renderAssistantEntry(entry) {
    var data = parseEntryData(entry);
    var reasoning = asText(data.reasoning);
    var content = asText(data.content);
    if (reasoning === '' && content === '') { return null; }
    var wrap = createMessageArticle(entry, 'assistant');
    if (reasoning !== '') { wrap.appendChild(renderReasoning(entry, reasoning)); }
    if (content !== '') {
      var body = document.createElement('div');
      body.className = 'msg-content md';
      renderMarkdownInto(body, content);
      wrap.appendChild(body);
    }
    return wrap;
  }

  function renderUnknownEntry(entry) {
    var details = document.createElement('details');
    details.className = 'log-raw';
    setLogAttrs(details, entry);
    var summary = document.createElement('summary');
    var seqLabel = entry && entry.seq !== undefined && entry.seq !== null ? ' · ' + t('log.seq', { seq: formatNumber(entry.seq) }) : '';
    summary.textContent = t('log.unknown_type', { type: asText(entry && entry.type) || 'unknown' }) + seqLabel;
    details.appendChild(summary);
    var pre = document.createElement('pre');
    var raw = entry ? entry.data : undefined;
    if (typeof raw === 'string') {
      pre.textContent = raw === '' ? t('log.empty_value') : raw;
    } else {
      try { pre.textContent = JSON.stringify(raw, null, 2); } catch (err) { pre.textContent = String(raw); }
      if (pre.textContent === undefined) { pre.textContent = t('log.empty_value'); }
    }
    details.appendChild(pre);
    return details;
  }

  function toolArgsText(data) {
    var raw = data ? data.arguments : '';
    if (raw === undefined || raw === null) { return ''; }
    if (typeof raw === 'string') { return raw; }
    try { return JSON.stringify(raw, null, 2); } catch (err) { return String(raw); }
  }

  // The model-supplied operation description lives in tool/call arguments as a
  // JSON string field. Empty, missing or malformed arguments fall back cleanly.
  function toolDescription(callData) {
    var raw = toolArgsText(callData);
    if (raw === '') { return ''; }
    try {
      var parsed = JSON.parse(raw);
      if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) { return ''; }
      if (typeof parsed.description !== 'string') { return ''; }
      return parsed.description.trim() === '' ? '' : parsed.description;
    } catch (err) {
      return '';
    }
  }

  function summarizeDescription(desc) {
    var s = asText(desc).replace(/\s+/g, ' ').trim();
    if (s.length > 160) { s = s.slice(0, 160) + '…'; }
    return s;
  }

  function toolDisplayName(rawName) {
    var name = asText(rawName);
    switch (name) {
      case 'list_dir': return t('tool.name.list_dir');
      case 'read_file': return t('tool.name.read_file');
      case 'write_file': return t('tool.name.write_file');
      case 'edit_file': return t('tool.name.edit_file');
      default: return name === '' ? t('tool.unnamed') : name;
    }
  }

  function summarizeResult(raw) {
    var s = asText(raw).replace(/\s+/g, ' ').trim();
    if (s === '') { return t('tool.empty_result'); }
    if (s.length > 120) { s = s.slice(0, 120) + '…'; }
    return s;
  }

  function toolGroupState(callEntry, resultEntry) {
    var isError = !!(resultEntry && parseEntryData(resultEntry).is_error);
    if (!callEntry) { return isError ? 'orphan-error' : 'orphan-result'; }
    if (!resultEntry) { return 'unfinished'; }
    return isError ? 'error' : 'ok';
  }

  function toolSummaryText(callEntry, resultEntry, state) {
    var callData = callEntry ? parseEntryData(callEntry) : null;
    var resultData = resultEntry ? parseEntryData(resultEntry) : null;
    var text;
    if (callEntry) {
      var tool = toolDisplayName(callData.name);
      var description = toolDescription(callData);
      if (description !== '') {
        text = t('tool.summary', { tool: tool, description: summarizeDescription(description) });
      } else {
        text = t('tool.summary_legacy', { tool: tool, args: summarizeArgs(toolArgsText(callData)) });
      }
    } else {
      var orphanTool = toolDisplayName(resultData && resultData.name);
      text = t('tool.result_summary', { tool: orphanTool, preview: summarizeResult(resultData && resultData.content) });
      text += ' · ' + t('tool.state.no_call');
    }
    if (state === 'error' || state === 'orphan-error') { text += ' · ' + t('tool.state.error'); }
    if (state === 'unfinished') { text += ' · ' + t('tool.state.unfinished'); }
    return text;
  }

  function renderToolGroup(callEntry, resultEntry) {
    var callData = callEntry ? parseEntryData(callEntry) : null;
    var resultData = resultEntry ? parseEntryData(resultEntry) : null;
    var state = toolGroupState(callEntry, resultEntry);
    var isError = state === 'error' || state === 'orphan-error';
    var lead = callEntry || resultEntry;

    var details = document.createElement('details');
    details.className = 'tool-group';
    setLogAttrs(details, lead);
    if (callEntry && resultEntry && resultEntry.seq !== undefined && resultEntry.seq !== null) {
      details.setAttribute('data-result-seq', String(resultEntry.seq));
    }
    var callID = asText(callData && callData.call_id) || asText(resultData && resultData.call_id);
    if (callID !== '') { details.setAttribute('data-call-id', callID); }
    details.setAttribute('data-state', state);
    details.setAttribute('data-tool-name', asText(callData && callData.name) || asText(resultData && resultData.name) || t('tool.unnamed'));

    var summary = document.createElement('summary');
    summary.textContent = toolSummaryText(callEntry, resultEntry, state);
    details.appendChild(summary);

    var body = document.createElement('div');
    body.className = 'tool-group-body';

    var metaParts = [];
    if (lead && lead.seq !== undefined && lead.seq !== null) { metaParts.push(t('log.seq', { seq: formatNumber(lead.seq) })); }
    if (callID !== '') { metaParts.push(callID); }
    if (resultEntry && lead && resultEntry.seq !== lead.seq) { metaParts.push(t('log.result_seq', { seq: formatNumber(resultEntry.seq) })); }
    if (lead && lead.time) {
      var when = formatTime(lead.time);
      if (when !== '') { metaParts.push(when); }
    }
    if (metaParts.length > 0) {
      var meta = document.createElement('div');
      meta.className = 'log-meta';
      meta.textContent = metaParts.join(' · ');
      body.appendChild(meta);
    }

    if (callEntry) {
      var descSection = document.createElement('section');
      descSection.className = 'tool-section tool-description';
      var descLabel = document.createElement('div');
      descLabel.className = 'tool-section-label';
      descLabel.textContent = t('tool.description');
      descSection.appendChild(descLabel);
      var fullDescription = toolDescription(callData);
      var descPre = document.createElement('pre');
      descPre.className = 'tool-description-text';
      if (fullDescription !== '') {
        descPre.textContent = fullDescription;
      } else {
        descPre.textContent = t('tool.no_description');
        descPre.classList.add('tool-pending');
      }
      descSection.appendChild(descPre);
      body.appendChild(descSection);
    }

    var callSection = document.createElement('section');
    callSection.className = 'tool-section';
    var callLabel = document.createElement('div');
    callLabel.className = 'tool-section-label';
    callLabel.textContent = callEntry ? t('tool.args') : t('tool.call');
    callSection.appendChild(callLabel);
    var argsPre = document.createElement('pre');
    argsPre.className = 'tool-args';
    if (callEntry) {
      var argsRaw = toolArgsText(callData);
      argsPre.textContent = argsRaw === '' ? t('tool.no_args') : prettyArgs(argsRaw);
    } else {
      argsPre.textContent = t('tool.no_call_text');
      argsPre.classList.add('tool-pending');
    }
    callSection.appendChild(argsPre);
    body.appendChild(callSection);

    var resultSection = document.createElement('section');
    resultSection.className = 'tool-section';
    var resultLabel = document.createElement('div');
    resultLabel.className = 'tool-section-label';
    var contentText = resultEntry ? asText(resultData.content) : '';
    var wasTruncated = contentText.length > MAX_TOOL_TEXT;
    if (!resultEntry) {
      resultLabel.textContent = t('tool.result');
    } else if (wasTruncated) {
      resultLabel.textContent = t('tool.result_truncated', { count: formatNumber(contentText.length) });
    } else {
      resultLabel.textContent = t('tool.result');
    }
    if (isError) { resultLabel.textContent += ' · ' + t('tool.state.error'); resultLabel.classList.add('tool-error'); }
    resultSection.appendChild(resultLabel);
    var resultPre = document.createElement('pre');
    resultPre.className = 'tool-result-text';
    if (!resultEntry) {
      resultPre.textContent = t('tool.no_result_text');
      resultPre.classList.add('tool-pending');
    } else if (contentText === '') {
      resultPre.textContent = t('tool.no_output_text');
    } else {
      resultPre.textContent = truncate(contentText, MAX_TOOL_TEXT);
    }
    if (isError) { resultPre.classList.add('tool-error'); }
    resultSection.appendChild(resultPre);
    body.appendChild(resultSection);

    details.appendChild(body);
    return details;
  }

  function renderEntries(entries) {
    var list = normalizeEntries(entries);
    var frag = document.createDocumentFragment();
    var usedResults = {};
    for (var i = 0; i < list.length; i++) {
      if (usedResults[i]) { continue; }
      var entry = list[i];
      var type = asText(entry.type);
      var node = null;
      if (type === 'user/message') {
        node = renderTextEntry(entry, 'user', asText(parseEntryData(entry).text));
      } else if (type === 'assistant/message') {
        node = renderAssistantEntry(entry);
      } else if (type === 'system/message') {
        node = renderTextEntry(entry, 'system', asText(parseEntryData(entry).text));
      } else if (type === 'tool/call') {
        var callID = entryCallID(entry);
        var matchIndex = -1;
        if (callID !== '') {
          for (var j = i + 1; j < list.length; j++) {
            if (usedResults[j]) { continue; }
            if (asText(list[j].type) !== 'tool/result') { continue; }
            if (entryCallID(list[j]) === callID) { matchIndex = j; break; }
          }
        }
        if (matchIndex >= 0) { usedResults[matchIndex] = true; }
        node = renderToolGroup(entry, matchIndex >= 0 ? list[matchIndex] : null);
      } else if (type === 'tool/result') {
        node = renderToolGroup(null, entry);
      } else {
        node = renderUnknownEntry(entry);
      }
      if (node) { frag.appendChild(node); }
    }
    return frag;
  }

  function statCount(value) {
    var n = Number(value);
    if (!isFinite(n) || n <= 0) { return 0; }
    return Math.floor(n);
  }

  // Aggregate the append-only log for the footer. Existing logs remain valid:
  // usage/duration fields are optional and simply contribute nothing when absent.
  function computeSessionStats(entries) {
    var stats = {
      turns: 0, steps: 0,
      promptTokens: 0, completionTokens: 0, cacheHitTokens: 0, totalTokens: 0,
      durationMs: 0, contextTokens: 0,
      tokensPerSecond: null, cacheHitPercent: null
    };
    var list = normalizeEntries(entries || []);
    for (var i = 0; i < list.length; i++) {
      var type = asText(list[i].type);
      if (type === 'user/message') { stats.turns++; continue; }
      if (type !== 'assistant/message') { continue; }
      stats.steps++;
      var data = parseEntryData(list[i]);
      if (!data || typeof data !== 'object') { continue; }
      var duration = Number(data.duration_ms);
      if (isFinite(duration) && duration > 0) { stats.durationMs += Math.round(duration); }
      var usage = data.usage;
      if (!usage || typeof usage !== 'object') { continue; }
      var prompt = statCount(usage.prompt_tokens);
      var completion = statCount(usage.completion_tokens);
      var total = statCount(usage.total_tokens);
      if (total === 0) { total = prompt + completion; }
      var hit = statCount(usage.cache_hit_tokens);
      if (prompt === 0 && completion === 0 && total === 0 && hit === 0) { continue; }
      stats.promptTokens += prompt;
      stats.completionTokens += completion;
      stats.cacheHitTokens += hit;
      stats.totalTokens += total;
      if (prompt > 0) { stats.contextTokens = prompt; }
    }
    if (stats.durationMs > 0 && stats.completionTokens > 0) {
      stats.tokensPerSecond = stats.completionTokens * 1000 / stats.durationMs;
    }
    if (stats.promptTokens > 0 && stats.cacheHitTokens > 0) {
      stats.cacheHitPercent = Math.min(100, Math.round(stats.cacheHitTokens * 100 / stats.promptTokens));
    }
    return stats;
  }

  function formatCompactNumber(value) {
    var n = Number(value) || 0;
    try {
      if (typeof Intl !== 'undefined' && Intl.NumberFormat) {
        return new Intl.NumberFormat(i18n.getLanguage(), { notation: 'compact', maximumFractionDigits: 1 }).format(n);
      }
    } catch (err) {}
    return formatNumber(n);
  }

  function formatRate(value) {
    var n = Number(value);
    if (!isFinite(n) || n <= 0) { return formatNumber(0); }
    var digits = n < 10 ? 1 : 0;
    try { return new Intl.NumberFormat(i18n.getLanguage(), { maximumFractionDigits: digits }).format(n); }
    catch (err) { return String(Math.round(n)); }
  }

  // Renders a DSH-like bottom details strip: turns/steps + speed, input tokens
  // with cache-hit rate, all-token total, and the latest prompt/context size.
  function renderStats() {
    if (!els.statsBar) { return; }
    var stats = null;
    if (state.currentId && !state.loadingMessages && state.entries && state.entries.length > 0) {
      stats = computeSessionStats(state.entries);
    }
    if (!stats || (stats.turns === 0 && stats.steps === 0)) {
      els.statsBar.hidden = true;
      setText(els.statActivity, '');
      setText(els.statTokens, '');
      setText(els.statTotal, '');
      setText(els.statContext, '');
      return;
    }
    els.statsBar.hidden = false;
    var activity = t('stats.activity', { turns: formatNumber(stats.turns), steps: formatNumber(stats.steps) });
    if (stats.tokensPerSecond !== null) {
      activity += ' · ' + t('stats.speed', { rate: formatRate(stats.tokensPerSecond) });
    }
    setText(els.statActivity, activity);
    var hasTokens = stats.promptTokens > 0;
    els.statTokensItem.hidden = !hasTokens;
    if (hasTokens) {
      var tokensText = t('stats.tokens', { tokens: formatCompactNumber(stats.promptTokens) });
      if (stats.cacheHitPercent !== null) {
        tokensText += ' · ' + t('stats.cache_hit', { percent: formatNumber(stats.cacheHitPercent) });
      }
      setText(els.statTokens, tokensText);
    } else {
      setText(els.statTokens, '');
    }
    var hasTotal = hasTokens || stats.completionTokens > 0 || stats.totalTokens > 0;
    els.statTotalItem.hidden = !hasTotal;
    setText(els.statTotal, hasTotal ? t('stats.total', { tokens: formatCompactNumber(stats.totalTokens) }) : '');
    var hasContext = stats.contextTokens > 0;
    els.statContextItem.hidden = !hasContext;
    setText(els.statContext, hasContext ? t('stats.context', { tokens: t('stats.tokens', { tokens: formatCompactNumber(stats.contextTokens) }) }) : '');
  }

  function renderPendingSteer(text) {
    var wrap = document.createElement('article');
    wrap.className = 'msg role-user pending-steer';
    wrap.setAttribute('data-pending-steer', 'true');
    var label = document.createElement('div');
    label.className = 'msg-role';
    label.textContent = t('role.user') + ' · ' + t('steer.pending');
    wrap.appendChild(label);
    appendMessageContent(wrap, text, 'user');
    return wrap;
  }

  function renderMessages() {
    hideQuoteAction();
    renderStats();
    if (!els.messages) { return; }
    if (!state.currentId) {
      showPlaceholder(t('sessions.empty'));
      return;
    }
    if (state.loadingMessages) {
      showPlaceholder(t('messages.loading_session'));
      return;
    }
    var entryCount = state.entries ? state.entries.length : 0;
    var pending = state.pendingSteers || [];
    if (entryCount === 0 && pending.length === 0 && !state.live) {
      showPlaceholder(t('messages.empty_session'));
      return;
    }
    els.messages.textContent = '';
    if (entryCount > 0) { els.messages.appendChild(renderEntries(state.entries)); }
    for (var i = 0; i < pending.length; i++) {
      els.messages.appendChild(renderPendingSteer(pending[i]));
    }
    if (state.live) { els.messages.appendChild(buildLiveDom()); }
    els.messages.scrollTop = els.messages.scrollHeight;
  }

  function selectSession(id) {
    if (state.sending) { return; }
    state.currentId = id;
    state.pendingSteers = [];
    renderSessions();
    var seq = ++state.selectSeq;
    hideAlert(els.chatError);
    state.loadingMessages = true;
    renderMessages();
    return api('GET', '/api/ui/sessions/' + encodeURIComponent(id) + '/messages').then(function (data) {
      if (seq !== state.selectSeq || state.locked) { return; }
      state.loadingMessages = false;
      state.entries = data && Array.isArray(data.entries) ? data.entries : [];
      if (data && data.session) { updateSession(data.session); }
      renderMessages();
    }).catch(function (err) {
      if (seq !== state.selectSeq || state.locked) { return; }
      if (err && err.code === 'HOST_LOCKED') { return; }
      state.loadingMessages = false;
      state.entries = [];
      renderMessages();
      showAlert(els.chatError, 'messages.load_failed', { message: formatError(err) });
    });
  }

  function loadSessions() {
    return api('GET', '/api/ui/sessions').then(function (data) {
      if (state.locked) { return undefined; }
      state.sessions = data && Array.isArray(data.sessions) ? data.sessions : [];
      if (state.currentId && !state.sessions.some(function (s) { return s.id === state.currentId; })) {
        state.currentId = null;
        state.entries = [];
        state.pendingSteers = [];
        state.loadingMessages = false;
      }
      hideAlert(els.sessionsError);
      renderSessions();
      if (!state.currentId) {
        if (state.sessions.length > 0 && !state.sending) {
          return selectSession(state.sessions[0].id);
        }
        renderMessages();
      }
      return undefined;
    }).catch(function (err) {
      if (state.locked || (err && err.code === 'HOST_LOCKED')) { return; }
      showAlert(els.sessionsError, 'sessions.load_failed', { message: formatError(err) });
      renderMessages();
    });
  }

  function newSession() {
    if (state.sending) { return; }
    hideAlert(els.chatError);
    hideAlert(els.sessionsError);
    return api('POST', '/api/ui/sessions', { title: '' }).then(function (data) {
      if (state.locked) { return; }
      var s = data.session;
      state.sessions.unshift(s);
      state.currentId = s.id;
      state.entries = [];
      state.pendingSteers = [];
      state.loadingMessages = false;
      state.selectSeq++;
      renderSessions();
      renderMessages();
      if (els.input) { els.input.focus(); }
    }).catch(function (err) {
      if (state.locked || (err && err.code === 'HOST_LOCKED')) { return; }
      showAlert(els.sessionsError, 'session.new_failed', { message: formatError(err) });
    });
  }

  function makeTitle(text) {
    var flat = String(text).replace(/\s+/g, ' ').trim();
    var chars = Array.from(flat);
    if (chars.length > 30) { return chars.slice(0, 30).join('') + '…'; }
    return flat;
  }

  function setSending(on) {
    state.sending = !!on;
    if (!on) { state.steering = false; }
    if (els.sendingIndicator) { els.sendingIndicator.hidden = !on; }
    if (els.sendingSteerHint) { els.sendingSteerHint.hidden = !on; }
    if (state.sending) {
      startApprovalPolling();
    } else {
      stopApprovalPolling();
    }
    syncComposerForApproval();
    updateSendButtonLabel();
  }

  function handleSteer() {
    if (!state.sending || state.steering || !state.currentId || state.approval) { return; }
    var text = els.input.value.trim();
    if (!text) { return; }
    hideAlert(els.chatError);
    state.steering = true;
    var sessionId = state.currentId;
    return api('POST', '/api/ui/sessions/' + encodeURIComponent(sessionId) + '/steer', { text: text }).then(function () {
      if (state.locked) { return; }
      if (state.sending && state.currentId === sessionId) {
        state.pendingSteers.push(text);
        if (els.input && els.input.value.trim() === text) {
          els.input.value = '';
          autoGrow();
        }
        renderMessages();
      }
    }).catch(function (err) {
      if (state.locked || (err && err.code === 'HOST_LOCKED')) { return; }
      if (err && err.code === 'CONFLICT') {
        showAlert(els.chatError, 'steer.conflict');
      } else {
        showAlert(els.chatError, 'steer.failed', { message: formatError(err) });
      }
    }).then(function () {
      state.steering = false;
    });
  }

  function approvalPath(sessionId) {
    return '/api/ui/sessions/' + encodeURIComponent(sessionId) + '/approval';
  }

  function syncComposerForApproval() {
    var waiting = !!state.approval;
    if (waiting) { hideQuoteAction(); }
    if (els.composer) { els.composer.hidden = waiting; }
    if (els.approvalCard) { els.approvalCard.hidden = !waiting; }
    if (els.input) { els.input.disabled = waiting || state.locked; }
    if (els.sendBtn) { els.sendBtn.disabled = waiting; }
    if (els.sendingSteerHint) { els.sendingSteerHint.hidden = !state.sending || waiting; }
  }

  function updateApprovalButtons() {
    var busy = !!state.approvalSubmitting;
    if (els.approvalApprove) {
      els.approvalApprove.disabled = busy;
      els.approvalApprove.textContent = busy ? t('approval.submitting') : t('approval.approve');
    }
    if (els.approvalReject) {
      els.approvalReject.disabled = busy;
      els.approvalReject.textContent = t('approval.reject');
    }
  }

  function renderApproval() {
    var pending = state.approval;
    if (!pending) {
      if (els.approvalCard) { els.approvalCard.hidden = true; }
      if (els.approvalMessage) { hideAlert(els.approvalMessage); }
      syncComposerForApproval();
      return;
    }
    setText(els.approvalDescription, pending.description || '');
    setText(els.approvalTool, pending.tool || '');
    setText(els.approvalAction, pending.action || '');
    setText(els.approvalTarget, pending.target || '');
    setText(els.approvalReason, pending.reason || '');
    setText(els.approvalWorkspace, pending.workspace || '');
    if (els.approvalReasonRow) { els.approvalReasonRow.hidden = !pending.reason; }
    if (els.approvalCard) { els.approvalCard.hidden = false; }
    if (els.composer) { els.composer.hidden = true; }
    updateApprovalButtons();
    syncComposerForApproval();
  }

  function stopApprovalPolling() {
    state.approvalPollSeq++;
    if (state.approvalTimer) {
      clearTimeout(state.approvalTimer);
      state.approvalTimer = null;
    }
    state.approvalSubmitting = false;
    state.approval = null;
    renderApproval();
  }

  function scheduleApprovalPoll(seq) {
    if (!state.sending || seq !== state.approvalPollSeq) { return; }
    state.approvalTimer = setTimeout(function () {
      state.approvalTimer = null;
      pollApproval(seq);
    }, APPROVAL_POLL_MS);
  }

  function pollApproval(seq) {
    if (!state.sending || seq !== state.approvalPollSeq) { return; }
    var sessionId = state.currentId;
    if (!sessionId) { scheduleApprovalPoll(seq); return; }
    return api('GET', approvalPath(sessionId)).then(function (data) {
      if (!state.sending || seq !== state.approvalPollSeq) { return; }
      applyPendingApproval(data && data.pending ? data.pending : null);
      scheduleApprovalPoll(seq);
    }).catch(function (err) {
      if (!state.sending || seq !== state.approvalPollSeq) { return; }
      if (err && err.code === 'HOST_LOCKED') { return; }
      // A transient poll error must not freeze the composer: keep polling.
      scheduleApprovalPoll(seq);
    });
  }

  function applyPendingApproval(pending) {
    if (state.approvalSubmitting) { return; }
    if (!pending) {
      if (state.approval) {
        state.approval = null;
        renderApproval();
      }
      return;
    }
    if (state.approval && state.approval.id === pending.id) { return; }
    state.approval = pending;
    if (els.approvalMessage) { hideAlert(els.approvalMessage); }
    renderApproval();
  }

  function startApprovalPolling() {
    stopApprovalPolling();
    if (state.sending) { scheduleApprovalPoll(state.approvalPollSeq); }
  }

  function decideApproval(approve) {
    if (!state.sending || !state.approval || state.approvalSubmitting) { return; }
    var sessionId = state.currentId;
    if (!sessionId) { return; }
    var approval = state.approval;
    state.approvalSubmitting = true;
    if (els.approvalMessage) { hideAlert(els.approvalMessage); }
    updateApprovalButtons();
    return api('POST', approvalPath(sessionId), { id: approval.id, approve: !!approve }).then(function () {
      if (state.currentId !== sessionId) { return; }
      state.approvalSubmitting = false;
      if (state.approval && state.approval.id === approval.id) { state.approval = null; }
      renderApproval();
    }).catch(function (err) {
      if (state.locked || (err && err.code === 'HOST_LOCKED')) { state.approvalSubmitting = false; return; }
      state.approvalSubmitting = false;
      if (err && err.code === 'CONFLICT') {
        if (state.approval && state.approval.id === approval.id) { state.approval = null; }
        renderApproval();
        showAlert(els.chatError, 'approval.stale');
        return;
      }
      if (state.approval && state.approval.id === approval.id) {
        updateApprovalButtons();
        showAlert(els.approvalMessage, 'approval.failed', { message: formatError(err) });
      }
    });
  }

  // ---- streaming responses -------------------------------------------------
  // state.live holds the in-flight assistant bubble: accumulated text,
  // reasoning, current step and tool status. It is rendered into a dedicated
  // DOM node that is updated in place as SSE events arrive. On done the live
  // state is cleared and the authoritative final entries are rendered instead,
  // so no text is duplicated.
  var liveDom = null;

  function streamingEnabled() {
    // The Host config defaults streaming to true. Configs without the field
    // (older Hosts / fake harnesses) keep the legacy non-streaming path.
    return !!(state.config && state.config.streaming === true);
  }

  function newLiveState() {
    return { content: '', reasoning: '', step: 0, tools: [], status: '' };
  }

  function ensureLiveTool(ev) {
    var live = state.live;
    if (!live) { return null; }
    var found = null;
    var i;
    if (ev.call_id) {
      for (i = 0; i < live.tools.length; i++) {
        if (live.tools[i].call_id === ev.call_id) { found = live.tools[i]; break; }
      }
    }
    if (!found) {
      var idx = typeof ev.index === 'number' ? ev.index : 0;
      for (i = 0; i < live.tools.length; i++) {
        if (live.tools[i].index === idx) { found = live.tools[i]; break; }
      }
    }
    if (!found) {
      found = { index: typeof ev.index === 'number' ? ev.index : 0, call_id: ev.call_id || '', name: ev.name || '', arguments: '', content: '', is_error: false, hasResult: false };
      live.tools.push(found);
    }
    if (ev.call_id && !found.call_id) { found.call_id = ev.call_id; }
    if (ev.name) { found.name = ev.name; }
    return found;
  }

  function applyStreamEvent(ev) {
    if (!ev || !ev.type) { return; }
    if (!state.live) { state.live = newLiveState(); }
    var live = state.live;
    switch (ev.type) {
      case 'step_started':
        live.step = ev.step || live.step;
        live.status = '';
        refreshLiveDom();
        return;
      case 'compaction':
        live.status = 'compacting';
        refreshLiveDom();
        return;
      case 'text_delta':
        live.content += asText(ev.delta);
        refreshLiveDom();
        return;
      case 'reasoning_delta':
        live.reasoning += asText(ev.delta);
        refreshLiveDom();
        return;
      case 'tool_call_started':
        if (live.status === 'compacting') { live.status = ''; }
        ensureLiveTool(ev);
        refreshLiveDom();
        return;
      case 'tool_call_delta':
        var td = ensureLiveTool(ev);
        if (td) { td.arguments += asText(ev.delta); }
        refreshLiveDom();
        return;
      case 'tool_call_completed':
        var tc = ensureLiveTool(ev);
        if (tc) { tc.arguments = asText(ev.arguments); }
        refreshLiveDom();
        return;
      case 'tool_result':
        var tr = ensureLiveTool(ev);
        if (tr) { tr.content = asText(ev.content); tr.is_error = !!ev.is_error; tr.hasResult = true; }
        refreshLiveDom();
        return;
      default:
        refreshLiveDom();
    }
  }

  function liveStatusText(live) {
    if (!live) { return ''; }
    if (live.status === 'compacting') { return t('stream.compacting'); }
    if (live.step > 0) { return t('stream.step', { step: formatNumber(live.step) }); }
    return '';
  }

  function liveToolLine(tool) {
    var name = tool.name ? tool.name : t('tool.unnamed');
    var stateText = t('stream.tool_running');
    if (tool.hasResult) { stateText = tool.is_error ? t('stream.tool_error') : t('stream.tool_done'); }
    var line = '→ ' + name;
    if (tool.arguments) { line += ' ' + summarizeArgs(tool.arguments); }
    return line + ' · ' + stateText;
  }

  function updateLiveDom() {
    if (!liveDom || !state.live) { return; }
    var live = state.live;
    var statusText = liveStatusText(live);
    liveDom.status.textContent = statusText;
    liveDom.status.hidden = statusText === '';
    var hasReasoning = live.reasoning !== '';
    liveDom.reasoning.hidden = !hasReasoning;
    liveDom.summary.textContent = hasReasoning ? t('reasoning.summary', { preview: singleLineReasoning(live.reasoning) }) : '';
    liveDom.reasoningText.textContent = live.reasoning;
    renderMarkdownInto(liveDom.content, live.content);
    liveDom.content.hidden = live.content === '';
    liveDom.tools.textContent = '';
    for (var i = 0; i < live.tools.length; i++) {
      var tool = live.tools[i];
      var row = document.createElement('div');
      var stateName = tool.hasResult ? (tool.is_error ? 'error' : 'done') : 'running';
      row.className = 'live-tool ' + stateName;
      row.setAttribute('data-tool-state', stateName);
      if (tool.call_id) { row.setAttribute('data-call-id', tool.call_id); }
      row.textContent = liveToolLine(tool);
      liveDom.tools.appendChild(row);
    }
  }

  function buildLiveDom() {
    var wrap = document.createElement('article');
    wrap.className = 'msg role-assistant streaming';
    wrap.setAttribute('data-streaming', 'true');
    var label = document.createElement('div');
    label.className = 'msg-role';
    label.textContent = roleLabel('assistant');
    wrap.appendChild(label);
    var status = document.createElement('div');
    status.className = 'stream-status';
    wrap.appendChild(status);
    var details = document.createElement('details');
    details.className = 'reasoning live-reasoning';
    var summary = document.createElement('summary');
    details.appendChild(summary);
    var rbody = document.createElement('div');
    rbody.className = 'reasoning-body';
    var rpre = document.createElement('pre');
    rpre.className = 'reasoning-text';
    rbody.appendChild(rpre);
    details.appendChild(rbody);
    wrap.appendChild(details);
    var content = document.createElement('div');
    content.className = 'msg-content live-content md';
    wrap.appendChild(content);
    var tools = document.createElement('div');
    tools.className = 'live-tools';
    wrap.appendChild(tools);
    liveDom = { node: wrap, status: status, reasoning: details, summary: summary, reasoningText: rpre, content: content, tools: tools };
    updateLiveDom();
    return wrap;
  }

  function refreshLiveDom() {
    if (!els.messages || !state.live) { return; }
    if (!liveDom) { renderMessages(); return; }
    updateLiveDom();
    els.messages.scrollTop = els.messages.scrollHeight;
  }

  // dispatchSSEBlock parses one blank-line-terminated SSE block. It returns
  // {done: response} for the terminal done event and throws on error events.
  function dispatchSSEBlock(block, onEvent) {
    var lines = String(block).split('\n');
    var eventName = 'message';
    var data = [];
    for (var i = 0; i < lines.length; i++) {
      var line = lines[i];
      if (line === '' || line.charAt(0) === ':') { continue; }
      var colon = line.indexOf(':');
      var field = colon >= 0 ? line.slice(0, colon) : line;
      var value = colon >= 0 ? line.slice(colon + 1) : '';
      if (value.charAt(0) === ' ') { value = value.slice(1); }
      if (field === 'event') { eventName = value; }
      else if (field === 'data') { data.push(value); }
    }
    if (data.length === 0) { return null; }
    var payload;
    try { payload = JSON.parse(data.join('\n')); }
    catch (err) {
      var pe = new Error(t('stream.disconnected'));
      pe.code = 'STREAM_BAD_EVENT';
      throw pe;
    }
    if (!payload || typeof payload !== 'object') { payload = { type: eventName }; }
    var type = payload.type ? payload.type : eventName;
    payload.type = type;
    if (type === 'done') {
      if (payload.response) { return { done: payload.response }; }
      var de = new Error(t('stream.disconnected'));
      de.code = 'STREAM_INCOMPLETE';
      throw de;
    }
    if (type === 'error') {
      var info = payload.error || {};
      var ee = new Error(info.message ? String(info.message) : t('error.unknown'));
      ee.code = info.code ? String(info.code) : 'STREAM_ERROR';
      throw ee;
    }
    if (onEvent) { onEvent(payload); }
    return null;
  }

  function consumeEventStream(response, onEvent) {
    return new Promise(function (resolve, reject) {
      var finished = false;
      function fail(err) { if (!finished) { finished = true; reject(err); } }
      function doneWith(resp) { if (!finished) { finished = true; resolve(resp); } }
      function feed(buffer) {
        var idx;
        while ((idx = buffer.indexOf('\n\n')) >= 0) {
          var block = buffer.slice(0, idx);
          buffer = buffer.slice(idx + 2);
          try {
            var result = dispatchSSEBlock(block, onEvent);
            if (result && result.done) { doneWith(result.done); return { buffer: buffer, stopped: true }; }
          } catch (err) {
            fail(err);
            return { buffer: buffer, stopped: true };
          }
        }
        return { buffer: buffer, stopped: false };
      }
      if (response && response.body && typeof response.body.getReader === 'function') {
        var reader = response.body.getReader();
        var decoder = new TextDecoder();
        var buffer = '';
        function pump() {
          if (finished) { return; }
          reader.read().then(function (part) {
            if (finished) { return; }
            if (part.done) {
              buffer = buffer.replace(/\r\n/g, '\n');
              if (buffer.trim() !== '') {
                try {
                  var tail = dispatchSSEBlock(buffer, onEvent);
                  if (tail && tail.done) { doneWith(tail.done); return; }
                } catch (err) { fail(err); return; }
              }
              var ie = new Error(t('stream.disconnected'));
              ie.code = 'STREAM_INCOMPLETE';
              fail(ie);
              return;
            }
            var chunk = typeof part.value === 'string' ? part.value : decoder.decode(part.value, { stream: true });
            buffer += chunk;
            buffer = buffer.replace(/\r\n/g, '\n');
            var res = feed(buffer);
            buffer = res.buffer;
            if (res.stopped) {
              if (typeof reader.cancel === 'function') { try { reader.cancel(); } catch (err) {} }
              return;
            }
            pump();
          }).catch(fail);
        }
        pump();
      } else {
        response.text().then(function (text) {
          feed(String(text).replace(/\r\n/g, '\n'));
          if (!finished) {
            var ie = new Error(t('stream.disconnected'));
            ie.code = 'STREAM_INCOMPLETE';
            fail(ie);
          }
        }).catch(fail);
      }
    });
  }

  function sendStreamingTurn(sessionId, text) {
    state.live = newLiveState();
    liveDom = null;
    if (state.currentId === sessionId) { renderMessages(); }
    if (typeof AbortController !== 'undefined') {
      state.streamAbort = new AbortController();
    } else {
      state.streamAbort = null;
    }
    var opts = {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Accept': 'text/event-stream', 'Content-Type': 'application/json', 'X-Mote-Web': '1' },
      body: JSON.stringify({ text: text })
    };
    if (state.streamAbort) { opts.signal = state.streamAbort.signal; }
    var url = '/api/ui/sessions/' + encodeURIComponent(sessionId) + '/messages/stream';
    return fetch(url, opts).then(function (res) {
      if (!res.ok) {
        return res.text().then(function (text) {
          var data = null;
          if (text) { try { data = JSON.parse(text); } catch (err) { data = null; } }
          var info = data && data.error ? data.error : null;
          var err = new Error(info && info.message ? info.message : t('error.http', { status: res.status }));
          err.code = info && info.code ? info.code : ('HTTP_' + res.status);
          err.status = res.status;
          if (err.code === 'HOST_LOCKED') { showLockScreen(); }
          throw err;
        });
      }
      return consumeEventStream(res, function (ev) { applyStreamEvent(ev); });
    }).then(function (resp) {
      state.live = null;
      liveDom = null;
      state.streamAbort = null;
      return { entries: resp && Array.isArray(resp.entries) ? resp.entries : [] };
    }, function (err) {
      state.live = null;
      liveDom = null;
      state.streamAbort = null;
      throw err;
    });
  }

  function handleSend() {
    if (state.approval) { return; }
    if (state.sending) { return handleSteer(); }
    var text = els.input.value.trim();
    if (!text) { return; }
    hideAlert(els.chatError);
    setSending(true);
    if (els.input) {
      els.input.value = '';
      autoGrow();
    }
    var sessionId = state.currentId;
    var createdHere = false;
    var chain = Promise.resolve();
    if (!sessionId) {
      chain = api('POST', '/api/ui/sessions', { title: makeTitle(text) }).then(function (data) {
        if (state.locked) { return; }
        var s = data.session;
        state.sessions.unshift(s);
        state.currentId = s.id;
        state.entries = [];
        state.pendingSteers = [];
        state.loadingMessages = false;
        state.selectSeq++;
        sessionId = s.id;
        createdHere = true;
        renderSessions();
        renderMessages();
      });
    }
    return chain.then(function () {
      if (state.locked) { return null; }
      if (streamingEnabled()) { return sendStreamingTurn(sessionId, text); }
      return api('POST', '/api/ui/sessions/' + encodeURIComponent(sessionId) + '/messages', { text: text });
    }).then(function (data) {
      if (state.locked || data === null) { return undefined; }
      state.entries = data && Array.isArray(data.entries) ? data.entries : [];
      state.pendingSteers = [];
      renderMessages();
      // A title tool call during the turn may have renamed this session. Refresh
      // the sidebar list for both the non-streaming and streaming done paths.
      // state.sending is still true and currentId is present, so loadSessions
      // only replaces state.sessions and rerenders the list: it does not select
      // another session, reload messages, or touch live/approval state.
      return loadSessions();
    }).catch(function (err) {
      if (state.locked || (err && err.code === 'HOST_LOCKED')) { return; }
      state.live = null;
      liveDom = null;
      if (err && err.name === 'AbortError') {
        showAlert(els.chatError, 'stream.cancelled');
        if (state.currentId) { renderMessages(); }
        return;
      }
      if (els.input && els.input.value === '') {
        els.input.value = text;
        autoGrow();
      }
      showAlert(els.chatError, 'messages.send_failed', { message: formatError(err) });
      if (state.currentId) { renderMessages(); }
    }).then(function () {
      setSending(false);
      if (els.input && !state.locked) { els.input.focus(); }
    });
  }

  function clearSensitiveUi() {
    hideQuoteAction();
    if (els.configApiKey) { els.configApiKey.value = ''; }
    clearPasswordFields();
    if (els.input) { els.input.value = ''; }
    if (els.unlockPassword) { els.unlockPassword.value = ''; }
    if (els.configPanel) { els.configPanel.hidden = true; }
    resetModelsUi();
    setProviderAddOpen(false);
    state.providers = [];
    state.activeProviderId = '';
    state.providerDeleteArmed = '';
    state.providerBusy = false;
    renderProviders();
    hideAlert(els.configMessage);
    hideAlert(els.securityMessage);
    hideAlert(els.lockMessage);
    hideAlert(els.chatError);
    hideAlert(els.sessionsError);
    hideAlert(els.unlockError);
  }

  function showLockScreen() {
    state.locked = true;
    state.sessions = [];
    state.currentId = null;
    state.entries = [];
    state.pendingSteers = [];
    state.config = null;
    state.configError = null;
    state.loadingMessages = false;
    state.selectSeq++;
    state.exporting = false;
    state.passwordSaving = false;
    state.locking = false;
    if (state.streamAbort) {
      try { state.streamAbort.abort(); } catch (err) {}
      state.streamAbort = null;
    }
    state.live = null;
    liveDom = null;
    setSending(false);
    clearSensitiveUi();
    if (els.sessionList) { els.sessionList.textContent = ''; }
    if (els.messages) { els.messages.textContent = ''; }
    if (els.statsBar) { els.statsBar.hidden = true; }
    if (els.exportLog) { els.exportLog.disabled = true; }
    updateExportButton();
    updatePasswordMeta();
    if (els.appShell) { els.appShell.hidden = true; }
    if (els.lockScreen) { els.lockScreen.hidden = false; }
    if (els.unlockPassword) {
      try { els.unlockPassword.focus(); } catch (err) {}
    }
  }

  function lockHostNow() {
    if (state.locking || state.locked) { return; }
    if (!state.config || !state.config.password_set) { return; }
    state.locking = true;
    hideAlert(els.lockMessage);
    updatePasswordMeta();
    return api('POST', '/api/ui/lock').then(function () {
      showLockScreen();
    }).catch(function (err) {
      if (err && err.code === 'HOST_LOCKED') {
        showLockScreen();
        return;
      }
      showAlert(els.lockMessage, 'lock.failed', { message: formatError(err) });
    }).then(function () {
      state.locking = false;
      updatePasswordMeta();
    });
  }

  function handleUnlock(ev) {
    if (ev && typeof ev.preventDefault === 'function') { ev.preventDefault(); }
    if (state.unlocking) { return; }
    var password = els.unlockPassword ? els.unlockPassword.value : '';
    hideAlert(els.unlockError);
    state.unlocking = true;
    if (els.unlockBtn) { els.unlockBtn.disabled = true; }
    api('POST', '/api/ui/unlock', { password: password }).then(function () {
      state.locked = false;
      if (els.unlockPassword) { els.unlockPassword.value = ''; }
      if (els.lockScreen) { els.lockScreen.hidden = true; }
      if (els.appShell) { els.appShell.hidden = false; }
      return refreshStatus().then(function (stillLocked) {
        if (stillLocked) {
          showLockScreen();
          return undefined;
        }
        return loadConfig().then(function () { return loadSessions(); });
      });
    }).catch(function (err) {
      if (err && err.code === 'HOST_LOCKED') {
        showLockScreen();
        return;
      }
      if (err && (err.status === 401 || err.code === 'UNAUTHORIZED')) {
        showAlert(els.unlockError, 'lock.wrong_password');
      } else {
        showAlert(els.unlockError, 'lock.failed', { message: formatError(err) });
      }
      if (els.unlockPassword) {
        els.unlockPassword.value = '';
        try { els.unlockPassword.focus(); } catch (focusErr) {}
      }
    }).then(function () {
      state.unlocking = false;
      if (els.unlockBtn) { els.unlockBtn.disabled = false; }
    });
  }

  function clearDraft() {
    if (!els.input) { return; }
    els.input.value = '';
    autoGrow();
  }

  function onGlobalKeydown(ev) {
    if (ev.altKey && !ev.ctrlKey && !ev.metaKey && !ev.shiftKey) {
      var key = ev.key || '';
      if (key === 'q' || key === 'Q' || ev.code === 'KeyQ') {
        if (tryQuoteKeyboardShortcut(ev)) { return; }
      }
    }
    if (ev.key !== 'Escape') { return; }
    if (state.locked) { return; }
    if (els.configPanel && !els.configPanel.hidden) {
      ev.preventDefault();
      closeConfig();
      return;
    }
    if (document.activeElement === els.input) {
      ev.preventDefault();
      clearDraft();
      els.input.blur();
    }
  }

  function renderLanguageOptions() {
    if (!els.langSelect || !i18n) { return; }
    els.langSelect.textContent = '';
    var langs = i18n.languages || [];
    for (var i = 0; i < langs.length; i++) {
      var option = document.createElement('option');
      option.value = langs[i].code;
      option.textContent = langs[i].name;
      els.langSelect.appendChild(option);
    }
  }

  // The CLI default-language select uses the same native language names as the
  // top bar selector; the canonical locale value is stored on the Host.
  function renderCliLanguageOptions() {
    if (!els.configCliLanguage || !i18n) { return; }
    els.configCliLanguage.textContent = '';
    var langs = i18n.languages || [];
    for (var i = 0; i < langs.length; i++) {
      var option = document.createElement('option');
      option.value = langs[i].code;
      option.textContent = langs[i].name;
      els.configCliLanguage.appendChild(option);
    }
  }

  function syncLanguageSelect() {
    if (els.langSelect && i18n) { els.langSelect.value = i18n.getLanguage(); }
  }

  function updateSendButtonLabel() {
    if (!els.sendBtn) { return; }
    els.sendBtn.textContent = state.sending ? t('send.steer') : t('send');
  }

  function handleLocaleChange() {
    syncLanguageSelect();
    syncQuoteLabels();
    if (state.hostChecked) { renderHostState(); renderSandboxState(state.hostStatus); }
    if (state.config || state.configError) { renderConfigSummary(); }
    updateConfigMeta();
    updateModelsFetchUi();
    renderModelsStatus();
    renderProviders();
    refreshAlert(els.chatError);
    refreshAlert(els.sessionsError);
    refreshAlert(els.configMessage);
    refreshAlert(els.securityMessage);
    refreshAlert(els.lockMessage);
    refreshAlert(els.unlockError);
    refreshAlert(els.approvalMessage);
    renderApproval();
    renderSessions();
    renderMessages();
    updateSendButtonLabel();
  }

  function setupLanguage() {
    if (!i18n) { return; }
    renderLanguageOptions();
    renderCliLanguageOptions();
    syncLanguageSelect();
    if (els.langSelect) {
      els.langSelect.addEventListener('change', function () {
        i18n.setLanguage(els.langSelect.value);
      });
    }
    i18n.onChange(handleLocaleChange);
    i18n.applyStatic();
  }

  function bindEvents() {
    els.newSession.addEventListener('click', newSession);
    els.composer.addEventListener('submit', function (ev) { ev.preventDefault(); handleSend(); });
    els.input.addEventListener('input', autoGrow);
    els.input.addEventListener('keydown', function (ev) {
      if (ev.key === 'Enter' && !ev.shiftKey && !ev.isComposing && ev.keyCode !== 229) {
        ev.preventDefault();
        handleSend();
      }
    });
    document.addEventListener('keydown', onGlobalKeydown);
    if (els.quoteBtn) {
      var keepQuoteSelection = function (ev) { if (ev && typeof ev.preventDefault === 'function') { ev.preventDefault(); } };
      els.quoteBtn.addEventListener('mousedown', keepQuoteSelection);
      els.quoteBtn.addEventListener('pointerdown', keepQuoteSelection);
      els.quoteBtn.addEventListener('click', function (ev) {
        if (ev && typeof ev.preventDefault === 'function') { ev.preventDefault(); }
        insertQuoteFromAction();
      });
    }
    document.addEventListener('selectionchange', updateQuoteAction);
    document.addEventListener('mouseup', updateQuoteAction);
    document.addEventListener('keyup', updateQuoteAction);
    document.addEventListener('scroll', updateQuoteAction, true);
    if (typeof window.addEventListener === 'function') { window.addEventListener('resize', updateQuoteAction); }
    if (els.messages) { els.messages.addEventListener('scroll', updateQuoteAction); }
    els.configOpen.addEventListener('click', openConfig);
    els.configClose.addEventListener('click', closeConfig);
    els.configCancel.addEventListener('click', closeConfig);
    els.configForm.addEventListener('submit', saveConfig);
    var tabRefs = configTabRefs();
    for (var ti = 0; ti < tabRefs.length; ti++) {
      (function (ref, index) {
        if (!ref.tab) { return; }
        ref.tab.addEventListener('click', function () { selectConfigTab(ref.name); });
        ref.tab.addEventListener('keydown', function (ev) { handleConfigTabKey(ev, index); });
      })(tabRefs[ti], ti);
    }
    if (els.configModelsFetch) {
      els.configModelsFetch.addEventListener('click', handleFetchModels);
    }
    if (els.providerNew) { els.providerNew.addEventListener('click', openProviderAdd); }
    if (els.providerCreate) { els.providerCreate.addEventListener('click', handleCreateProvider); }
    if (els.providerCancel) { els.providerCancel.addEventListener('click', function () { setProviderAddOpen(false); }); }
    if (els.providerAddPanel) {
      els.providerAddPanel.addEventListener('keydown', function (ev) {
        if (ev && ev.key === 'Enter' && ev.target && ev.target.tagName !== 'TEXTAREA' && ev.target.tagName !== 'BUTTON') {
          ev.preventDefault();
          handleCreateProvider();
        }
      });
    }
    els.configPanel.addEventListener('click', function (ev) {
      if (ev.target === els.configPanel) { closeConfig(); }
    });
    els.exportLog.addEventListener('click', exportCurrentSession);
    els.passwordSave.addEventListener('click', handlePasswordSave);
    els.passwordRemove.addEventListener('click', handlePasswordRemove);
    els.lockHost.addEventListener('click', lockHostNow);
    if (els.approvalApprove) { els.approvalApprove.addEventListener('click', function () { decideApproval(true); }); }
    if (els.approvalReject) { els.approvalReject.addEventListener('click', function () { decideApproval(false); }); }
    els.unlockForm.addEventListener('submit', handleUnlock);
  }

  function startup() {
    bindEls();
    bindEvents();
    setupLanguage();
    syncQuoteLabels();
    setupTheme();
    autoGrow();
    updateExportButton();
    updatePasswordMeta();
    updateSendButtonLabel();
    refreshStatus().then(function (locked) {
      if (locked) {
        showLockScreen();
        return;
      }
      loadConfig();
      loadSessions();
    });
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', startup);
  } else {
    startup();
  }
})();
