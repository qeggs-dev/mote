(function () {
  'use strict';

  var MAX_INPUT_HEIGHT = 200;
  var MAX_TOOL_TEXT = 20000;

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
    selectSeq: 0,
    configSaving: false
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
      configSummary: byId('config-summary'),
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

  function refreshStatus() {
    return api('GET', '/api/ui/status').then(function (st) {
      state.hostChecked = true;
      state.hostConnected = true;
      state.hostError = null;
      renderHostState();
      setText(els.hostVersion, st.version);
      setText(els.hostProtocol, st.protocol);
      setText(els.hostSchema, st.schema_version);
      setText(els.hostPid, st.pid);
      setText(els.hostStarted, st.started_at);
      setText(els.webVersion, st.web_version);
    }).catch(function (err) {
      state.hostChecked = true;
      state.hostConnected = false;
      state.hostError = err;
      renderHostState();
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
    }).catch(function (err) {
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
  }

  function openConfig() {
    if (!els.configPanel) { return; }
    hideAlert(els.configMessage);
    els.configPanel.hidden = false;
    els.configApiKey.value = '';
    updateConfigMeta();
    api('GET', '/api/ui/config').then(function (cfg) {
      state.config = cfg;
      els.configBaseUrl.value = cfg.base_url || '';
      els.configModel.value = cfg.model || '';
      els.configApiKey.value = '';
      updateConfigMeta();
      renderConfigSummary();
      els.configBaseUrl.focus();
      els.configBaseUrl.select();
    }).catch(function (err) {
      showAlert(els.configMessage, 'config.load_failed', { message: formatError(err) });
    });
  }

  function closeConfig() {
    if (!els.configPanel) { return; }
    els.configPanel.hidden = true;
    els.configApiKey.value = '';
    hideAlert(els.configMessage);
  }

  function saveConfig(ev) {
    ev.preventDefault();
    if (state.configSaving) { return; }
    state.configSaving = true;
    els.configSave.disabled = true;
    hideAlert(els.configMessage);
    var payload = {
      base_url: els.configBaseUrl.value.trim(),
      model: els.configModel.value.trim()
    };
    var keyValue = els.configApiKey.value;
    if (keyValue !== '') { payload.api_key = keyValue; }
    api('PUT', '/api/ui/config', payload).then(function (cfg) {
      state.config = cfg;
      els.configApiKey.value = '';
      updateConfigMeta();
      renderConfigSummary();
      showOk(els.configMessage, 'config.saved');
    }).catch(function (err) {
      showAlert(els.configMessage, 'config.save_failed', { message: formatError(err) });
    }).then(function () {
      state.configSaving = false;
      els.configSave.disabled = false;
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
    if (!state.entries || state.entries.length === 0) {
      showPlaceholder(t('messages.empty_session'));
      return;
    }
    els.messages.textContent = '';
    els.messages.appendChild(renderEntries(state.entries));
    els.messages.scrollTop = els.messages.scrollHeight;
  }

  function selectSession(id) {
    if (state.sending) { return; }
    state.currentId = id;
    renderSessions();
    var seq = ++state.selectSeq;
    hideAlert(els.chatError);
    state.loadingMessages = true;
    renderMessages();
    return api('GET', '/api/ui/sessions/' + encodeURIComponent(id) + '/messages').then(function (data) {
      if (seq !== state.selectSeq) { return; }
      state.loadingMessages = false;
      state.entries = data && Array.isArray(data.entries) ? data.entries : [];
      if (data && data.session) { updateSession(data.session); }
      renderMessages();
    }).catch(function (err) {
      if (seq !== state.selectSeq) { return; }
      state.loadingMessages = false;
      state.entries = [];
      renderMessages();
      showAlert(els.chatError, 'messages.load_failed', { message: formatError(err) });
    });
  }

  function loadSessions() {
    return api('GET', '/api/ui/sessions').then(function (data) {
      state.sessions = data && Array.isArray(data.sessions) ? data.sessions : [];
      if (state.currentId && !state.sessions.some(function (s) { return s.id === state.currentId; })) {
        state.currentId = null;
        state.entries = [];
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
      showAlert(els.sessionsError, 'sessions.load_failed', { message: formatError(err) });
      renderMessages();
    });
  }

  function newSession() {
    if (state.sending) { return; }
    hideAlert(els.chatError);
    hideAlert(els.sessionsError);
    return api('POST', '/api/ui/sessions', { title: '' }).then(function (data) {
      var s = data.session;
      state.sessions.unshift(s);
      state.currentId = s.id;
      state.entries = [];
      state.loadingMessages = false;
      state.selectSeq++;
      renderSessions();
      renderMessages();
      els.input.focus();
    }).catch(function (err) {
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
    state.sending = on;
    if (els.sendBtn) {
      els.sendBtn.disabled = on;
      els.sendBtn.textContent = on ? t('send.sending') : t('send');
    }
    if (els.input) { els.input.disabled = on; }
    if (els.sendingIndicator) { els.sendingIndicator.hidden = !on; }
  }

  function handleSend() {
    if (state.sending) { return; }
    var text = els.input.value.trim();
    if (!text) { return; }
    hideAlert(els.chatError);
    setSending(true);
    var sessionId = state.currentId;
    var createdHere = false;
    var chain = Promise.resolve();
    if (!sessionId) {
      chain = api('POST', '/api/ui/sessions', { title: makeTitle(text) }).then(function (data) {
        var s = data.session;
        state.sessions.unshift(s);
        state.currentId = s.id;
        state.entries = [];
        state.loadingMessages = false;
        state.selectSeq++;
        sessionId = s.id;
        createdHere = true;
        renderSessions();
        renderMessages();
      });
    }
    return chain.then(function () {
      return api('POST', '/api/ui/sessions/' + encodeURIComponent(sessionId) + '/messages', { text: text });
    }).then(function (data) {
      state.entries = data && Array.isArray(data.entries) ? data.entries : [];
      els.input.value = '';
      autoGrow();
      renderMessages();
      return loadSessions();
    }).catch(function (err) {
      showAlert(els.chatError, 'messages.send_failed', { message: formatError(err) });
      if (createdHere) { renderMessages(); }
    }).then(function () {
      setSending(false);
      if (els.input) { els.input.focus(); }
    });
  }

  function clearDraft() {
    if (!els.input) { return; }
    els.input.value = '';
    autoGrow();
  }

  function onGlobalKeydown(ev) {
    if (ev.key !== 'Escape') { return; }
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
    els.sendBtn.textContent = state.sending ? t('send.sending') : t('send');
  }

  function handleLocaleChange() {
    syncLanguageSelect();
    if (state.hostChecked) { renderHostState(); }
    if (state.config || state.configError) { renderConfigSummary(); }
    updateConfigMeta();
    refreshAlert(els.chatError);
    refreshAlert(els.sessionsError);
    refreshAlert(els.configMessage);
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
  }

  function startup() {
    bindEls();
    bindEvents();
    setupLanguage();
    autoGrow();
    refreshStatus();
    loadConfig();
    loadSessions();
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', startup);
  } else {
    startup();
  }
})();
