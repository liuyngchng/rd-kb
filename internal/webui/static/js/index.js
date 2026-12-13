// rd-kb 控制台逻辑：API Key 管理 / MCP 配置生成 / 用户管理（管理员）。
(function () {
    const $ = (id) => document.getElementById(id);

    let currentUser = null;
    let lastCreatedKey = null; // { name, api_key }
    let lastMcpConfig = null;

    // 完整 API Key 长度：sk- (3) + 48 位 hex = 51 字符（等宽字体下固定宽度）。
    const KEY_FULL_LEN = 51;

    // 生成掩码显示：sk- + 前若干字符 + * 填充到固定长度，保证图标位置不随展开/隐藏移动。
    function maskKey(prefix, fullLen) {
        const shown = prefix || 'sk-';
        if (shown.length >= fullLen) return shown.slice(0, fullLen);
        return shown + '*'.repeat(fullLen - shown.length);
    }

    // ---- 工具 ----
    function toast(msg, type) {
        const el = $('toast');
        el.textContent = msg;
        el.className = 'cfg-toast ' + (type || 'success');
        el.style.display = 'block';
        clearTimeout(el._timer);
        el._timer = setTimeout(() => { el.style.display = 'none'; }, 3000);
    }

    async function api(method, path, body) {
        const opts = { method, headers: {} };
        if (body !== undefined) {
            opts.headers['Content-Type'] = 'application/json';
            opts.body = JSON.stringify(body);
        }
        const res = await fetch(path, opts);
        let data = {};
        try { data = await res.json(); } catch (_) {}
        if (!res.ok) throw new Error(data.error || ('请求失败: ' + res.status));
        return data;
    }

    function escapeHtml(s) {
        return String(s == null ? '' : s)
            .replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
            .replace(/"/g, '&quot;').replace(/'/g, '&#39;');
    }

    function fmtTime(t) {
        if (!t) return '-';
        return String(t).replace('T', ' ').slice(0, 19);
    }

    window.togglePwd = function (el) {
        const input = el.parentElement.querySelector('input');
        const isPwd = input.type === 'password';
        input.type = isPwd ? 'text' : 'password';
        el.className = isPwd ? 'fas fa-eye-slash pwd-eye' : 'fas fa-eye pwd-eye';
    };

    // ---- 侧栏 ----
    function buildSidebar(isAdmin) {
        const tabs = [
            { id: 'keys', icon: 'fa-key', label: 'API Key' },
            { id: 'mcp', icon: 'fa-plug', label: 'MCP 配置' },
        ];
        if (isAdmin) {
            tabs.push({ id: 'users', icon: 'fa-users', label: '用户管理' });
        }
        const nav = $('cfgSidebar');
        nav.innerHTML = tabs.map((t) =>
            `<div class="cfg-tab" data-tab="${t.id}" onclick="switchTab('${t.id}')"><i class="fas ${t.icon}"></i> ${t.label}</div>`
        ).join('');
    }

    window.switchTab = function (id) {
        document.querySelectorAll('.cfg-tab').forEach((el) =>
            el.classList.toggle('active', el.dataset.tab === id));
        document.querySelectorAll('.cfg-section').forEach((el) =>
            el.classList.toggle('active', el.id === 'section-' + id));
        if (id === 'keys') loadKeys();
        if (id === 'users') loadUsers();
    };

    // ---- 登录态检查 ----
    async function init() {
        try {
            currentUser = await api('GET', '/api/web/me');
        } catch (_) {
            location.href = '/login';
            return;
        }

        if (currentUser.must_change_pwd) {
            location.href = '/login';
            return;
        }

        $('headerUser').textContent = currentUser.username + ' · ' + (currentUser.role === 'admin' ? '管理员' : '普通用户');
        buildSidebar(currentUser.role === 'admin');
        switchTab('keys');
    }

    window.doLogout = async function () {
        try { await api('POST', '/api/web/logout'); } catch (_) {}
        location.href = '/login';
    };

    // ---- API Key ----
    async function loadKeys() {
        const tbody = $('keysTbody');
        try {
            const data = await api('GET', '/api/web/keys');
            const keys = data.data || [];
            if (keys.length === 0) {
                tbody.innerHTML = '<tr><td colspan="6" style="text-align:center;color:#999;">暂无 Key，点击上方创建</td></tr>';
                return;
            }
            tbody.innerHTML = keys.map((k, i) => `
                <tr>
                    <td class="col-seq">${i + 1}</td>
                    <td>${escapeHtml(k.name) || '-'}</td>
                    <td class="col-key">
                        <span class="key-text" id="key-${k.id}">${escapeHtml(maskKey(k.key_prefix, KEY_FULL_LEN))}</span>
                        <button class="cfg-btn-sm key-btn" onclick="toggleRevealKey(${k.id})" title="查看明文">
                            <i class="fas fa-eye"></i>
                        </button>
                        <button class="cfg-btn-sm key-btn" onclick="copyKeyText(${k.id})" title="复制明文">
                            <i class="fas fa-copy"></i>
                        </button>
                    </td>
                    <td>${k.revoked
                        ? '<span class="badge badge-revoked">已吊销</span>'
                        : '<span class="badge badge-active">有效</span>'}</td>
                    <td class="col-date">${fmtTime(k.created_at)}</td>
                    <td class="col-action">
                        ${k.revoked ? ''
                            : `<button class="cfg-btn-danger-sm" onclick="revokeKey(${k.id})" title="吊销"><i class="fas fa-ban"></i></button>`}
                    </td>
                </tr>`).join('');
        } catch (e) {
            tbody.innerHTML = `<tr><td colspan="6" style="text-align:center;color:#c62828;">${escapeHtml(e.message)}</td></tr>`;
        }
    }

    // 查看 key 明文（点击眼睛）：第一次点击拉取并显示，再点收起。
    // 展开显示完整 51 字符 key，收起用 * 填充回固定长度，图标位置不移动。
    window.toggleRevealKey = async function (id) {
        const span = $('key-' + id);
        if (span.dataset.revealed === '1') {
            span.textContent = maskKey(span.dataset.prefix, KEY_FULL_LEN);
            span.removeAttribute('title');
            delete span.dataset.revealed;
            return;
        }
        try {
            const data = await api('GET', '/api/web/keys/' + id + '/reveal');
            span.dataset.fullKey = data.api_key;
            span.dataset.prefix = data.api_key.slice(0, 12);
            span.textContent = data.api_key; // 完整 key，恰好 51 字符
            span.title = data.api_key;
            span.dataset.revealed = '1';
        } catch (e) {
            toast(e.message, 'error');
        }
    };

    // 复制 key 明文：优先用已缓存的完整明文，没有则先拉取。
    window.copyKeyText = async function (id) {
        const span = $('key-' + id);
        try {
            let full = span.dataset.fullKey;
            if (!full) {
                const data = await api('GET', '/api/web/keys/' + id + '/reveal');
                full = data.api_key;
                span.dataset.fullKey = full;
            }
            await navigator.clipboard.writeText(full);
            toast('已复制');
        } catch (e) {
            toast(e.message || '复制失败', 'error');
        }
    };

    window.createKey = async function () {
        const name = $('newKeyName').value.trim();
        try {
            const data = await api('POST', '/api/web/keys', { name });
            lastCreatedKey = { name: data.name, api_key: data.api_key };
            $('keyModalName').textContent = data.name || '-';
            $('keyModalValue').textContent = data.api_key;
            $('keyModal').classList.add('show');
            $('newKeyName').value = '';
            loadKeys();
        } catch (e) {
            toast(e.message, 'error');
        }
    };

    window.revokeKey = async function (id) {
        if (!confirm('确认吊销该 Key？吊销后使用它的 MCP 客户端将无法连接。')) return;
        try {
            await api('DELETE', '/api/web/keys/' + id);
            toast('已吊销');
            loadKeys();
        } catch (e) {
            toast(e.message, 'error');
        }
    };

    window.copyKey = async function () {
        try {
            await navigator.clipboard.writeText(lastCreatedKey.api_key);
            toast('已复制');
        } catch (_) {
            toast('复制失败，请手动复制', 'error');
        }
    };

    window.closeKeyModal = function () {
        $('keyModal').classList.remove('show');
    };

    window.fromKeyModalToMcp = function () {
        closeKeyModal();
        $('mcpApiKey').value = lastCreatedKey.api_key;
        switchTab('mcp');
        generateMcpConfig();
    };

    // ---- MCP 配置 ----
    window.generateMcpConfig = async function () {
        const apiKey = $('mcpApiKey').value.trim();
        if (!apiKey) {
            toast('请先粘贴 API Key', 'error');
            return;
        }
        try {
            const cfg = await api('POST', '/api/web/mcp-config', { api_key: apiKey });
            lastMcpConfig = cfg;
            const box = document.createElement('div');
            box.className = 'mcp-config-box';
            box.textContent = JSON.stringify(cfg, null, 2);
            const result = $('mcpConfigResult');
            result.innerHTML = '';
            result.appendChild(box);
            $('downloadMcpBtn').style.display = 'inline-flex';
            toast('配置已生成');
        } catch (e) {
            toast(e.message, 'error');
        }
    };

    window.downloadMcpConfig = function () {
        if (!lastMcpConfig) return;
        const blob = new Blob([JSON.stringify(lastMcpConfig, null, 2)], { type: 'application/json' });
        const url = URL.createObjectURL(blob);
        const a = document.createElement('a');
        a.href = url;
        a.download = 'rd-kb-mcp-config.json';
        a.click();
        URL.revokeObjectURL(url);
    };

    // ---- 用户管理 ----
    async function loadUsers() {
        const tbody = $('usersTbody');
        try {
            const data = await api('GET', '/api/web/users');
            const users = data.data || [];
            if (users.length === 0) {
                tbody.innerHTML = '<tr><td colspan="5" style="text-align:center;color:#999;">暂无用户</td></tr>';
                return;
            }
            tbody.innerHTML = users.map((u, i) => `
                <tr>
                    <td class="col-seq">${i + 1}</td>
                    <td>${escapeHtml(u.username)}</td>
                    <td>${u.role === 'admin' ? '管理员' : '普通用户'}</td>
                    <td class="col-date">${fmtTime(u.created_at)}</td>
                    <td class="col-action">
                        ${u.username === 'admin' ? ''
                            : `<button class="cfg-btn-sm" onclick="toggleRole(${u.id}, '${u.role}')" style="margin-right:6px;">${u.role === 'admin' ? '降为普通' : '设为管理'}</button>
                               <button class="cfg-btn-danger-sm" onclick="deleteUser(${u.id}, '${escapeHtml(u.username)}')"><i class="fas fa-trash"></i></button>`}
                    </td>
                </tr>`).join('');
        } catch (e) {
            tbody.innerHTML = `<tr><td colspan="5" style="text-align:center;color:#c62828;">${escapeHtml(e.message)}</td></tr>`;
        }
    }

    window.addUser = async function () {
        const username = $('newUserName').value.trim();
        const password = $('newUserPwd').value;
        const role = $('newUserRole').value;
        if (!username || !password) {
            toast('用户名和密码不能为空', 'error');
            return;
        }
        try {
            await api('POST', '/api/web/users', { username, password, role });
            toast('用户已创建');
            $('newUserName').value = '';
            $('newUserPwd').value = '';
            loadUsers();
        } catch (e) {
            toast(e.message, 'error');
        }
    };

    window.toggleRole = async function (id, curRole) {
        const newRole = curRole === 'admin' ? 'user' : 'admin';
        try {
            await api('PATCH', '/api/web/users/' + id, { role: newRole });
            toast('角色已更新');
            loadUsers();
        } catch (e) {
            toast(e.message, 'error');
        }
    };

    window.deleteUser = async function (id, username) {
        if (!confirm('确认删除用户 ' + username + ' ？')) return;
        try {
            await api('DELETE', '/api/web/users/' + id);
            toast('用户已删除');
            loadUsers();
        } catch (e) {
            toast(e.message, 'error');
        }
    };

    // ---- 修改密码 ----
    window.openChangePwd = function () {
        $('changePwdModal').classList.add('show');
    };
    window.closeChangePwd = function () {
        $('changePwdModal').classList.remove('show');
        $('changePwdError').style.display = 'none';
    };

    $('changePwdForm').addEventListener('submit', async function (e) {
        e.preventDefault();
        const errBox = $('changePwdError');
        errBox.style.display = 'none';

        const oldPwd = $('curPwd').value;
        const newPwd = $('newPwd').value;
        const confirmPwd = $('confirmPwd').value;

        if (newPwd.length < 8) {
            errBox.textContent = '新密码至少 8 位';
            errBox.style.display = 'block';
            return;
        }
        if (newPwd !== confirmPwd) {
            errBox.textContent = '两次输入的密码不一致';
            errBox.style.display = 'block';
            return;
        }

        try {
            await api('POST', '/api/web/change-password', { old_password: oldPwd, new_password: newPwd });
            toast('密码已修改');
            closeChangePwd();
            $('changePwdForm').reset();
        } catch (err) {
            errBox.textContent = err.message;
            errBox.style.display = 'block';
        }
    });

    init();
})();
