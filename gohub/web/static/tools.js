// Explorer tools: what to do about names already taken, pinned folders,
// disk usage and duplicate finding. Mixed into explorer().

function explorerTools(userId) {
    const pinsKey = 'lanhub.pins.' + userId;
    let pins = [];
    try { pins = JSON.parse(localStorage.getItem(pinsKey)) || []; } catch (e) { /* private window */ }
    const MB = 1024 * 1024;

    return {
        // -- names already taken --
        conflict: { open: false, names: [], where: '', resolve: null },
        askConflict(names, where) {
            if (this.conflict.resolve) this.conflict.resolve(null);
            return new Promise(resolve => { this.conflict = { open: true, names, where, resolve }; });
        },
        answerConflict(answer) {
            const resolve = this.conflict.resolve;
            this.conflict = { open: false, names: [], where: '', resolve: null };
            if (resolve) resolve(answer);
        },
        foldName(pane, name) { return this.machine(pane).os === 'linux' ? name : name.toLowerCase(); },
        nextName(pane, taken, wanted, isFolder) {
            const dot = isFolder ? -1 : wanted.lastIndexOf('.');
            const base = dot > 0 ? wanted.slice(0, dot) : wanted, ext = dot > 0 ? wanted.slice(dot) : '';
            let name = wanted;
            for (let n = 2; taken.has(this.foldName(pane, name)); n++) name = base + ' (' + n + ')' + ext;
            return name;
        },
        // planNames decides the name each incoming item gets in dir. Returns
        // null when the person cancels. Replaced items are never erased: the
        // caller moves them to the recycle bin first.
        async planNames(pane, dir, items, sameFolder) {
            const listing = (await api('GET', '/api/machines/' + pane.machineId + '/list?path=' + encodeURIComponent(dir))).entries;
            const existing = new Map(listing.map(e => [this.foldName(pane, e.name), e]));
            const taken = new Set(existing.keys());
            const clashes = sameFolder ? [] : items.filter(i => existing.has(this.foldName(pane, i.name)));
            let choice = 'keep';
            if (clashes.length) {
                choice = await this.askConflict(clashes.map(i => i.name), this.machine(pane).name + ' — ' + dir);
                if (!choice) return null;
            }
            const plan = [];
            for (const item of items) {
                const old = existing.get(this.foldName(pane, item.name));
                let name = item.name, replaces = null;
                if (taken.has(this.foldName(pane, name))) {
                    if (choice === 'skip') continue;
                    if (choice === 'replace' && old) replaces = old;
                    else name = this.nextName(pane, taken, name, item.type === 'dir');
                }
                taken.add(this.foldName(pane, name));
                plan.push({ item, name, replaces });
            }
            return plan;
        },
        // binExisting moves what's being replaced to the recycle bin and
        // returns its id there.
        async binExisting(machineId, path) {
            const res = await api('POST', '/api/machines/' + machineId + '/delete', { path });
            return res.trash.id;
        },

        // -- pinned folders --
        pins,
        pinMenu: false,
        savePins() { try { localStorage.setItem(pinsKey, JSON.stringify(this.pins)); } catch (e) { /* private window */ } },
        myPins() { return this.pins.filter(p => this.machines.some(m => m.id === p.machineId)); },
        isPinned(pane) { return this.pins.some(p => p.machineId === pane.machineId && p.path === pane.path); },
        togglePin(pane) {
            if (pane.path === null) return;
            if (this.isPinned(pane)) this.pins = this.pins.filter(p => !(p.machineId === pane.machineId && p.path === pane.path));
            else {
                const parts = pane.path.split(this.sep(pane)).filter(Boolean);
                this.pins = this.pins.concat([{ machineId: pane.machineId, path: pane.path, label: parts.length ? parts[parts.length - 1] : '/' }]);
            }
            this.savePins();
        },
        removePin(pin) { this.pins = this.pins.filter(p => p !== pin); this.savePins(); },
        openPin(pin) {
            this.pinMenu = false;
            const active = this.active();
            let pane = active && active.machineId === pin.machineId ? active : this.panes.find(p => p.machineId === pin.machineId);
            if (!pane) pane = this.addPane(pin.machineId);
            this.activeId = pane.id;
            this.navigate(pane, pin.path);
        },
        pinMachine(pin) { return this.machine({ machineId: pin.machineId }); },

        // -- disk usage --
        usage: { open: false },
        async openUsage(pane, path) {
            path = path || pane.path;
            if (path === null) { this.say('Open a drive or folder first.', false); return; }
            const u = { open: true, machineId: pane.machineId, paneId: pane.id, root: path, dir: path, id: null, status: 'running',
                files: 0, bytes: 0, entries: [], largest: [], skipped: 0, tab: 'folders', error: null };
            this.usage = u;
            const current = this.usage;
            try {
                current.id = (await api('POST', '/api/machines/' + u.machineId + '/scans', { path })).id;
                while (this.usage === current && current.open && current.status === 'running') {
                    await this.loadUsage(current);
                    if (current.status === 'running') await new Promise(r => setTimeout(r, 800));
                }
                // Closed while it was starting: don't leave the machine scanning.
                if (this.usage !== current || !current.open) this.stopScan(current);
            } catch (e) { current.error = e.message; current.status = 'error'; }
        },
        async loadUsage(u, dir) {
            const res = await api('GET', '/api/machines/' + u.machineId + '/scans/' + u.id + (dir ? '?dir=' + encodeURIComponent(dir) : ''));
            u.status = res.status; u.files = res.files; u.bytes = res.bytes; u.skipped = res.skipped;
            if (res.status === 'done') { u.dir = res.dir; u.entries = res.entries; u.largest = res.largest; }
        },
        async usageInto(dir) {
            const u = this.usage;
            try { await this.loadUsage(u, dir); u.error = null; u.tab = 'folders'; } catch (e) { u.error = e.message; }
        },
        usageUp() {
            const u = this.usage, pane = { machineId: u.machineId };
            if (u.dir === u.root) return;
            const up = this.parentOf(pane, u.dir);
            const trimmed = s => s.replace(/(.)[\\/]+$/, '$1');
            this.usageInto(trimmed(up).length <= trimmed(u.root).length ? u.root : trimmed(up));
        },
        usageShare(entry) {
            const top = this.usage.entries.length ? this.usage.entries[0].size : 0;
            return top > 0 ? Math.max(1, Math.round(entry.size / top * 100)) : 0;
        },
        canDeleteOn(machineId) { return !!this.machine({ machineId }).canWrite; },
        async usageDelete(entry) {
            const u = this.usage;
            if (!confirm('Move "' + entry.name + '" (' + humanSize(entry.size) + ') to the recycle bin?\n\nThe space is freed when the recycle bin is emptied.')) return;
            try {
                const id = await this.binExisting(u.machineId, entry.path);
                this.remember('Moved "' + entry.name + '" to the recycle bin', this.trashStep(u.machineId, [id]));
                await this.loadUsage(u, u.dir);
            } catch (e) { u.error = e.message; }
            this.reloadAll();
        },
        usageShow(path, isFolder) {
            const u = this.usage;
            let pane = this.paneById(u.paneId) || this.panes.find(p => p.machineId === u.machineId);
            if (!pane) pane = this.addPane(u.machineId);
            this.closeUsage();
            this.activeId = pane.id;
            this.navigate(pane, isFolder ? path : this.parentOf(pane, path));
        },
        stopScan(u) {
            if (u.id && u.status === 'running') api('POST', '/api/machines/' + u.machineId + '/scans/' + u.id + '/cancel', {}).catch(() => {});
        },
        closeUsage() { this.stopScan(this.usage); this.usage.open = false; },

        // -- duplicates --
        dup: { open: false },
        openDuplicates() {
            const folders = [];
            for (const p of this.panes) {
                if (p.path === null || p.zip || folders.some(f => f.machineId === p.machineId && f.path === p.path)) continue;
                folders.push({ machineId: p.machineId, path: p.path, on: true });
            }
            if (this.dup.id && this.dup.status === 'done') { this.dup.open = true; return; }
            this.dup = { open: true, folders, minSize: MB, id: null, status: 'setup', scanned: 0, done: 0, total: 0, groups: [], notes: [], partial: false, chosen: {}, error: null, busy: false };
        },
        async runDuplicates() {
            const d = this.dup;
            const targets = d.folders.filter(f => f.on).map(f => ({ machine: f.machineId, path: f.path }));
            if (!targets.length) { d.error = 'Tick at least one folder.'; return; }
            d.error = null; d.status = 'scanning';
            const current = this.dup;
            try {
                current.id = (await api('POST', '/api/duplicates', { targets, min_size: Number(current.minSize) })).id;
                while (this.dup === current && (current.status === 'scanning' || current.status === 'comparing')) {
                    await new Promise(r => setTimeout(r, 700));
                    const res = await api('GET', '/api/duplicates/' + current.id);
                    Object.assign(current, { status: res.status, scanned: res.scanned, done: res.done, total: res.total, notes: res.notes || [], partial: res.partial });
                    if (res.status === 'done') current.groups = res.groups;
                }
            } catch (e) { current.error = e.message; current.status = 'setup'; }
        },
        async cancelDuplicates() {
            if (this.dup.id) await api('POST', '/api/duplicates/' + this.dup.id + '/cancel', {}).catch(() => {});
            this.dup.status = 'setup'; this.dup.id = null;
            this.dup = { ...this.dup };
        },
        newDuplicates() { this.dup = { open: false }; this.openDuplicates(); },
        fileKey(f) { return f.machine_id + '|' + f.path; },
        wasted() { return this.dup.groups ? this.dup.groups.reduce((n, g) => n + g.size * (g.files.length - 1), 0) : 0; },
        chosenFiles() {
            const out = [];
            for (const g of this.dup.groups || []) for (const f of g.files) if (this.dup.chosen[this.fileKey(f)]) out.push({ group: g, file: f });
            return out;
        },
        chosenSize() { return this.chosenFiles().reduce((n, c) => n + c.group.size, 0); },
        // One copy of everything always stays unticked.
        lastUnticked(group, f) {
            return !this.dup.chosen[this.fileKey(f)] && group.files.filter(x => !this.dup.chosen[this.fileKey(x)]).length === 1;
        },
        toggleDup(group, f) {
            if (!f.can_delete || this.lastUnticked(group, f)) return;
            const k = this.fileKey(f);
            this.dup.chosen = { ...this.dup.chosen, [k]: !this.dup.chosen[k] };
        },
        // selectExtras ticks all but the oldest (or newest) copy of each.
        selectExtras(keepNewest) {
            const chosen = {};
            for (const g of this.dup.groups) {
                const files = [...g.files].sort((a, b) => a.modified.localeCompare(b.modified));
                const keep = files.find(f => !f.can_delete) || (keepNewest ? files[files.length - 1] : files[0]);
                for (const f of files) if (f !== keep && f.can_delete) chosen[this.fileKey(f)] = true;
            }
            this.dup.chosen = chosen;
        },
        // stillThere checks that a copy being kept is still where it was.
        async stillThere(f, size) {
            const pane = { machineId: f.machine_id };
            try {
                const res = await api('GET', '/api/machines/' + f.machine_id + '/list?path=' + encodeURIComponent(this.parentOf(pane, f.path)));
                return res.entries.some(e => e.path === f.path && e.size === size);
            } catch (e) { return false; }
        },
        async deleteDuplicates() {
            const d = this.dup;
            const list = this.chosenFiles();
            if (!list.length || d.busy) return;
            if (!confirm('Move ' + list.length + (list.length === 1 ? ' copy' : ' copies') + ' (' + humanSize(this.chosenSize()) + ') to the recycle bin?\n\nOne copy of each file stays where it is.')) return;
            d.busy = true; d.error = null;
            const binned = {};
            let failed = 0;
            for (const group of [...new Set(list.map(c => c.group))]) {
                const ticked = group.files.filter(f => d.chosen[this.fileKey(f)]);
                let kept = false;
                for (const f of group.files) if (!ticked.includes(f) && await this.stillThere(f, group.size)) { kept = true; break; }
                if (!kept) { failed += ticked.length; d.error = 'Some were left alone: the copy to be kept has moved or changed since the search.'; continue; }
                for (const f of ticked) {
                    try {
                        (binned[f.machine_id] = binned[f.machine_id] || []).push(await this.binExisting(f.machine_id, f.path));
                        group.files = group.files.filter(x => x !== f);
                        delete d.chosen[this.fileKey(f)];
                    } catch (e) { failed++; d.error = e.message; }
                }
            }
            d.groups = d.groups.filter(g => g.files.length > 1);
            d.busy = false;
            const steps = Object.entries(binned).map(([m, ids]) => this.trashStep(Number(m), ids));
            const count = Object.values(binned).reduce((n, ids) => n + ids.length, 0);
            if (count) this.remember('Moved ' + count + (count === 1 ? ' copy' : ' copies') + ' to the recycle bin', async () => { for (const s of steps) await s(); });
            if (failed) this.say(failed + ' not moved', false);
            this.reloadAll();
        },
    };
}
