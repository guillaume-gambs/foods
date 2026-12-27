// Login, account requests, food suggestions and the admin panel.

const ROLES = { admin: 'administrateur', editor: 'utilisateur' };
const SUGGESTION_STATUS = { pending: '⏳ En attente', accepted: '✅ Acceptée', rejected: '❌ Refusée' };

Object.assign(FoodApp.prototype, {
    setupAccount() {
        Object.entries({
            loginForm: () => this.submitLogin(),
            registerForm: () => this.submitRegistration(),
            passwordForm: () => this.changePassword(),
            settingsForm: () => this.saveSettings(),
            emailForm: () => this.saveEmail(),
            suggestForm: () => this.submitSuggestion(),
            foodForm: () => this.addFood(),
            confirmForm: () => this.submitConfirmation(),
            promptForm: () => this.submitPrompt()
        }).forEach(([id, action]) => onSubmit(document.getElementById(id), action));
        document.querySelectorAll('.admin-view-btn').forEach(btn => {
            btn.addEventListener('click', () => {
                this.showAdminView(btn.dataset.view);
                this.syncURL(true);
                this.loadAdmin();
            });
        });
        document.addEventListener('sessionlost', () => {
            this.askReload('🔐 Session terminée', 'Vous avez été déconnecté, ou un autre compte est maintenant connecté dans ce navigateur.');
        });
        document.getElementById('reloadBtn').addEventListener('click', () => location.reload());
        document.getElementById('exportBtn').addEventListener('click', () => this.exportData());
        document.getElementById('copyPassword').addEventListener('click', () => this.copyPassword());
        document.querySelectorAll('[data-open-modal]').forEach(btn => {
            btn.addEventListener('click', () => this.openModal(btn.dataset.openModal));
        });
        document.querySelectorAll('[data-close-modal]').forEach(btn => {
            btn.addEventListener('click', () => this.closeModals());
        });
        // Whatever closed it: a password must not stay in the page.
        document.querySelectorAll('dialog').forEach(dialog => dialog.addEventListener('close', () => {
            dialog.querySelectorAll('input').forEach(input => { input.value = ''; });
            dialog.querySelectorAll('.modal-error').forEach(el => { el.textContent = ''; });
        }));
    },

    openModal(id) {
        this.closeModals();
        document.getElementById(id).showModal();
    },

    closeModals() {
        document.querySelectorAll('dialog[open]').forEach(dialog => dialog.close());
    },

    // For what only a fresh page can solve.
    askReload(title, text) {
        document.getElementById('reloadTitle').textContent = title;
        document.getElementById('reloadText').textContent = text;
        if (!document.getElementById('reloadModal').open) this.openModal('reloadModal');
    },

    // Finds out who is logged in. Returns false if the server did not answer.
    async checkAuth() {
        const res = await api('GET', '/api/me');
        if (!res.ok && res.status !== 401) {
            this.askReload('Le site ne répond pas', apiError(res));
            return false;
        }
        this.user = res.ok ? res.data : null;
        accountId = this.user ? this.user.id : null;
        await this.updateAuthUI();
        return true;
    },

    async updateAuthUI() {
        const isAdmin = this.user?.role === 'admin';
        const hasProfile = Boolean(this.user?.profiles.length);
        const link = (label, onclick, id = '') => h('button', { type: 'button', className: 'btn-link', id, onclick }, label);
        document.getElementById('userArea').replaceChildren(...(this.user ? [
            h('span', { className: 'user-info' }, isAdmin ? `${this.user.username} (${ROLES.admin})` : this.user.username),
            this.user.impersonated_by ? null : link('⚙️ Paramètres', () => this.openMode('account')),
            link('Déconnexion', () => this.logout(), 'logoutBtn')
        ].filter(Boolean) : [
            link('🔐 Connexion', () => this.openModal('loginModal')),
            link('✨ Créer un compte', () => this.openModal('registerModal'))
        ]));
        this.showImpersonation();
        document.querySelectorAll('.mode-admin').forEach(el => { el.hidden = !isAdmin; });
        document.querySelectorAll('.mode-visitor').forEach(btn => { btn.hidden = isAdmin; });
        document.querySelectorAll('.mode-rater').forEach(btn => { btn.hidden = !hasProfile; });
        document.getElementById('suggestLogin').hidden = Boolean(this.user);
        document.getElementById('suggestContent').hidden = !this.user;

        if (this.user) {
            await Promise.all([this.populateRateProfiles(), isAdmin ? this.loadAdmin() : this.loadSuggestions(),
                hasProfile ? this.loadSocial() : null]);
        }
    },

    async submitLogin() {
        const res = await api('POST', '/api/login', {
            username: document.getElementById('loginUsername').value.trim(),
            password: document.getElementById('loginPassword').value
        });
        if (!res.ok) {
            document.getElementById('loginError').textContent = apiError(res, {
                401: 'Identifiants invalides.',
                403: "Votre compte attend encore l'approbation d'un administrateur.",
                423: 'Votre compte est suspendu. Contactez un administrateur.'
            });
            return;
        }
        const wanted = this.pendingRoute || (this.mode === 'suggest' ? location.hash : null);
        this.gameSlug = null; // the records depend on who plays
        this.closeModals();
        // What the search shows of Guillaume's list depends on who is asking.
        await this.loadFoods();
        this.refreshExplore();
        if (!await this.checkAuth() || !this.user) return;
        if (wanted) {
            history.replaceState(null, '', wanted);
            await this.applyRoute();
        } else {
            await this.openMode(this.user.role === 'admin' ? 'admin' : this.user.profiles.length ? 'rate' : 'search');
        }
    },

    async submitRegistration() {
        const error = document.getElementById('registerError');
        const password = document.getElementById('registerPassword').value;
        if (password !== document.getElementById('registerConfirm').value) {
            error.textContent = 'Les deux mots de passe sont différents.';
            return;
        }
        const res = await api('POST', '/api/register', {
            display_name: document.getElementById('registerName').value.trim(),
            username: document.getElementById('registerUsername').value.trim(),
            email: document.getElementById('registerEmail').value.trim(),
            password
        });
        if (!res.ok) {
            error.textContent = apiError(res, {
                400: 'Vérifiez l\'adresse email. Identifiant : 3 à 30 lettres sans accent, chiffres, points ou tirets. Mot de passe : entre 8 et 200 caractères.',
                409: 'Cet identifiant ou cette adresse email est déjà utilisé.'
            });
            return;
        }
        this.closeModals();
        showToast("Demande envoyée ! Vous pourrez vous connecter dès qu'un administrateur l'aura approuvée.", 'success');
    },

    // Reloads the page: nothing private may stay in it on a shared computer.
    async logout() {
        const res = await api('POST', '/api/logout');
        if (!res.ok && res.status !== 401) showToast(apiError(res), 'error');
        else this.reloadAt('#/explorer');
    },

    // ---- Settings ----
    openAccount() {
        const me = this.user.profiles[0];
        document.getElementById('settingsForm').hidden = !me;
        document.getElementById('settingsSaved').textContent = '';
        if (me) {
            document.getElementById('settingsName').value = me.name;
            document.getElementById(me.public ? 'listPublic' : 'listPrivate').checked = true;
        }
        document.getElementById('settingsEmail').value = this.user.email;
        document.getElementById('emailPassword').value = '';
        document.getElementById('emailSaved').textContent = this.user.email ? '' : "Vous n'avez pas encore d'adresse.";
        document.getElementById('passwordForm').reset();
        document.getElementById('passwordError').textContent = '';
        document.getElementById('exportError').textContent = '';
        document.getElementById('exportBox').hidden = this.user.profiles.length === 0;
    },

    async saveSettings() {
        const saved = document.getElementById('settingsSaved');
        const settings = {
            name: document.getElementById('settingsName').value.trim(),
            public: document.getElementById('listPublic').checked
        };
        const res = await api('PUT', '/api/settings', settings);
        if (!res.ok) {
            saved.textContent = apiError(res, { 400: 'Choisissez un prénom de 40 caractères maximum.' });
            return;
        }
        const me = Object.assign(this.user.profiles[0], settings);
        [...document.getElementById('rateProfile').options].find(o => o.value === me.slug).textContent = me.name;
        saved.textContent = '✅ Enregistré';
    },

    async saveEmail() {
        const saved = document.getElementById('emailSaved');
        const email = document.getElementById('settingsEmail').value.trim().toLowerCase();
        const res = await api('PUT', '/api/email', {
            email,
            password: document.getElementById('emailPassword').value
        });
        if (!res.ok) {
            saved.textContent = apiError(res, {
                400: "Cette adresse email n'est pas valide.", 403: 'Mot de passe incorrect.',
                409: 'Cette adresse est déjà utilisée par un autre compte.'
            });
            return;
        }
        document.getElementById('emailPassword').value = '';
        this.user.email = email;
        saved.textContent = '✅ Enregistré';
    },

    async exportData() {
        const error = document.getElementById('exportError');
        error.textContent = '';
        let res;
        try {
            res = await apiFetch('/api/export');
        } catch (e) {
            res = { ok: false, status: 0 };
        }
        if (!res.ok) {
            // Only the general limits say when to retry.
            const daily = res.status === 429 && !res.headers.has('Retry-After');
            error.textContent = daily ? 'Vous avez déjà exporté vos données depuis moins de 24 heures.' : apiError(res);
            return;
        }
        const url = URL.createObjectURL(await res.blob());
        const link = h('a', { href: url, download: `gouts-${this.user.username}.zip` });
        document.body.append(link);
        link.click();
        link.remove();
        setTimeout(() => URL.revokeObjectURL(url), 10000);
    },

    async changePassword() {
        const error = document.getElementById('passwordError');
        const next = document.getElementById('passwordNew').value;
        if (next !== document.getElementById('passwordConfirm').value) {
            error.textContent = 'Les deux nouveaux mots de passe sont différents.';
            return;
        }
        const res = await api('POST', '/api/password', {
            current: document.getElementById('passwordCurrent').value, new: next
        });
        if (!res.ok) {
            error.textContent = apiError(res, {
                400: 'Le nouveau mot de passe doit faire entre 8 et 200 caractères.',
                403: 'Le mot de passe actuel est incorrect.'
            });
            return;
        }
        document.getElementById('passwordForm').reset();
        error.textContent = '';
        showToast('Mot de passe modifié. Vos autres appareils ont été déconnectés.', 'success');
    },

    // ---- Suggestions ----
    async submitSuggestion() {
        const name = document.getElementById('suggestName').value.trim();
        const category = document.getElementById('suggestCategory').value;
        const description = document.getElementById('suggestDescription').value.trim();
        const res = await api('POST', '/api/suggestions', { name, category, description });
        if (!res.ok) {
            showToast(apiError(res, {
                400: 'Indiquez un nom (80 caractères maximum) et une catégorie (40 maximum). Description : 500 maximum.',
                409: 'Cet aliment existe déjà ou a déjà été suggéré !'
            }), 'error');
            return;
        }
        document.getElementById('suggestForm').reset();
        await this.loadSuggestions();
        showToast('Merci pour votre suggestion ! Un administrateur va la relire.', 'success');
    },

    async loadSuggestions() {
        const res = await api('GET', '/api/suggestions');
        const mine = res.ok ? res.data : [];
        document.getElementById('suggestionsList').replaceChildren(...(mine.length === 0
            ? [emptyMessage(res.ok ? 'Aucune suggestion pour le moment.' : apiError(res))]
            : mine.map(s => h('div', { className: 'suggestion-item' },
                h('h4', {}, s.name),
                h('div', { className: 'category' }, `Catégorie : ${s.category}`),
                s.description ? h('div', { className: 'description' }, s.description) : null,
                h('div', { className: 'date' }, `${SUGGESTION_STATUS[s.status]}, suggéré le ${formatDate(s.created_at)}`)))));
    },

    // ---- Admin ----
    async showAdminView(view) {
        this.adminView = view;
        document.getElementById('foodForm').reset();
        document.getElementById('foodSaved').textContent = '';
        document.querySelectorAll('.admin-view-btn').forEach(btn => {
            btn.classList.toggle('selected', btn.dataset.view === view);
        });
        document.querySelectorAll('.admin-view').forEach(el => { el.hidden = el.id !== `admin-${view}`; });
        if (view === 'logs') {
            this.logPaged = false;
            await this.loadLogs();
        }
    },

    async loadAdmin() {
        const [registrations, suggestions, users, history, headRequests] = await Promise.all([
            api('GET', '/api/registrations'), api('GET', '/api/suggestions'),
            api('GET', '/api/users'), api('GET', '/api/requests/history'),
            api('GET', '/api/head-requests')
        ]);
        this.renderUsers(users);
        this.renderRequestHistory(history);
        const accounts = registrations.ok ? registrations.data : [];
        const foods = suggestions.ok ? suggestions.data.filter(s => s.status === 'pending') : [];
        const heads = headRequests.ok ? headRequests.data : [];
        const count = accounts.length + heads.length + foods.length;
        const label = (id, text, n) => { document.getElementById(id).textContent = n ? `${text} (${n})` : text; };
        label('adminModeBtn', '🛡️ Admin', count);
        label('adminRequestsTab', '📥 Demandes', accounts.length + heads.length);
        label('adminSuggestionsTab', '💡 Suggestions', foods.length);

        const row = (title, detail, accept, reject) => h('div', { className: 'rate-row' },
            h('div', { className: 'rate-row-info' },
                h('span', { className: 'rate-row-name' }, title),
                h('span', { className: 'rate-row-category' }, detail)),
            h('div', { className: 'row-actions' },
                h('button', { className: 'small-btn primary', onclick: accept }, 'Accepter'),
                h('button', { className: 'small-btn danger', onclick: reject }, 'Refuser')));
        const fill = (id, result, rows, empty) => document.getElementById(id).replaceChildren(
            ...(rows.length ? rows : [emptyMessage(result.ok ? empty : apiError(result))]));

        fill('adminRegistrations', registrations, accounts.map(a => row(
            `${a.display_name} (${a.username})`, `${a.email ? `${a.email} - ` : ''}Demandé le ${formatDate(a.created_at)}`,
            () => this.review(`/api/registrations/${a.id}/approve`),
            () => confirm(`Refuser et supprimer la demande de ${a.username} ?`)
                && this.review(`/api/registrations/${a.id}/reject`))), 'Aucune demande de compte.');
        fill('adminHeads', headRequests, heads.map(q => row(
            `👑 Nommer ${q.member} chef de la famille « ${q.family} »`,
            `Demandé par ${q.requested_by || 'inconnu'} le ${formatDate(q.created_at)}`,
            () => this.review(`/api/head-requests/${q.id}/accept`, { conflict: 'Cette personne a quitté la famille, ou la famille a déjà un chef.' }),
            () => this.review(`/api/head-requests/${q.id}/reject`))), 'Aucune demande de chef de famille.');
        fill('adminSuggestions', suggestions, foods.map(s => row(
            s.name, [s.category, `par ${s.created_by || 'inconnu'}`, s.description].filter(Boolean).join(' - '),
            () => this.review(`/api/suggestions/${s.id}/accept`, { conflict: 'Cet aliment existe déjà dans le catalogue.', catalogChanged: true }),
            () => this.review(`/api/suggestions/${s.id}/reject`))), 'Aucune suggestion à relire.');
    },

    renderUsers(res) {
        const container = document.getElementById('adminUsers');
        if (!res.ok) {
            container.replaceChildren(emptyMessage(apiError(res)));
            return;
        }
        container.replaceChildren(...res.data.map(u => {
            const button = (label, onclick, extra = '') => h('button', { className: `small-btn${extra}`, onclick }, label);
            const detail = [
                ROLES[u.role],
                u.email || 'sans email',
                u.profiles ? `profil ${u.profiles}, ${u.ratings} note${u.ratings > 1 ? 's' : ''}` : 'sans profil',
                `créé le ${formatDate(u.created_at)}`,
                u.last_login_at ? `vu le ${formatDate(u.last_login_at)}` : 'jamais connecté'
            ].join(' - ');
            return h('div', { className: 'rate-row' },
                h('div', { className: 'rate-row-info' },
                    h('span', { className: 'rate-row-name' }, u.suspended ? `⛔ ${u.username} (suspendu)` : u.username),
                    h('span', { className: 'rate-row-category' }, detail)),
                u.id === this.user.id ? h('span', { className: 'rate-row-category' }, 'Votre compte') : h('div', { className: 'row-actions' },
                    u.role !== 'admin' && !u.suspended ? button('Prendre sa place', () => this.askImpersonation(u)) : null,
                    button('Réinitialiser le mot de passe', () => this.resetPassword(u)),
                    u.suspended
                        ? button('Réactiver', () => this.manageUser('POST', `/api/users/${u.id}/reactivate`), ' primary')
                        : button('Suspendre', () => this.manageUser('POST', `/api/users/${u.id}/suspend`)),
                    button('Supprimer', () => this.deleteUser(u), ' danger')));
        }));
    },

    renderRequestHistory(res) {
        const by = (name) => name ? ` par ${name}` : '';
        const rows = (res.ok ? res.data : []).map(q => h('div', { className: 'rate-row' },
            h('div', { className: 'rate-row-info' },
                h('span', { className: 'rate-row-name' }, `${{ account: '👤', head: '👑' }[q.kind] || '💡'} ${q.name} (${q.detail})`),
                h('span', { className: 'rate-row-category' }, `Demandé le ${formatDate(q.requested_at)}${by(q.requested_by)}`)),
            h('div', { className: 'rate-row-info' },
                h('span', {}, q.status === 'accepted' ? '✅ Accepté' : '❌ Refusé'),
                h('span', { className: 'rate-row-category' },
                    q.reviewed_at ? `Le ${formatDate(q.reviewed_at)}${by(q.reviewed_by)}` : 'Date inconnue'))));
        document.getElementById('adminHistory').replaceChildren(...(rows.length ? rows
            : [emptyMessage(res.ok ? 'Aucune demande traitée.' : apiError(res))]));
    },

    async manageUser(method, path) {
        const res = await api(method, path);
        if (!res.ok) showToast(apiError(res, { 404: "Ce compte n'existe plus." }), 'error');
        await this.loadAdmin();
    },

    deleteUser(user) {
        this.askPassword({
            title: `Supprimer ${user.username}`,
            hint: `Suppression définitive de ${user.profiles
                ? `son compte, du profil ${user.profiles}, de ses ${user.ratings} note(s) et de son historique` : 'son compte'}.`,
            errors: { 404: "Ce compte n'existe plus." },
            run: (password) => api('DELETE', `/api/users/${user.id}`, { password }),
            done: () => this.loadAdmin()
        });
    },

    resetPassword(user) {
        this.askPassword({
            title: `Réinitialiser le mot de passe de ${user.username}`,
            hint: 'Son mot de passe actuel ne marchera plus et ses appareils seront déconnectés.',
            errors: { 404: "Ce compte n'existe plus." },
            run: (password) => api('POST', `/api/users/${user.id}/reset-password`, { password }),
            done: (data) => {
                this.openModal('tempPasswordModal');
                document.getElementById('tempPasswordUser').textContent = user.username;
                document.getElementById('copyPassword').textContent = '📋 Copier';
                const input = document.getElementById('tempPassword');
                input.value = data.password;
                input.select();
            }
        });
    },

    // Asks the admin for their password before a sensitive action. run gets it and
    // calls the API; done gets the answer.
    askPassword({ title, hint, run, done, errors = {} }) {
        this.openModal('confirmModal');
        this.confirmation = { run, done, errors };
        document.getElementById('confirmTitle').textContent = title;
        document.getElementById('confirmHint').textContent = hint;
    },

    async submitConfirmation() {
        const { run, done, errors } = this.confirmation;
        const res = await run(document.getElementById('confirmPassword').value);
        if (!res.ok) {
            document.getElementById('confirmError').textContent = apiError(res, { 403: 'Mot de passe incorrect.', ...errors });
            return;
        }
        this.closeModals();
        await done(res.data);
    },

    async submitPrompt() {
        const value = document.getElementById('promptInput').value.trim();
        if (!value) return;
        this.closeModals();
        if (this.promptCallback) await this.promptCallback(value);
    },

    // ---- Impersonation ----
    // Both ways reload the page, so that nothing of the other user stays in it.
    askImpersonation(user) {
        this.askPassword({
            title: `🎭 Prendre la place de ${user.username}`,
            hint: "Vous verrez ses données privées pendant 30 minutes au plus. C'est inscrit au journal.",
            errors: { 409: "Impossible d'agir pour ce compte." },
            run: (password) => api('POST', `/api/users/${user.id}/impersonate`, { password }),
            done: () => this.reloadAt('#/explorer')
        });
    },

    async stopImpersonation() {
        const res = await api('POST', '/api/impersonation/stop');
        if (!res.ok && res.status !== 401) showToast(apiError(res), 'error');
        else this.reloadAt('#/admin/comptes');
    },

    reloadAt(route) {
        document.querySelectorAll('form').forEach(form => form.reset()); // Firefox would fill them again
        history.replaceState(null, '', route);
        location.reload();
    },

    showImpersonation() {
        const banner = document.getElementById('impersonation');
        const active = Boolean(this.user && this.user.impersonated_by);
        clearTimeout(this.impersonationTimer);
        banner.hidden = !active;
        banner.replaceChildren();
        if (!active) return;
        banner.append(
            `🎭 ${this.user.impersonated_by}, vous agissez pour ${this.user.username} jusqu'au ${formatDate(this.user.impersonated_until)}. Seules les notes et les suggestions sont modifiables.`,
            h('button', { className: 'small-btn', id: 'stopImpersonation', onclick: () => this.stopImpersonation() }, 'Reprendre mon compte'));
        // The server goes back to the admin account by itself; so does the page.
        this.impersonationTimer = setTimeout(() => this.reloadAt('#/admin/comptes'),
            (this.user.impersonated_seconds + 1) * 1000);
    },

    async loadAdminGuide() {
        if (this.user?.role !== 'admin') return;
        const res = await api('GET', '/api/admin/guide');
        if (res.ok && this.user) {
            document.getElementById('adminGuide').replaceChildren(...res.data.map(item =>
                h('li', {}, h('strong', {}, item.title), ` : ${item.text}`)));
        }
    },

    async copyPassword() {
        const input = document.getElementById('tempPassword');
        input.select();
        let copied;
        try {
            await navigator.clipboard.writeText(input.value);
            copied = true;
        } catch (error) {
            copied = document.execCommand('copy'); // clipboard API needs HTTPS or localhost
        }
        document.getElementById('copyPassword').textContent = copied ? '✅ Copié' : 'Copiez avec Ctrl+C';
    },

    async refreshCatalog() {
        await this.loadFoods();
        this.refreshExplore();
        this.initializeSuggestForm();
        await this.loadRateFoods();
    },

    // Keeps the category afterwards, to add several foods in a row.
    async addFood() {
        const input = document.getElementById('foodName');
        const name = input.value.trim();
        const res = await api('POST', '/api/foods', { name, category: document.getElementById('foodCategory').value.trim() });
        document.getElementById('foodSaved').textContent = res.ok ? `✅ « ${name} » est dans le catalogue.` : apiError(res, {
            400: 'Indiquez un nom et une catégorie.', 409: 'Cet aliment existe déjà.'
        });
        if (!res.ok) return;
        input.value = '';
        input.focus();
        await this.refreshCatalog();
    },

    async review(path, { conflict, catalogChanged = false } = {}) {
        const res = await api('POST', path);
        if (!res.ok) {
            showToast(apiError(res, { 404: 'Cette demande a déjà été traitée.', 409: conflict }), 'error');
        } else if (catalogChanged) {
            await this.refreshCatalog();
        }
        await this.loadAdmin();
    }
});
