const messagesElement = document.querySelector('#messages');
const nicknameElement = document.querySelector('#nickname');
const textElement = document.querySelector('#text');
const fileElement = document.querySelector('#file');
const sendElement = document.querySelector('#send');
const statusElement = document.querySelector('#status');
const uploadStateElement = document.querySelector('#upload-state');
const template = document.querySelector('#message-template');
const seen = new Set();

nicknameElement.value = localStorage.getItem('minichat.nickname') || '';
nicknameElement.addEventListener('input', () => {
  localStorage.setItem('minichat.nickname', nicknameElement.value);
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
  if (!message || seen.has(message.id)) return;
  seen.add(message.id);
  const nearBottom = messagesElement.scrollHeight - messagesElement.scrollTop - messagesElement.clientHeight < 120;
  const node = template.content.firstElementChild.cloneNode(true);
  node.dataset.id = message.id;
  node.querySelector('.user').textContent = message.user;
  const time = new Date(message.createdAt);
  const timeElement = node.querySelector('time');
  timeElement.dateTime = message.createdAt;
  timeElement.textContent = Number.isNaN(time.getTime()) ? '' : time.toLocaleString();

  const text = node.querySelector('.text');
  const fileCard = node.querySelector('.file-card');
  const copyButton = node.querySelector('.copy');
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
  if (nearBottom || message.user === nicknameElement.value.trim()) {
    messagesElement.scrollTop = messagesElement.scrollHeight;
  }
}

async function fetchHistory() {
  const response = await fetch('/api/messages', { cache: 'no-store' });
  if (!response.ok) throw new Error('history failed');
  const messages = await response.json();
  messages.forEach(renderMessage);
  messagesElement.scrollTop = messagesElement.scrollHeight;
}

function connectEvents() {
  const source = new EventSource('/api/events');
  source.addEventListener('ready', async () => {
    setConnection(true);
    try { await fetchHistory(); } catch (_) { setConnection(false); }
  });
  source.addEventListener('message', (event) => {
    try { renderMessage(JSON.parse(event.data)); } catch (_) { /* wait for resync */ }
  });
  source.onerror = () => setConnection(false);
}

async function sendText() {
  const text = textElement.value;
  if (!text.trim()) return;
  sendElement.disabled = true;
  try {
    const response = await fetch('/api/messages', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ user: nicknameElement.value, text })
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

fetchHistory().catch(() => setConnection(false));
connectEvents();
