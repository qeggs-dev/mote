(function () {
  'use strict';

  var MAX_INPUT_HEIGHT = 200;
  var MAX_TOOL_TEXT = 20000;

  var state = {
    sessions: [],
    currentId: null,
    entries: [],
    config: null,
    sending: false,
    selectSeq: 0,
    configSaving: false
  };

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
      sendingIndicator: byId('sending-indicator')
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
          var err = new Error(info && info.message ? info.message : ('请求失败（HTTP ' + res.status + '）'));
          err.code = info && info.code ? info.code : ('HTTP_' + res.status);
          err.status = res.status;
          throw err;
        }
        return data;
      });
    });
  }

  function formatError(err) {
    if (!err) { return '未知错误'; }
    var code = err.code ? String(err.code) : '';
    var msg = err.message ? String(err.message) : String(err);
    return code ? code + '：' + msg : msg;
  }

  function setText(el, value) {
    if (el) { el.textContent = value === undefined || value === null ? '' : String(value); }
  }

  function showAlert(el, text) {
    if (!el) { return; }
    el.textContent = text;
    el.classList.remove('ok');
    el.hidden = false;
  }

  function showOk(el, text) {
    if (!el) { return; }
    el.textContent = text;
    el.classList.add('ok');
    el.hidden = false;
  }

  function hideAlert(el) {
    if (!el) { return; }
    el.hidden = true;
    el.textContent = '';
  }

  function formatTime(raw) {
    if (!raw) { return ''; }
    var d = new Date(raw);
    if (isNaN(d.getTime())) { return String(raw); }
    try {
      return d.toLocaleString('zh-CN', { hour12: false, month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit' });
    } catch (err) {
      return d.toISOString();
    }
  }

  function truncate(text, max) {
    var s = String(text);
    if (s.length <= max) { return s; }
    return s.slice(0, max) + '\n…（内容过长，已截断）';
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

  function refreshStatus() {
    return api('GET', '/api/ui/status').then(function (st) {
      if (!els.hostState) { return; }
      els.hostState.textContent = '';
      var dot = document.createElement('span');
      dot.className = 'dot';
      els.hostState.appendChild(dot);
      els.hostState.appendChild(document.createTextNode('Host 已连接'));
      els.hostState.className = 'host-state ok';
      setText(els.hostVersion, st.version);
      setText(els.hostProtocol, st.protocol);
      setText(els.hostSchema, st.schema_version);
      setText(els.hostPid, st.pid);
      setText(els.hostStarted, st.started_at);
      setText(els.webVersion, st.web_version);
    }).catch(function (err) {
      if (!els.hostState) { return; }
      els.hostState.textContent = '无法连接 Host：' + formatError(err);
      els.hostState.className = 'host-state error';
    });
  }

  function renderConfigSummary() {
    if (!els.configSummary) { return; }
    var cfg = state.config;
    if (!cfg) { els.configSummary.textContent = '配置未读取'; return; }
    var parts = [];
    parts.push('模型：' + (cfg.model ? cfg.model : '未配置'));
    parts.push(cfg.api_key_set ? 'API Key 已设置' : 'API Key 未设置');
    els.configSummary.textContent = parts.join(' · ');
  }

  function loadConfig() {
    return api('GET', '/api/ui/config').then(function (cfg) {
      state.config = cfg;
      renderConfigSummary();
    }).catch(function (err) {
      if (els.configSummary) { els.configSummary.textContent = '配置读取失败：' + formatError(err); }
    });
  }

  function updateConfigMeta() {
    var set = !!(state.config && state.config.api_key_set);
    if (els.configApiKey) {
      els.configApiKey.placeholder = set ? '已设置 · 留空保持原值' : '未设置 · 输入 API Key';
    }
    setText(els.configKeyHint, set ? 'API Key 已设置：留空表示保持原值。' : 'API Key 未设置。');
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
      showAlert(els.configMessage, '读取配置失败：' + formatError(err));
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
      showOk(els.configMessage, '配置已保存。');
    }).catch(function (err) {
      showAlert(els.configMessage, '保存失败：' + formatError(err));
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
      title.textContent = s.title || '未命名会话';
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
      case 'user': return '你';
      case 'assistant': return '助手';
      case 'tool': return '工具';
      case 'system': return '系统';
      default: return role || '消息';
    }
  }

  function summarizeArgs(raw) {
    var s = String(raw || '').replace(/\s+/g, ' ').trim();
    if (s === '') { return '（无参数）'; }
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
    body.textContent = text === '' ? '（空消息）' : text;
    wrap.appendChild(body);
  }

  function renderReasoning(entry, reasoning) {
    var details = document.createElement('details');
    details.className = 'reasoning';
    setLogAttrs(details, entry);
    var summary = document.createElement('summary');
    summary.textContent = '思维链 · ' + Array.from(reasoning).length + ' 字';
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
    var seqLabel = entry && entry.seq !== undefined && entry.seq !== null ? ' · seq ' + entry.seq : '';
    summary.textContent = '日志条目 · ' + (asText(entry && entry.type) || 'unknown') + seqLabel;
    details.appendChild(summary);
    var pre = document.createElement('pre');
    var raw = entry ? entry.data : undefined;
    if (typeof raw === 'string') {
      pre.textContent = raw === '' ? '（空）' : raw;
    } else {
      try { pre.textContent = JSON.stringify(raw, null, 2); } catch (err) { pre.textContent = String(raw); }
      if (pre.textContent === undefined) { pre.textContent = '（空）'; }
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

  function summarizeResult(raw) {
    var s = asText(raw).replace(/\s+/g, ' ').trim();
    if (s === '') { return '（空结果）'; }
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
    var parts = [];
    var callData = callEntry ? parseEntryData(callEntry) : null;
    var resultData = resultEntry ? parseEntryData(resultEntry) : null;
    if (callEntry) {
      parts.push('工具调用');
      parts.push(asText(callData.name) || '未命名工具');
      parts.push(summarizeArgs(toolArgsText(callData)));
    } else {
      parts.push('工具结果');
      parts.push(asText(resultData && resultData.name) || '未命名工具');
      parts.push('无对应调用');
    }
    if (state === 'error' || state === 'orphan-error') { parts.push('错误'); }
    if (state === 'unfinished') { parts.push('未完成'); }
    if (!callEntry) { parts.push(summarizeResult(resultData && resultData.content)); }
    return parts.join(' · ');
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
    details.setAttribute('data-tool-name', asText(callData && callData.name) || asText(resultData && resultData.name) || '未命名工具');

    var summary = document.createElement('summary');
    summary.textContent = toolSummaryText(callEntry, resultEntry, state);
    details.appendChild(summary);

    var body = document.createElement('div');
    body.className = 'tool-group-body';

    var metaParts = [];
    if (lead && lead.seq !== undefined && lead.seq !== null) { metaParts.push('seq ' + lead.seq); }
    if (callID !== '') { metaParts.push(callID); }
    if (resultEntry && lead && resultEntry.seq !== lead.seq) { metaParts.push('结果 seq ' + resultEntry.seq); }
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

    var callSection = document.createElement('section');
    callSection.className = 'tool-section';
    var callLabel = document.createElement('div');
    callLabel.className = 'tool-section-label';
    callLabel.textContent = callEntry ? '调用参数' : '调用';
    callSection.appendChild(callLabel);
    var argsPre = document.createElement('pre');
    argsPre.className = 'tool-args';
    if (callEntry) {
      var argsRaw = toolArgsText(callData);
      argsPre.textContent = argsRaw === '' ? '（无参数）' : prettyArgs(argsRaw);
    } else {
      argsPre.textContent = '（无对应调用）';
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
      resultLabel.textContent = '结果';
    } else if (wasTruncated) {
      resultLabel.textContent = '结果（已截断，共 ' + contentText.length + ' 字）';
    } else {
      resultLabel.textContent = '结果';
    }
    if (isError) { resultLabel.textContent += ' · 错误'; resultLabel.classList.add('tool-error'); }
    resultSection.appendChild(resultLabel);
    var resultPre = document.createElement('pre');
    resultPre.className = 'tool-result-text';
    if (!resultEntry) {
      resultPre.textContent = '（未收到结果）';
      resultPre.classList.add('tool-pending');
    } else if (contentText === '') {
      resultPre.textContent = '（无输出）';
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

  function renderMessages() {
    if (!els.messages) { return; }
    if (!state.currentId) {
      showPlaceholder('还没有会话。点击「新建会话」，或直接在下方输入消息开始。');
      return;
    }
    if (!state.entries || state.entries.length === 0) {
      showPlaceholder('这个会话还没有消息，在下方输入开始对话。');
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
    showPlaceholder('正在加载消息…');
    return api('GET', '/api/ui/sessions/' + encodeURIComponent(id) + '/messages').then(function (data) {
      if (seq !== state.selectSeq) { return; }
      state.entries = data && Array.isArray(data.entries) ? data.entries : [];
      if (data && data.session) { updateSession(data.session); }
      renderMessages();
    }).catch(function (err) {
      if (seq !== state.selectSeq) { return; }
      state.entries = [];
      renderMessages();
      showAlert(els.chatError, '加载消息失败：' + formatError(err));
    });
  }

  function loadSessions() {
    return api('GET', '/api/ui/sessions').then(function (data) {
      state.sessions = data && Array.isArray(data.sessions) ? data.sessions : [];
      if (state.currentId && !state.sessions.some(function (s) { return s.id === state.currentId; })) {
        state.currentId = null;
        state.entries = [];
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
      showAlert(els.sessionsError, '会话列表加载失败：' + formatError(err));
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
      state.selectSeq++;
      renderSessions();
      renderMessages();
      els.input.focus();
    }).catch(function (err) {
      showAlert(els.sessionsError, '新建会话失败：' + formatError(err));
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
      els.sendBtn.textContent = on ? '发送中…' : '发送';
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
      showAlert(els.chatError, '发送失败：' + formatError(err));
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
