const messagesElement = document.querySelector('#messages');
const nicknameElement = document.querySelector('#nickname');
const textElement = document.querySelector('#text');
const fileElement = document.querySelector('#file');
const sendElement = document.querySelector('#send');
const statusElement = document.querySelector('#status');
const uploadStateElement = document.querySelector('#upload-state');
const template = document.querySelector('#message-template');
const networkOpenElement = document.querySelector('#network-open');
const networkDialogElement = document.querySelector('#network-dialog');
const networkCloseElement = document.querySelector('#network-close');
const networkSummaryElement = document.querySelector('#network-summary');
const networkTitleElement = document.querySelector('#network-title');
const networkMessageElement = document.querySelector('#network-message');
const networkAdapterElement = document.querySelector('#network-adapter');
const autoRepairElement = document.querySelector('#auto-repair');
const networkErrorElement = document.querySelector('#network-error');
const networkEnableElement = document.querySelector('#network-enable');
const networkRepairElement = document.querySelector('#network-repair');
const networkRestoreElement = document.querySelector('#network-restore');
const networkShutdownElement = document.querySelector('#network-shutdown');
const seen = new Set();
const pendingEvents = [];
let adminAvailable = false;
let adminBusy = false;
let adminTimer = null;
let lastMID = '';
let syncingHistory = false;
let resyncRequested = false;

function createUID() {
  const bytes = new Uint8Array(16);
  crypto.getRandomValues(bytes);
  return Array.from(bytes, (value) => value.toString(16).padStart(2, '0')).join('');
}

function readCookie(name) {
  const prefix = `${name}=`;
  for (const item of document.cookie.split(';')) {
    const value = item.trim();
    if (value.startsWith(prefix)) return decodeURIComponent(value.slice(prefix.length));
  }
  return '';
}

function writeCookie(name, value) {
  document.cookie = `${name}=${encodeURIComponent(value)}; Max-Age=31536000; Path=/; SameSite=Strict`;
}

function loadUID() {
  try {
    const stored = localStorage.getItem('minichat.uid') || readCookie('minichat_uid');
    if (/^[0-9a-f]{32}$/.test(stored)) {
      writeCookie('minichat_uid', stored);
      return stored;
    }
    const created = createUID();
    localStorage.setItem('minichat.uid', created);
    writeCookie('minichat_uid', created);
    return created;
  } catch (_) {
    const stored = readCookie('minichat_uid');
    if (/^[0-9a-f]{32}$/.test(stored)) return stored;
    const created = createUID();
    writeCookie('minichat_uid', created);
    return created;
  }
}

const clientUID = loadUID();

let storedNickname = '';
try { storedNickname = localStorage.getItem('minichat.nickname') || ''; } catch (_) { /* use cookie */ }
nicknameElement.value = storedNickname || readCookie('minichat_nickname') || '';
writeCookie('minichat_nickname', nicknameElement.value);
nicknameElement.addEventListener('input', () => {
  try { localStorage.setItem('minichat.nickname', nicknameElement.value); } catch (_) { /* cookie remains available */ }
  writeCookie('minichat_nickname', nicknameElement.value);
});

function setConnection(online) {
  statusElement.classList.toggle('offline', !online);
  statusElement.classList.toggle('online', online);
  statusElement.lastChild.textContent = online ? '已连接' : '连接中断';
}

function formatSize(bytes) {
  if (bytes < 1024) return `${bytes} B`;
  const units = ['KiB', 'MiB', 'GiB'];
  let value = bytes;
  let unit = 'B';
  for (const current of units) {
    value /= 1024;
    unit = current;
    if (value < 1024) break;
  }
  return `${value.toFixed(value < 10 ? 2 : 1)} ${unit}`;
}

function formatTimestamp(value) {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return '';
  const pad = (number, width = 2) => String(number).padStart(width, '0');
  const now = new Date();
  const sameDay = date.getFullYear() === now.getFullYear() &&
    date.getMonth() === now.getMonth() && date.getDate() === now.getDate();
  const clock = `${pad(date.getHours())}:${pad(date.getMinutes())}`;
  return sameDay ? clock : `${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${clock}`;
}

function formatExactTimestamp(value) {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return '';
  const pad = (number, width = 2) => String(number).padStart(width, '0');
  const offsetMinutes = -date.getTimezoneOffset();
  const offsetSign = offsetMinutes >= 0 ? '+' : '-';
  const absoluteOffset = Math.abs(offsetMinutes);
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())} ` +
    `${pad(date.getHours())}:${pad(date.getMinutes())}:${pad(date.getSeconds())}.${pad(date.getMilliseconds(), 3)} ` +
    `UTC${offsetSign}${pad(Math.floor(absoluteOffset / 60))}:${pad(absoluteOffset % 60)}`;
}

async function copyText(value, button) {
  try {
    if (navigator.clipboard && window.isSecureContext) {
      await navigator.clipboard.writeText(value);
    } else {
      const helper = document.createElement('textarea');
      helper.value = value;
      helper.setAttribute('readonly', '');
      helper.style.position = 'fixed';
      helper.style.opacity = '0';
      document.body.appendChild(helper);
      helper.select();
      if (!document.execCommand('copy')) throw new Error('copy failed');
      helper.remove();
    }
    const original = button.textContent;
    button.textContent = '已复制';
    setTimeout(() => { button.textContent = original; }, 900);
  } catch (_) {
    button.textContent = '复制失败';
  }
}

function renderMessage(message) {
  const mid = message?.mid || message?.id;
  if (!message || !mid || seen.has(mid)) return;
  seen.add(mid);
  lastMID = mid;
  const nearBottom = messagesElement.scrollHeight - messagesElement.scrollTop - messagesElement.clientHeight < 120;
  const node = template.content.firstElementChild.cloneNode(true);
  node.dataset.id = mid;
  node.classList.toggle('mine', message.uid === clientUID);
  node.querySelector('.user').textContent = message.user;
  node.querySelector('.uid').textContent = message.uid || '—';
  node.querySelector('.mid').textContent = mid;
  node.querySelector('.sender-ip').textContent = message.senderIp || '—';
  node.querySelector('.exact-time').textContent = formatExactTimestamp(message.createdAt);
  const time = new Date(message.createdAt);
  const timeElement = node.querySelector('time');
  timeElement.dateTime = message.createdAt;
  timeElement.textContent = formatTimestamp(message.createdAt);
  if (!Number.isNaN(time.getTime())) timeElement.title = time.toISOString();

  const text = node.querySelector('.text');
  const fileCard = node.querySelector('.file-card');
  const copyButton = node.querySelector('.copy');
  const detailsButton = node.querySelector('.details-toggle');
  const details = node.querySelector('.message-details');
  detailsButton.addEventListener('click', () => {
    details.hidden = !details.hidden;
    detailsButton.setAttribute('aria-expanded', String(!details.hidden));
  });
  if (message.kind === 'file') {
    text.hidden = true;
    fileCard.hidden = false;
    const link = node.querySelector('.file-link');
    link.href = message.fileUrl;
    link.textContent = message.fileName;
    link.setAttribute('download', message.fileName);
    node.querySelector('.file-size').textContent = formatSize(message.fileSize);
    const hash = node.querySelector('.hash');
    hash.textContent = `SHA-256  ${message.sha256}`;
    copyButton.textContent = '复制哈希';
    copyButton.addEventListener('click', () => copyText(message.sha256, copyButton));
  } else {
    text.textContent = message.text;
    copyButton.addEventListener('click', () => copyText(message.text, copyButton));
  }
  messagesElement.appendChild(node);
  if (nearBottom || message.uid === clientUID) {
    messagesElement.scrollTop = messagesElement.scrollHeight;
  }
}

async function fetchHistory() {
  const cursor = lastMID ? `?after=${encodeURIComponent(lastMID)}` : '';
  const response = await fetch(`/api/messages${cursor}`, { cache: 'no-store' });
  if (!response.ok) throw new Error('history failed');
  const messages = await response.json();
  messages.forEach(renderMessage);
  messagesElement.scrollTop = messagesElement.scrollHeight;
}

async function resyncHistory() {
  if (syncingHistory) {
    resyncRequested = true;
    return;
  }
  syncingHistory = true;
  try {
    do {
      resyncRequested = false;
      await fetchHistory();
      while (pendingEvents.length > 0) renderMessage(pendingEvents.shift());
    } while (resyncRequested);
    setConnection(true);
  } catch (_) {
    setConnection(false);
  } finally {
    syncingHistory = false;
  }
}

function connectEvents() {
  const source = new EventSource('/api/events');
  source.addEventListener('ready', () => { resyncHistory(); });
  source.addEventListener('message', (event) => {
    try {
      const message = JSON.parse(event.data);
      if (syncingHistory) pendingEvents.push(message);
      else renderMessage(message);
    } catch (_) { /* wait for resync */ }
  });
  source.onerror = () => setConnection(false);
}

function setDiagnostic(name, ok, goodText = '正常', badText = '异常') {
  const row = document.querySelector(`[data-check="${name}"]`);
  row.classList.toggle('good', Boolean(ok));
  row.classList.toggle('bad', !ok);
  row.querySelector('strong').textContent = ok ? goodText : badText;
}

function renderAdmin(payload) {
  const network = payload.network;
  const status = network.status || {};
  networkOpenElement.hidden = false;
  adminAvailable = true;

  networkSummaryElement.className = 'network-summary';
  if (network.recoveryPending) {
    networkSummaryElement.classList.add('fault');
    networkTitleElement.textContent = '请恢复电脑网络';
    networkMessageElement.textContent = network.lastError || '上次恢复没有完成，可以再次点击恢复。';
  } else if (!network.active) {
    networkSummaryElement.classList.add('waiting');
    const restored = String(status.Message ?? status.message ?? '').includes('恢复');
    networkTitleElement.textContent = restored ? '电脑网络已恢复' : '本机已就绪';
    networkMessageElement.textContent = status.Message ?? status.message ??
      '现在可以在这台电脑上测试聊天；需要其他电脑加入时，再建立局域网。';
  } else if (status.healthy && payload.teamRunning) {
    networkSummaryElement.classList.add('healthy');
    networkTitleElement.textContent = '局域网已建立';
    networkMessageElement.textContent = '其他电脑现在可以加入聊天。';
  } else {
    networkSummaryElement.classList.add('fault');
    networkTitleElement.textContent = '局域网需要检查';
    networkMessageElement.textContent = payload.teamError || network.lastError ||
      status.Message || status.message || '请检查网线和所选网卡。';
  }

  const previous = networkAdapterElement.value;
  networkAdapterElement.replaceChildren();
  const candidates = network.candidates || [];
  if (candidates.length === 0) {
    const option = new Option('未发现物理有线网卡', '');
    networkAdapterElement.add(option);
  } else {
    for (const adapter of candidates) {
      const flags = [];
      if (adapter.IsUsb ?? adapter.isUsb) flags.push('USB');
      if (!(adapter.Safe ?? adapter.safe)) flags.push('不可用');
      const name = adapter.Name || adapter.name;
      const label = flags.length > 0 ? `${name} · ${flags.join(' / ')}` : name;
      const option = new Option(label, name);
      option.disabled = !(adapter.Safe ?? adapter.safe);
      networkAdapterElement.add(option);
    }
  }
  networkAdapterElement.value = network.adapterName || previous;
  if (!networkAdapterElement.value && candidates.length > 0) networkAdapterElement.selectedIndex = 0;

  setDiagnostic('external', status.ExternalDefaultGatewayFound ?? status.externalDefaultGatewayFound);
  setDiagnostic('address', status.AddressConfigured ?? status.addressConfigured);
  setDiagnostic('gateway', status.TeamDefaultGatewayEmpty ?? status.teamDefaultGatewayEmpty);
  setDiagnostic('route', status.DirectRouteConfigured ?? status.directRouteConfigured);
  setDiagnostic('firewall', status.FirewallReady ?? status.firewallReady);
  const isolated = (status.ForwardingDisabled ?? status.forwardingDisabled) &&
    (status.BridgeDisabled ?? status.bridgeDisabled) &&
    (status.IcsDisabled ?? status.icsDisabled);
  setDiagnostic('isolation', isolated);

  autoRepairElement.checked = network.autoRepair;
  networkEnableElement.textContent = network.active ? '重新建立局域网' : '建立局域网';
  networkRepairElement.disabled = !network.active || network.recoveryPending ||
    !(status.CanRepair ?? status.canRepair) || adminBusy;
  networkRestoreElement.disabled = !network.active || adminBusy;
  const selectedOption = networkAdapterElement.options[networkAdapterElement.selectedIndex];
  networkEnableElement.disabled = network.recoveryPending || !networkAdapterElement.value ||
    selectedOption?.disabled || adminBusy;
  networkAdapterElement.disabled = adminBusy;
  autoRepairElement.disabled = adminBusy;
  networkErrorElement.hidden = !network.lastError;
  networkErrorElement.textContent = network.lastError || '';
}

async function fetchAdminStatus() {
  try {
    const response = await fetch('/api/admin/status', { cache: 'no-store' });
    if (!response.ok) return;
    renderAdmin(await response.json());
    if (!adminTimer) adminTimer = setInterval(fetchAdminStatus, 5000);
  } catch (_) {
    if (adminAvailable) {
      networkErrorElement.hidden = false;
      networkErrorElement.textContent = '暂时无法连接。';
    }
  }
}

async function runAdminAction(path, body = {}) {
  adminBusy = true;
  networkErrorElement.hidden = true;
  for (const button of document.querySelectorAll('.network-actions button')) button.disabled = true;
  try {
    const response = await fetch(path, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body)
    });
    const payload = await response.json().catch(() => ({}));
    if (!response.ok) throw new Error(payload.detail || `操作失败（${response.status}）`);
    if (payload.network) renderAdmin(payload);
    return payload;
  } catch (error) {
    networkErrorElement.hidden = false;
    networkErrorElement.textContent = error.message;
    throw error;
  } finally {
    adminBusy = false;
    fetchAdminStatus();
  }
}

async function sendText() {
  const text = textElement.value;
  if (!text.trim()) return;
  sendElement.disabled = true;
  try {
    const response = await fetch('/api/messages', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ uid: clientUID, user: nicknameElement.value, text })
    });
    if (!response.ok) {
      const error = await response.json().catch(() => ({}));
      throw new Error(error.detail || `发送失败（${response.status}）`);
    }
    textElement.value = '';
    textElement.focus();
  } catch (error) {
    alert(error.message);
  } finally {
    sendElement.disabled = false;
  }
}

function uploadFile(file) {
  return new Promise((resolve, reject) => {
    const form = new FormData();
    form.append('uid', clientUID);
    form.append('user', nicknameElement.value);
    form.append('file', file);
    const request = new XMLHttpRequest();
    request.open('POST', '/api/files');
    request.upload.onprogress = (event) => {
      if (event.lengthComputable) {
        uploadStateElement.textContent = `上传 ${Math.round(event.loaded / event.total * 100)}%`;
      }
    };
    request.onload = () => {
      if (request.status >= 200 && request.status < 300) resolve();
      else {
        let detail = `上传失败（${request.status}）`;
        try { detail = JSON.parse(request.responseText).detail || detail; } catch (_) { /* use default */ }
        reject(new Error(detail));
      }
    };
    request.onerror = () => reject(new Error('网络连接中断'));
    request.send(form);
  });
}

sendElement.addEventListener('click', sendText);
textElement.addEventListener('keydown', (event) => {
  if (event.key === 'Enter' && !event.shiftKey && !event.isComposing) {
    event.preventDefault();
    sendText();
  }
});
fileElement.addEventListener('change', async () => {
  const file = fileElement.files[0];
  if (!file) return;
  fileElement.disabled = true;
  try {
    await uploadFile(file);
    uploadStateElement.textContent = '上传完成';
  } catch (error) {
    uploadStateElement.textContent = error.message;
  } finally {
    fileElement.value = '';
    fileElement.disabled = false;
    setTimeout(() => { uploadStateElement.textContent = ''; }, 2500);
  }
});

networkOpenElement.addEventListener('click', () => {
  networkDialogElement.showModal();
  fetchAdminStatus();
});
networkCloseElement.addEventListener('click', () => networkDialogElement.close());
networkDialogElement.addEventListener('click', (event) => {
  if (event.target === networkDialogElement) networkDialogElement.close();
});
networkEnableElement.addEventListener('click', () => runAdminAction('/api/admin/configure', {
  adapter: networkAdapterElement.value
}).catch(() => {}));
networkRepairElement.addEventListener('click', () => runAdminAction('/api/admin/repair').catch(() => {}));
networkRestoreElement.addEventListener('click', () => {
  runAdminAction('/api/admin/restore').catch(() => {});
});
autoRepairElement.addEventListener('change', () => runAdminAction('/api/admin/auto-repair', {
  enabled: autoRepairElement.checked
}).catch(() => {}));
networkShutdownElement.addEventListener('click', async () => {
  if (!confirm('退出 MiniChat？')) return;
  try {
    await runAdminAction('/api/admin/shutdown');
    networkTitleElement.textContent = '正在退出';
    networkMessageElement.textContent = '';
  } catch (_) { /* error is shown in the dialog */ }
});

connectEvents();
fetchAdminStatus();
