// The notification bell and the "turn on for this device" controls.

function notifyBell() {
    return {
        open: false,
        unread: 0,
        items: [],
        start() {
            this.load();
            setInterval(() => { if (!document.hidden) this.load(); }, 30000);
            if ('serviceWorker' in navigator) navigator.serviceWorker.addEventListener('message', () => this.load());
        },
        async load() {
            try {
                const d = await api('GET', '/api/notifications');
                this.unread = d.unread;
                this.items = d.items;
            } catch (e) { /* keep the last list */ }
        },
        toggle() {
            this.open = !this.open;
            if (this.open) this.load();
        },
        async readAll() {
            if (!this.items.length) return;
            await api('POST', '/api/notifications/read', { up_to: this.items[0].id });
            this.load();
        },
        async openItem(n) {
            try { await api('POST', '/api/notifications/read', { id: n.id }); } catch (e) { /* still go there */ }
            window.location = n.url || '/notifications';
        },
    };
}

function pushKeyBytes(s) {
    const raw = atob(s.replace(/-/g, '+').replace(/_/g, '/'));
    return Uint8Array.from(raw, c => c.charCodeAt(0));
}

function pushDevice() {
    return {
        state: 'checking', // on, off, denied, insecure, ios, unsupported
        busy: false,
        message: '',
        failed: false,
        async start() {
            const ios = /iPhone|iPad|iPod/.test(navigator.userAgent);
            const installed = window.matchMedia('(display-mode: standalone)').matches || navigator.standalone;
            if (!window.isSecureContext) { this.state = 'insecure'; return; }
            if (!('serviceWorker' in navigator) || !('PushManager' in window) || !('Notification' in window)) {
                this.state = ios && !installed ? 'ios' : 'unsupported';
                return;
            }
            if (Notification.permission === 'denied') { this.state = 'denied'; return; }
            try {
                const reg = await navigator.serviceWorker.register('/sw.js');
                const sub = await reg.pushManager.getSubscription();
                this.state = sub && Notification.permission === 'granted' ? 'on' : 'off';
                // The hub may have forgotten this browser (restored backup, other account).
                if (this.state === 'on') await api('POST', '/api/push/subscribe', sub.toJSON());
            } catch (e) { this.state = 'off'; }
        },
        say(text, failed) { this.message = text; this.failed = !!failed; },
        async enable() {
            this.busy = true;
            this.say('');
            try {
                if (await Notification.requestPermission() !== 'granted') {
                    this.state = Notification.permission === 'denied' ? 'denied' : 'off';
                    return;
                }
                await navigator.serviceWorker.register('/sw.js');
                const reg = await navigator.serviceWorker.ready;
                const key = pushKeyBytes((await api('GET', '/api/push/key')).key);
                let sub = await reg.pushManager.getSubscription();
                // A subscription made with another hub key can't be reused.
                if (sub && sub.options.applicationServerKey && new Uint8Array(sub.options.applicationServerKey).join() !== key.join()) {
                    await sub.unsubscribe();
                    sub = null;
                }
                sub = sub || await reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: key });
                await api('POST', '/api/push/subscribe', sub.toJSON());
                window.location.reload();
            } catch (e) {
                this.say('Could not turn notifications on: ' + e.message, true);
            } finally { this.busy = false; }
        },
        async disable() {
            this.busy = true;
            try {
                const reg = await navigator.serviceWorker.ready;
                const sub = await reg.pushManager.getSubscription();
                if (sub) {
                    await api('POST', '/api/push/unsubscribe', { endpoint: sub.endpoint });
                    await sub.unsubscribe();
                }
                window.location.reload();
            } catch (e) {
                this.say(e.message, true);
            } finally { this.busy = false; }
        },
        async remove(id) {
            await api('POST', '/api/push/unsubscribe', { id });
            window.location.reload();
        },
        async test() {
            this.busy = true;
            try { this.say((await api('POST', '/api/push/test', {})).message); }
            catch (e) { this.say(e.message, true); }
            finally { this.busy = false; }
        },
    };
}

// Connecting a person's own Monita instance.
function monitaConnect() {
    return {
        open: false,
        useToken: false,
        needCode: false,
        busy: false,
        message: '',
        failed: false,
        form: { url: '', username: '', password: '', code: '', token: '' },
        say(text, failed) { this.message = text; this.failed = !!failed; },
        async connect() {
            this.busy = true;
            this.say('');
            const f = this.form;
            const body = this.useToken ? { url: f.url, token: f.token } : { url: f.url, username: f.username, password: f.password, code: f.code };
            try {
                await api('POST', '/api/monita/connect', body);
                window.location.reload();
            } catch (e) {
                this.needCode = this.needCode || !!(e.data && e.data.mfa);
                this.say(e.message, true);
            } finally { this.busy = false; }
        },
        async test() {
            this.busy = true;
            try { this.say((await api('POST', '/api/monita/test', {})).message); }
            catch (e) { this.say(e.message, true); }
            finally { this.busy = false; }
        },
        async disconnect() {
            if (!confirm('Stop sending your alerts to Monita? The channel and its history stay in Monita.')) return;
            await api('POST', '/api/monita/disconnect', {});
            window.location.reload();
        },
    };
}

// An optional ntfy topic for a person's alerts.
function ntfyConnect() {
    return {
        open: false,
        busy: false,
        message: '',
        failed: false,
        form: { url: 'https://ntfy.sh', topic: '', token: '' },
        say(text, failed) { this.message = text; this.failed = !!failed; },
        // Anyone who knows a topic on a public server can read it.
        randomTopic() { this.form.topic = 'lanhub-' + randomToken().slice(0, 24); },
        async connect() {
            this.busy = true;
            this.say('');
            try {
                await api('POST', '/api/ntfy/connect', this.form);
                window.location.reload();
            } catch (e) {
                this.say(e.message, true);
            } finally { this.busy = false; }
        },
        async test() {
            this.busy = true;
            try { this.say((await api('POST', '/api/ntfy/test', {})).message); }
            catch (e) { this.say(e.message, true); }
            finally { this.busy = false; }
        },
        async disconnect() {
            if (!confirm('Stop sending your alerts to ntfy?')) return;
            await api('POST', '/api/ntfy/disconnect', {});
            window.location.reload();
        },
    };
}
