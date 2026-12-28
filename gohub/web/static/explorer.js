// LANHub Explorer: panes and tabs over several machines. Alpine.js does the
// binding; explorer() is the component the page uses.

let paneSeq = 0;

const PAGE_OF_ROWS = 500; // rows drawn at once, so a huge folder stays quick

function explorer(machines, firstId, userId) {
    const sessionKey = 'lanhub.session.' + userId;
    const layoutsKey = 'lanhub.layouts.' + userId;
    const stored = (key, fallback) => { try { return JSON.parse(localStorage.getItem(key)) || fallback; } catch (e) { return fallback; } };
    const store = (key, value) => { try { localStorage.setItem(key, JSON.stringify(value)); } catch (e) { /* private window */ } };
    const isDir = e => e.type === 'dir' || e.type === 'drive';

    return Object.assign(explorerTools(userId), {
        machines,
        panes: [],
        activeId: null,
        renaming: null, // { paneId, path, value }
        dragging: null,
        dropTarget: null,
        menu: { open: false, x: 0, y: 0, paneId: null },
        clipboard: null, // { machineId, items, cut }
        undoStack: [],
        toast: null, // { text, canUndo, timer }
        busy: null, // text while a long job runs
        bin: { open: false, machineId: null, items: [], loading: false, error: null },
        bulk: { open: false, paneId: null, mode: 'replace', find: '', replace: '', prefix: '', suffix: '', base: '', start: 1, digits: 2 },
        layouts: stored(layoutsKey, []),
        layoutMenu: false,
        compare: { open: false, on: false, running: false, a: null, b: null, deep: false, marks: {}, list: [], note: '' },
        help: false,
        previewUrl: null,
        previewName: null,
        previewKind: 'frame',
        previewVideo: null, // { machineId, path } while the LANHub player is open
        previewStep: 0,
        global: { query: '', searching: false, searched: false, results: [], failures: [], partial: false, pending: [] },

        init() {
            const known = id => this.machines.some(m => m.id === id);
            const saved = stored(sessionKey, []).filter(p => known(p.machineId));
            if (saved.length) {
                for (const p of saved) this.addPane(p.machineId, p);
                if (firstId && known(firstId) && !this.panes.some(p => p.machineId === firstId)) this.addPane(firstId);
            } else {
                const order = [...this.machines].sort((a, b) => (b.id === firstId) - (a.id === firstId));
                for (const m of order) this.addPane(m.id);
            }
            const first = this.panes.find(p => p.machineId === firstId) || this.panes[0];
            this.activeId = first ? first.id : null;
        },

        // -- panes, tabs, layouts --
        machine(pane) { return (pane && this.machines.find(m => m.id === pane.machineId)) || {}; },
        sep(pane) { return this.machine(pane).os === 'windows' ? '\\' : '/'; },
        root(pane) { return this.machine(pane).os === 'windows' ? 'C:\\' : '/'; },
        paneById(id) { return this.panes.find(p => p.id === id); },
        active() { return this.paneById(this.activeId) || this.panes[0] || null; },
        canChange(pane) { return !!pane && !!this.machine(pane).canWrite && !pane.zip; },

        addPane(machineId, saved) {
            saved = saved || {};
            const tabs = (saved.tabs && saved.tabs.length ? saved.tabs : [null]).map(path => ({ path }));
            const tab = Math.min(saved.tab || 0, tabs.length - 1);
            const pane = {
                id: 'p' + (++paneSeq), machineId, tabs, tab, path: tabs[tab].path, zip: null, entries: [],
                sort: saved.sort || 'name', dir: saved.dir || 'asc', showHidden: !!saved.showHidden, view: saved.view || 'list',
                selected: [], anchor: null, cursor: null, limit: PAGE_OF_ROWS, seq: 0,
                error: null, loading: false, uploading: null,
                search: { query: '', results: null, loading: false },
            };
            this.panes.push(pane);
            // Work on Alpine's reactive copy, or later changes won't redraw.
            const live = this.panes[this.panes.length - 1];
            this.activeId = live.id;
            this.load(live);
            this.saveSession();
            return live;
        },
        closePane(pane) {
            this.panes = this.panes.filter(p => p.id !== pane.id);
            this.stopCompare();
            this.saveSession();
        },
        snapshot() {
            return this.panes.map(p => ({
                machineId: p.machineId, tabs: p.tabs.map((t, i) => i === p.tab ? p.path : t.path), tab: p.tab,
                sort: p.sort, dir: p.dir, showHidden: p.showHidden, view: p.view,
            }));
        },
        saveSession() { store(sessionKey, this.snapshot()); },
        saveLayout() {
            const name = (prompt('Name this layout') || '').trim();
            if (!name) return;
            this.layouts = this.layouts.filter(l => l.name !== name).concat([{ name, panes: this.snapshot() }]);
            store(layoutsKey, this.layouts);
        },
        applyLayout(layout) {
            this.layoutMenu = false;
            this.stopCompare();
            this.panes = [];
            for (const p of layout.panes) if (this.machines.some(m => m.id === p.machineId)) this.addPane(p.machineId, p);
            this.saveSession();
        },
        removeLayout(layout) {
            this.layouts = this.layouts.filter(l => l.name !== layout.name);
            store(layoutsKey, this.layouts);
        },
        tabLabel(pane, i) {
            const path = i === pane.tab ? pane.path : pane.tabs[i].path;
            if (path === null) return 'Drives';
            const parts = path.split(this.sep(pane)).filter(Boolean);
            return parts.length ? parts[parts.length - 1] : '/';
        },
        newTab(pane, path) {
            pane.tabs[pane.tab].path = pane.path;
            pane.tabs.push({ path: path === undefined ? pane.path : path });
            this.showTab(pane, pane.tabs.length - 1, true);
        },
        showTab(pane, i, leaving) {
            if (!leaving) {
                if (i === pane.tab) return;
                pane.tabs[pane.tab].path = pane.path;
            }
            pane.tab = i;
            this.navigate(pane, pane.tabs[i].path);
        },
        closeTab(pane, i) {
            if (pane.tabs.length < 2) return;
            pane.tabs[pane.tab].path = pane.path;
            const wasCurrent = i === pane.tab;
            pane.tabs.splice(i, 1);
            if (i < pane.tab) pane.tab--;
            if (wasCurrent) {
                pane.tab = Math.min(i, pane.tabs.length - 1);
                this.navigate(pane, pane.tabs[pane.tab].path);
            }
            this.saveSession();
        },

        // -- listing --
        async load(pane) {
            // Only the newest request may fill the pane: a slow reply for a
            // folder already left must not replace the one on screen.
            const seq = ++pane.seq;
            pane.loading = true;
            let url = '/api/machines/' + pane.machineId;
            if (pane.zip) url += '/zip?' + new URLSearchParams({ path: pane.zip.file, inner: pane.zip.inner });
            else url += '/list' + (pane.path === null ? '' : '?path=' + encodeURIComponent(pane.path));
            let entries = [], error = null;
            try {
                entries = (await api('GET', url)).entries || [];
                if (pane.zip) for (const e of entries) e.hidden = e.name.startsWith('.');
            } catch (e) { error = e.message; }
            if (seq !== pane.seq) return;
            pane.entries = entries;
            pane.error = error;
            pane.loading = false;
            const here = new Set(entries.map(e => e.path));
            pane.selected = pane.selected.filter(p => here.has(p));
        },
        go(pane, path, zip) {
            pane.path = path;
            pane.zip = zip;
            pane.entries = [];
            pane.selected = [];
            pane.anchor = pane.cursor = null;
            pane.limit = PAGE_OF_ROWS;
            pane.search.results = null;
            this.renaming = null;
            if (this.compare.on && (pane.id === this.compare.a || pane.id === this.compare.b)) this.stopCompare();
            this.load(pane);
            this.saveSession();
        },
        navigate(pane, path) { this.go(pane, path, null); },
        openZip(pane, file) { this.go(pane, pane.path, { file, inner: '' }); },
        parentOf(pane, path) {
            const sep = this.sep(pane);
            let t = path.endsWith(sep) ? path.slice(0, -1) : path;
            const i = t.lastIndexOf(sep);
            if (i < 0) return null;
            if (i === 0) return t.length > 1 && sep === '/' ? '/' : null;
            return t.slice(0, i + 1);
        },
        up(pane) {
            if (pane.zip) {
                if (!pane.zip.inner) return this.navigate(pane, pane.path);
                const i = pane.zip.inner.lastIndexOf('/');
                return this.go(pane, pane.path, { file: pane.zip.file, inner: i < 0 ? '' : pane.zip.inner.slice(0, i) });
            }
            if (pane.path) this.navigate(pane, this.parentOf(pane, pane.path));
        },
        crumbs(pane) {
            const out = [];
            if (pane.path !== null) {
                const sep = this.sep(pane);
                const segs = pane.path.split(sep).filter(s => s !== '');
                let running = sep === '\\' ? '' : '/';
                segs.forEach((seg, i) => {
                    running = (i === 0 && sep === '\\') ? seg + sep : running + seg + sep;
                    const path = running;
                    out.push({ key: path, label: seg, go: () => this.navigate(pane, path) });
                });
            }
            if (pane.zip) {
                const file = pane.zip.file;
                const name = file.split(this.sep(pane)).pop();
                out.push({ key: 'zip', label: name, go: () => this.openZip(pane, file) });
                let inner = '';
                for (const seg of pane.zip.inner.split('/').filter(Boolean)) {
                    inner = inner ? inner + '/' + seg : seg;
                    const to = inner;
                    out.push({ key: 'zip:' + to, label: seg, go: () => this.go(pane, pane.path, { file, inner: to }) });
                }
            }
            return out;
        },
        visible(pane) {
            const list = pane.showHidden ? [...pane.entries] : pane.entries.filter(e => !e.hidden);
            const dir = pane.dir === 'asc' ? 1 : -1;
            list.sort((a, b) => {
                if (isDir(a) !== isDir(b)) return isDir(a) ? -1 : 1;
                if (pane.sort === 'size') return ((a.size ?? -1) - (b.size ?? -1)) * dir;
                if (pane.sort === 'modified') return String(a.modified || '').localeCompare(String(b.modified || '')) * dir;
                return a.name.localeCompare(b.name, undefined, { sensitivity: 'base', numeric: true }) * dir;
            });
            return list;
        },
        sortBy(pane, col) {
            if (pane.sort === col) pane.dir = pane.dir === 'asc' ? 'desc' : 'asc';
            else { pane.sort = col; pane.dir = 'asc'; }
            this.saveSession();
        },

        // -- selecting --
        isSelected(pane, entry) { return pane.selected.includes(entry.path); },
        selectedEntries(pane) {
            const chosen = new Set(pane.selected);
            return this.visible(pane).filter(e => chosen.has(e.path));
        },
        // movable are the selected items that can be changed: not drives.
        movable(pane) { return this.selectedEntries(pane).filter(e => e.type !== 'drive'); },
        select(pane, entry, event) {
            this.activeId = pane.id;
            const list = this.visible(pane).map(e => e.path);
            if (event && event.shiftKey && pane.anchor && list.includes(pane.anchor)) {
                const a = list.indexOf(pane.anchor), b = list.indexOf(entry.path);
                pane.selected = list.slice(Math.min(a, b), Math.max(a, b) + 1);
            } else if (event && (event.ctrlKey || event.metaKey)) {
                pane.selected = this.isSelected(pane, entry) ? pane.selected.filter(p => p !== entry.path) : pane.selected.concat(entry.path);
                pane.anchor = entry.path;
            } else {
                pane.selected = [entry.path];
                pane.anchor = entry.path;
            }
            pane.cursor = entry.path;
        },
        selectAll(pane) { pane.selected = this.visible(pane).map(e => e.path); },
        clearSelection(pane) { pane.selected = []; pane.anchor = pane.cursor = null; },
        isZip(entry) { return entry.type === 'file' && entry.name.toLowerCase().endsWith('.zip'); },
        open(pane, entry) {
            if (!entry) return;
            if (isDir(entry)) {
                if (pane.zip) return this.go(pane, pane.path, { file: pane.zip.file, inner: entry.path });
                return this.navigate(pane, entry.path);
            }
            if (!pane.zip && this.isZip(entry)) return this.openZip(pane, entry.path);
            this.openPreview(pane, entry);
        },

        // -- context menu --
        showMenu(pane, entry, event) {
            this.activeId = pane.id;
            if (entry && !this.isSelected(pane, entry)) this.select(pane, entry);
            if (!entry) this.clearSelection(pane);
            this.menu = { open: true, x: Math.min(event.clientX, window.innerWidth - 220), y: event.clientY, paneId: pane.id };
            // Once drawn, pull it up if it would run off the bottom.
            this.$nextTick(() => {
                const el = this.$refs.menu;
                if (el) this.menu.y = Math.max(8, Math.min(this.menu.y, window.innerHeight - el.offsetHeight - 8));
            });
        },
        menuItems() {
            const pane = this.paneById(this.menu.paneId);
            if (!pane) return [];
            const chosen = this.selectedEntries(pane);
            const movable = chosen.filter(e => e.type !== 'drive');
            const one = chosen.length === 1 ? chosen[0] : null;
            const write = this.machine(pane).canWrite;
            const items = [];
            const add = (label, run, extra) => items.push(Object.assign({ label, run }, extra));
            if (one) add('Open', () => this.open(pane, one), { key: 'Enter' });
            if (one && isDir(one) && !pane.zip) add('Open in new tab', () => this.newTab(pane, one.path));
            if (one && one.type === 'file') {
                add('Preview', () => this.openPreview(pane, one), { key: 'Space' });
                add('Download', () => this.download(pane, one));
            }
            if (pane.zip) {
                if (chosen.length) add('Extract', () => this.extract(pane, chosen.map(e => e.path)));
                add('Extract all', () => this.extract(pane, []));
                return items;
            }
            if (movable.length && write) {
                add('Cut', () => this.copyToClipboard(pane, true), { key: 'Ctrl+X' });
            }
            if (movable.length) add('Copy', () => this.copyToClipboard(pane, false), { key: 'Ctrl+C' });
            if (write && this.clipboard && pane.path !== null) add('Paste', () => this.paste(pane), { key: 'Ctrl+V' });
            if (write && movable.length) {
                add(movable.length > 1 ? 'Rename ' + movable.length + ' items…' : 'Rename', () => this.startRenameSelected(pane), { key: 'F2' });
                add('Compress to ZIP…', () => this.compress(pane), { disabled: pane.path === null });
                if (one && this.isZip(one)) add('Extract to folder', () => this.extractWhole(pane, one));
                add('Delete', () => this.remove(pane), { key: 'Del', danger: true });
                add('Delete permanently…', () => this.remove(pane, true), { key: 'Shift+Del', danger: true });
            }
            if (write && pane.path !== null && !movable.length) add('New folder', () => this.mkdir(pane));
            if (one && isDir(one)) add('Disk usage', () => this.openUsage(pane, one.path));
            if (!chosen.length && pane.path !== null) add('Disk usage of this folder', () => this.openUsage(pane));
            return items;
        },
        runMenu(item) {
            if (item.disabled) return;
            this.menu.open = false;
            item.run();
        },

        // -- undo --
        remember(label, undo) {
            this.undoStack.push({ label, undo });
            if (this.undoStack.length > 30) this.undoStack.shift();
            this.say(label, true);
        },
        say(text, canUndo) {
            if (this.toast) clearTimeout(this.toast.timer);
            this.toast = { text, canUndo, timer: setTimeout(() => { this.toast = null; }, canUndo ? 12000 : 6000) };
        },
        async undo() {
            const step = this.undoStack.pop();
            if (!step || this.busy) return;
            this.toast = null;
            this.busy = 'Undoing…';
            try {
                await step.undo();
                this.say('Undone: ' + step.label, false);
            } catch (e) { this.say('Couldn\'t undo: ' + e.message, false); }
            this.busy = null;
            this.reloadAll();
        },
        reloadAll() { for (const p of this.panes) this.load(p); },
        // showing reloads every pane on machineId showing folder.
        reloadFolder(machineId, folder) {
            for (const p of this.panes) if (p.machineId === machineId && p.path === folder && !p.zip) this.load(p);
        },

        // -- changes --
        join(pane, dir, name) { return dir.replace(/[\\/]+$/, '') + this.sep(pane) + name; },
        freeName(pane, wanted) {
            const used = new Set(pane.entries.map(e => e.name.toLowerCase()));
            const dot = wanted.lastIndexOf('.');
            const base = dot > 0 ? wanted.slice(0, dot) : wanted, ext = dot > 0 ? wanted.slice(dot) : '';
            let name = wanted;
            for (let n = 2; used.has(name.toLowerCase()); n++) name = base + ' ' + n + ext;
            return name;
        },
        trashStep(machineId, ids) {
            return async () => { for (const id of ids) await api('POST', '/api/machines/' + machineId + '/trash/restore', { id }); };
        },
        async mkdir(pane) {
            if (pane.path === null || !this.canChange(pane)) return;
            const name = this.freeName(pane, 'New Folder');
            const target = this.join(pane, pane.path, name);
            const machineId = pane.machineId;
            try {
                await api('POST', '/api/machines/' + machineId + '/mkdir', { path: target });
                this.remember('Made folder "' + name + '"', () => api('POST', '/api/machines/' + machineId + '/delete', { path: target }));
                await this.load(pane);
                this.renaming = { paneId: pane.id, path: target, value: name };
            } catch (e) { pane.error = e.message; }
        },
        startRename(pane, entry) { this.renaming = { paneId: pane.id, path: entry.path, value: entry.name }; },
        startRenameSelected(pane) {
            const items = this.movable(pane);
            if (!this.canChange(pane) || !items.length) return;
            if (items.length === 1) return this.startRename(pane, items[0]);
            this.bulk = { ...this.bulk, open: true, paneId: pane.id, mode: 'replace', find: '', replace: '', prefix: '', suffix: '', base: '', start: 1 };
        },
        isRenaming(pane, entry) { return this.renaming && this.renaming.paneId === pane.id && this.renaming.path === entry.path; },
        async confirmRename() {
            const r = this.renaming;
            this.renaming = null;
            if (!r || !r.value) return;
            const pane = this.paneById(r.paneId);
            const entry = pane.entries.find(e => e.path === r.path);
            const old = entry ? entry.name : null;
            if (old === r.value) return;
            const machineId = pane.machineId;
            const renamed = this.join(pane, this.parentOf(pane, r.path), r.value);
            try {
                await api('POST', '/api/machines/' + machineId + '/rename', { path: r.path, new_name: r.value });
                if (old) this.remember('Renamed to "' + r.value + '"', () => api('POST', '/api/machines/' + machineId + '/rename', { path: renamed, new_name: old }));
            } catch (e) { pane.error = e.message; }
            this.load(pane);
        },

        // Bulk rename: what each selected item would be called.
        bulkPlan() {
            const pane = this.paneById(this.bulk.paneId);
            if (!pane || !this.bulk.open) return [];
            const b = this.bulk;
            const items = this.movable(pane);
            const chosen = new Set(items.map(e => e.path));
            const taken = new Set(pane.entries.filter(e => !chosen.has(e.path)).map(e => e.name.toLowerCase()));
            const seen = {};
            const plan = items.map((e, i) => {
                const dot = e.type === 'file' ? e.name.lastIndexOf('.') : -1;
                const stem = dot > 0 ? e.name.slice(0, dot) : e.name, ext = dot > 0 ? e.name.slice(dot) : '';
                let name = e.name;
                if (b.mode === 'replace' && b.find) name = e.name.split(b.find).join(b.replace);
                if (b.mode === 'affix') name = b.prefix + stem + b.suffix + ext;
                if (b.mode === 'number' && b.base) name = b.base + ' ' + String(Number(b.start || 0) + i).padStart(Number(b.digits) || 1, '0') + ext;
                seen[name.toLowerCase()] = (seen[name.toLowerCase()] || 0) + 1;
                return { path: e.path, old: e.name, name };
            });
            for (const p of plan) {
                p.problem = !p.name.trim() || /[\\/]/.test(p.name) || p.name === '.' || p.name === '..' ? 'not a valid name'
                    : taken.has(p.name.toLowerCase()) ? 'already in this folder'
                    : seen[p.name.toLowerCase()] > 1 ? 'used twice' : '';
            }
            return plan;
        },
        bulkReady() {
            const plan = this.bulkPlan();
            return plan.some(p => p.name !== p.old) && !plan.some(p => p.problem);
        },
        async renameMany(pane, changes) {
            // Through temporary names when a new name is another item's old
            // one, so swaps and renumbering work.
            const rename = (from, to) => api('POST', '/api/machines/' + pane.machineId + '/rename', { path: from, new_name: to });
            const at = (path, name) => this.join(pane, this.parentOf(pane, path), name);
            const olds = new Set(changes.map(c => c.old.toLowerCase()));
            const done = [];
            const stamp = Date.now().toString(36);
            try {
                const second = [];
                for (let i = 0; i < changes.length; i++) {
                    const c = changes[i];
                    if (olds.has(c.name.toLowerCase())) {
                        const temp = c.old + '.renaming-' + stamp + '-' + i;
                        await rename(c.path, temp);
                        done.push({ from: c.path, to: at(c.path, temp), old: c.old });
                        second.push({ path: at(c.path, temp), name: c.name });
                    } else second.push({ path: c.path, name: c.name });
                }
                for (const c of second) {
                    await rename(c.path, c.name);
                    done.push({ from: c.path, to: at(c.path, c.name), old: c.path.split(this.sep(pane)).pop() });
                }
            } catch (e) {
                for (const d of done.reverse()) await rename(d.to, d.old).catch(() => {});
                throw e;
            }
            return async () => { for (const d of [...done].reverse()) await rename(d.to, d.old); };
        },
        async applyBulk() {
            if (!this.bulkReady()) return;
            const pane = this.paneById(this.bulk.paneId);
            const changes = this.bulkPlan().filter(p => p.name !== p.old);
            this.bulk.open = false;
            this.busy = 'Renaming…';
            try {
                const undo = await this.renameMany(pane, changes);
                this.remember('Renamed ' + changes.length + ' items', undo);
            } catch (e) { this.say('Nothing was renamed: ' + e.message, false); }
            this.busy = null;
            pane.selected = [];
            this.load(pane);
        },

        async remove(pane, permanent) {
            const items = this.movable(pane);
            if (!this.canChange(pane) || !items.length || this.busy) return;
            const what = items.length === 1 ? '"' + items[0].name + '"' : items.length + ' items';
            if (permanent && !confirm('Permanently delete ' + what + '? This cannot be undone.')) return;
            const machineId = pane.machineId;
            const binned = [], refused = [];
            let failure = null;
            this.busy = 'Deleting ' + what + '…';
            for (const item of items) {
                try {
                    const res = await api('POST', '/api/machines/' + machineId + '/delete', { path: item.path, permanent: !!permanent });
                    if (res.trash) binned.push(res.trash.id);
                } catch (e) {
                    if (e.data && e.data.needs_permanent) refused.push({ item, reason: e.message });
                    else failure = e.message;
                }
            }
            if (refused.length && confirm(refused[0].reason + '\n\nPermanently delete ' + (refused.length === 1 ? '"' + refused[0].item.name + '"' : refused.length + ' items') + ' instead? This cannot be undone.')) {
                for (const r of refused) {
                    try { await api('POST', '/api/machines/' + machineId + '/delete', { path: r.item.path, permanent: true }); }
                    catch (e) { failure = e.message; }
                }
            }
            this.busy = null;
            if (binned.length) this.remember('Moved ' + (binned.length === 1 ? what : binned.length + ' items') + ' to the recycle bin', this.trashStep(machineId, binned));
            await this.load(pane);
            if (failure) pane.error = failure;
        },

        // -- recycle bin --
        async openBin(pane) {
            this.bin = { open: true, machineId: pane.machineId, items: [], loading: true, error: null };
            await this.loadBin();
        },
        async loadBin() {
            this.bin.loading = true;
            try { this.bin.items = (await api('GET', '/api/machines/' + this.bin.machineId + '/trash')).items; this.bin.error = null; }
            catch (e) { this.bin.error = e.message; }
            this.bin.loading = false;
        },
        async binAction(action, body) {
            if (action === 'purge' && !confirm(body.all ? 'Permanently delete everything in the recycle bin?' : 'Permanently delete this item?')) return;
            try { await api('POST', '/api/machines/' + this.bin.machineId + '/trash/' + action, body); this.bin.error = null; }
            catch (e) { this.bin.error = e.message; return; }
            await this.loadBin();
            this.reloadAll();
        },

        // -- copy, cut, paste, drag --
        copyToClipboard(pane, cut) {
            const items = this.movable(pane);
            if (!items.length || pane.zip || (cut && !this.canChange(pane))) return;
            this.clipboard = { machineId: pane.machineId, items: items.map(e => ({ path: e.path, name: e.name, type: e.type })), cut };
            this.say((cut ? 'Cut ' : 'Copied ') + items.length + (items.length === 1 ? ' item' : ' items'), false);
        },
        async paste(pane) {
            const c = this.clipboard;
            if (!c || !this.canChange(pane) || pane.path === null) return;
            await this.transfer(c.machineId, c.items, pane, pane.path, !c.cut);
            if (c.cut) this.clipboard = null;
        },
        // transfer copies or moves items into dir on the pane's machine.
        async transfer(sourceMachine, items, pane, dir, copy) {
            const target = pane.machineId;
            const source = { machineId: sourceMachine };
            const trim = p => p === null ? '' : p.replace(/[\\/]+$/, '');
            const fold = p => this.machine(pane).os === 'linux' ? trim(p) : trim(p).toLowerCase();
            const sameFolder = sourceMachine === target && items.every(i => fold(this.parentOf(source, i.path)) === fold(dir));
            if (sameFolder && !copy) return;
            let plan;
            try { plan = await this.planNames(pane, dir, items, sameFolder); }
            catch (e) { pane.error = e.message; return; }
            if (!plan || !plan.length) return;
            const done = [];
            let failure = null, relayed = false, replaced = 0;
            const count = plan.length + (plan.length === 1 ? ' item' : ' items');
            this.busy = (copy ? 'Copying ' : 'Moving ') + count + '…';
            for (const { item, name, replaces } of plan) {
                let old = null;
                try {
                    if (replaces) {
                        // Binning the folder an item is in would bin the item too.
                        if (sourceMachine === target && (fold(item.path) + this.sep(pane)).startsWith(fold(replaces.path) + this.sep(pane))) {
                            throw new Error('"' + item.name + '" is inside what it would replace.');
                        }
                        old = await this.binExisting(target, replaces.path);
                    }
                    const res = await api('POST', '/api/drop', {
                        source_machine: sourceMachine, source_path: item.path, name, target_machine: target,
                        target_dir: dir, copy, is_dir: item.type === 'dir',
                    });
                    if (old) replaced++;
                    if (res && res.result === 'relay') relayed = true;
                    else if (res && res.result === 'done') done.push({ item, name, old, made: this.join(pane, dir, name) });
                } catch (e) {
                    failure = e.data && e.data.needs_permanent ? 'Couldn\'t replace "' + name + '": ' + e.message : e.message;
                    // Put back what was set aside for a copy that didn't happen.
                    if (old) await api('POST', '/api/machines/' + target + '/trash/restore', { id: old }).catch(() => {});
                }
            }
            this.busy = null;
            if (relayed) window.dispatchEvent(new Event('lanhub:transfer-started'));
            // Undo covers work on one machine; transfers between machines
            // run in the background and are left alone.
            if (done.length) {
                this.remember((copy ? 'Copied ' : 'Moved ') + done.length + (done.length === 1 ? ' item' : ' items'), async () => {
                    for (const d of done) {
                        if (copy) await api('POST', '/api/machines/' + target + '/delete', { path: d.made });
                        else {
                            const back = this.parentOf(source, d.item.path);
                            await api('POST', '/api/drop', { source_machine: target, source_path: d.made, name: d.item.name,
                                target_machine: sourceMachine, target_dir: back, copy: false, is_dir: d.item.type === 'dir' });
                        }
                        if (d.old) await api('POST', '/api/machines/' + target + '/trash/restore', { id: d.old });
                    }
                });
            } else if (replaced) this.say('The replaced files are in the recycle bin.', false);
            // Reload first, then show any error: a reload clears the pane's
            // error, which made a refused drop flash red and vanish.
            await Promise.all(this.panes.filter(p => p.machineId === sourceMachine || p.machineId === target).map(p => this.load(p)));
            if (failure) pane.error = failure;
        },
        startDrag(event, pane, entry) {
            if (entry.type === 'drive') return;
            if (!this.isSelected(pane, entry)) this.select(pane, entry);
            const items = this.movable(pane).map(e => ({ path: e.path, name: e.name, type: e.type }));
            this.dragging = { paneId: pane.id, items };
            event.dataTransfer.effectAllowed = 'copyMove';
            event.dataTransfer.setData('text/plain', JSON.stringify(this.dragging));
            const canvas = document.createElement('canvas');
            const ctx = canvas.getContext('2d');
            const label = items.length > 1 ? items.length + ' items' : entry.name.length > 28 ? entry.name.slice(0, 25) + '…' : entry.name;
            ctx.font = '600 13px system-ui, sans-serif';
            canvas.width = ctx.measureText(label).width + 28; canvas.height = 32;
            ctx.font = '600 13px system-ui, sans-serif';
            ctx.fillStyle = '#ac8544'; ctx.beginPath(); ctx.roundRect(0, 0, canvas.width, canvas.height, 16); ctx.fill();
            ctx.fillStyle = '#ffffff'; ctx.textBaseline = 'middle'; ctx.fillText(label, 14, 17);
            event.dataTransfer.setDragImage(canvas, 12, 16);
        },
        endDrag() { this.dragging = null; this.dropTarget = null; },
        async handleDrop(event, pane, targetPath) {
            this.dropTarget = null;
            if (pane.zip) { pane.error = 'Files can\'t be added to a ZIP. Compress them into a new one.'; return; }
            if (event.dataTransfer.files && event.dataTransfer.files.length > 0) {
                this.upload(pane, event.dataTransfer.files, targetPath || pane.path);
                return;
            }
            const raw = event.dataTransfer.getData('text/plain');
            if (!raw) return;
            let data;
            try { data = JSON.parse(raw); } catch (e) { return; }
            const src = this.paneById(data.paneId);
            if (!src || !data.items) return;
            const dir = targetPath ?? pane.path;
            if (src.zip) {
                if (src.machineId !== pane.machineId || !dir) { pane.error = 'Extract it on ' + this.machine(src).name + ' first, then drag it across.'; return; }
                return this.extract(src, data.items.map(i => i.path), dir);
            }
            if (!dir) {
                pane.error = 'Open a folder on ' + this.machine(pane).name + ' first, or drop onto one of its drives or folders.';
                return;
            }
            const items = data.items.filter(i => i.path !== dir);
            if (!items.length || (data.paneId === pane.id && dir === pane.path)) return;
            await this.transfer(src.machineId, items, pane, dir, !event.ctrlKey);
        },
        async upload(pane, files, dir) {
            dir = dir || pane.path;
            if (!files || !files.length || !dir || !this.canChange(pane)) return;
            const list = [...files]; // the input is cleared as soon as we wait
            let plan;
            try {
                plan = await this.planNames(pane, dir, list.map(f => ({ name: f.name, type: 'file', file: f })), false);
                if (!plan || !plan.length) return;
                for (const p of plan) if (p.replaces) await this.binExisting(pane.machineId, p.replaces.path);
            } catch (e) { pane.error = e.message; return; }
            const fd = new FormData();
            for (const p of plan) fd.append('files', p.item.file, p.name);
            const xhr = new XMLHttpRequest();
            xhr.open('POST', '/api/machines/' + pane.machineId + '/upload?path=' + encodeURIComponent(dir));
            xhr.setRequestHeader('X-CSRF-Token', csrfToken());
            xhr.setRequestHeader('Accept', 'application/json');
            pane.uploading = 0;
            xhr.upload.onprogress = e => { if (e.lengthComputable) pane.uploading = Math.round(e.loaded / e.total * 100); };
            xhr.onload = () => {
                pane.uploading = null;
                let message = null;
                if (xhr.status >= 300) {
                    try { message = JSON.parse(xhr.responseText).message; } catch (e) { message = 'Upload failed (' + xhr.status + ')'; }
                }
                this.load(pane).then(() => { if (message) pane.error = message; });
            };
            xhr.onerror = () => { pane.uploading = null; pane.error = 'The upload was interrupted.'; };
            xhr.send(fd);
        },

        // -- ZIP --
        async compress(pane) {
            const items = this.movable(pane);
            if (!this.canChange(pane) || pane.path === null || !items.length) return;
            const suggested = this.freeName(pane, (items.length === 1 ? items[0].name.replace(/\.[^.]*$/, '') || items[0].name : 'Archive') + '.zip');
            let name = (prompt('Name of the ZIP', suggested) || '').trim();
            if (!name || /[\\/]/.test(name)) return;
            if (!name.toLowerCase().endsWith('.zip')) name += '.zip';
            const machineId = pane.machineId, folder = pane.path, dest = this.join(pane, folder, name);
            this.busy = 'Compressing…';
            try {
                await api('POST', '/api/machines/' + machineId + '/zip/create', { paths: items.map(e => e.path), dest });
                this.remember('Made ' + name, () => api('POST', '/api/machines/' + machineId + '/delete', { path: dest }));
            } catch (e) { pane.error = e.message; this.say(e.message, false); }
            this.busy = null;
            this.reloadFolder(machineId, folder);
        },
        // extractInto unpacks into a new folder, which undo can then remove.
        async extractNew(pane, file, inners, base, parent, wanted) {
            const machineId = pane.machineId;
            this.busy = 'Extracting…';
            let failure = null;
            for (let n = 1; n <= 20; n++) {
                const name = n === 1 ? wanted : wanted + ' ' + n;
                const dest = this.join(pane, parent, name);
                try {
                    await api('POST', '/api/machines/' + machineId + '/zip/extract', { path: file, inners, base, dest, new_folder: true });
                    this.remember('Extracted into "' + name + '"', () => api('POST', '/api/machines/' + machineId + '/delete', { path: dest }));
                    failure = null;
                    break;
                } catch (e) {
                    failure = e.message;
                    if (e.status !== 409) break;
                }
            }
            this.busy = null;
            this.reloadFolder(machineId, parent);
            if (failure) { pane.error = failure; this.say(failure, false); }
        },
        folderNameFor(pane, file) { return file.split(this.sep(pane)).pop().replace(/\.zip$/i, '') || 'Extracted'; },
        extractWhole(pane, entry) { return this.extractNew(pane, entry.path, [], '', pane.path, this.folderNameFor(pane, entry.path)); },
        // extract from inside an open ZIP: into dir when dragged there,
        // otherwise into a new folder next to the ZIP.
        async extract(pane, inners, dir) {
            if (!this.machine(pane).canWrite) { this.say('You have read-only access to this machine.', false); return; }
            const file = pane.zip.file;
            // "Extract all" is the whole archive, wherever in it you are.
            const inner = inners.length ? pane.zip.inner : '';
            if (!dir) return this.extractNew(pane, file, inners, inner, this.parentOf(pane, file), this.folderNameFor(pane, file));
            this.busy = 'Extracting…';
            try {
                await api('POST', '/api/machines/' + pane.machineId + '/zip/extract', { path: file, inners, base: inner, dest: dir });
                this.say('Extracted', false);
            } catch (e) { this.say(e.message, false); }
            this.busy = null;
            this.reloadFolder(pane.machineId, dir);
        },

        // -- preview / download --
        // Images fit the window, video and audio use the browser's player,
        // everything else (PDF, text) opens in the sandboxed frame.
        openPreview(pane, entry) {
            this.closePreview();
            this.previewKind = isPreviewableImage(entry.name) ? 'image' : (mediaKind(entry.name) || 'frame');
            if (pane.zip && (this.previewKind === 'video' || this.previewKind === 'audio')) {
                this.say('Extract this file to play it.', false);
                return;
            }
            this.previewName = entry.name;
            const step = ++this.previewStep;
            // Wait a tick so the old player is gone before the new one opens.
            this.$nextTick(() => {
                if (step !== this.previewStep) return;
                if (pane.zip) this.previewUrl = this.zipUrl(pane, entry);
                else if (this.previewKind === 'video') {
                    // The LANHub player works out how to play it (see lanhubPlayer).
                    this.previewVideo = { machineId: pane.machineId, path: entry.path };
                    this.previewUrl = 'player';
                } else {
                    const endpoint = this.previewKind === 'audio' ? '/media' : '/preview';
                    this.previewUrl = '/machines/' + pane.machineId + endpoint + '?path=' + encodeURIComponent(entry.path);
                }
            });
        },
        closePreview() {
            // Stop playback (and any conversion behind it) before hiding.
            document.querySelectorAll('[data-preview-media]').forEach(el => { el.pause(); el.removeAttribute('src'); el.load(); });
            this.previewStep++;
            this.previewUrl = null; this.previewName = null; this.previewVideo = null;
        },
        zipUrl(pane, entry) { return '/machines/' + pane.machineId + '/zip-file?' + new URLSearchParams({ path: pane.zip.file, inner: entry.path }); },
        downloadUrl(pane, entry) {
            if (pane.zip) return this.zipUrl(pane, entry) + '&download=1';
            return '/machines/' + pane.machineId + '/download?path=' + encodeURIComponent(entry.path);
        },
        download(pane, entry) {
            const a = document.createElement('a');
            a.href = this.downloadUrl(pane, entry);
            a.download = entry.name;
            document.body.appendChild(a);
            a.click();
            a.remove();
        },
        // The grid asks the agent for a small picture. Agents before 1.6.0, and
        // formats they can't shrink, fall back to the picture itself if it
        // isn't too big.
        thumbUrl(pane, entry) {
            if (pane.zip) return this.zipUrl(pane, entry);
            if (entry.name.toLowerCase().endsWith('.svg')) return this.fullUrl(pane, entry);
            return '/machines/' + pane.machineId + '/thumb?' + new URLSearchParams({ path: entry.path, v: entry.modified || '' });
        },
        fullUrl(pane, entry) { return '/machines/' + pane.machineId + '/preview?path=' + encodeURIComponent(entry.path); },
        thumbFailed(pane, entry, img) {
            if (!pane.zip && !img.dataset.full && entry.size <= 4 * 1024 * 1024) {
                img.dataset.full = '1';
                img.src = this.fullUrl(pane, entry);
                return;
            }
            img.outerHTML = fileIcon('file', entry.name, true);
        },
        shortDate(value) {
            if (!value) return '';
            const d = new Date(value);
            return d.toLocaleDateString([], d.getFullYear() === new Date().getFullYear() ? { month: 'short', day: 'numeric' } : { month: 'numeric', day: 'numeric', year: '2-digit' });
        },
        fullDate(value) { return value ? new Date(value).toLocaleString([], { dateStyle: 'medium', timeStyle: 'short', hour12: true }) : ''; },

        // -- compare --
        openCompare() {
            const first = this.active();
            const second = this.panes.find(p => p !== first);
            if (!first || !second) return;
            this.compare = { open: true, on: false, running: false, a: first.id, b: second.id, deep: false, marks: {}, list: [], note: '' };
        },
        stopCompare() { this.compare.open = false; this.compare.on = false; this.compare.running = false; this.compare.marks = {}; },
        paneLabel(p) { return this.machine(p).name + ' — ' + (p.path === null ? 'Drives' : p.path); },
        async runCompare() {
            const c = this.compare;
            const a = this.paneById(c.a), b = this.paneById(c.b);
            if (!a || !b || a === b || a.path === null || b.path === null || a.zip || b.zip) {
                c.note = 'Pick two different panes, each showing a folder.';
                return;
            }
            c.running = true; c.on = true; c.list = []; c.marks = { [a.id]: {}, [b.id]: {} }; c.note = '';
            const foldCase = this.machine(a).os === 'windows' || this.machine(b).os === 'windows';
            const key = name => foldCase ? name.toLowerCase() : name;
            const list = async (pane, path) => (await api('GET', '/api/machines/' + pane.machineId + '/list?path=' + encodeURIComponent(path))).entries;
            const showHidden = a.showHidden || b.showHidden;
            const run = this.compare;
            let folders = 0, cut = false;
            // walk returns whether the two folders differ.
            const walk = async (pathA, pathB, rel, top) => {
                if (this.compare !== run || !run.on) return false;
                if (++folders > 1500) { cut = true; return false; }
                const [ea, eb] = await Promise.all([list(a, pathA), list(b, pathB)]);
                const other = new Map(eb.filter(e => showHidden || !e.hidden).map(e => [key(e.name), e]));
                let differs = false;
                const note = (name, text) => {
                    differs = true;
                    if (c.list.length < 500) c.list.push({ path: rel + name, text });
                };
                const mark = (x, y, textA, textB) => {
                    if (!top) return;
                    if (x) c.marks[a.id][x.path] = textA;
                    if (y) c.marks[b.id][y.path] = textB;
                };
                for (const x of ea.filter(e => showHidden || !e.hidden)) {
                    const y = other.get(key(x.name));
                    other.delete(key(x.name));
                    if (!y) { note(x.name, 'only on ' + this.machine(a).name + ' (left)'); mark(x, null, 'only here'); continue; }
                    if ((x.type === 'dir') !== (y.type === 'dir')) { note(x.name, 'a file on one side, a folder on the other'); mark(x, y, 'differs', 'differs'); continue; }
                    if (x.type === 'dir') {
                        if (c.deep && await walk(x.path, y.path, rel + x.name + '/', false)) { differs = true; mark(x, y, 'differs inside', 'differs inside'); }
                        continue;
                    }
                    const later = Date.parse(x.modified) - Date.parse(y.modified);
                    if (x.size !== y.size) {
                        note(x.name, 'different size' + (Math.abs(later) > 2000 ? (later > 0 ? ', left is newer' : ', right is newer') : ''));
                        mark(x, y, later > 2000 ? 'newer' : later < -2000 ? 'older' : 'differs', later > 2000 ? 'older' : later < -2000 ? 'newer' : 'differs');
                    } else if (Math.abs(later) > 2000) {
                        // Copying doesn't always keep a file's date.
                        note(x.name, 'same size, different date');
                        mark(x, y, 'date differs', 'date differs');
                    }
                }
                for (const y of other.values()) { note(y.name, 'only on ' + this.machine(b).name + ' (right)'); mark(null, y, '', 'only here'); }
                return differs;
            };
            try {
                const differs = await walk(a.path, b.path, '', true);
                c.note = cut ? 'Stopped after 1,500 folders. Compare a smaller folder for a full answer.'
                    : !differs ? (c.deep ? 'No differences found (names, sizes and dates).' : 'No differences in the files here. Subfolders were matched by name only.')
                    : c.list.length >= 500 ? 'Showing the first 500 differences.' : '';
            } catch (e) { c.note = e.message; c.on = false; }
            c.running = false;
        },
        markOf(pane, entry) { return (this.compare.on && this.compare.marks[pane.id] && this.compare.marks[pane.id][entry.path]) || ''; },
        selectMissing(paneId) {
            const pane = this.paneById(paneId);
            const marks = this.compare.marks[paneId] || {};
            pane.selected = this.visible(pane).filter(e => marks[e.path] === 'only here').map(e => e.path);
            this.activeId = paneId;
        },

        // -- keyboard --
        moveCursor(pane, step, extend) {
            const list = this.visible(pane);
            if (!list.length) return;
            const at = list.findIndex(e => e.path === pane.cursor);
            const next = list[Math.max(0, Math.min(list.length - 1, at < 0 ? 0 : at + step))];
            if (list.indexOf(next) >= pane.limit) pane.limit += PAGE_OF_ROWS;
            this.select(pane, next, { shiftKey: extend });
            this.$nextTick(() => {
                const row = document.querySelector('[data-pane="' + pane.id + '"] [data-cursor="true"]');
                if (row) row.scrollIntoView({ block: 'nearest' });
            });
        },
        onKey(event) {
            const typing = event.target.closest && event.target.closest('input:not([type=checkbox]), textarea, select, [contenteditable]');
            const key = event.key;
            const ctrl = event.ctrlKey || event.metaKey;
            if (key === 'Escape') {
                if (this.previewUrl) return this.closePreview();
                if (this.conflict.open) return this.answerConflict(null);
                if (this.menu.open) return void (this.menu.open = false);
                if (this.usage.open) return this.closeUsage();
                if (this.dup.open) return void (this.dup.open = false);
                if (this.bin.open || this.bulk.open || this.help) return void (this.bin.open = this.bulk.open = this.help = false);
                if (this.compare.open) return this.stopCompare();
                if (!typing && this.active()) this.clearSelection(this.active());
                return;
            }
            if (typing || this.bin.open || this.bulk.open || this.help || this.conflict.open || this.usage.open || this.dup.open) return;
            const pane = this.active();
            if (!pane) return;
            const cursor = () => this.visible(pane).find(e => e.path === pane.cursor);
            const done = () => event.preventDefault();
            if (this.previewUrl) {
                if (key === ' ') { done(); return this.closePreview(); }
                if (key === 'ArrowDown' || key === 'ArrowUp') {
                    done();
                    this.moveCursor(pane, key === 'ArrowDown' ? 1 : -1);
                    const next = cursor();
                    if (next && next.type === 'file') this.openPreview(pane, next);
                }
                return;
            }
            // Leave buttons and links to work as usual with Enter and Space.
            if ((key === 'Enter' || key === ' ') && event.target.closest('button, a, label')) event.target.blur();
            if (key === 'ArrowDown' || key === 'ArrowUp') {
                done();
                const grid = pane.view === 'grid' ? 3 : 1;
                this.moveCursor(pane, (key === 'ArrowDown' ? 1 : -1) * grid, event.shiftKey);
            } else if (pane.view === 'grid' && (key === 'ArrowLeft' || key === 'ArrowRight')) {
                done(); this.moveCursor(pane, key === 'ArrowRight' ? 1 : -1, event.shiftKey);
            } else if (key === 'Enter') { done(); this.open(pane, cursor()); }
            else if (key === 'Backspace') { done(); this.up(pane); }
            else if (key === ' ') {
                done();
                const e = cursor();
                if (e && e.type === 'file') this.openPreview(pane, e);
            }
            else if (key === 'Delete') { done(); this.remove(pane, event.shiftKey); }
            else if (key === 'F2') { done(); this.startRenameSelected(pane); }
            else if (ctrl && key.toLowerCase() === 'a') { done(); this.selectAll(pane); }
            else if (ctrl && key.toLowerCase() === 'c' && pane.selected.length) { done(); this.copyToClipboard(pane, false); }
            else if (ctrl && key.toLowerCase() === 'x' && pane.selected.length) { done(); this.copyToClipboard(pane, true); }
            else if (ctrl && key.toLowerCase() === 'v' && this.clipboard) { done(); this.paste(pane); }
            else if (ctrl && key.toLowerCase() === 'z') { done(); this.undo(); }
            else if (event.altKey && key.toLowerCase() === 't') { done(); this.newTab(pane); }
            else if (event.altKey && key.toLowerCase() === 'w') { done(); this.closeTab(pane, pane.tab); }
            else if (key === 'Tab' && this.panes.length > 1 && pane.selected.length) {
                done();
                const i = this.panes.indexOf(pane);
                this.activeId = this.panes[(i + (event.shiftKey ? this.panes.length - 1 : 1)) % this.panes.length].id;
            }
            else if (key === '?') { done(); this.help = true; }
        },

        // -- search --
        async searchPane(pane) {
            const q = pane.search.query.trim();
            if (!q) { pane.search.results = null; return; }
            pane.search.loading = true;
            try {
                const res = await api('GET', '/api/machines/' + pane.machineId + '/search?q=' + encodeURIComponent(q)
                    + '&path=' + encodeURIComponent(pane.path || this.root(pane)));
                pane.search.results = res.entries;
                pane.error = res.truncated ? 'Showing partial results — the search hit its limit.' : null;
            } catch (e) { pane.search.results = []; pane.error = e.message; }
            pane.search.loading = false;
        },
        clearSearch(pane) { pane.search.query = ''; pane.search.results = null; },
        openSearchResult(pane, r) {
            this.clearSearch(pane);
            this.navigate(pane, r.type === 'dir' ? r.path : this.parentOf(pane, r.path));
        },

        // Search everywhere: results stream in as each machine answers.
        async runGlobalSearch() {
            const q = this.global.query.trim();
            if (!q) { this.clearGlobal(); return; }
            this.global = { query: q, searching: true, searched: true, results: [], failures: [], partial: false,
                pending: this.machines.map(m => m.name) };
            try {
                const res = await fetch('/api/search?q=' + encodeURIComponent(q), { headers: { 'Accept': 'application/x-ndjson' } });
                if (!res.ok) throw new Error('Search failed (' + res.status + ')');
                const reader = res.body.getReader();
                const decoder = new TextDecoder();
                let buf = '';
                for (;;) {
                    const { value, done } = await reader.read();
                    if (done) break;
                    buf += decoder.decode(value, { stream: true });
                    let nl;
                    while ((nl = buf.indexOf('\n')) >= 0) {
                        const line = buf.slice(0, nl).trim();
                        buf = buf.slice(nl + 1);
                        if (line) this.onSearchEvent(JSON.parse(line));
                    }
                }
            } catch (e) {
                this.global.failures.push({ machine: 'Search', color: '#8c7a63', reason: e.message });
            }
            this.global.searching = false;
            this.global.pending = [];
        },
        onSearchEvent(ev) {
            const g = this.global;
            if (ev.type === 'results') {
                for (const e of ev.entries || []) g.results.push({ ...e, machine_id: ev.machine_id, machine: ev.machine, color: ev.color });
                if (ev.truncated) g.partial = true;
            } else if (ev.type === 'failed') {
                g.failures.push({ machine: ev.machine, color: ev.color, reason: ev.reason });
            } else if (ev.type === 'machine_done') {
                g.pending = g.pending.filter(n => n !== ev.machine);
            }
        },
        clearGlobal() { this.global = { query: '', searching: false, searched: false, results: [], failures: [], partial: false, pending: [] }; },
        openGlobalResult(r) {
            let pane = this.panes.find(p => p.machineId === r.machine_id);
            if (!pane) pane = this.addPane(r.machine_id);
            this.activeId = pane.id;
            this.navigate(pane, this.parentOf(pane, r.path));
        },
    });
}
