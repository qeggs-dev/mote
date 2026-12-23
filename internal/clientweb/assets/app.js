(function () {
  'use strict';

  var MAX_INPUT_HEIGHT = 200;
  var MAX_TOOL_TEXT = 20000;

  var state = {
    sessions: [],
    currentId: null,
    messages: [],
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

  function renderToolCall(tc) {
    var name = tc && tc.name ? String(tc.name) : '未命名工具';
    var rawArgs = tc && tc.arguments !== undefined && tc.arguments !== null ? String(tc.arguments) : '';
    var box = document.createElement('div');
    box.className = 'tool-call';
    var head = document.createElement('div');
    head.className = 'tool-head';
    var badge = document.createElement('span');
    badge.className = 'tool-badge';
    badge.textContent = '工具调用';
    head.appendChild(badge);
    var nameEl = document.createElement('span');
    nameEl.className = 'tool-name';
    nameEl.textContent = name;
    head.appendChild(nameEl);
    box.appendChild(head);
    var summary = document.createElement('code');
    summary.className = 'tool-args-summary';
    summary.textContent = summarizeArgs(rawArgs);
    box.appendChild(summary);
    if (rawArgs !== '') {
      var details = document.createElement('details');
      var sum = document.createElement('summary');
      sum.textContent = '查看完整参数';
      details.appendChild(sum);
      var pre = document.createElement('pre');
      pre.textContent = truncate(prettyArgs(rawArgs), 8000);
      details.appendChild(pre);
      box.appendChild(details);
    }
    return box;
  }

  function renderToolResult(msg, content) {
    var name = msg && msg.name ? String(msg.name) : '';
    var details = document.createElement('details');
    details.className = 'tool-result';
    var sum = document.createElement('summary');
    var head = name !== '' ? '工具结果 · ' + name : '工具结果';
    var preview = content.replace(/\s+/g, ' ').trim();
    if (preview.length > 100) { preview = preview.slice(0, 100) + '…'; }
    sum.textContent = preview === '' ? head + '（空）' : head + ' — ' + preview;
    details.appendChild(sum);
    var pre = document.createElement('pre');
    pre.textContent = content === '' ? '（无输出）' : truncate(content, MAX_TOOL_TEXT);
    details.appendChild(pre);
    return details;
  }

  function renderMessage(msg) {
    var role = msg && msg.role ? String(msg.role) : 'assistant';
    var wrap = document.createElement('article');
    wrap.className = 'msg role-' + role.replace(/[^a-z]/gi, '');
    var label = document.createElement('div');
    label.className = 'msg-role';
    label.textContent = roleLabel(role);
    wrap.appendChild(label);
    var content = msg && typeof msg.content === 'string' ? msg.content : '';
    var calls = msg && Array.isArray(msg.tool_calls) ? msg.tool_calls : [];
    if (role === 'tool') {
      wrap.appendChild(renderToolResult(msg, content));
      return wrap;
    }
    if (content !== '') {
      var body = document.createElement('div');
      body.className = 'msg-content';
      body.textContent = content;
      wrap.appendChild(body);
    }
    for (var i = 0; i < calls.length; i++) {
      wrap.appendChild(renderToolCall(calls[i]));
    }
    if (content === '' && calls.length === 0) {
      var empty = document.createElement('div');
      empty.className = 'msg-content empty';
      empty.textContent = '（空消息）';
      wrap.appendChild(empty);
    }
    return wrap;
  }

  function renderMessages() {
    if (!els.messages) { return; }
    if (!state.currentId) {
      showPlaceholder('还没有会话。点击「新建会话」，或直接在下方输入消息开始。');
      return;
    }
    if (state.messages.length === 0) {
      showPlaceholder('这个会话还没有消息，在下方输入开始对话。');
      return;
    }
    els.messages.textContent = '';
    var frag = document.createDocumentFragment();
    state.messages.forEach(function (m) { frag.appendChild(renderMessage(m)); });
    els.messages.appendChild(frag);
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
      state.messages = data && Array.isArray(data.messages) ? data.messages : [];
      if (data && data.session) { updateSession(data.session); }
      renderMessages();
    }).catch(function (err) {
      if (seq !== state.selectSeq) { return; }
      state.messages = [];
      renderMessages();
      showAlert(els.chatError, '加载消息失败：' + formatError(err));
    });
  }

  function loadSessions() {
    return api('GET', '/api/ui/sessions').then(function (data) {
      state.sessions = data && Array.isArray(data.sessions) ? data.sessions : [];
      if (state.currentId && !state.sessions.some(function (s) { return s.id === state.currentId; })) {
        state.currentId = null;
        state.messages = [];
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
      state.messages = [];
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
        state.messages = [];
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
      if (Array.isArray(data.messages)) { state.messages = data.messages; }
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
