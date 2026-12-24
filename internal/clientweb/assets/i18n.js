(function (root) {
  'use strict';

  var FALLBACK = 'en';
  var STORAGE_KEY = 'mote.locale';

  var LANGUAGES = [
  {
    "code": "zh-CN",
    "name": "简体中文"
  },
  {
    "code": "zh-TW",
    "name": "繁體中文"
  },
  {
    "code": "en",
    "name": "English"
  },
  {
    "code": "ja",
    "name": "日本語"
  },
  {
    "code": "ko",
    "name": "한국어"
  },
  {
    "code": "es",
    "name": "Español"
  },
  {
    "code": "fr",
    "name": "Français"
  },
  {
    "code": "de",
    "name": "Deutsch"
  },
  {
    "code": "it",
    "name": "Italiano"
  },
  {
    "code": "pt-BR",
    "name": "Português (Brasil)"
  },
  {
    "code": "ru",
    "name": "Русский"
  },
  {
    "code": "vi",
    "name": "Tiếng Việt"
  }
];

  var MESSAGES = {
  "zh-CN": {
    "app.tagline": "WebUI 客户端",
    "lang.label": "语言",
    "host.connected": "Host 已连接",
    "host.version": "Host 版本",
    "host.protocol": "协议版本",
    "host.schema": "Schema 版本",
    "host.pid": "Host PID",
    "host.started": "启动时间",
    "host.web_version": "WebUI 版本",
    "config.open": "配置",
    "sessions.sidebar": "会话侧栏",
    "sessions.title": "会话",
    "sessions.new": "新建会话",
    "sessions.list": "会话列表",
    "sessions.empty": "还没有会话。点击「新建会话」，或直接在下方输入消息开始。",
    "config.loading": "正在读取配置…",
    "messages.region": "消息区",
    "messages.loading": "正在加载会话…",
    "composer.placeholder": "输入消息… Enter 发送，Shift+Enter 换行",
    "composer.label": "消息输入框",
    "send": "发送",
    "send.sending": "发送中…",
    "sending.indicator": "正在等待 Host 回复…",
    "config.title": "LLM 配置",
    "config.close.label": "关闭配置",
    "config.close": "关闭",
    "config.base_url": "Base URL",
    "config.model": "模型",
    "config.api_key": "API Key",
    "config.hint": "API Key 输入框始终为空；留空表示保持已保存的 Key 不变。",
    "config.cancel": "取消",
    "config.save": "保存配置",
    "error.http": "请求失败（HTTP {status}）",
    "error.unknown": "未知错误",
    "error.code_message": "{code}：{message}",
    "host.connect_failed": "无法连接 Host：{message}",
    "config.not_read": "配置未读取",
    "config.model_line": "模型：{model}",
    "config.not_configured": "未配置",
    "config.key_set": "API Key 已设置",
    "config.key_unset": "API Key 未设置",
    "config.load_failed": "配置读取失败：{message}",
    "config.key_placeholder_set": "已设置 · 留空保持原值",
    "config.key_placeholder_unset": "未设置 · 输入 API Key",
    "config.key_hint_set": "API Key 已设置：留空表示保持原值。",
    "config.key_hint_unset": "API Key 未设置。",
    "config.saved": "配置已保存。",
    "config.save_failed": "保存失败：{message}",
    "session.untitled": "未命名会话",
    "session.new_failed": "新建会话失败：{message}",
    "sessions.load_failed": "会话列表加载失败：{message}",
    "messages.load_failed": "加载消息失败：{message}",
    "messages.send_failed": "发送失败：{message}",
    "messages.empty_session": "这个会话还没有消息，在下方输入开始对话。",
    "messages.loading_session": "正在加载消息…",
    "role.user": "你",
    "role.assistant": "助手",
    "role.tool": "工具",
    "role.system": "系统",
    "role.message": "消息",
    "msg.empty": "（空消息）",
    "reasoning.summary": "思维链 · {count} 字",
    "truncate.notice": "\n…（内容过长，已截断）",
    "log.unknown_type": "日志条目 · {type}",
    "log.seq": "seq {seq}",
    "log.result_seq": "结果 seq {seq}",
    "log.empty_value": "（空）",
    "tool.name.list_dir": "列出目录",
    "tool.name.read_file": "读取文件",
    "tool.name.write_file": "写入文件",
    "tool.name.edit_file": "编辑文件",
    "tool.unnamed": "未命名工具",
    "tool.no_args": "（无参数）",
    "tool.empty_result": "（空结果）",
    "tool.summary": "工具调用 · {tool} · {description}",
    "tool.summary_legacy": "工具调用 · {tool} · {args}",
    "tool.state.error": "错误",
    "tool.state.unfinished": "未完成",
    "tool.state.no_call": "无对应调用",
    "tool.result_summary": "工具结果 · {tool} · {preview}",
    "tool.description": "操作描述",
    "tool.no_description": "（无操作描述）",
    "tool.args": "调用参数",
    "tool.call": "调用",
    "tool.result": "结果",
    "tool.result_truncated": "结果（已截断，共 {count} 字）",
    "tool.no_call_text": "（无对应调用）",
    "tool.no_result_text": "（未收到结果）",
    "tool.no_output_text": "（无输出）"
  },
  "zh-TW": {
    "app.tagline": "WebUI 用戶端",
    "lang.label": "語言",
    "host.connected": "Host 已連線",
    "host.version": "Host 版本",
    "host.protocol": "協定版本",
    "host.schema": "Schema 版本",
    "host.pid": "Host PID",
    "host.started": "啟動時間",
    "host.web_version": "WebUI 版本",
    "config.open": "設定",
    "sessions.sidebar": "工作階段側欄",
    "sessions.title": "工作階段",
    "sessions.new": "新增工作階段",
    "sessions.list": "工作階段清單",
    "sessions.empty": "還沒有工作階段。點選「新增工作階段」，或直接在下方輸入訊息開始。",
    "config.loading": "正在讀取設定…",
    "messages.region": "訊息區",
    "messages.loading": "正在載入工作階段…",
    "composer.placeholder": "輸入訊息… Enter 傳送，Shift+Enter 換行",
    "composer.label": "訊息輸入框",
    "send": "傳送",
    "send.sending": "傳送中…",
    "sending.indicator": "正在等待 Host 回覆…",
    "config.title": "LLM 設定",
    "config.close.label": "關閉設定",
    "config.close": "關閉",
    "config.base_url": "Base URL",
    "config.model": "模型",
    "config.api_key": "API Key",
    "config.hint": "API Key 輸入框始終為空；留空表示保留已儲存的 Key 不變。",
    "config.cancel": "取消",
    "config.save": "儲存設定",
    "error.http": "請求失敗（HTTP {status}）",
    "error.unknown": "未知錯誤",
    "error.code_message": "{code}：{message}",
    "host.connect_failed": "無法連線至 Host：{message}",
    "config.not_read": "尚未讀取設定",
    "config.model_line": "模型：{model}",
    "config.not_configured": "未設定",
    "config.key_set": "API Key 已設定",
    "config.key_unset": "API Key 未設定",
    "config.load_failed": "讀取設定失敗：{message}",
    "config.key_placeholder_set": "已設定 · 留空保留原值",
    "config.key_placeholder_unset": "未設定 · 輸入 API Key",
    "config.key_hint_set": "API Key 已設定：留空表示保留原值。",
    "config.key_hint_unset": "API Key 未設定。",
    "config.saved": "設定已儲存。",
    "config.save_failed": "儲存失敗：{message}",
    "session.untitled": "未命名工作階段",
    "session.new_failed": "新增工作階段失敗：{message}",
    "sessions.load_failed": "載入工作階段清單失敗：{message}",
    "messages.load_failed": "載入訊息失敗：{message}",
    "messages.send_failed": "傳送失敗：{message}",
    "messages.empty_session": "這個工作階段還沒有訊息，在下方輸入開始對話。",
    "messages.loading_session": "正在載入訊息…",
    "role.user": "你",
    "role.assistant": "助手",
    "role.tool": "工具",
    "role.system": "系統",
    "role.message": "訊息",
    "msg.empty": "（空訊息）",
    "reasoning.summary": "思維鏈 · {count} 字",
    "truncate.notice": "\n…（內容過長，已截斷）",
    "log.unknown_type": "日誌項目 · {type}",
    "log.seq": "seq {seq}",
    "log.result_seq": "結果 seq {seq}",
    "log.empty_value": "（空）",
    "tool.name.list_dir": "列出目錄",
    "tool.name.read_file": "讀取檔案",
    "tool.name.write_file": "寫入檔案",
    "tool.name.edit_file": "編輯檔案",
    "tool.unnamed": "未命名工具",
    "tool.no_args": "（無參數）",
    "tool.empty_result": "（空結果）",
    "tool.summary": "工具呼叫 · {tool} · {description}",
    "tool.summary_legacy": "工具呼叫 · {tool} · {args}",
    "tool.state.error": "錯誤",
    "tool.state.unfinished": "未完成",
    "tool.state.no_call": "沒有對應的呼叫",
    "tool.result_summary": "工具結果 · {tool} · {preview}",
    "tool.description": "操作描述",
    "tool.no_description": "（無操作描述）",
    "tool.args": "呼叫參數",
    "tool.call": "呼叫",
    "tool.result": "結果",
    "tool.result_truncated": "結果（已截斷，共 {count} 字）",
    "tool.no_call_text": "（沒有對應的呼叫）",
    "tool.no_result_text": "（未收到結果）",
    "tool.no_output_text": "（無輸出）"
  },
  "en": {
    "app.tagline": "WebUI client",
    "lang.label": "Language",
    "host.connected": "Host connected",
    "host.version": "Host version",
    "host.protocol": "Protocol version",
    "host.schema": "Schema version",
    "host.pid": "Host PID",
    "host.started": "Started at",
    "host.web_version": "WebUI version",
    "config.open": "Settings",
    "sessions.sidebar": "Session sidebar",
    "sessions.title": "Sessions",
    "sessions.new": "New session",
    "sessions.list": "Session list",
    "sessions.empty": "No sessions yet. Choose “New session”, or type a message below to start.",
    "config.loading": "Loading settings…",
    "messages.region": "Messages",
    "messages.loading": "Loading session…",
    "composer.placeholder": "Type a message… Enter to send, Shift+Enter for a new line",
    "composer.label": "Message input",
    "send": "Send",
    "send.sending": "Sending…",
    "sending.indicator": "Waiting for Host reply…",
    "config.title": "LLM settings",
    "config.close.label": "Close settings",
    "config.close": "Close",
    "config.base_url": "Base URL",
    "config.model": "Model",
    "config.api_key": "API Key",
    "config.hint": "The API Key field is always empty; leave it blank to keep the saved key.",
    "config.cancel": "Cancel",
    "config.save": "Save settings",
    "error.http": "Request failed (HTTP {status})",
    "error.unknown": "Unknown error",
    "error.code_message": "{code}: {message}",
    "host.connect_failed": "Cannot reach Host: {message}",
    "config.not_read": "Settings not loaded",
    "config.model_line": "Model: {model}",
    "config.not_configured": "Not configured",
    "config.key_set": "API Key set",
    "config.key_unset": "API Key not set",
    "config.load_failed": "Could not load settings: {message}",
    "config.key_placeholder_set": "Saved · leave blank to keep",
    "config.key_placeholder_unset": "Not set · enter API Key",
    "config.key_hint_set": "API Key is set: leave blank to keep the saved key.",
    "config.key_hint_unset": "API Key is not set.",
    "config.saved": "Settings saved.",
    "config.save_failed": "Could not save: {message}",
    "session.untitled": "Untitled session",
    "session.new_failed": "Could not create session: {message}",
    "sessions.load_failed": "Could not load sessions: {message}",
    "messages.load_failed": "Could not load messages: {message}",
    "messages.send_failed": "Could not send: {message}",
    "messages.empty_session": "This session has no messages yet. Type below to start.",
    "messages.loading_session": "Loading messages…",
    "role.user": "You",
    "role.assistant": "Assistant",
    "role.tool": "Tool",
    "role.system": "System",
    "role.message": "Message",
    "msg.empty": "(empty message)",
    "reasoning.summary": "Reasoning · {count} chars",
    "truncate.notice": "\n… (content too long, truncated)",
    "log.unknown_type": "Log entry · {type}",
    "log.seq": "seq {seq}",
    "log.result_seq": "result seq {seq}",
    "log.empty_value": "(empty)",
    "tool.name.list_dir": "List directory",
    "tool.name.read_file": "Read file",
    "tool.name.write_file": "Write file",
    "tool.name.edit_file": "Edit file",
    "tool.unnamed": "Unnamed tool",
    "tool.no_args": "(no arguments)",
    "tool.empty_result": "(empty result)",
    "tool.summary": "Tool call · {tool} · {description}",
    "tool.summary_legacy": "Tool call · {tool} · {args}",
    "tool.state.error": "Error",
    "tool.state.unfinished": "Unfinished",
    "tool.state.no_call": "No matching call",
    "tool.result_summary": "Tool result · {tool} · {preview}",
    "tool.description": "Operation",
    "tool.no_description": "(no operation description)",
    "tool.args": "Arguments",
    "tool.call": "Call",
    "tool.result": "Result",
    "tool.result_truncated": "Result (truncated, {count} chars)",
    "tool.no_call_text": "(no matching call)",
    "tool.no_result_text": "(no result received)",
    "tool.no_output_text": "(no output)"
  },
  "ja": {
    "app.tagline": "WebUI クライアント",
    "lang.label": "言語",
    "host.connected": "Host に接続済み",
    "host.version": "Host バージョン",
    "host.protocol": "プロトコルバージョン",
    "host.schema": "Schema バージョン",
    "host.pid": "Host PID",
    "host.started": "起動時刻",
    "host.web_version": "WebUI バージョン",
    "config.open": "設定",
    "sessions.sidebar": "セッションサイドバー",
    "sessions.title": "セッション",
    "sessions.new": "新しいセッション",
    "sessions.list": "セッション一覧",
    "sessions.empty": "セッションはまだありません。「新しいセッション」を選ぶか、下にメッセージを入力して開始してください。",
    "config.loading": "設定を読み込み中…",
    "messages.region": "メッセージ領域",
    "messages.loading": "セッションを読み込み中…",
    "composer.placeholder": "メッセージを入力… Enter で送信、Shift+Enter で改行",
    "composer.label": "メッセージ入力欄",
    "send": "送信",
    "send.sending": "送信中…",
    "sending.indicator": "Host の応答を待っています…",
    "config.title": "LLM 設定",
    "config.close.label": "設定を閉じる",
    "config.close": "閉じる",
    "config.base_url": "Base URL",
    "config.model": "モデル",
    "config.api_key": "API Key",
    "config.hint": "API Key 欄は常に空です。空のままにすると保存済みのキーを維持します。",
    "config.cancel": "キャンセル",
    "config.save": "設定を保存",
    "error.http": "リクエストに失敗しました（HTTP {status}）",
    "error.unknown": "不明なエラー",
    "error.code_message": "{code}：{message}",
    "host.connect_failed": "Host に接続できません：{message}",
    "config.not_read": "設定は未読み込みです",
    "config.model_line": "モデル：{model}",
    "config.not_configured": "未設定",
    "config.key_set": "API Key 設定済み",
    "config.key_unset": "API Key 未設定",
    "config.load_failed": "設定の読み込みに失敗しました：{message}",
    "config.key_placeholder_set": "設定済み · 空欄なら現行のまま",
    "config.key_placeholder_unset": "未設定 · API Key を入力",
    "config.key_hint_set": "API Key は設定済みです。空欄のままにすると既存のキーを維持します。",
    "config.key_hint_unset": "API Key は設定されていません。",
    "config.saved": "設定を保存しました。",
    "config.save_failed": "保存に失敗しました：{message}",
    "session.untitled": "名称未設定のセッション",
    "session.new_failed": "セッションの作成に失敗しました：{message}",
    "sessions.load_failed": "セッション一覧の読み込みに失敗しました：{message}",
    "messages.load_failed": "メッセージの読み込みに失敗しました：{message}",
    "messages.send_failed": "送信に失敗しました：{message}",
    "messages.empty_session": "このセッションにはまだメッセージがありません。下に入力して開始してください。",
    "messages.loading_session": "メッセージを読み込み中…",
    "role.user": "あなた",
    "role.assistant": "アシスタント",
    "role.tool": "ツール",
    "role.system": "システム",
    "role.message": "メッセージ",
    "msg.empty": "（空のメッセージ）",
    "reasoning.summary": "思考の連鎖 · {count} 文字",
    "truncate.notice": "\n…（内容が長すぎるため、省略しました）",
    "log.unknown_type": "ログ項目 · {type}",
    "log.seq": "seq {seq}",
    "log.result_seq": "結果 seq {seq}",
    "log.empty_value": "（空）",
    "tool.name.list_dir": "ディレクトリ一覧",
    "tool.name.read_file": "ファイルを読む",
    "tool.name.write_file": "ファイルに書き込む",
    "tool.name.edit_file": "ファイルを編集",
    "tool.unnamed": "名称未設定のツール",
    "tool.no_args": "（引数なし）",
    "tool.empty_result": "（空の結果）",
    "tool.summary": "ツール呼び出し · {tool} · {description}",
    "tool.summary_legacy": "ツール呼び出し · {tool} · {args}",
    "tool.state.error": "エラー",
    "tool.state.unfinished": "未完了",
    "tool.state.no_call": "対応する呼び出しなし",
    "tool.result_summary": "ツール結果 · {tool} · {preview}",
    "tool.description": "操作の説明",
    "tool.no_description": "（操作の説明なし）",
    "tool.args": "呼び出し引数",
    "tool.call": "呼び出し",
    "tool.result": "結果",
    "tool.result_truncated": "結果（省略表示、全 {count} 文字）",
    "tool.no_call_text": "（対応する呼び出しなし）",
    "tool.no_result_text": "（結果を受け取っていません）",
    "tool.no_output_text": "（出力なし）"
  },
  "ko": {
    "app.tagline": "WebUI 클라이언트",
    "lang.label": "언어",
    "host.connected": "Host 연결됨",
    "host.version": "Host 버전",
    "host.protocol": "프로토콜 버전",
    "host.schema": "Schema 버전",
    "host.pid": "Host PID",
    "host.started": "시작 시간",
    "host.web_version": "WebUI 버전",
    "config.open": "설정",
    "sessions.sidebar": "세션 사이드바",
    "sessions.title": "세션",
    "sessions.new": "새 세션",
    "sessions.list": "세션 목록",
    "sessions.empty": "아직 세션이 없습니다. '새 세션'을 선택하거나 아래에 메시지를 입력해 시작하세요.",
    "config.loading": "설정을 불러오는 중…",
    "messages.region": "메시지 영역",
    "messages.loading": "세션을 불러오는 중…",
    "composer.placeholder": "메시지 입력… Enter로 전송, Shift+Enter로 줄바꿈",
    "composer.label": "메시지 입력창",
    "send": "보내기",
    "send.sending": "보내는 중…",
    "sending.indicator": "Host 응답을 기다리는 중…",
    "config.title": "LLM 설정",
    "config.close.label": "설정 닫기",
    "config.close": "닫기",
    "config.base_url": "Base URL",
    "config.model": "모델",
    "config.api_key": "API Key",
    "config.hint": "API Key 입력란은 항상 비어 있습니다. 비워 두면 저장된 키를 유지합니다.",
    "config.cancel": "취소",
    "config.save": "설정 저장",
    "error.http": "요청 실패 (HTTP {status})",
    "error.unknown": "알 수 없는 오류",
    "error.code_message": "{code}: {message}",
    "host.connect_failed": "Host에 연결할 수 없습니다: {message}",
    "config.not_read": "설정을 불러오지 않았습니다",
    "config.model_line": "모델: {model}",
    "config.not_configured": "미설정",
    "config.key_set": "API Key 설정됨",
    "config.key_unset": "API Key 미설정",
    "config.load_failed": "설정을 불러오지 못했습니다: {message}",
    "config.key_placeholder_set": "설정됨 · 비워 두면 기존 값 유지",
    "config.key_placeholder_unset": "미설정 · API Key 입력",
    "config.key_hint_set": "API Key가 설정되어 있습니다. 비워 두면 기존 키를 유지합니다.",
    "config.key_hint_unset": "API Key가 설정되지 않았습니다.",
    "config.saved": "설정을 저장했습니다.",
    "config.save_failed": "저장하지 못했습니다: {message}",
    "session.untitled": "제목 없는 세션",
    "session.new_failed": "세션을 만들지 못했습니다: {message}",
    "sessions.load_failed": "세션 목록을 불러오지 못했습니다: {message}",
    "messages.load_failed": "메시지를 불러오지 못했습니다: {message}",
    "messages.send_failed": "전송하지 못했습니다: {message}",
    "messages.empty_session": "이 세션에는 아직 메시지가 없습니다. 아래에 입력해 대화를 시작하세요.",
    "messages.loading_session": "메시지를 불러오는 중…",
    "role.user": "나",
    "role.assistant": "어시스턴트",
    "role.tool": "도구",
    "role.system": "시스템",
    "role.message": "메시지",
    "msg.empty": "(빈 메시지)",
    "reasoning.summary": "추론 · {count}자",
    "truncate.notice": "\n… (내용이 너무 길어 잘렸습니다)",
    "log.unknown_type": "로그 항목 · {type}",
    "log.seq": "seq {seq}",
    "log.result_seq": "결과 seq {seq}",
    "log.empty_value": "(비어 있음)",
    "tool.name.list_dir": "디렉터리 목록",
    "tool.name.read_file": "파일 읽기",
    "tool.name.write_file": "파일 쓰기",
    "tool.name.edit_file": "파일 편집",
    "tool.unnamed": "이름 없는 도구",
    "tool.no_args": "(인자 없음)",
    "tool.empty_result": "(빈 결과)",
    "tool.summary": "도구 호출 · {tool} · {description}",
    "tool.summary_legacy": "도구 호출 · {tool} · {args}",
    "tool.state.error": "오류",
    "tool.state.unfinished": "미완료",
    "tool.state.no_call": "대응하는 호출 없음",
    "tool.result_summary": "도구 결과 · {tool} · {preview}",
    "tool.description": "작업 설명",
    "tool.no_description": "(작업 설명 없음)",
    "tool.args": "호출 인자",
    "tool.call": "호출",
    "tool.result": "결과",
    "tool.result_truncated": "결과 (잘림, 총 {count}자)",
    "tool.no_call_text": "(대응하는 호출 없음)",
    "tool.no_result_text": "(결과를 받지 못했습니다)",
    "tool.no_output_text": "(출력 없음)"
  },
  "es": {
    "app.tagline": "Cliente WebUI",
    "lang.label": "Idioma",
    "host.connected": "Host conectado",
    "host.version": "Versión del Host",
    "host.protocol": "Versión del protocolo",
    "host.schema": "Versión de Schema",
    "host.pid": "PID del Host",
    "host.started": "Inicio",
    "host.web_version": "Versión de WebUI",
    "config.open": "Configuración",
    "sessions.sidebar": "Barra lateral de sesiones",
    "sessions.title": "Sesiones",
    "sessions.new": "Nueva sesión",
    "sessions.list": "Lista de sesiones",
    "sessions.empty": "Aún no hay sesiones. Elige «Nueva sesión» o escribe un mensaje abajo para empezar.",
    "config.loading": "Cargando configuración…",
    "messages.region": "Mensajes",
    "messages.loading": "Cargando sesión…",
    "composer.placeholder": "Escribe un mensaje… Enter para enviar, Shift+Enter para nueva línea",
    "composer.label": "Campo de mensaje",
    "send": "Enviar",
    "send.sending": "Enviando…",
    "sending.indicator": "Esperando respuesta del Host…",
    "config.title": "Configuración de LLM",
    "config.close.label": "Cerrar configuración",
    "config.close": "Cerrar",
    "config.base_url": "Base URL",
    "config.model": "Modelo",
    "config.api_key": "API Key",
    "config.hint": "El campo API Key siempre está vacío; déjalo en blanco para conservar la clave guardada.",
    "config.cancel": "Cancelar",
    "config.save": "Guardar configuración",
    "error.http": "Solicitud fallida (HTTP {status})",
    "error.unknown": "Error desconocido",
    "error.code_message": "{code}: {message}",
    "host.connect_failed": "No se puede conectar con el Host: {message}",
    "config.not_read": "Configuración no cargada",
    "config.model_line": "Modelo: {model}",
    "config.not_configured": "Sin configurar",
    "config.key_set": "API Key configurada",
    "config.key_unset": "API Key no configurada",
    "config.load_failed": "No se pudo cargar la configuración: {message}",
    "config.key_placeholder_set": "Guardada · deja en blanco para conservar",
    "config.key_placeholder_unset": "Sin configurar · escribe la API Key",
    "config.key_hint_set": "La API Key está configurada: déjalo en blanco para conservarla.",
    "config.key_hint_unset": "No hay API Key configurada.",
    "config.saved": "Configuración guardada.",
    "config.save_failed": "No se pudo guardar: {message}",
    "session.untitled": "Sesión sin título",
    "session.new_failed": "No se pudo crear la sesión: {message}",
    "sessions.load_failed": "No se pudieron cargar las sesiones: {message}",
    "messages.load_failed": "No se pudieron cargar los mensajes: {message}",
    "messages.send_failed": "No se pudo enviar: {message}",
    "messages.empty_session": "Esta sesión aún no tiene mensajes. Escribe abajo para empezar.",
    "messages.loading_session": "Cargando mensajes…",
    "role.user": "Tú",
    "role.assistant": "Asistente",
    "role.tool": "Herramienta",
    "role.system": "Sistema",
    "role.message": "Mensaje",
    "msg.empty": "(mensaje vacío)",
    "reasoning.summary": "Razonamiento · {count} caracteres",
    "truncate.notice": "\n… (contenido demasiado largo, truncado)",
    "log.unknown_type": "Entrada de registro · {type}",
    "log.seq": "seq {seq}",
    "log.result_seq": "seq del resultado {seq}",
    "log.empty_value": "(vacío)",
    "tool.name.list_dir": "Listar directorio",
    "tool.name.read_file": "Leer archivo",
    "tool.name.write_file": "Escribir archivo",
    "tool.name.edit_file": "Editar archivo",
    "tool.unnamed": "Herramienta sin nombre",
    "tool.no_args": "(sin argumentos)",
    "tool.empty_result": "(resultado vacío)",
    "tool.summary": "Llamada a herramienta · {tool} · {description}",
    "tool.summary_legacy": "Llamada a herramienta · {tool} · {args}",
    "tool.state.error": "Error",
    "tool.state.unfinished": "Sin terminar",
    "tool.state.no_call": "Sin llamada correspondiente",
    "tool.result_summary": "Resultado de herramienta · {tool} · {preview}",
    "tool.description": "Operación",
    "tool.no_description": "(sin descripción de la operación)",
    "tool.args": "Argumentos",
    "tool.call": "Llamada",
    "tool.result": "Resultado",
    "tool.result_truncated": "Resultado (truncado, {count} caracteres)",
    "tool.no_call_text": "(sin llamada correspondiente)",
    "tool.no_result_text": "(no se recibió resultado)",
    "tool.no_output_text": "(sin salida)"
  },
  "fr": {
    "app.tagline": "Client WebUI",
    "lang.label": "Langue",
    "host.connected": "Host connecté",
    "host.version": "Version du Host",
    "host.protocol": "Version du protocole",
    "host.schema": "Version du schéma",
    "host.pid": "PID du Host",
    "host.started": "Démarrage",
    "host.web_version": "Version de WebUI",
    "config.open": "Paramètres",
    "sessions.sidebar": "Barre latérale des sessions",
    "sessions.title": "Sessions",
    "sessions.new": "Nouvelle session",
    "sessions.list": "Liste des sessions",
    "sessions.empty": "Aucune session pour l’instant. Choisissez « Nouvelle session » ou saisissez un message ci-dessous pour commencer.",
    "config.loading": "Chargement des paramètres…",
    "messages.region": "Messages",
    "messages.loading": "Chargement de la session…",
    "composer.placeholder": "Saisissez un message… Entrée pour envoyer, Maj+Entrée pour un saut de ligne",
    "composer.label": "Zone de saisie du message",
    "send": "Envoyer",
    "send.sending": "Envoi…",
    "sending.indicator": "En attente de la réponse du Host…",
    "config.title": "Paramètres LLM",
    "config.close.label": "Fermer les paramètres",
    "config.close": "Fermer",
    "config.base_url": "Base URL",
    "config.model": "Modèle",
    "config.api_key": "API Key",
    "config.hint": "Le champ API Key est toujours vide ; laissez-le vide pour conserver la clé enregistrée.",
    "config.cancel": "Annuler",
    "config.save": "Enregistrer les paramètres",
    "error.http": "Requête échouée (HTTP {status})",
    "error.unknown": "Erreur inconnue",
    "error.code_message": "{code} : {message}",
    "host.connect_failed": "Impossible de joindre le Host : {message}",
    "config.not_read": "Paramètres non chargés",
    "config.model_line": "Modèle : {model}",
    "config.not_configured": "Non configuré",
    "config.key_set": "API Key enregistrée",
    "config.key_unset": "API Key non enregistrée",
    "config.load_failed": "Échec du chargement des paramètres : {message}",
    "config.key_placeholder_set": "Enregistrée · laisser vide pour conserver",
    "config.key_placeholder_unset": "Non définie · saisir l’API Key",
    "config.key_hint_set": "L’API Key est enregistrée : laissez le champ vide pour la conserver.",
    "config.key_hint_unset": "Aucune API Key n’est enregistrée.",
    "config.saved": "Paramètres enregistrés.",
    "config.save_failed": "Échec de l’enregistrement : {message}",
    "session.untitled": "Session sans titre",
    "session.new_failed": "Impossible de créer la session : {message}",
    "sessions.load_failed": "Impossible de charger les sessions : {message}",
    "messages.load_failed": "Impossible de charger les messages : {message}",
    "messages.send_failed": "Impossible d’envoyer : {message}",
    "messages.empty_session": "Cette session n’a encore aucun message. Saisissez un texte ci-dessous pour commencer.",
    "messages.loading_session": "Chargement des messages…",
    "role.user": "Vous",
    "role.assistant": "Assistant",
    "role.tool": "Outil",
    "role.system": "Système",
    "role.message": "Message",
    "msg.empty": "(message vide)",
    "reasoning.summary": "Raisonnement · {count} caractères",
    "truncate.notice": "\n… (contenu trop long, tronqué)",
    "log.unknown_type": "Entrée de journal · {type}",
    "log.seq": "seq {seq}",
    "log.result_seq": "seq du résultat {seq}",
    "log.empty_value": "(vide)",
    "tool.name.list_dir": "Lister le répertoire",
    "tool.name.read_file": "Lire le fichier",
    "tool.name.write_file": "Écrire le fichier",
    "tool.name.edit_file": "Modifier le fichier",
    "tool.unnamed": "Outil sans nom",
    "tool.no_args": "(aucun argument)",
    "tool.empty_result": "(résultat vide)",
    "tool.summary": "Appel d’outil · {tool} · {description}",
    "tool.summary_legacy": "Appel d’outil · {tool} · {args}",
    "tool.state.error": "Erreur",
    "tool.state.unfinished": "Inachevé",
    "tool.state.no_call": "Aucun appel correspondant",
    "tool.result_summary": "Résultat d’outil · {tool} · {preview}",
    "tool.description": "Opération",
    "tool.no_description": "(aucune description d’opération)",
    "tool.args": "Arguments",
    "tool.call": "Appel",
    "tool.result": "Résultat",
    "tool.result_truncated": "Résultat (tronqué, {count} caractères)",
    "tool.no_call_text": "(aucun appel correspondant)",
    "tool.no_result_text": "(aucun résultat reçu)",
    "tool.no_output_text": "(aucune sortie)"
  },
  "de": {
    "app.tagline": "WebUI-Client",
    "lang.label": "Sprache",
    "host.connected": "Host verbunden",
    "host.version": "Host-Version",
    "host.protocol": "Protokollversion",
    "host.schema": "Schema-Version",
    "host.pid": "Host-PID",
    "host.started": "Gestartet am",
    "host.web_version": "WebUI-Version",
    "config.open": "Einstellungen",
    "sessions.sidebar": "Sitzungs-Seitenleiste",
    "sessions.title": "Sitzungen",
    "sessions.new": "Neue Sitzung",
    "sessions.list": "Sitzungsliste",
    "sessions.empty": "Noch keine Sitzungen. Wähle „Neue Sitzung“ oder gib unten eine Nachricht ein, um zu beginnen.",
    "config.loading": "Einstellungen werden geladen…",
    "messages.region": "Nachrichten",
    "messages.loading": "Sitzung wird geladen…",
    "composer.placeholder": "Nachricht eingeben… Enter zum Senden, Umschalt+Enter für eine neue Zeile",
    "composer.label": "Nachrichteneingabe",
    "send": "Senden",
    "send.sending": "Wird gesendet…",
    "sending.indicator": "Warte auf Antwort des Hosts…",
    "config.title": "LLM-Einstellungen",
    "config.close.label": "Einstellungen schließen",
    "config.close": "Schließen",
    "config.base_url": "Base URL",
    "config.model": "Modell",
    "config.api_key": "API Key",
    "config.hint": "Das API-Key-Feld ist immer leer; leer lassen, um den gespeicherten Schlüssel zu behalten.",
    "config.cancel": "Abbrechen",
    "config.save": "Einstellungen speichern",
    "error.http": "Anfrage fehlgeschlagen (HTTP {status})",
    "error.unknown": "Unbekannter Fehler",
    "error.code_message": "{code}: {message}",
    "host.connect_failed": "Host nicht erreichbar: {message}",
    "config.not_read": "Einstellungen nicht geladen",
    "config.model_line": "Modell: {model}",
    "config.not_configured": "Nicht konfiguriert",
    "config.key_set": "API Key gesetzt",
    "config.key_unset": "API Key nicht gesetzt",
    "config.load_failed": "Einstellungen konnten nicht geladen werden: {message}",
    "config.key_placeholder_set": "Gespeichert · leer lassen zum Behalten",
    "config.key_placeholder_unset": "Nicht gesetzt · API Key eingeben",
    "config.key_hint_set": "API Key ist gespeichert: leer lassen, um den Schlüssel zu behalten.",
    "config.key_hint_unset": "Es ist kein API Key gespeichert.",
    "config.saved": "Einstellungen gespeichert.",
    "config.save_failed": "Speichern fehlgeschlagen: {message}",
    "session.untitled": "Unbenannte Sitzung",
    "session.new_failed": "Sitzung konnte nicht erstellt werden: {message}",
    "sessions.load_failed": "Sitzungen konnten nicht geladen werden: {message}",
    "messages.load_failed": "Nachrichten konnten nicht geladen werden: {message}",
    "messages.send_failed": "Senden fehlgeschlagen: {message}",
    "messages.empty_session": "Diese Sitzung enthält noch keine Nachrichten. Gib unten etwas ein, um zu beginnen.",
    "messages.loading_session": "Nachrichten werden geladen…",
    "role.user": "Du",
    "role.assistant": "Assistent",
    "role.tool": "Werkzeug",
    "role.system": "System",
    "role.message": "Nachricht",
    "msg.empty": "(leere Nachricht)",
    "reasoning.summary": "Gedankengang · {count} Zeichen",
    "truncate.notice": "\n… (Inhalt zu lang, gekürzt)",
    "log.unknown_type": "Protokolleintrag · {type}",
    "log.seq": "seq {seq}",
    "log.result_seq": "Ergebnis-seq {seq}",
    "log.empty_value": "(leer)",
    "tool.name.list_dir": "Verzeichnis auflisten",
    "tool.name.read_file": "Datei lesen",
    "tool.name.write_file": "Datei schreiben",
    "tool.name.edit_file": "Datei bearbeiten",
    "tool.unnamed": "Unbenanntes Werkzeug",
    "tool.no_args": "(keine Argumente)",
    "tool.empty_result": "(leeres Ergebnis)",
    "tool.summary": "Werkzeugaufruf · {tool} · {description}",
    "tool.summary_legacy": "Werkzeugaufruf · {tool} · {args}",
    "tool.state.error": "Fehler",
    "tool.state.unfinished": "Unvollständig",
    "tool.state.no_call": "Kein passender Aufruf",
    "tool.result_summary": "Werkzeugergebnis · {tool} · {preview}",
    "tool.description": "Operation",
    "tool.no_description": "(keine Operationsbeschreibung)",
    "tool.args": "Argumente",
    "tool.call": "Aufruf",
    "tool.result": "Ergebnis",
    "tool.result_truncated": "Ergebnis (gekürzt, {count} Zeichen)",
    "tool.no_call_text": "(kein passender Aufruf)",
    "tool.no_result_text": "(kein Ergebnis erhalten)",
    "tool.no_output_text": "(keine Ausgabe)"
  },
  "it": {
    "app.tagline": "Client WebUI",
    "lang.label": "Lingua",
    "host.connected": "Host connesso",
    "host.version": "Versione Host",
    "host.protocol": "Versione protocollo",
    "host.schema": "Versione schema",
    "host.pid": "PID Host",
    "host.started": "Avvio",
    "host.web_version": "Versione WebUI",
    "config.open": "Impostazioni",
    "sessions.sidebar": "Barra laterale sessioni",
    "sessions.title": "Sessioni",
    "sessions.new": "Nuova sessione",
    "sessions.list": "Elenco sessioni",
    "sessions.empty": "Ancora nessuna sessione. Scegli «Nuova sessione» o scrivi un messaggio qui sotto per iniziare.",
    "config.loading": "Caricamento impostazioni…",
    "messages.region": "Messaggi",
    "messages.loading": "Caricamento sessione…",
    "composer.placeholder": "Scrivi un messaggio… Invio per inviare, Maiusc+Invio per andare a capo",
    "composer.label": "Campo messaggio",
    "send": "Invia",
    "send.sending": "Invio…",
    "sending.indicator": "In attesa della risposta dell’Host…",
    "config.title": "Impostazioni LLM",
    "config.close.label": "Chiudi impostazioni",
    "config.close": "Chiudi",
    "config.base_url": "Base URL",
    "config.model": "Modello",
    "config.api_key": "API Key",
    "config.hint": "Il campo API Key è sempre vuoto; lascialo vuoto per mantenere la chiave salvata.",
    "config.cancel": "Annulla",
    "config.save": "Salva impostazioni",
    "error.http": "Richiesta non riuscita (HTTP {status})",
    "error.unknown": "Errore sconosciuto",
    "error.code_message": "{code}: {message}",
    "host.connect_failed": "Impossibile raggiungere l’Host: {message}",
    "config.not_read": "Impostazioni non caricate",
    "config.model_line": "Modello: {model}",
    "config.not_configured": "Non configurato",
    "config.key_set": "API Key impostata",
    "config.key_unset": "API Key non impostata",
    "config.load_failed": "Impossibile caricare le impostazioni: {message}",
    "config.key_placeholder_set": "Salvata · lascia vuoto per mantenerla",
    "config.key_placeholder_unset": "Non impostata · inserisci l’API Key",
    "config.key_hint_set": "L’API Key è impostata: lascia vuoto per mantenere la chiave salvata.",
    "config.key_hint_unset": "Nessuna API Key impostata.",
    "config.saved": "Impostazioni salvate.",
    "config.save_failed": "Salvataggio non riuscito: {message}",
    "session.untitled": "Sessione senza titolo",
    "session.new_failed": "Impossibile creare la sessione: {message}",
    "sessions.load_failed": "Impossibile caricare le sessioni: {message}",
    "messages.load_failed": "Impossibile caricare i messaggi: {message}",
    "messages.send_failed": "Invio non riuscito: {message}",
    "messages.empty_session": "Questa sessione non ha ancora messaggi. Scrivi qui sotto per iniziare.",
    "messages.loading_session": "Caricamento messaggi…",
    "role.user": "Tu",
    "role.assistant": "Assistente",
    "role.tool": "Strumento",
    "role.system": "Sistema",
    "role.message": "Messaggio",
    "msg.empty": "(messaggio vuoto)",
    "reasoning.summary": "Ragionamento · {count} caratteri",
    "truncate.notice": "\n… (contenuto troppo lungo, troncato)",
    "log.unknown_type": "Voce di log · {type}",
    "log.seq": "seq {seq}",
    "log.result_seq": "seq risultato {seq}",
    "log.empty_value": "(vuoto)",
    "tool.name.list_dir": "Elenca directory",
    "tool.name.read_file": "Leggi file",
    "tool.name.write_file": "Scrivi file",
    "tool.name.edit_file": "Modifica file",
    "tool.unnamed": "Strumento senza nome",
    "tool.no_args": "(nessun argomento)",
    "tool.empty_result": "(risultato vuoto)",
    "tool.summary": "Chiamata strumento · {tool} · {description}",
    "tool.summary_legacy": "Chiamata strumento · {tool} · {args}",
    "tool.state.error": "Errore",
    "tool.state.unfinished": "Non completata",
    "tool.state.no_call": "Nessuna chiamata corrispondente",
    "tool.result_summary": "Risultato strumento · {tool} · {preview}",
    "tool.description": "Operazione",
    "tool.no_description": "(nessuna descrizione dell’operazione)",
    "tool.args": "Argomenti",
    "tool.call": "Chiamata",
    "tool.result": "Risultato",
    "tool.result_truncated": "Risultato (troncato, {count} caratteri)",
    "tool.no_call_text": "(nessuna chiamata corrispondente)",
    "tool.no_result_text": "(nessun risultato ricevuto)",
    "tool.no_output_text": "(nessun output)"
  },
  "pt-BR": {
    "app.tagline": "Cliente WebUI",
    "lang.label": "Idioma",
    "host.connected": "Host conectado",
    "host.version": "Versão do Host",
    "host.protocol": "Versão do protocolo",
    "host.schema": "Versão do Schema",
    "host.pid": "PID do Host",
    "host.started": "Início",
    "host.web_version": "Versão do WebUI",
    "config.open": "Configurações",
    "sessions.sidebar": "Barra lateral de sessões",
    "sessions.title": "Sessões",
    "sessions.new": "Nova sessão",
    "sessions.list": "Lista de sessões",
    "sessions.empty": "Ainda não há sessões. Escolha “Nova sessão” ou digite uma mensagem abaixo para começar.",
    "config.loading": "Carregando configurações…",
    "messages.region": "Mensagens",
    "messages.loading": "Carregando sessão…",
    "composer.placeholder": "Digite uma mensagem… Enter para enviar, Shift+Enter para nova linha",
    "composer.label": "Campo de mensagem",
    "send": "Enviar",
    "send.sending": "Enviando…",
    "sending.indicator": "Aguardando resposta do Host…",
    "config.title": "Configurações de LLM",
    "config.close.label": "Fechar configurações",
    "config.close": "Fechar",
    "config.base_url": "Base URL",
    "config.model": "Modelo",
    "config.api_key": "API Key",
    "config.hint": "O campo API Key está sempre vazio; deixe em branco para manter a chave salva.",
    "config.cancel": "Cancelar",
    "config.save": "Salvar configurações",
    "error.http": "Falha na solicitação (HTTP {status})",
    "error.unknown": "Erro desconhecido",
    "error.code_message": "{code}: {message}",
    "host.connect_failed": "Não foi possível conectar ao Host: {message}",
    "config.not_read": "Configurações não carregadas",
    "config.model_line": "Modelo: {model}",
    "config.not_configured": "Não configurado",
    "config.key_set": "API Key definida",
    "config.key_unset": "API Key não definida",
    "config.load_failed": "Não foi possível carregar as configurações: {message}",
    "config.key_placeholder_set": "Salva · deixe em branco para manter",
    "config.key_placeholder_unset": "Não definida · digite a API Key",
    "config.key_hint_set": "A API Key está definida: deixe em branco para manter a chave salva.",
    "config.key_hint_unset": "Nenhuma API Key definida.",
    "config.saved": "Configurações salvas.",
    "config.save_failed": "Não foi possível salvar: {message}",
    "session.untitled": "Sessão sem título",
    "session.new_failed": "Não foi possível criar a sessão: {message}",
    "sessions.load_failed": "Não foi possível carregar as sessões: {message}",
    "messages.load_failed": "Não foi possível carregar as mensagens: {message}",
    "messages.send_failed": "Não foi possível enviar: {message}",
    "messages.empty_session": "Esta sessão ainda não tem mensagens. Digite abaixo para começar.",
    "messages.loading_session": "Carregando mensagens…",
    "role.user": "Você",
    "role.assistant": "Assistente",
    "role.tool": "Ferramenta",
    "role.system": "Sistema",
    "role.message": "Mensagem",
    "msg.empty": "(mensagem vazia)",
    "reasoning.summary": "Raciocínio · {count} caracteres",
    "truncate.notice": "\n… (conteúdo muito longo, truncado)",
    "log.unknown_type": "Entrada de log · {type}",
    "log.seq": "seq {seq}",
    "log.result_seq": "seq do resultado {seq}",
    "log.empty_value": "(vazio)",
    "tool.name.list_dir": "Listar diretório",
    "tool.name.read_file": "Ler arquivo",
    "tool.name.write_file": "Escrever arquivo",
    "tool.name.edit_file": "Editar arquivo",
    "tool.unnamed": "Ferramenta sem nome",
    "tool.no_args": "(sem argumentos)",
    "tool.empty_result": "(resultado vazio)",
    "tool.summary": "Chamada de ferramenta · {tool} · {description}",
    "tool.summary_legacy": "Chamada de ferramenta · {tool} · {args}",
    "tool.state.error": "Erro",
    "tool.state.unfinished": "Inacabada",
    "tool.state.no_call": "Sem chamada correspondente",
    "tool.result_summary": "Resultado da ferramenta · {tool} · {preview}",
    "tool.description": "Operação",
    "tool.no_description": "(sem descrição da operação)",
    "tool.args": "Argumentos",
    "tool.call": "Chamada",
    "tool.result": "Resultado",
    "tool.result_truncated": "Resultado (truncado, {count} caracteres)",
    "tool.no_call_text": "(sem chamada correspondente)",
    "tool.no_result_text": "(nenhum resultado recebido)",
    "tool.no_output_text": "(sem saída)"
  },
  "ru": {
    "app.tagline": "Клиент WebUI",
    "lang.label": "Язык",
    "host.connected": "Host подключён",
    "host.version": "Версия Host",
    "host.protocol": "Версия протокола",
    "host.schema": "Версия Schema",
    "host.pid": "PID Host",
    "host.started": "Время запуска",
    "host.web_version": "Версия WebUI",
    "config.open": "Настройки",
    "sessions.sidebar": "Боковая панель сеансов",
    "sessions.title": "Сеансы",
    "sessions.new": "Новый сеанс",
    "sessions.list": "Список сеансов",
    "sessions.empty": "Сеансов пока нет. Нажмите «Новый сеанс» или введите сообщение ниже, чтобы начать.",
    "config.loading": "Загрузка настроек…",
    "messages.region": "Сообщения",
    "messages.loading": "Загрузка сеанса…",
    "composer.placeholder": "Введите сообщение… Enter — отправить, Shift+Enter — новая строка",
    "composer.label": "Поле ввода сообщения",
    "send": "Отправить",
    "send.sending": "Отправка…",
    "sending.indicator": "Ожидание ответа Host…",
    "config.title": "Настройки LLM",
    "config.close.label": "Закрыть настройки",
    "config.close": "Закрыть",
    "config.base_url": "Base URL",
    "config.model": "Модель",
    "config.api_key": "API Key",
    "config.hint": "Поле API Key всегда пустое; оставьте его пустым, чтобы сохранить текущий ключ.",
    "config.cancel": "Отмена",
    "config.save": "Сохранить настройки",
    "error.http": "Запрос не выполнен (HTTP {status})",
    "error.unknown": "Неизвестная ошибка",
    "error.code_message": "{code}: {message}",
    "host.connect_failed": "Не удалось подключиться к Host: {message}",
    "config.not_read": "Настройки не загружены",
    "config.model_line": "Модель: {model}",
    "config.not_configured": "Не настроено",
    "config.key_set": "API Key задан",
    "config.key_unset": "API Key не задан",
    "config.load_failed": "Не удалось загрузить настройки: {message}",
    "config.key_placeholder_set": "Сохранён · оставьте пустым, чтобы сохранить",
    "config.key_placeholder_unset": "Не задан · введите API Key",
    "config.key_hint_set": "API Key сохранён: оставьте поле пустым, чтобы не менять его.",
    "config.key_hint_unset": "API Key ещё не задан.",
    "config.saved": "Настройки сохранены.",
    "config.save_failed": "Не удалось сохранить: {message}",
    "session.untitled": "Сеанс без названия",
    "session.new_failed": "Не удалось создать сеанс: {message}",
    "sessions.load_failed": "Не удалось загрузить список сеансов: {message}",
    "messages.load_failed": "Не удалось загрузить сообщения: {message}",
    "messages.send_failed": "Не удалось отправить: {message}",
    "messages.empty_session": "В этом сеансе ещё нет сообщений. Введите сообщение ниже, чтобы начать.",
    "messages.loading_session": "Загрузка сообщений…",
    "role.user": "Вы",
    "role.assistant": "Ассистент",
    "role.tool": "Инструмент",
    "role.system": "Система",
    "role.message": "Сообщение",
    "msg.empty": "(пустое сообщение)",
    "reasoning.summary": "Цепочка рассуждений · {count} симв.",
    "truncate.notice": "\n… (содержимое слишком длинное, сокращено)",
    "log.unknown_type": "Запись журнала · {type}",
    "log.seq": "seq {seq}",
    "log.result_seq": "seq результата {seq}",
    "log.empty_value": "(пусто)",
    "tool.name.list_dir": "Показать содержимое каталога",
    "tool.name.read_file": "Прочитать файл",
    "tool.name.write_file": "Записать файл",
    "tool.name.edit_file": "Изменить файл",
    "tool.unnamed": "Инструмент без имени",
    "tool.no_args": "(без аргументов)",
    "tool.empty_result": "(пустой результат)",
    "tool.summary": "Вызов инструмента · {tool} · {description}",
    "tool.summary_legacy": "Вызов инструмента · {tool} · {args}",
    "tool.state.error": "Ошибка",
    "tool.state.unfinished": "Не завершено",
    "tool.state.no_call": "Нет соответствующего вызова",
    "tool.result_summary": "Результат инструмента · {tool} · {preview}",
    "tool.description": "Описание операции",
    "tool.no_description": "(нет описания операции)",
    "tool.args": "Аргументы вызова",
    "tool.call": "Вызов",
    "tool.result": "Результат",
    "tool.result_truncated": "Результат (сокращено, всего {count} симв.)",
    "tool.no_call_text": "(нет соответствующего вызова)",
    "tool.no_result_text": "(результат не получен)",
    "tool.no_output_text": "(нет вывода)"
  },
  "vi": {
    "app.tagline": "Giao diện WebUI",
    "lang.label": "Ngôn ngữ",
    "host.connected": "Đã kết nối Host",
    "host.version": "Phiên bản Host",
    "host.protocol": "Phiên bản giao thức",
    "host.schema": "Phiên bản Schema",
    "host.pid": "PID Host",
    "host.started": "Thời gian khởi động",
    "host.web_version": "Phiên bản WebUI",
    "config.open": "Cấu hình",
    "sessions.sidebar": "Thanh bên phiên",
    "sessions.title": "Phiên",
    "sessions.new": "Phiên mới",
    "sessions.list": "Danh sách phiên",
    "sessions.empty": "Chưa có phiên nào. Hãy chọn “Phiên mới” hoặc nhập tin nhắn bên dưới để bắt đầu.",
    "config.loading": "Đang tải cấu hình…",
    "messages.region": "Khu vực tin nhắn",
    "messages.loading": "Đang tải phiên…",
    "composer.placeholder": "Nhập tin nhắn… Enter để gửi, Shift+Enter để xuống dòng",
    "composer.label": "Ô nhập tin nhắn",
    "send": "Gửi",
    "send.sending": "Đang gửi…",
    "sending.indicator": "Đang chờ Host trả lời…",
    "config.title": "Cấu hình LLM",
    "config.close.label": "Đóng cấu hình",
    "config.close": "Đóng",
    "config.base_url": "Base URL",
    "config.model": "Mô hình",
    "config.api_key": "API Key",
    "config.hint": "Ô API Key luôn trống; để trống để giữ nguyên khóa đã lưu.",
    "config.cancel": "Hủy",
    "config.save": "Lưu cấu hình",
    "error.http": "Yêu cầu thất bại (HTTP {status})",
    "error.unknown": "Lỗi không xác định",
    "error.code_message": "{code}: {message}",
    "host.connect_failed": "Không thể kết nối Host: {message}",
    "config.not_read": "Chưa tải cấu hình",
    "config.model_line": "Mô hình: {model}",
    "config.not_configured": "Chưa cấu hình",
    "config.key_set": "Đã đặt API Key",
    "config.key_unset": "Chưa đặt API Key",
    "config.load_failed": "Không tải được cấu hình: {message}",
    "config.key_placeholder_set": "Đã lưu · để trống để giữ nguyên",
    "config.key_placeholder_unset": "Chưa đặt · nhập API Key",
    "config.key_hint_set": "Đã đặt API Key: để trống để giữ nguyên khóa đã lưu.",
    "config.key_hint_unset": "Chưa đặt API Key.",
    "config.saved": "Đã lưu cấu hình.",
    "config.save_failed": "Không lưu được: {message}",
    "session.untitled": "Phiên chưa đặt tên",
    "session.new_failed": "Không tạo được phiên: {message}",
    "sessions.load_failed": "Không tải được danh sách phiên: {message}",
    "messages.load_failed": "Không tải được tin nhắn: {message}",
    "messages.send_failed": "Không gửi được: {message}",
    "messages.empty_session": "Phiên này chưa có tin nhắn. Hãy nhập bên dưới để bắt đầu.",
    "messages.loading_session": "Đang tải tin nhắn…",
    "role.user": "Bạn",
    "role.assistant": "Trợ lý",
    "role.tool": "Công cụ",
    "role.system": "Hệ thống",
    "role.message": "Tin nhắn",
    "msg.empty": "(tin nhắn trống)",
    "reasoning.summary": "Suy luận · {count} ký tự",
    "truncate.notice": "\n… (nội dung quá dài, đã cắt bớt)",
    "log.unknown_type": "Mục nhật ký · {type}",
    "log.seq": "seq {seq}",
    "log.result_seq": "seq kết quả {seq}",
    "log.empty_value": "(trống)",
    "tool.name.list_dir": "Liệt kê thư mục",
    "tool.name.read_file": "Đọc tệp",
    "tool.name.write_file": "Ghi tệp",
    "tool.name.edit_file": "Sửa tệp",
    "tool.unnamed": "Công cụ chưa đặt tên",
    "tool.no_args": "(không có đối số)",
    "tool.empty_result": "(kết quả trống)",
    "tool.summary": "Gọi công cụ · {tool} · {description}",
    "tool.summary_legacy": "Gọi công cụ · {tool} · {args}",
    "tool.state.error": "Lỗi",
    "tool.state.unfinished": "Chưa hoàn tất",
    "tool.state.no_call": "Không có lệnh gọi tương ứng",
    "tool.result_summary": "Kết quả công cụ · {tool} · {preview}",
    "tool.description": "Mô tả thao tác",
    "tool.no_description": "(không có mô tả thao tác)",
    "tool.args": "Đối số lệnh gọi",
    "tool.call": "Lệnh gọi",
    "tool.result": "Kết quả",
    "tool.result_truncated": "Kết quả (đã cắt bớt, tổng {count} ký tự)",
    "tool.no_call_text": "(không có lệnh gọi tương ứng)",
    "tool.no_result_text": "(chưa nhận được kết quả)",
    "tool.no_output_text": "(không có đầu ra)"
  }
};

  var current = FALLBACK;
  var listeners = [];

  function hasOwn(obj, key) {
    return Object.prototype.hasOwnProperty.call(obj, key);
  }

  function normalizeLocale(value) {
    if (typeof value !== 'string') { return null; }
    var raw = value.trim().replace(/_/g, '-').toLowerCase();
    if (raw === '') { return null; }
    var i;
    for (i = 0; i < LANGUAGES.length; i++) {
      if (LANGUAGES[i].code.toLowerCase() === raw) { return LANGUAGES[i].code; }
    }
    var parts = raw.split('-');
    var primary = parts[0];
    if (primary === 'zh') {
      var rest = parts.slice(1).join('-');
      if (rest === 'tw' || rest === 'hk' || rest === 'mo' || rest.indexOf('hant') === 0) {
        return 'zh-TW';
      }
      return 'zh-CN';
    }
    if (primary === 'pt') { return 'pt-BR'; }
    for (i = 0; i < LANGUAGES.length; i++) {
      if (LANGUAGES[i].code.toLowerCase() === primary) { return LANGUAGES[i].code; }
    }
    return null;
  }

  function queryParam(search, name) {
    var s = String(search || '');
    if (s.charAt(0) === '?') { s = s.slice(1); }
    if (s === '') { return null; }
    var parts = s.split('&');
    for (var i = 0; i < parts.length; i++) {
      var pair = parts[i];
      if (pair === '') { continue; }
      var eq = pair.indexOf('=');
      var rawName = eq >= 0 ? pair.slice(0, eq) : pair;
      var rawValue = eq >= 0 ? pair.slice(eq + 1) : '';
      var decodedName;
      try { decodedName = decodeURIComponent(rawName.replace(/\+/g, ' ')); } catch (err) { decodedName = rawName; }
      if (decodedName !== name) { continue; }
      try { return decodeURIComponent(rawValue.replace(/\+/g, ' ')); } catch (err) { return rawValue; }
    }
    return null;
  }

  function readSaved() {
    try {
      if (root.localStorage && typeof root.localStorage.getItem === 'function') {
        return root.localStorage.getItem(STORAGE_KEY);
      }
    } catch (err) {}
    return null;
  }

  function writeSaved(code) {
    try {
      if (root.localStorage && typeof root.localStorage.setItem === 'function') {
        root.localStorage.setItem(STORAGE_KEY, code);
      }
    } catch (err) {}
  }

  function environment() {
    var nav = root.navigator || {};
    var languages = nav.languages;
    var list = [];
    if (languages && typeof languages.length === 'number' && typeof languages !== 'string') {
      for (var i = 0; i < languages.length; i++) { list.push(languages[i]); }
    } else if (typeof languages === 'string') {
      list.push(languages);
    }
    if (list.length === 0 && nav.language) { list.push(nav.language); }
    return {
      search: (root.location && root.location.search) || '',
      saved: readSaved(),
      languages: list,
      language: nav.language || ''
    };
  }

  function resolveLocale(options) {
    var opts = options && typeof options === 'object' ? options : environment();
    var fromUrl = normalizeLocale(queryParam(opts.search || '', 'lang'));
    if (fromUrl) { return fromUrl; }
    var saved = normalizeLocale(opts.saved || '');
    if (saved) { return saved; }
    var list = opts.languages;
    if (typeof list === 'string') { list = [list]; }
    if (list && typeof list.length === 'number') {
      for (var i = 0; i < list.length; i++) {
        var fromList = normalizeLocale(list[i]);
        if (fromList) { return fromList; }
      }
    }
    var fromLanguage = normalizeLocale(opts.language || '');
    if (fromLanguage) { return fromLanguage; }
    return FALLBACK;
  }

  function interpolate(text, vars) {
    if (!vars || typeof vars !== 'object') { return text; }
    return text.replace(/\{([A-Za-z0-9_]+)\}/g, function (match, name) {
      if (!hasOwn(vars, name) || vars[name] === undefined || vars[name] === null) { return match; }
      return String(vars[name]);
    });
  }

  function translate(lang, key, vars) {
    if (typeof key !== 'string' || key === '') { return ''; }
    var pack = MESSAGES[lang] || {};
    var text = hasOwn(pack, key) ? pack[key] : undefined;
    if (typeof text !== 'string') {
      var fallback = MESSAGES[FALLBACK] || {};
      text = hasOwn(fallback, key) ? fallback[key] : key;
    }
    return interpolate(text, vars);
  }

  function t(key, vars) {
    return translate(current, key, vars);
  }

  function getLanguage() { return current; }

  function writeDocumentLanguage() {
    try {
      var doc = root.document;
      if (doc && doc.documentElement) {
        doc.documentElement.lang = current;
        if (typeof doc.documentElement.setAttribute === 'function') {
          doc.documentElement.setAttribute('lang', current);
        }
      }
    } catch (err) {}
  }

  function replaceUrl() {
    try {
      var loc = root.location;
      var hist = root.history;
      if (!loc || !hist || typeof hist.replaceState !== 'function') { return; }
      var search = String(loc.search || '');
      if (search.charAt(0) === '?') { search = search.slice(1); }
      var parts = search === '' ? [] : search.split('&');
      var kept = [];
      for (var i = 0; i < parts.length; i++) {
        var pair = parts[i];
        if (pair === '') { continue; }
        var eq = pair.indexOf('=');
        var rawName = eq >= 0 ? pair.slice(0, eq) : pair;
        var name;
        try { name = decodeURIComponent(rawName.replace(/\+/g, ' ')); } catch (err) { name = rawName; }
        if (name === 'lang') { continue; }
        kept.push(pair);
      }
      kept.push('lang=' + encodeURIComponent(current));
      var next = (loc.pathname || '/') + '?' + kept.join('&') + (loc.hash || '');
      hist.replaceState(null, '', next);
    } catch (err) {}
  }

  function applyStatic(scope) {
    var doc = scope || root.document;
    if (!doc || typeof doc.querySelectorAll !== 'function') { return; }
    var nodes, i, key;
    nodes = doc.querySelectorAll('[data-i18n]');
    for (i = 0; nodes && i < nodes.length; i++) {
      key = nodes[i].getAttribute('data-i18n');
      if (key) { nodes[i].textContent = t(key); }
    }
    nodes = doc.querySelectorAll('[data-i18n-placeholder]');
    for (i = 0; nodes && i < nodes.length; i++) {
      key = nodes[i].getAttribute('data-i18n-placeholder');
      if (key) { nodes[i].setAttribute('placeholder', t(key)); }
    }
    nodes = doc.querySelectorAll('[data-i18n-aria-label]');
    for (i = 0; nodes && i < nodes.length; i++) {
      key = nodes[i].getAttribute('data-i18n-aria-label');
      if (key) { nodes[i].setAttribute('aria-label', t(key)); }
    }
    nodes = doc.querySelectorAll('[data-i18n-title]');
    for (i = 0; nodes && i < nodes.length; i++) {
      key = nodes[i].getAttribute('data-i18n-title');
      if (key) { nodes[i].setAttribute('title', t(key)); }
    }
  }

  function onChange(listener) {
    if (typeof listener !== 'function') { return function () {}; }
    listeners.push(listener);
    return function () {
      var index = listeners.indexOf(listener);
      if (index >= 0) { listeners.splice(index, 1); }
    };
  }

  function notify() {
    var snapshot = listeners.slice();
    for (var i = 0; i < snapshot.length; i++) {
      try { snapshot[i](current); } catch (err) {}
    }
  }

  function setLanguage(value, options) {
    var next = normalizeLocale(value);
    if (!next) { return current; }
    var opts = options || {};
    current = next;
    if (opts.persist !== false) { writeSaved(current); }
    replaceUrl();
    writeDocumentLanguage();
    applyStatic();
    notify();
    return current;
  }

  function initialise() {
    current = resolveLocale(environment());
    replaceUrl();
    writeDocumentLanguage();
    applyStatic();
  }

  var api = {
    languages: LANGUAGES.map(function (lang) { return { code: lang.code, name: lang.name }; }),
    defaultLanguage: FALLBACK,
    messages: MESSAGES,
    normalizeLocale: normalizeLocale,
    resolve: resolveLocale,
    getLanguage: getLanguage,
    setLanguage: setLanguage,
    t: t,
    apply: applyStatic,
    applyStatic: applyStatic,
    onChange: onChange
  };

  root.MoteI18n = api;
  initialise();
})(typeof window !== 'undefined' ? window : this);
