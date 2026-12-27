// "Journal" view of the admin panel: what happened on the server, for admins.

const LOG_REFRESH_MS = 10000;
const LOG_CATEGORIES = {
    auth: 'Connexion', account: 'Compte', request: 'Demande', family: 'Famille',
    admin: 'Admin', warning: 'Alerte', system: 'Système'
};

Object.assign(FoodApp.prototype, {
    setupLogs() {
        document.getElementById('logCategory').append(
            ...Object.entries(LOG_CATEGORIES).map(([value, label]) => h('option', { value }, label)));
        document.getElementById('logCategory').addEventListener('change', () => this.loadLogs());
        let typing;
        document.getElementById('logSearch').addEventListener('input', () => {
            clearTimeout(typing);
            typing = setTimeout(() => this.loadLogs(), 300);
        });
        document.getElementById('logMore').addEventListener('click', async (e) => {
            e.target.disabled = true; // a second click would load the same entries again
            await this.loadLogs(true);
            e.target.disabled = false;
        });
        document.getElementById('logDelete').addEventListener('click', () => this.deleteLogs());
        // Keeps the first page live; pauses once older entries are loaded, which a
        // refresh would drop.
        setInterval(() => {
            if (this.mode === 'admin' && this.adminView === 'logs' && !document.hidden && !this.logPaged) this.loadLogs();
        }, LOG_REFRESH_MS);
    },

    async loadLogs(older = false) {
        const viewer = document.getElementById('logViewer');
        const params = new URLSearchParams({
            category: document.getElementById('logCategory').value,
            q: document.getElementById('logSearch').value.trim()
        });
        const filter = params.toString();
        if (older) params.set('before', this.logOldest);
        const res = await api('GET', `/api/logs?${params}`);
        const current = new URLSearchParams({
            category: document.getElementById('logCategory').value,
            q: document.getElementById('logSearch').value.trim()
        });
        if (!this.user || filter !== current.toString()) return; // logged out or filter changed meanwhile
        if (!older && this.logPaged && filter === this.logFilter) return; // older entries were loaded meanwhile
        if (!res.ok) {
            viewer.replaceChildren(h('div', {}, apiError(res)));
            return;
        }

        const { events, status } = res.data;
        const lines = events.map(e => h('div', { className: `log-line log-${e.category}` },
            h('span', { className: 'log-date' }, formatDate(e.at, 'medium')),
            h('span', { className: 'log-category' }, LOG_CATEGORIES[e.category] || e.category),
            h('span', { className: 'log-message' }, e.message),
            h('span', { className: 'log-ip' }, e.ip)));
        if (older) viewer.append(...lines);
        else viewer.replaceChildren(...(lines.length ? lines : [h('div', {}, 'Aucune entrée.')]));
        this.logPaged = older;
        this.logFilter = filter;
        if (events.length) this.logOldest = events[events.length - 1].id;
        document.getElementById('logMore').hidden = events.length < 200;

        const minutes = Math.floor(status.uptime_seconds / 60);
        const uptime = minutes < 60 ? `${minutes} min`
            : minutes < 1440 ? `${Math.floor(minutes / 60)} h ${minutes % 60} min`
            : `${Math.floor(minutes / 1440)} j ${Math.floor(minutes % 1440 / 60)} h`;
        const megabytes = (bytes) => `${(bytes / 1048576).toLocaleString('fr-FR', { maximumFractionDigits: 1 })} Mo`;
        document.getElementById('logStatus').replaceChildren(...[
            ['En marche depuis', uptime], ['Mémoire', megabytes(status.memory_bytes)],
            ['Base de données', megabytes(status.database_bytes)], ['Comptes', status.accounts]
        ].map(([label, value]) => h('div', { className: 'stat-item' },
            h('div', { className: 'stat-number' }, value), h('div', { className: 'stat-label' }, label))));
    },

    deleteLogs() {
        const select = document.getElementById('logAge');
        if (!select.value) return;
        const days = select.value;
        this.askPassword({
            title: 'Effacer le journal',
            hint: `Suppression définitive : ${select.selectedOptions[0].textContent.toLowerCase()}.`,
            run: (password) => api('DELETE', `/api/logs?days=${days}`, { password }),
            done: () => {
                select.value = '';
                this.logPaged = false;
                return this.loadLogs();
            }
        });
    }
});
