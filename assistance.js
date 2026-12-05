let assistSession = '';
let assistAttempt = 0;
let assistActive = false;
let inputPending = [];
let inputFlushing = false;
let inputTimer = null;
const remoteKeys = new Set();
let pointerPosition = {x: 0.5, y: 0.5};
let lastPointerMove = 0;

async function assistPost(path, body) {
    if (!csrf) {
        const tokenResponse = await fetch('/api/assist/token', {signal: AbortSignal.timeout(5000)});
        if (!tokenResponse.ok) throw new Error('请刷新看板并重新登录');
        csrf = (await tokenResponse.json()).csrf;
    }
    const response = await fetch('/api/assist/' + path, {
        method: 'POST',
        headers: {'Content-Type': 'application/json', 'X-Monitor-CSRF': csrf},
        body: JSON.stringify(body),
        signal: AbortSignal.timeout(10000),
    });
    const result = await response.json();
    if (!response.ok) throw new Error(result.error || '远程协助请求失败');
    return result;
}
function assistMessage(message) {
    byId('assist-status').textContent = message;
}
async function startAssistance() {
    if (!selectedDevice) return;
    const device = selectedDevice;
    const attempt = ++assistAttempt;
    const previous = assistSession;
    assistSession = '';
    assistActive = false;
    inputPending = [];
    remoteKeys.clear();
    byId('assist-frame').hidden = true;
    byId('assist-toolbar').hidden = true;
    if (!byId('assist-dialog').open) byId('assist-dialog').showModal();
    assistMessage('正在向 ' + device.name + ' 请求协助…');
    try {
        if (previous) await assistPost('stop', {session: previous}).catch(() => {});
        const result = await assistPost('start', {id: device.id});
        if (attempt !== assistAttempt) {
            assistPost('stop', {session: result.session}).catch(() => {});
            return;
        }
        assistSession = result.session;
        pollAssistance(result.session);
    } catch (error) {
        if (attempt === assistAttempt) assistMessage(error.message);
    }
}
async function pollAssistance(session) {
    if (session !== assistSession) return;
    try {
        const response = await fetch('/api/assist/view?session=' + encodeURIComponent(session),
            {signal: AbortSignal.timeout(10000)});
        const result = await response.json();
        if (session !== assistSession) return;
        if (!response.ok) throw new Error(result.error || '会话已结束');
        assistActive = result.state === 'active';
        if (result.state === 'pending') {
            assistMessage('等待被控电脑点击“允许”。请确认该电脑已勾选网页远程协助。');
        } else if (result.state === 'active') {
            assistMessage('远程协助中 · 点击画面可操作 · 被控电脑可随时从托盘结束');
            byId('assist-toolbar').hidden = false;
            if (result.frame) {
                byId('assist-frame').src = 'data:image/jpeg;base64,' + result.frame;
                byId('assist-frame').hidden = false;
            }
        } else {
            endAssistance(false);
            assistMessage(result.state === 'declined' ? '被控电脑拒绝了本次请求。' : '被控电脑已结束协助。');
            return;
        }
    } catch (error) {
        if (session !== assistSession) return;
        endAssistance(false);
        assistMessage(error.message + '，可重新发起协助。');
        return;
    }
    setTimeout(() => pollAssistance(session), 800);
}
function endAssistance(closeDialog) {
    const session = assistSession;
    ++assistAttempt;
    assistSession = '';
    assistActive = false;
    inputPending = [];
    remoteKeys.clear();
    clearTimeout(inputTimer);
    byId('assist-frame').hidden = true;
    byId('assist-frame').removeAttribute('src');
    byId('assist-toolbar').hidden = true;
    if (session) assistPost('stop', {session}).catch(() => {});
    if (closeDialog && byId('assist-dialog').open) byId('assist-dialog').close();
}
function queueInput(command) {
    if (!assistActive || !assistSession) return;
    if (inputPending.length >= 96) {
        endAssistance(false);
        assistMessage('输入连接繁忙，会话已停止，请重新请求协助。');
        return;
    }
    inputPending.push(command);
    clearTimeout(inputTimer);
    inputTimer = setTimeout(flushInput, 60);
}
async function flushInput() {
    if (inputFlushing) return;
    inputFlushing = true;
    const session = assistSession;
    try {
        while (inputPending.length && assistActive && session === assistSession) {
            const commands = inputPending.splice(0, 32);
            await assistPost('input', {session, commands});
        }
    } catch (error) {
        if (session === assistSession) {
            endAssistance(false);
            assistMessage('输入失败，会话已停止。' + error.message);
        }
    } finally {
        inputFlushing = false;
    }
}
function normalizedPointer(event) {
    const rect = byId('assist-frame').getBoundingClientRect();
    pointerPosition = {
        x: Math.max(0, Math.min(1, (event.clientX - rect.left) / rect.width)),
        y: Math.max(0, Math.min(1, (event.clientY - rect.top) / rect.height)),
    };
    return pointerPosition;
}
const frame = byId('assist-frame');
frame.draggable = false;
frame.addEventListener('contextmenu', event => event.preventDefault());
frame.addEventListener('pointerdown', event => {
    if (!assistActive || ![0, 2].includes(event.button)) return;
    event.preventDefault();
    frame.focus();
    frame.setPointerCapture(event.pointerId);
    queueInput({kind: 'mouse', ...normalizedPointer(event), action: event.button === 2 ? 'right_down' : 'left_down'});
});
frame.addEventListener('pointerup', event => {
    if (!assistActive || ![0, 2].includes(event.button)) return;
    event.preventDefault();
    queueInput({kind: 'mouse', ...normalizedPointer(event), action: event.button === 2 ? 'right_up' : 'left_up'});
    if (frame.hasPointerCapture(event.pointerId)) frame.releasePointerCapture(event.pointerId);
});
frame.addEventListener('pointermove', event => {
    if (!assistActive || performance.now() - lastPointerMove < 120) return;
    lastPointerMove = performance.now();
    queueInput({kind: 'mouse', ...normalizedPointer(event), action: 'move'});
});
frame.addEventListener('pointercancel', event => {
    for (const action of ['left_up', 'right_up']) queueInput({kind: 'mouse', ...normalizedPointer(event), action});
});
frame.addEventListener('wheel', event => {
    if (!assistActive || !event.deltaY) return;
    event.preventDefault();
    queueInput({kind: 'mouse', ...normalizedPointer(event), action: event.deltaY < 0 ? 'wheel_up' : 'wheel_down'});
}, {passive: false});
const supportedKeys = new Set([8, 9, 13, 16, 17, 18, 19, 20, 27,
    ...Array.from({length: 15}, (_, i) => 32 + i), ...Array.from({length: 46}, (_, i) => 48 + i),
    ...Array.from({length: 28}, (_, i) => 96 + i), ...Array.from({length: 7}, (_, i) => 186 + i),
    ...Array.from({length: 4}, (_, i) => 219 + i)]);
for (const kind of ['keydown', 'keyup']) {
    frame.addEventListener(kind, event => {
        if (!assistActive || event.isComposing || !supportedKeys.has(event.keyCode)) return;
        event.preventDefault();
        const down = kind === 'keydown';
        if (down) remoteKeys.add(event.keyCode);
        else remoteKeys.delete(event.keyCode);
        queueInput({kind: 'key', key: event.keyCode, down});
    });
}
frame.addEventListener('blur', () => {
    for (const key of remoteKeys) queueInput({kind: 'key', key, down: false});
    remoteKeys.clear();
    for (const action of ['left_up', 'right_up']) queueInput({kind: 'mouse', ...pointerPosition, action});
});
function shortcut(key) {
    queueInput({kind: 'key', key, down: true});
    queueInput({kind: 'key', key, down: false});
}
byId('assist-send-text').addEventListener('click', () => {
    const input = byId('assist-text');
    if (input.value) queueInput({kind: 'text', text: input.value});
    input.value = '';
});
byId('assist-enter').addEventListener('click', () => shortcut(13));
byId('assist-escape').addEventListener('click', () => shortcut(27));
byId('assist-button').addEventListener('click', startAssistance);
byId('assist-retry').addEventListener('click', startAssistance);
byId('assist-stop').addEventListener('click', () => endAssistance(true));
byId('assist-dialog').addEventListener('cancel', () => endAssistance(false));
byId('assist-dialog').addEventListener('close', () => endAssistance(false));
window.addEventListener('pagehide', () => {
    if (assistSession && csrf) fetch('/api/assist/stop', {
        method: 'POST', keepalive: true,
        headers: {'Content-Type': 'application/json', 'X-Monitor-CSRF': csrf},
        body: JSON.stringify({session: assistSession}),
    }).catch(() => {});
});
