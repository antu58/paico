const options = new URLSearchParams(location.search);
const en = options.get('lang') === 'en';
const t = (zh, english) => en ? english : zh;
document.documentElement.lang = en ? 'en' : 'zh-CN';
document.title = t('派派协作远程桌面', 'PaiCo remote desktop');
document.documentElement.classList.toggle('dark', options.get('dark') === 'true');
function measureViewport() {
  if (innerHeight > 0) {
    document.documentElement.style.height = innerHeight + 'px';
    document.body.style.height = innerHeight + 'px';
  }
}
measureViewport();
window.addEventListener('resize', measureViewport);
window.visualViewport?.addEventListener('resize', measureViewport);
requestAnimationFrame(measureViewport);
setTimeout(measureViewport, 250);
const status = document.querySelector('#status');
const screen = document.querySelector('#screen');
const tell = text => { status.textContent = text; };
const failed = () => tell(t('连接失败，请检查设备与 VNC 配置。', 'Connection failed. Check device and VNC configuration.'));

if (options.get('demo') === 'true') {
  tell(t('预览 · 本地模拟屏幕', 'Preview · Local simulated desktop'));
  const desktop = document.createElement('section');
  desktop.className = 'demo';
  const label = document.createElement('p');
  label.textContent = t('演示桌面', 'Demo desktop');
  const button = document.createElement('button');
  button.textContent = t('点击模拟应用', 'Click simulated app');
  button.addEventListener('click', () => {
    label.textContent = t('已打开模拟应用', 'Simulated app opened');
    button.textContent = t('再次点击', 'Click again');
  });
  desktop.append(label, button);
  screen.append(desktop);
} else {
  tell(t('正在连接…', 'Connecting…'));
  try {
    const { default: RFB } = await import('./novnc/core/rfb.js');
    // noVNC supports any raw channel shaped like WebSocket/RTCDataChannel.
    // Only binary frames cross the native bridge; tickets stay in Android.
    const channel = {
      readyState: 'connecting',
      binaryType: 'arraybuffer',
      protocol: 'binary',
      onopen: null, onmessage: null, onerror: null, onclose: null,
      send(data) {
        const bytes = new Uint8Array(data);
        // The gateway caps binary messages at 64 KiB.
        for (let offset = 0; offset < bytes.length; offset += 32768) {
          SkiffBridge.send(btoa(String.fromCharCode(...bytes.subarray(offset, offset + 32768))));
        }
      },
      close() {
        this.readyState = 'closing';
        SkiffBridge.disconnect();
      }
    };
    window.skiffEvent = (kind, data) => {
      if (kind === 'open') {
        channel.readyState = 'open'; channel.onopen?.();
      } else if (kind === 'data') {
        if (channel.readyState === 'open') channel.onmessage?.({ data: Uint8Array.from(atob(data), c => c.charCodeAt(0)).buffer });
      } else {
        channel.readyState = 'closed';
        if (kind === 'error') { failed(); channel.onerror?.({}); }
        channel.onclose?.({ code: kind === 'error' ? 1011 : 1000 });
      }
    };
    const rfb = new RFB(screen, channel, { shared: true });
    rfb.scaleViewport = true;
    rfb.resizeSession = false;
    rfb.viewOnly = false;
    rfb.addEventListener('connect', () => tell(t('已连接', 'Connected')));
    rfb.addEventListener('disconnect', event => {
      if (event.detail.clean) tell(t('连接已关闭', 'Disconnected'));
      else failed();
    });
    rfb.addEventListener('securityfailure', failed);
    const credentials = document.querySelector('#credentials');
    const username = document.querySelector('#username');
    const password = document.querySelector('#password');
    document.querySelector('#user-text').textContent = t('VNC 用户名', 'VNC username');
    document.querySelector('#password-text').textContent = t('VNC 密码', 'VNC password');
    document.querySelector('#submit').textContent = t('连接', 'Connect');
    rfb.addEventListener('credentialsrequired', event => {
      const types = event.detail.types || [];
      document.querySelector('#user-label').hidden = !types.includes('username');
      document.querySelector('#password-label').hidden = !types.includes('password');
      credentials.hidden = false;
    });
    credentials.addEventListener('submit', event => {
      event.preventDefault();
      rfb.sendCredentials({ username: username.value, password: password.value });
      username.value = '';
      password.value = '';
      credentials.hidden = true;
    });
    SkiffBridge.start();
  } catch (_) { failed(); }
}
