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
    streamAbort: null
  };

  function t(key, vars) { return i18n.t(key, vars); }

  function formatNumber(value) {
    try { return Number(value).toLocaleString(i18n.getLanguage()); }
    catch (err) { return String(value); }
  }

  var els = {};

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
      configBaseUrl: byId('config-base-url'),
      configModel: byId('config-model'),
      configApiKey: byId('config-api-key'),
      configKeyHint: byId('config-key-hint'),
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
      statContextItem: byId('stat-context-item')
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
    if (els.configApiKey) { els.configApiKey.value = ''; }
  }

  function openConfig() {
    if (!els.configPanel || state.locked) { return; }
    hideAlert(els.configMessage);
    hideAlert(els.securityMessage);
    hideAlert(els.lockMessage);
    els.configPanel.hidden = false;
    if (els.configApiKey) { els.configApiKey.value = ''; }
    clearPasswordFields();
    if (els.configTheme) { els.configTheme.value = state.theme; }
    updateConfigMeta();
    api('GET', '/api/ui/config').then(function (cfg) {
      if (state.locked) { return; }
      state.config = cfg;
      fillConfigForm(cfg);
      clearPasswordFields();
      updateConfigMeta();
      renderConfigSummary();
      if (els.configBaseUrl) {
        els.configBaseUrl.focus();
        els.configBaseUrl.select();
      }
    }).catch(function (err) {
      if (err && err.code === 'HOST_LOCKED') { return; }
      showAlert(els.configMessage, 'config.load_failed', { message: formatError(err) });
    });
  }

  function closeConfig() {
    if (!els.configPanel) { return; }
    els.configPanel.hidden = true;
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
      reasoning_effort: els.configReasoning ? els.configReasoning.value : '',
      system_prompt: els.configSystemPrompt ? els.configSystemPrompt.value : ''
    };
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
      state.config = cfg;
      fillConfigForm(cfg);
      updateConfigMeta();
      renderConfigSummary();
      showOk(els.configMessage, 'config.saved');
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

  function appendMessageContent(wrap, text) {
    var body = document.createElement('div');
    body.className = 'msg-content' + (text === '' ? ' empty' : '');
    body.textContent = text === '' ? t('msg.empty') : text;
    wrap.appendChild(body);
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
    appendMessageContent(wrap, text);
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
      body.className = 'msg-content';
      body.textContent = content;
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
    appendMessageContent(wrap, text);
    return wrap;
  }

  function renderMessages() {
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
    liveDom.content.textContent = live.content;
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
    content.className = 'msg-content live-content';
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
    if (els.configApiKey) { els.configApiKey.value = ''; }
    clearPasswordFields();
    if (els.input) { els.input.value = ''; }
    if (els.unlockPassword) { els.unlockPassword.value = ''; }
    if (els.configPanel) { els.configPanel.hidden = true; }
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

  function syncLanguageSelect() {
    if (els.langSelect && i18n) { els.langSelect.value = i18n.getLanguage(); }
  }

  function updateSendButtonLabel() {
    if (!els.sendBtn) { return; }
    els.sendBtn.textContent = state.sending ? t('send.steer') : t('send');
  }

  function handleLocaleChange() {
    syncLanguageSelect();
    if (state.hostChecked) { renderHostState(); renderSandboxState(state.hostStatus); }
    if (state.config || state.configError) { renderConfigSummary(); }
    updateConfigMeta();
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
    els.configOpen.addEventListener('click', openConfig);
    els.configClose.addEventListener('click', closeConfig);
    els.configCancel.addEventListener('click', closeConfig);
    els.configForm.addEventListener('submit', saveConfig);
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