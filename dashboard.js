const byId = id => document.getElementById(id);
const formatTime = new Intl.DateTimeFormat('zh-CN', {dateStyle: 'short', timeStyle: 'medium'});
const shortTime = new Intl.DateTimeFormat('zh-CN', {hour: '2-digit', minute: '2-digit'});
let devices = null;
let selectedDevice = null;
let historySamples = [];
let historyRequest = 0;
let activeTab = 'performance';
let csrf = '';

function element(tag, text, className = '') {
    const node = document.createElement(tag);
    node.textContent = text;
    node.className = className;
    return node;
}
function bytes(value) {
    if (!Number.isFinite(value)) return '未上报';
    if (value < 1024) return Math.round(value) + ' B';
    const unit = Math.min(4, Math.floor(Math.log(value) / Math.log(1024)));
    return (value / 1024 ** unit).toFixed(1) + ' ' + ['B', 'KB', 'MB', 'GB', 'TB'][unit];
}
function percent(value) {
    return Number.isFinite(value) ? value.toFixed(1) + '%' : '等待采样';
}
function frequency(value) {
    return value ? (value / 1000).toFixed(2) + ' GHz' : '未上报';
}
function uptime(seconds) {
    if (!Number.isFinite(seconds)) return '未上报';
    return Math.floor(seconds / 86400) + ' 天 ' + Math.floor(seconds % 86400 / 3600) + ' 小时';
}
function addresses(device) {
    return [...new Set((device.details?.networks || []).flatMap(network => network.ipv4 || []))];
}
function factNodes(pairs) {
    return pairs.flatMap(([label, value]) => [
        element('dt', label),
        element('dd', value === undefined || value === null || value === '' ? '未上报' : String(value)),
    ]);
}
function facts(target, pairs) {
    byId(target).replaceChildren(...factNodes(pairs));
}
function parts(target, items, heading, fields) {
    byId(target).replaceChildren(...(items.length ? items.map((item, index) => {
        const panel = element('div', '', 'part');
        const list = element('dl', '', 'facts');
        list.append(...factNodes(fields(item)));
        panel.append(element('h4', heading(item, index)), list);
        return panel;
    }) : [element('p', '系统尚未提供该项信息。', 'notice')]));
}
function usage(value) {
    const group = element('div', '', 'metric');
    const meter = document.createElement('meter');
    meter.min = 0;
    meter.max = 100;
    meter.value = value;
    group.append(meter, element('span', percent(value)));
    return group;
}
function metric(value) {
    const cell = document.createElement('td');
    cell.append(usage(value));
    return cell;
}
function renderHardware(device) {
    const d = device.details || {};
    byId('device-title').textContent = device.name;
    byId('device-subtitle').textContent = (device.online ? '在线' : '离线 · 显示最后采样数据') +
        ' · 最近上报 ' + formatTime.format(device.seen * 1000);
    byId('legacy-notice').hidden = Boolean(d.agent_version && d.memory_modules);
    facts('system-facts', [
        ['电脑名称', d.hostname || device.name], ['设备 ID', device.id], ['操作系统', device.os],
        ['厂商 / 型号', [d.manufacturer, d.model].filter(Boolean).join(' / ')], ['序列号', d.serial],
        ['主板', [d.board_manufacturer, d.board_model].filter(Boolean).join(' / ')], ['BIOS 版本', d.bios_version],
        ['当前用户', d.logged_user], ['域 / 工作组', d.domain], ['系统架构', d.architecture],
        ['开机时长', uptime(d.uptime_seconds)], ['采集端版本', d.agent_version],
    ]);
    facts('hardware-facts', [
        ['CPU 型号', d.cpu_model], ['核心 / 线程', d.cpu_cores ? d.cpu_cores + ' 核 / ' + d.cpu_threads + ' 线程' : d.cpu_threads],
        ['标称频率', frequency(d.cpu_mhz)], ['系统报告频率', frequency(d.current_mhz)], ['CPU 占用', percent(device.cpu)],
        ['内存已用', bytes(d.memory_used) + ' / ' + bytes(d.memory_total)], ['内存可用', bytes(d.memory_available)],
        ['系统缓存', bytes(d.memory_cached)], ['提交使用 / 上限', bytes(d.commit_used) + ' / ' + bytes(d.commit_limit)],
        ['进程 / 线程', Number.isFinite(d.process_count) ? d.process_count + ' / ' + d.thread_count : undefined],
        ['句柄数量', d.handle_count],
    ]);
    byId('cpu-current').textContent = percent(device.cpu);
    byId('memory-current').textContent = percent(device.memory);
    byId('disk-current').textContent = Number.isFinite(d.disk_active) ? percent(d.disk_active) : '';
    byId('cpu-cores').replaceChildren(...((d.cpu_usage || []).length ? d.cpu_usage.map((value, index) => {
        const core = element('div', '', 'core');
        core.append(element('span', '逻辑 ' + (index + 1), 'sub'), usage(value));
        return core;
    }) : [element('p', '尚未上报逻辑处理器占用。', 'notice')]));
    const modules = d.memory_modules || [];
    byId('memory-summary').textContent = modules.length ? '已安装 ' + modules.length + ' 根 · 容量合计 ' +
        bytes(modules.reduce((sum, module) => sum + (module.capacity || 0), 0)) +
        (d.memory_slots ? ' · 系统报告插槽数 ' + d.memory_slots : '') : '升级采集端并重新采样后，可显示内存条资料。';
    parts('memory-modules', modules, (module, index) => module.slot || '内存条 ' + (index + 1), module => [
        ['容量', module.capacity ? bytes(module.capacity) : undefined], ['内存类型', module.type], ['标称速度', module.speed ? module.speed + ' MT/s' : undefined],
        ['配置速度', module.configured_speed ? module.configured_speed + ' MT/s' : undefined], ['厂商', module.manufacturer],
        ['型号', module.part_number], ['序列号', module.serial], ['Bank', module.bank],
    ]);
    parts('processors', d.processors || [], (processor, index) => processor.socket || '处理器 ' + (index + 1), processor => [
        ['型号', processor.name], ['核心 / 线程', processor.cores + ' / ' + processor.threads],
        ['最高标称频率', frequency(processor.max_mhz)], ['L2 缓存', processor.l2_kb ? bytes(processor.l2_kb * 1024) : undefined],
        ['L3 缓存', processor.l3_kb ? bytes(processor.l3_kb * 1024) : undefined],
        ['固件虚拟化', typeof processor.virtualization_enabled === 'boolean' ? (processor.virtualization_enabled ? '已启用' : '未启用') : undefined],
    ]);
    parts('physical-disks', d.physical_disks || [], disk => '磁盘 ' + disk.index + ' · ' + disk.model, disk => [
        ['容量', bytes(disk.capacity)], ['介质类型', disk.media_type], ['总线 / 接口', disk.bus_type || disk.interface],
        ['序列号', disk.serial], ['固件', disk.firmware], ['系统报告状态', disk.health || disk.status], ['分区数', disk.partitions],
    ]);
    parts('graphics', d.graphics || [], card => card.name, card => [
        ['驱动版本', card.driver], ['当前分辨率', card.width && card.height ? card.width + ' × ' + card.height : undefined],
        ['刷新率', card.refresh_hz ? card.refresh_hz + ' Hz' : undefined],
    ]);
    const disks = (d.disks || []).map(disk => {
        const block = element('div', '', 'disk');
        const head = element('div', '', 'disk-head');
        head.append(element('strong', disk.path), element('span', percent(disk.used_percent)));
        const meter = document.createElement('meter');
        meter.min = 0;
        meter.max = 100;
        meter.value = disk.used_percent;
        block.append(head, meter, element('span', '可用 ' + bytes(disk.free_bytes) + ' / 总计 ' +
            bytes(disk.total_bytes) + (disk.fstype ? ' · ' + disk.fstype : ''), 'sub'));
        return block;
    });
    byId('disks').replaceChildren(...(disks.length ? disks : [element('p', '未上报分区信息。', 'notice')]));
    const networks = (d.networks || []).map(network => {
        const block = element('div', '', 'network');
        const list = element('dl', '', 'facts');
        list.append(...factNodes([
            ['IPv4', (network.ipv4 || []).join(' · ')], ['MAC', network.mac],
            ['链路速率', network.speed_mbps ? network.speed_mbps + ' Mbps' : undefined],
            ['接收 / 发送', Number.isFinite(network.receive_rate) ?
                bytes(network.receive_rate) + '/s · ' + bytes(network.send_rate) + '/s' : '第二次采样后显示'],
            ['累计接收', bytes(network.received_bytes)], ['累计发送', bytes(network.sent_bytes)],
            ['接收 / 发送错误', Number.isFinite(network.receive_errors) ? network.receive_errors + ' / ' + network.send_errors : undefined],
        ]));
        block.append(element('h4', network.name), list);
        return block;
    });
    byId('networks').replaceChildren(...(networks.length ? networks : [element('p', '未上报网络信息。', 'notice')]));
}
function renderProcesses() {
    if (!selectedDevice) return;
    const view = byId('process-view').value;
    const sort = byId('process-sort').value;
    const rows = [...(selectedDevice.details?.[view] || [])];
    rows.sort((left, right) => sort === 'name' ? left.name.localeCompare(right.name, 'zh-CN') :
        (right[sort] ?? -1) - (left[sort] ?? -1));
    byId('process-title').textContent = view === 'applications' ? '应用占用' : '高占用进程';
    byId('process-id-heading').textContent = view === 'applications' ? '进程数' : 'PID';
    byId('process-status').textContent = rows.length ? '共 ' + rows.length + ' 项 · 采样于 ' +
        formatTime.format((selectedDevice.sampled_at || selectedDevice.seen) * 1000) +
        (sort === 'name' ? '' : ' · 占用最高的排在第一位') : '尚未收到进程数据，请更新该电脑的采集端。';
    byId('process-rows').replaceChildren(...rows.map((process, index) => {
        const row = element('tr', '', index === 0 && sort !== 'name' ? 'highest' : '');
        row.append(element('td', process.name, 'process-name'),
            element('td', view === 'applications' ? process.count : process.pid),
            element('td', percent(process.cpu)), element('td', bytes(process.working_set)), element('td', bytes(process.private_bytes)));
        return row;
    }));
}
function selectTab(name) {
    activeTab = name;
    for (const tab of document.querySelectorAll('[data-tab]')) {
        const selected = tab.dataset.tab === name;
        tab.setAttribute('aria-selected', String(selected));
        tab.tabIndex = selected ? 0 : -1;
        byId(tab.getAttribute('aria-controls')).hidden = !selected;
    }
    if (name === 'performance') requestAnimationFrame(renderCharts);
}
for (const tab of document.querySelectorAll('[data-tab]')) {
    tab.addEventListener('click', () => selectTab(tab.dataset.tab));
    tab.addEventListener('keydown', event => {
        if (!['ArrowLeft', 'ArrowRight'].includes(event.key)) return;
        event.preventDefault();
        const tabs = [...document.querySelectorAll('[data-tab]')];
        const index = (tabs.indexOf(tab) + (event.key === 'ArrowRight' ? 1 : -1) + tabs.length) % tabs.length;
        tabs[index].focus();
        selectTab(tabs[index].dataset.tab);
    });
}
function showDetails(device) {
    selectedDevice = device;
    renderHardware(device);
    renderProcesses();
    if (!byId('device-dialog').open) {
        byId('device-dialog').showModal();
        selectTab('performance');
    }
    loadHistory();
}
async function loadHistory() {
    if (!selectedDevice) return;
    const requestId = ++historyRequest;
    const range = byId('history-range').value;
    byId('history-status').textContent = '正在读取历史数据…';
    try {
        const response = await fetch('/api/history?id=' + encodeURIComponent(selectedDevice.id) + '&minutes=' + range,
            {signal: AbortSignal.timeout(8000)});
        if (!response.ok) throw new Error(response.status);
        const {samples} = await response.json();
        if (requestId !== historyRequest) return;
        historySamples = samples.sort((left, right) => left.sampled_at - right.sampled_at);
        byId('history-status').textContent = samples.length ? '范围内 ' + samples.length +
            ' 个采样点，长时间范围按时间段保留最近一个样本。断开的线段表示缺少采样。' : '这个时间范围暂无记录，采集后会自动更新。';
        byId('history-table').hidden = samples.length === 0;
        byId('history-rows').replaceChildren(...samples.slice(-30).reverse().map(sample => {
            const row = document.createElement('tr');
            row.append(element('td', formatTime.format(sample.sampled_at * 1000)), metric(sample.cpu), metric(sample.memory), metric(sample.disk));
            return row;
        }));
        renderCharts();
    } catch {
        if (requestId === historyRequest) byId('history-status').textContent = '暂时无法读取历史数据，请重试。';
    }
}
const chartDefinitions = [
    {id: 'cpu-chart', unit: '%', series: [{name: 'CPU', color: '#8bb5ff', read: sample => sample.cpu}]},
    {id: 'memory-chart', unit: '%', series: [{name: '内存', color: '#6fe0b0', read: sample => sample.memory}]},
    {id: 'disk-chart', unit: '%', series: [{name: '磁盘活动', color: '#c5a4ff', read: sample => sample.details?.disk_active}]},
    {id: 'disk-io-chart', unit: 'rate', series: [
        {name: '读取', color: '#8bb5ff', read: sample => sample.details?.disk_read_rate},
        {name: '写入', color: '#6fe0b0', read: sample => sample.details?.disk_write_rate},
    ]},
    {id: 'network-chart', unit: 'rate', series: [
        {name: '接收', color: '#8bb5ff', read: sample => sample.details?.network_receive_rate},
        {name: '发送', color: '#6fe0b0', read: sample => sample.details?.network_send_rate},
    ]},
];
function renderCharts() {
    if (activeTab !== 'performance' || !byId('device-dialog').open) return;
    chartDefinitions.forEach(drawChart);
}
function chartValue(value, definition) {
    if (!Number.isFinite(value)) return '未上报';
    return definition.unit === '%' ? value.toFixed(1) + '%' : bytes(value) + '/s';
}
function drawChart(definition) {
    const canvas = byId(definition.id);
    const size = canvas.getBoundingClientRect();
    if (size.width < 1) return;
    const ratio = Math.min(2, devicePixelRatio || 1);
    canvas.width = Math.round(size.width * ratio);
    canvas.height = Math.round(size.height * ratio);
    const context = canvas.getContext('2d');
    context.scale(ratio, ratio);
    const width = size.width;
    const height = size.height;
    const padding = {left: 62, right: 14, top: 14, bottom: 29};
    const plotWidth = width - padding.left - padding.right;
    const plotHeight = height - padding.top - padding.bottom;
    const end = Date.now() / 1000;
    const range = Number(byId('history-range').value) * 60;
    const start = end - range;
    const values = historySamples.flatMap(sample => definition.series.map(series => series.read(sample))).filter(Number.isFinite);
    const maximum = definition.unit === '%' ? 100 : Math.max(1, ...values) * 1.15;
    const x = time => padding.left + Math.max(0, Math.min(1, (time - start) / range)) * plotWidth;
    const y = value => padding.top + (1 - value / maximum) * plotHeight;
    context.font = '11px system-ui';
    context.textBaseline = 'middle';
    for (let tick = 0; tick <= 4; tick++) {
        const value = maximum * tick / 4;
        context.strokeStyle = '#2a3546';
        context.beginPath();
        context.moveTo(padding.left, y(value));
        context.lineTo(width - padding.right, y(value));
        context.stroke();
        context.fillStyle = '#a0aec0';
        context.textAlign = 'right';
        context.fillText(definition.unit === '%' ? Math.round(value) + '%' : bytes(value) + '/s', padding.left - 7, y(value));
    }
    for (let tick = 0; tick <= 3; tick++) {
        context.textAlign = tick === 0 ? 'left' : tick === 3 ? 'right' : 'center';
        context.fillText(shortTime.format((start + range * tick / 3) * 1000), padding.left + plotWidth * tick / 3, height - 10);
    }
    if (!values.length) {
        context.textAlign = 'center';
        context.fillText('等待该指标的采样数据', padding.left + plotWidth / 2, padding.top + plotHeight / 2);
    }
    const gapLimit = Math.max(90, range / 720 * 3);
    for (const series of definition.series) {
        context.strokeStyle = series.color;
        context.fillStyle = series.color;
        context.lineWidth = 2;
        context.beginPath();
        let lastTime = null;
        for (const sample of historySamples) {
            const value = series.read(sample);
            if (!Number.isFinite(value)) {
                lastTime = null;
                continue;
            }
            if (lastTime === null || sample.sampled_at - lastTime > gapLimit) context.moveTo(x(sample.sampled_at), y(value));
            else context.lineTo(x(sample.sampled_at), y(value));
            lastTime = sample.sampled_at;
        }
        context.stroke();
        if (historySamples.length === 1 && Number.isFinite(series.read(historySamples[0]))) {
            context.beginPath();
            context.arc(x(historySamples[0].sampled_at), y(series.read(historySamples[0])), 3, 0, Math.PI * 2);
            context.fill();
        }
    }
    canvas.setAttribute('aria-label', definition.series.map(series => series.name).join('、') + '折线图，' + historySamples.length + ' 个采样点');
    canvas.onpointermove = event => {
        if (!historySamples.length) return;
        const time = start + Math.max(0, Math.min(1, (event.clientX - canvas.getBoundingClientRect().left - padding.left) / plotWidth)) * range;
        const nearest = historySamples.reduce((best, sample) => Math.abs(sample.sampled_at - time) < Math.abs(best.sampled_at - time) ? sample : best);
        const tip = canvas.parentElement.querySelector('.chart-tip');
        tip.textContent = formatTime.format(nearest.sampled_at * 1000) + '\n' +
            definition.series.map(series => series.name + ' ' + chartValue(series.read(nearest), definition)).join('\n');
        tip.hidden = false;
    };
    canvas.onpointerleave = () => { canvas.parentElement.querySelector('.chart-tip').hidden = true; };
}
const chartObserver = new ResizeObserver(() => renderCharts());
for (const definition of chartDefinitions) chartObserver.observe(byId(definition.id));
function render() {
    const online = devices.filter(device => device.online).length;
    byId('total').textContent = devices.length;
    byId('online').textContent = online;
    byId('offline').textContent = devices.length - online;
    const query = byId('search').value.trim().toLowerCase();
    const filter = byId('filter').value;
    const matches = devices.filter(device => [device.name, device.os, device.id, ...addresses(device)]
        .some(value => value.toLowerCase().includes(query)) && (filter === 'all' || device.online === (filter === 'online')));
    byId('table').hidden = matches.length === 0;
    byId('empty').hidden = matches.length !== 0;
    byId('empty').textContent = devices.length ? '没有符合筛选条件的电脑。' : '暂无设备。启动采集端后，设备会自动显示。';
    byId('rows').replaceChildren(...matches.map(device => {
        const row = document.createElement('tr');
        const name = element('td', '', 'name-cell');
        const button = element('button', device.name, 'link');
        button.addEventListener('click', () => showDetails(device));
        name.append(button, element('span', device.details?.cpu_model || device.os, 'sub'));
        const cells = [element('td', device.online ? '在线' : '离线', device.online ? 'online' : 'offline'),
            element('td', addresses(device).join(' / ') || '未上报'), metric(device.cpu), metric(device.memory), metric(device.disk),
            element('td', formatTime.format(device.seen * 1000), 'muted')];
        cells.forEach((cell, index) => cell.dataset.label = ['状态', 'IP 地址', 'CPU', '内存', '监控盘空间', '最近上报'][index]);
        row.append(name, ...cells);
        return row;
    }));
    if (selectedDevice) {
        const latest = devices.find(device => device.id === selectedDevice.id);
        const changed = latest && latest.sampled_at !== selectedDevice.sampled_at;
        selectedDevice = latest || selectedDevice;
        if (byId('remote-dialog').open) renderRemoteStatus(selectedDevice);
        if (byId('device-dialog').open) {
            renderHardware(selectedDevice);
            renderProcesses();
            if (changed) loadHistory();
        }
    }
}
let remoteEnabled = false;
let remoteStatusKnown = false;

function renderRemoteStatus(device) {
    const details = device.details || {};
    let state = '采集端已连接，可以发起协助。';
    if (!remoteStatusKnown) state = '正在读取主控远程设置…';
    else if (!remoteEnabled) state = '请在主控窗口启用网页远程协助与局域网唤醒，再重启收集服务。';
    else if (!device.online) state = '电脑离线，请确认采集端正在运行。';
    else if (!details.assist_enabled) state = '请在被控电脑的采集端勾选“启用网页远程协助”。';
    else if (!device.assist_connected) state = '采集端尚未连接协助通道，请检查采集端的主控地址和端口。';
    byId('remote-assist-status').textContent = state;
    byId('assist-button').disabled = !remoteStatusKnown || !remoteEnabled || !device.online ||
        !details.assist_enabled || !device.assist_connected;

    const rdp = details.rdp;
    let rdpStatus = '暂无 Windows 远程桌面状态。可在被控电脑的系统设置中检查。';
    if (rdp && !device.online) rdpStatus = '电脑离线，以下端口来自上次上报。';
    else if (rdp && !rdp.enabled) rdpStatus = '被控端的 Windows 远程桌面未启用。';
    else if (rdp?.listening) rdpStatus = '被控端本机可连接端口 ' + rdp.port + '。跨电脑连接仍取决于网络和防火墙。';
    else if (rdp) rdpStatus = 'Windows 已启用远程桌面，但被控端本机未连通端口 ' + rdp.port + '。';
    if (!addresses(device).length) rdpStatus += ' 设备尚未上报目标 IP。';
    byId('remote-status').textContent = rdpStatus;
    byId('remote-download').disabled = !addresses(device).length;

    byId('remote-wake-panel').hidden = !details.wake_enabled;
    byId('remote-wake').disabled = !remoteStatusKnown || !remoteEnabled || device.online || !byId('remote-mac').options.length;
}
byId('remote-button').addEventListener('click', async () => {
    const device = selectedDevice;
    byId('remote-address').replaceChildren(...addresses(device).map(ip => new Option(ip, ip)));
    byId('remote-port').value = device.details?.rdp?.port ?? 3389;
    const nics = (device.details?.networks || []).filter(nic => /^(?:[0-9a-f]{2}[:-]){5}[0-9a-f]{2}$/i.test(nic.mac));
    byId('remote-mac').replaceChildren(...nics.map(nic => new Option(nic.name + ' · ' + nic.mac, nic.mac)));
    byId('remote-wake-status').textContent = '';
    remoteStatusKnown = false;
    renderRemoteStatus(device);
    byId('remote-dialog').showModal();
    try {
        const response = await fetch('/api/assist/token', {signal: AbortSignal.timeout(5000)});
        if (!response.ok) throw new Error();
        const token = await response.json();
        csrf = token.csrf;
        remoteEnabled = token.enabled;
        remoteStatusKnown = true;
        if (selectedDevice?.id === device.id) renderRemoteStatus(selectedDevice);
    } catch {
        byId('remote-assist-status').textContent = '无法读取主控远程设置，请关闭后重试。';
    }
});
byId('remote-rdp-form').addEventListener('submit', event => {
    event.preventDefault();
    const ip = byId('remote-address').value;
    const port = byId('remote-port').valueAsNumber;
    if (!addresses(selectedDevice).includes(ip) || !/^(\d{1,3}\.){3}\d{1,3}$/.test(ip) ||
        !Number.isInteger(port) || port < 1 || port > 65535) return;
    const content = 'full address:s:' + ip + ':' + port + '\r\nprompt for credentials:i:1\r\nauthentication level:i:2\r\n';
    const url = URL.createObjectURL(new Blob([content], {type: 'application/x-rdp'}));
    const link = element('a', '');
    link.href = url;
    link.download = 'LanPCMonitor-' + ip + '-' + port + '.rdp';
    document.body.append(link);
    link.click();
    link.remove();
    setTimeout(() => URL.revokeObjectURL(url), 10000);
});
byId('remote-wake').addEventListener('click', async () => {
    const device = selectedDevice;
    const button = byId('remote-wake');
    button.disabled = true;
    const status = byId('remote-wake-status');
    status.textContent = '正在发送唤醒请求…';
    try {
        await assistPost('wake', {id: device.id, mac: byId('remote-mac').value});
        status.textContent = '主控已发送唤醒包。请等待电脑启动和采集端重新上线。';
    } catch (error) {
        status.textContent = error.message;
    } finally {
        if (selectedDevice?.id === device.id) renderRemoteStatus(selectedDevice);
    }
});
byId('search').addEventListener('input', () => { if (devices) render(); });
byId('filter').addEventListener('change', () => { if (devices) render(); });
byId('process-view').addEventListener('change', renderProcesses);
byId('process-sort').addEventListener('change', renderProcesses);
byId('history-range').addEventListener('change', loadHistory);
byId('reload-history').addEventListener('click', loadHistory);
async function refresh() {
    try {
        const response = await fetch('/api/devices', {signal: AbortSignal.timeout(5000)});
        if (!response.ok) throw new Error(response.status);
        ({devices} = await response.json());
        render();
        byId('sync').textContent = '更新于 ' + new Date().toLocaleTimeString('zh-CN');
    } catch {
        byId('sync').textContent = devices ? '连接中断 · 显示上次读取的状态' : '暂时无法连接 · 正在重试';
    } finally {
        setTimeout(refresh, 5000);
    }
}
refresh();
