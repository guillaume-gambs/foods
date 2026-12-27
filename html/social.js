// "Comparer" and "Famille et amis" panels.

const LIKES = 3;    // from "J'aime"
const DISLIKES = 1; // up to "Je n'aime pas"
const RELATIONS = { self: 'Moi', family: 'Famille', friend: 'Amis', public: 'Listes publiques' };
const FAMILY_ROLES = { head: '👑 Chef de famille', member: 'Membre' };

Object.assign(FoodApp.prototype, {
    setupSocial() {
        ['compareA', 'compareB'].forEach(id => {
            document.getElementById(id).addEventListener('change', () => this.loadComparison());
        });
        onSubmit(document.getElementById('familyForm'), () => this.createFamily());
        onSubmit(document.getElementById('friendForm'), () => this.addFriend());
    },

    // The profiles whose list the visitor may see, with the reason (relation).
    async loadProfiles() {
        const res = await api('GET', '/api/profiles');
        this.profiles = res.ok ? res.data : [];
        this.profilesError = res.ok ? '' : apiError(res);
    },

    // <option>s grouped by relation, in the order of RELATIONS.
    profileOptions(profiles) {
        return Object.entries(RELATIONS).map(([relation, label]) => {
            const group = profiles.filter(p => p.relation === relation);
            return group.length ? h('optgroup', { label }, group.map(p => h('option', { value: p.slug }, p.name))) : null;
        }).filter(Boolean);
    },

    // Titled, collapsible list of foods with everybody's smiley.
    foodSection(title, foods, profiles, open = false) {
        return h('details', { className: 'food-section', open: open && foods.length > 0 },
            h('summary', {}, `${title} (${foods.length})`),
            foods.map(food => h('div', { className: 'rate-row' },
                h('div', { className: 'rate-row-info' },
                    h('span', { className: 'rate-row-name' }, food.name),
                    h('span', { className: 'rate-row-category' }, food.category)),
                h('div', {}, food.ratings.map((r, i) => ratingEmoji(r, profiles[i].name))))));
    },

    // ---- Comparison ----
    async openCompare(wantedA, wantedB) {
        await this.loadProfiles();
        const selects = ['compareA', 'compareB'].map(id => document.getElementById(id));
        const slugs = this.profiles.map(p => p.slug);
        const own = this.user && this.user.profiles[0];
        const first = own ? own.slug : slugs.includes('guillaume') ? 'guillaume' : slugs[0];
        const other = slugs.includes('guillaume') && first !== 'guillaume'
            ? 'guillaume' : slugs.find(slug => slug !== first);

        selects.forEach((select, i) => {
            const previous = [wantedA, wantedB][i] || select.value;
            select.replaceChildren(...this.profileOptions(this.profiles));
            select.value = slugs.includes(previous) ? previous : [first, other][i];
        });
        if (selects[0].value === selects[1].value) {
            selects[0].value = first;
            selects[1].value = other;
        }
        await this.loadComparison();
    },

    async loadComparison() {
        const [a, b] = ['compareA', 'compareB'].map(id => document.getElementById(id).value);
        const container = document.getElementById('compareResult');
        if (this.mode === 'compare') this.syncURL();
        const message = (text) => container.replaceChildren(emptyMessage(text));
        if (this.profiles.length < 2) {
            message(this.profilesError ? this.profilesError : this.user
                ? 'Vous ne voyez pas encore deux listes. Ajoutez un ami ou rejoignez une famille.'
                : 'Les listes sont privées par défaut. Connectez-vous pour comparer celles de votre famille et de vos amis.');
            return;
        }
        if (a === b) {
            message('Choisissez deux personnes différentes.');
            return;
        }
        message('Chargement...');
        const res = await api('GET', `/api/compare?profiles=${encodeURIComponent(a)},${encodeURIComponent(b)}`);
        if (a !== document.getElementById('compareA').value || b !== document.getElementById('compareB').value) return;
        if (!res.ok) {
            message(apiError(res, { 404: "Cette liste n'est plus visible." }));
            return;
        }

        const { profiles, foods } = res.data;
        const common = foods.filter(f => f.ratings.every(r => r !== null));
        if (common.length === 0) {
            message("Ces deux personnes n'ont encore noté aucun aliment en commun.");
            return;
        }
        const gap = (f) => Math.abs(f.ratings[0] - f.ratings[1]);
        const match = Math.round(100 - common.reduce((sum, f) => sum + gap(f), 0) / common.length / 5 * 100);
        container.replaceChildren(
            h('div', { className: 'match-score' }, `${match} %`),
            h('p', { className: 'match-label' },
                `de goûts en commun, sur ${common.length} aliment${common.length > 1 ? 's' : ''} noté${common.length > 1 ? 's' : ''} par les deux`),
            this.foodSection('😋 Aimé par les deux', common.filter(f => Math.min(...f.ratings) >= LIKES), profiles, true),
            this.foodSection('⚡ Les plus gros désaccords',
                common.filter(f => gap(f) >= 2).sort((x, y) => gap(y) - gap(x)), profiles, true),
            this.foodSection("😖 Aucun des deux n'aime", common.filter(f => Math.max(...f.ratings) <= DISLIKES), profiles),
            this.foodSection('❓ Noté par une seule personne', foods.filter(f => f.ratings.includes(null)), profiles));
    },

    // ---- Family and friends ----
    async openFamilies(id = null) {
        ['familyForm', 'friendForm'].forEach(form => document.getElementById(form).reset());
        ['familyError', 'friendError'].forEach(error => { document.getElementById(error).textContent = ''; });
        document.getElementById('familyResult').replaceChildren();
        await this.loadSocial();
        const family = this.families.find(f => f.id === id && f.status === 'accepted');
        if (family) await this.showFamily(family);
        else this.shownFamily = null;
    },

    // Loads both lists and shows the number of invitations on the tab.
    async loadSocial() {
        const [families, friends] = await Promise.all([api('GET', '/api/families'), api('GET', '/api/friends')]);
        this.families = families.ok ? families.data : [];
        this.friends = friends.ok ? friends.data : [];
        const waiting = this.families.filter(f => f.status === 'pending').length
            + this.friends.filter(f => f.status === 'received').length;
        document.getElementById('familyModeBtn').textContent = `👥 Famille et amis${waiting ? ` (${waiting})` : ''}`;

        const fill = (target, res, rows, empty) => document.getElementById(target).replaceChildren(
            ...(rows.length ? rows : [emptyMessage(res.ok ? empty : apiError(res))]));
        fill('familyList', families, this.families.map(f => this.familyCard(f)), 'Aucune famille pour le moment.');
        fill('friendList', friends, this.friends.map(f => this.friendRow(f)), 'Aucun ami pour le moment.');
    },

    // Runs an action of this panel, then refreshes it. A question is asked first
    // when given. keepOnError leaves the panel as it is on a failure.
    async socialAction(method, path, body, { question, errors, keepOnError = false } = {}) {
        if (question && !confirm(question)) return;
        const res = await api(method, path, body);
        if (!res.ok) showToast(apiError(res, errors), 'error');
        if (!res.ok && keepOnError) return; // what was typed can be corrected
        await this.loadSocial();
        const shown = this.families.find(f => f.id === this.shownFamily && f.status === 'accepted');
        if (shown) await this.showFamily(shown, { scroll: false });
        else this.closeFamily();
    },

    familyCard(family) {
        const button = (label, onclick, extra = '') => h('button', { type: 'button', className: `small-btn${extra}`, onclick }, label);
        const url = `/api/families/${family.id}`;
        const me = this.user.profiles[0];
        const isHead = family.role === 'head';
        const alone = family.members.filter(m => m.status === 'accepted').length === 1;
        const lastHead = { 409: alone ? 'Vous êtes seul dans cette famille : utilisez « Supprimer ».'
            : "C'est le seul chef de famille : nommez-en un autre d'abord." };

        if (family.status === 'pending') {
            return h('div', { className: 'family-card' }, h('div', { className: 'rate-row' },
                h('div', { className: 'rate-row-info' },
                    h('span', { className: 'rate-row-name' }, `✉️ Invitation : ${family.name}`),
                    h('span', { className: 'rate-row-category' },
                        `De ${family.members.map(m => m.name).join(', ')}. En acceptant, les membres et vous verrez vos listes.`)),
                h('div', { className: 'row-actions' },
                    button('Accepter', () => this.socialAction('POST', `${url}/accept`, null, { errors: { 404: 'Cette invitation a été annulée ou déjà acceptée.' } }), ' primary'),
                    button('Refuser', () => this.socialAction('DELETE', `${url}/members/${me.id}`, null, { errors: { 404: 'Cette invitation a été annulée.' } }), ' danger'))));
        }

        const memberRow = (m, extra) => h('div', { className: 'rate-row' },
            h('div', { className: 'rate-row-info' },
                h('span', { className: 'rate-row-name' }, m.id === me.id ? `${m.name} (vous)` : m.name),
                h('span', { className: 'rate-row-category' }, m.status === 'pending' ? '⏳ Invitation envoyée' : FAMILY_ROLES[m.role])),
            h('div', { className: 'row-actions' },
                extra,
                isHead && m.status === 'accepted' ? button(m.role === 'head' ? 'Rendre membre' : 'Nommer chef',
                    () => this.socialAction('PUT', `${url}/members/${m.id}`, { role: m.role === 'head' ? 'member' : 'head' }, { errors: lastHead })) : null,
                m.id === me.id
                    ? button('Quitter', () => this.leaveFamily(family, me, lastHead), ' danger')
                    : isHead ? button(m.status === 'pending' ? 'Annuler' : 'Retirer', () => this.socialAction('DELETE', `${url}/members/${m.id}`, null, {
                        question: m.status === 'pending' ? null : `Retirer ${m.name} de « ${family.name} » ?`, errors: lastHead
                    }), ' danger') : null));

        const input = h('input', {
            type: 'text', placeholder: 'Identifiant de la personne', maxLength: 30, required: true, autocapitalize: 'none',
            ariaLabel: `Identifiant de la personne à inviter dans ${family.name}`
        });
        const propose = (m) => button('Proposer comme chef', () => this.socialAction('POST', `${url}/head-request`, { member: m.id }, {
            question: `Demander à un administrateur de nommer ${m.name} chef de « ${family.name} » ?`,
            errors: { 409: 'Une demande est déjà en cours, ou un chef est de retour.' }
        }));
        const invite = h('form', { className: 'inline-form' }, input,
            h('button', { type: 'submit', className: 'small-btn primary' }, 'Inviter'));
        onSubmit(invite, () => this.socialAction('POST', `${url}/members`, { username: input.value.trim() }, { errors: {
            404: 'Aucun compte avec cet identifiant.', 409: 'Cette personne est déjà dans la famille ou déjà invitée.',
            400: 'Cette famille est complète (20 personnes).'
        }, keepOnError: true }));

        return h('div', { className: 'family-card' },
            h('div', { className: 'rate-row' },
                h('div', { className: 'rate-row-info' },
                    h('span', { className: 'rate-row-name' }, `👨‍👩‍👧 ${family.name}`),
                    h('span', { className: 'rate-row-category' }, `Votre rôle : ${FAMILY_ROLES[family.role]}`)),
                h('div', { className: 'row-actions' },
                    button('Voir les goûts', () => this.showFamily(family, { push: true }), ' primary'),
                    isHead ? button('Renommer', () => this.renameFamily(family)) : null,
                    isHead ? button('Supprimer', () => this.deleteFamily(family), ' danger') : null)),
            family.requested ? h('p', { className: 'rate-hint' }, `⏳ Un administrateur doit décider si ${family.requested} devient chef de famille.`)
                : family.headless ? h('p', { className: 'rate-hint' }, "Cette famille n'a plus de chef disponible. Proposez quelqu'un, un administrateur décidera.") : null,
            family.members.map(m => memberRow(m, family.headless && !family.requested && m.status === 'accepted' && m.role !== 'head' ? propose(m) : null)),
            isHead ? invite : null);
    },

    async createFamily() {
        const res = await api('POST', '/api/families', { name: document.getElementById('familyName').value.trim() });
        if (res.ok) {
            document.getElementById('familyForm').reset();
            await this.loadSocial();
        }
        document.getElementById('familyError').textContent = res.ok ? '' : apiError(res, { 400: 'Choisissez un nom de 40 caractères maximum.' });
    },

    renameFamily(family) {
        this.openModal('promptModal');
        document.getElementById('promptTitle').textContent = 'Renommer la famille';
        const input = document.getElementById('promptInput');
        input.value = family.name;
        input.select();
        this.promptCallback = async (value) => {
            if (value === family.name) return;
            await this.socialAction('PUT', `/api/families/${family.id}`, { name: value }, { errors: { 400: 'Nom trop long (40 caractères maximum).' } });
        };
    },

    closeFamily() {
        this.shownFamily = null;
        document.getElementById('familyResult').replaceChildren();
        if (this.mode === 'family') this.syncURL();
    },

    async leaveFamily(family, me, errors) {
        await this.socialAction('DELETE', `/api/families/${family.id}/members/${me.id}`, null, {
            question: `Quitter « ${family.name} » ? Ses membres ne verront plus votre liste.`, errors
        });
    },

    async deleteFamily(family) {
        await this.socialAction('DELETE', `/api/families/${family.id}`, null, {
            question: `Supprimer la famille « ${family.name} » pour tout le monde ? Les notes sont conservées.`
        });
    },

    friendRow(friend) {
        const url = `/api/friends/${friend.id}`;
        const button = (label, onclick, extra) => h('button', { type: 'button', className: `small-btn${extra}`, onclick }, label);
        const [detail, ...actions] = {
            friend: ['Vous voyez vos listes', button('Retirer', () => this.socialAction('DELETE', url, null, {
                question: `Retirer ${friend.name} de vos amis ?`
            }), ' danger')],
            sent: ['⏳ Demande envoyée', button('Annuler', () => this.socialAction('DELETE', url), ' danger')],
            received: ['✉️ Veut être votre ami',
                button('Accepter', () => this.socialAction('POST', `${url}/accept`, null, { errors: { 404: 'Cette demande a été annulée ou déjà acceptée.' } }), ' primary'),
                button('Refuser', () => this.socialAction('DELETE', url, null, { errors: { 404: 'Cette demande a été annulée.' } }), ' danger')]
        }[friend.status];
        return h('div', { className: 'rate-row' },
            h('div', { className: 'rate-row-info' },
                h('span', { className: 'rate-row-name' }, friend.name),
                h('span', { className: 'rate-row-category' }, detail)),
            h('div', { className: 'row-actions' }, actions));
    },

    async addFriend() {
        const res = await api('POST', '/api/friends', { username: document.getElementById('friendUsername').value.trim() });
        if (res.ok) {
            document.getElementById('friendForm').reset();
            await this.loadSocial();
        }
        document.getElementById('friendError').textContent = res.ok ? '' : apiError(res, {
            400: 'Vous ne pouvez pas vous ajouter vous-même.',
            404: 'Aucun compte avec cet identifiant.',
            409: 'Cette personne est déjà votre ami ou a déjà reçu votre demande.'
        });
    },

    async showFamily(family, { push = false, scroll = true } = {}) {
        this.shownFamily = family.id;
        if (this.mode === 'family') this.syncURL(push);
        const container = document.getElementById('familyResult');
        const members = family.members.filter(m => m.status === 'accepted');
        const message = (text) => container.replaceChildren(h('p', { className: 'notice' }, text));
        if (members.length < 2) {
            message(`Vous êtes seul dans « ${family.name} ». Les goûts s'afficheront dès qu'une personne aura accepté votre invitation.`);
            return;
        }
        const res = await api('GET', `/api/compare?profiles=${members.map(m => encodeURIComponent(m.slug)).join(',')}`);
        if (this.shownFamily !== family.id) return; // another one was opened meanwhile
        if (!res.ok) {
            message(apiError(res, { 404: 'Cette famille a changé, rechargez la page.' }));
            return;
        }
        const { profiles, foods } = res.data;
        const known = (f) => f.ratings.filter(r => r !== null);
        const average = (f) => known(f).reduce((sum, r) => sum + r, 0) / known(f).length;
        const ranked = [...foods].sort((x, y) => average(y) - average(x));
        const everyone = (f) => known(f).length === profiles.length;
        const refused = (f) => Math.min(...known(f)) <= DISLIKES;
        const loved = (f) => Math.min(...known(f)) >= LIKES;
        const silent = profiles.filter((_, i) => foods.every(f => f.ratings[i] === null)).map(p => p.name);

        container.replaceChildren(
            h('h3', {}, `Les goûts de « ${family.name} »`),
            h('p', { className: 'rate-hint' }, `Smileys dans l'ordre : ${profiles.map(p => p.name).join(', ')}.`),
            ...(silent.length ? [h('p', { className: 'notice' }, `Pas encore de note pour : ${silent.join(', ')}.`)] : []),
            this.foodSection('😋 Tout le monde aime', ranked.filter(f => everyone(f) && loved(f)), profiles, true),
            this.foodSection("🙂 Aimé, mais tout le monde n'a pas noté", ranked.filter(f => !everyone(f) && loved(f)), profiles),
            this.foodSection("🚫 À éviter : au moins une personne n'aime pas", ranked.filter(refused).reverse(), profiles, true),
            this.foodSection('😐 Sans enthousiasme', ranked.filter(f => !loved(f) && !refused(f)), profiles));
        if (scroll) container.scrollIntoView({ behavior: 'smooth', block: 'start' });
    }
});
