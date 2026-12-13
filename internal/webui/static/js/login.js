// rd-kb 登录页逻辑：登录 + 首次登录强制改密。
(function () {
    const $ = (id) => document.getElementById(id);

    function showError(msg) {
        const box = $('loginError');
        $('loginErrorMsg').textContent = msg;
        box.style.display = 'flex';
    }
    function hideError() {
        $('loginError').style.display = 'none';
    }

    // 密码可见性切换
    window.togglePwd = function (el) {
        const input = el.parentElement.querySelector('input');
        const isPwd = input.type === 'password';
        input.type = isPwd ? 'text' : 'password';
        el.className = isPwd ? 'fas fa-eye-slash pwd-eye' : 'fas fa-eye pwd-eye';
    };

    // 已登录则直接跳转
    (async function () {
        try {
            const res = await fetch('/api/web/me');
            if (res.ok) {
                const me = await res.json();
                if (me.must_change_pwd) {
                    $('forcePwdModal').style.display = 'flex';
                } else {
                    location.href = '/static/index.html';
                }
            }
        } catch (_) {}
    })();

    // 登录
    $('loginForm').addEventListener('submit', async function (e) {
        e.preventDefault();
        hideError();

        const username = $('userName').value.trim();
        const password = $('userPwd').value;

        const res = await fetch('/api/web/login', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ username, password }),
        });
        const data = await res.json();

        if (!res.ok) {
            showError(data.error || '登录失败');
            return;
        }

        if (data.must_change_pwd) {
            $('forcePwdModal').style.display = 'flex';
        } else {
            location.href = '/static/index.html';
        }
    });

    // 强制改密
    $('forcePwdForm').addEventListener('submit', async function (e) {
        e.preventDefault();
        const errBox = $('forcePwdError');
        errBox.style.display = 'none';

        const newPwd = $('forceNewPwd').value;
        const confirmPwd = $('forceConfirmPwd').value;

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

        const res = await fetch('/api/web/change-password', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ new_password: newPwd }),
        });
        const data = await res.json();

        if (!res.ok) {
            errBox.textContent = data.error || '修改失败';
            errBox.style.display = 'block';
            return;
        }

        location.href = '/static/index.html';
    });
})();
